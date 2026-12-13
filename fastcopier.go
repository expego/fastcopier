package fastcopier

import (
	"fmt"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
)

// ctxPool reuses Context objects to reduce per-call allocations.
var ctxPool = sync.Pool{
	New: func() any {
		return newContext()
	},
}

// mergeCtxPool reuses Context objects for Merge (SkipZeroFields=true) calls.
var mergeCtxPool = sync.Pool{
	New: func() any {
		return newContext()
	},
}

// maxPooledMemo caps the sharing memo a pooled Context keeps between calls.
const maxPooledMemo = 1024

const (
	// DefaultTagName is the struct tag key used to configure field copying.
	DefaultTagName = "fastcopier"
)

// tagState pairs the default tag with a generation so one atomic load yields a consistent snapshot.
type tagState struct {
	name string
	gen  uint32
}

var defaultTagState atomic.Pointer[tagState]

func init() {
	defaultTagState.Store(&tagState{name: DefaultTagName})
}

// CircularRefPolicy controls what happens when a pointer cycle is detected during copying.
type CircularRefPolicy int

const (
	// CircularRefError returns ErrCircularReference when a cycle is detected (default).
	CircularRefError CircularRefPolicy = iota
	// CircularRefSkip silently sets the back-pointer to nil instead of returning an error.
	CircularRefSkip
)

// Context holds configuration for a single copy operation.
type Context struct {
	// CopyBetweenPtrAndValue allows copying between pointers and values (default: true).
	CopyBetweenPtrAndValue bool

	// IgnoreNonCopyableTypes silently skips non-copyable types instead of returning an error (default: false).
	IgnoreNonCopyableTypes bool

	// UseGlobalCache controls whether the global plan cache is used (default: true).
	UseGlobalCache bool

	// CircularRef controls behaviour when a pointer cycle is detected (default: CircularRefError).
	CircularRef CircularRefPolicy

	// SkipZeroFields skips copying fields whose source value is the zero value for its type.
	// When true, only non-zero source fields overwrite the destination — useful for PATCH semantics.
	// Used by Merge; can also be set directly via WithSkipZeroFields.
	SkipZeroFields bool

	// PreserveSharing keeps dst's pointer graph isomorphic to src's: shared pointers stay shared
	// and pointer cycles are rebuilt. Ignored under SkipZeroFields (Merge). See WithPreserveSharing.
	PreserveSharing bool

	// TagName overrides the struct tag key used for field configuration (default: "fastcopier").
	// When empty, the global defaultTagName is used.
	TagName string

	// fieldMask, when non-nil, restricts copying to only the named fields (matched by key after tag resolution).
	fieldMask map[string]struct{}

	cache planCache

	// acquired is set while a Context handed out by AcquireContext is held, so ReleaseContext is idempotent.
	acquired atomic.Bool

	// visited tracks pointer addresses for circular-reference detection (lazy-initialised).
	visited map[ptrKey]bool

	// visitedAgg tracks maps and slices on the current copy path (lazy-initialised).
	visitedAgg map[aggKey]struct{}

	// ptrPath and aggPath hold the first maxPathDepth in-progress pointers and aggregates; deeper ones spill to the maps.
	ptrPath [maxPathDepth]uintptr
	ptrTyp  [maxPathDepth]uint32
	aggPath [maxPathDepth]aggKey
	nPtr    int
	nAgg    int

	// memo maps each src pointee to its dst copy when PreserveSharing is on (lazy-initialised).
	memo map[memoKey]reflect.Value

	// building holds plan keys under construction so recursive types resolve to a deferredPlan.
	building map[planKey]struct{}

	// bufs holds zeroed scratch values for map iteration; it deliberately survives reset for reuse.
	bufs []scratchBuf

	guard sliceGuard

	// detached is set while filling fresh memory not yet linked into dst, which src therefore cannot reach.
	detached bool

	flags uint8

	// resolveDepth is >0 while resolvePlan is building, so nested results stay out of the plan table.
	resolveDepth int

	// defTag/tagGen snapshot the default tag at prepare so plan keys and tag lookups agree.
	defTag string
	tagGen uint32
}

func newContext() *Context {
	return &Context{
		CopyBetweenPtrAndValue: true,
		UseGlobalCache:         true,
	}
}

// Option is a configuration function for Copy.
type Option func(ctx *Context)

// WithCopyBetweenPtrAndValue sets whether copying between pointers and values is allowed.
func WithCopyBetweenPtrAndValue(flag bool) Option {
	return func(ctx *Context) { ctx.CopyBetweenPtrAndValue = flag }
}

// WithIgnoreNonCopyableTypes sets whether non-copyable types are silently skipped.
func WithIgnoreNonCopyableTypes(flag bool) Option {
	return func(ctx *Context) { ctx.IgnoreNonCopyableTypes = flag }
}

// WithGlobalCache sets whether the global plan cache is used.
func WithGlobalCache(flag bool) Option {
	return func(ctx *Context) { ctx.UseGlobalCache = flag }
}

// WithPreserveSharing makes pointers shared in src stay shared in dst and rebuilds pointer cycles.
func WithPreserveSharing(flag bool) Option {
	return func(ctx *Context) { ctx.PreserveSharing = flag }
}

// Copy performs a deep copy from src into dst.
// dst must be a non-nil pointer to a struct, slice, or map; src may be a value or pointer.
// For the common []Src → []Dst conversion, see Map.
func Copy(dst, src any, options ...Option) error {
	dstVal, srcVal, dstType, err := validateAndDeref(dst, src)
	if err != nil {
		return err
	}

	if len(options) == 0 {
		if e := lookupDefault(dstType, srcVal.Type()); e != nil {
			return runEntry(e, dstVal, srcVal)
		}
	}

	ctx := ctxPool.Get().(*Context)
	for _, opt := range options {
		opt(ctx)
	}
	ctx.prepare()
	if ctx.sharing() && srcVal.CanAddr() {
		// A pointer back to the root src must resolve to dst itself.
		ctx.remember(memoKey{ptr: srcVal.UnsafeAddr(), srcType: srcVal.Type(), dstType: dstType}, dstVal.Addr())
	}

	plan, err := resolvePlan(ctx, dstType, srcVal.Type())
	if err != nil {
		ctx.reset()
		ctxPool.Put(ctx)
		return err
	}
	err = plan.Copy(dstVal, srcVal, ctx)
	ctx.reset()
	ctxPool.Put(ctx)
	return err
}

// copyFreshRoot is Copy for a dst known to be a zero value, so no dst storage can be reused.
func copyFreshRoot(dst, src any, options []Option) error {
	dstVal, srcVal, dstType, err := validateAndDeref(dst, src)
	if err != nil {
		return err
	}

	if len(options) == 0 {
		if e := lookupDefault(dstType, srcVal.Type()); e != nil {
			return runEntryFresh(e, dstVal, srcVal)
		}
	}
	// Mirrors Copy's tail, which stays inline: an extra call costs ~1 ns on flat copies.
	return copyFreshResolved(dstVal, srcVal, dstType, options)
}

func copyFreshResolved(dstVal, srcVal reflect.Value, dstType reflect.Type, options []Option) error {
	ctx := ctxPool.Get().(*Context)
	for _, opt := range options {
		opt(ctx)
	}
	ctx.prepare()
	if ctx.sharing() && srcVal.CanAddr() {
		// A pointer back to the root src must resolve to dst itself.
		ctx.remember(memoKey{ptr: srcVal.UnsafeAddr(), srcType: srcVal.Type(), dstType: dstType}, dstVal.Addr())
	}

	plan, err := resolvePlan(ctx, dstType, srcVal.Type())
	if err != nil {
		ctx.reset()
		ctxPool.Put(ctx)
		return err
	}
	err = ctx.copyDetached(plan, dstVal, srcVal)
	ctx.reset()
	ctxPool.Put(ctx)
	return err
}

// runEntry runs a table hit, taking a Context from the pool only when the plan needs one.
func runEntry(e *tableEntry, dst, src reflect.Value) error {
	switch e.mode {
	case modeAssign:
		dst.Set(src)
		return nil
	case modeNoCtx:
		return e.plan.Copy(dst, src, nil)
	case modeBridged:
		ctx := ctxPool.Get().(*Context)
		ctx.prepare()
		err := e.plan.(*bridgedPlan).copyFn(dst, src, ctx)
		ctx.reset()
		ctxPool.Put(ctx)
		return err
	}
	ctx := ctxPool.Get().(*Context)
	ctx.prepare()
	err := e.plan.Copy(dst, src, ctx)
	ctx.reset()
	ctxPool.Put(ctx)
	return err
}

// runEntryFresh is runEntry for a zero dst: only Context plans have a fresh-dst path.
func runEntryFresh(e *tableEntry, dst, src reflect.Value) error {
	if e.mode != modeCtx {
		return runEntry(e, dst, src)
	}
	ctx := ctxPool.Get().(*Context)
	ctx.prepare()
	err := ctx.copyDetached(e.plan, dst, src)
	ctx.reset()
	ctxPool.Put(ctx)
	return err
}

// validateAndDeref performs the pre-flight checks shared by Copy and Merge:
//   - both dst and src must be non-nil
//   - dst must be a non-nil pointer
//   - src must be non-nil (if a pointer)
//   - src is dereferenced once so callers always receive a non-pointer srcVal
//
// On success it returns the dereferenced dst value, the dereferenced src value,
// and the element type of dst. On failure it returns a descriptive wrapped error.
func validateAndDeref(dst, src any) (dstVal, srcVal reflect.Value, dstType reflect.Type, err error) {
	if dst == nil || src == nil {
		err = fmt.Errorf("%w: source and destination must be non-nil", ErrValueInvalid)
		return
	}
	dstVal = reflect.ValueOf(dst)
	srcVal = reflect.ValueOf(src)
	dstType = dstVal.Type()
	if dstType.Kind() != reflect.Pointer {
		err = fmt.Errorf("%w: destination must be a pointer", ErrTypeInvalid)
		return
	}
	dstVal = dstVal.Elem()
	dstType = dstType.Elem()
	if !dstVal.IsValid() {
		err = fmt.Errorf("%w: destination must be non-nil", ErrValueInvalid)
		return
	}
	if srcVal.Kind() == reflect.Pointer && srcVal.IsNil() {
		err = fmt.Errorf("%w: source must be non-nil", ErrValueInvalid)
		return
	}
	if srcVal.Kind() == reflect.Pointer {
		srcVal = srcVal.Elem()
	}
	return
}

// reset clears per-call state so the Context can be returned to the pool.
// It resets ALL fields to their defaults so that no stale state leaks between calls.
func (ctx *Context) reset() {
	ctx.nPtr, ctx.nAgg = 0, 0
	for k := range ctx.visited {
		delete(ctx.visited, k)
	}
	for k := range ctx.visitedAgg {
		delete(ctx.visitedAgg, k)
	}
	if len(ctx.memo) > maxPooledMemo {
		ctx.memo = nil // don't pin a huge table in the pool
	} else if len(ctx.memo) > 0 {
		clear(ctx.memo) // drops every src/dst reference
	}
	if ctx.guard.active {
		ctx.guard = sliceGuard{} // only left set if a copy panicked
	}
	ctx.fieldMask = nil
	ctx.TagName = ""
	ctx.SkipZeroFields = false
	ctx.PreserveSharing = false
	ctx.IgnoreNonCopyableTypes = false
	ctx.CircularRef = CircularRefError
	ctx.CopyBetweenPtrAndValue = true
	ctx.UseGlobalCache = true
	ctx.flags = 0
	ctx.detached = false
	ctx.resolveDepth = 0
	ctx.defTag = ""
	ctx.tagGen = 0
	ctx.cache = nil
}

// effectiveTagName returns the tag name to use for this context.
func (ctx *Context) effectiveTagName() string {
	if ctx.TagName != "" {
		return ctx.TagName
	}
	if ctx.defTag != "" {
		return ctx.defTag
	}
	return defaultTagState.Load().name
}

// WithCircularReferencePolicy sets the behaviour when a pointer cycle is detected.
func WithCircularReferencePolicy(p CircularRefPolicy) Option {
	return func(ctx *Context) { ctx.CircularRef = p }
}

// WithTagName overrides the struct tag key used for field configuration for this copy operation.
// When not set, the global defaultTagName ("fastcopier") is used.
// Using a custom tag name bypasses the global plan cache to avoid cross-contamination.
func WithTagName(tag string) Option {
	tag = strings.TrimSpace(tag) // once, here: the returned Option may be shared across goroutines
	return func(ctx *Context) {
		if tag != "" {
			ctx.TagName = tag
			ctx.UseGlobalCache = false
		}
	}
}

// WithFields restricts copying to only the named fields (matched by key after tag resolution).
//
// WARNING: WithFields bypasses the global plan cache on every call. Do NOT use it in
// hot loops — each call rebuilds the field-filtered plan from scratch. For repeated
// use with the same field set, call MustRegister (or Inspect) once at startup and
// then use Copy without options; the cached plan already covers only the fields you
// registered.
func WithFields(fields ...string) Option {
	return func(ctx *Context) {
		if len(fields) == 0 {
			return
		}
		ctx.fieldMask = make(map[string]struct{}, len(fields))
		for _, f := range fields {
			ctx.fieldMask[f] = struct{}{}
		}
		ctx.UseGlobalCache = false
	}
}

// WithSkipZeroFields instructs Copy to skip any source field whose value is the zero
// value for its type. Only non-zero fields overwrite the destination.
// This is the PATCH semantics option — see also Merge.
func WithSkipZeroFields(skip bool) Option {
	return func(ctx *Context) { ctx.SkipZeroFields = skip }
}

// Clone returns a deep copy of src.
// It is a generic convenience wrapper around Copy that eliminates the need to
// pre-declare a destination variable and pass its address.
func Clone[T any](src T, options ...Option) (T, error) {
	if len(options) == 0 {
		t := reflect.TypeFor[T]()
		if e := lookupDefault(t, t); e != nil {
			if e.mode == modeAssign {
				return src, nil // flat, tag-free: the by-value parameter already is the deep copy
			}
			if p, ok := e.plan.(*registeredFuncPlan[T, T]); ok {
				return cloneRegistered(p, src)
			}
			if p, ok := e.plan.(*bridgedPlan); ok {
				if fn, ok := p.ctxFn.(func(*T, *T, *Context) error); ok {
					return cloneRegisteredCtx(fn, src)
				}
			}
		}
	}
	box := &cloneBox[T]{src: src}
	err := copyFreshRoot(&box.dst, &box.src, options)
	return box.dst, err
}

// cloneBox lets Clone allocate dst and src together.
type cloneBox[T any] struct{ dst, src T }

// cloneRegistered calls a registered T-to-T copier directly, skipping reflection.
func cloneRegistered[T any](p *registeredFuncPlan[T, T], src T) (T, error) {
	box := &cloneBox[T]{src: src}
	err := p.fn(&box.dst, &box.src)
	return box.dst, err
}

// cloneRegisteredCtx is cloneRegistered for a generated copier that takes the call's Context.
func cloneRegisteredCtx[T any](fn func(*T, *T, *Context) error, src T) (T, error) {
	box := &cloneBox[T]{src: src}
	ctx := ctxPool.Get().(*Context)
	ctx.prepare()
	err := fn(&box.dst, &box.src, ctx)
	ctx.reset()
	ctxPool.Put(ctx)
	return box.dst, err
}

// Map converts a []Src slice into a []Dst slice by copying each element.
// It is a generic convenience wrapper around Copy for the common []Src → []Dst
// pattern, eliminating the need to pre-declare the destination slice.
//
// Note: passing options disables the global plan cache for this call (a fresh plan is
// built each time). For hot-loop use, call MustRegister at startup and omit options.
//
// Example:
//
//	dtos, err := fastcopier.Map[UserEntity, UserDTO](entities)
func Map[Src, Dst any](src []Src, options ...Option) ([]Dst, error) {
	var dst []Dst
	if err := Copy(&dst, &src, options...); err != nil {
		return nil, err
	}
	return dst, nil
}

// Merge copies only the non-zero fields of src into dst, leaving existing dst
// values intact where the corresponding src field is zero.
//
// This implements PATCH semantics: only fields explicitly set in src overwrite dst.
// It is equivalent to Copy with WithSkipZeroFields(true).
//
// Example:
//
//	existing := User{Name: "Alice", Age: 30, Email: "alice@example.com"}
//	patch := User{Email: "new@example.com"} // only Email is non-zero
//	fastcopier.Merge(&existing, &patch)
//	// existing.Name == "Alice", existing.Age == 30, existing.Email == "new@example.com"
func Merge(dst, src any, options ...Option) error {
	if len(options) == 0 {
		// Fast path: use a dedicated pool for SkipZeroFields=true contexts,
		// avoiding the []Option allocation that WithSkipZeroFields(true) would cause.
		dstVal, srcVal, dstType, err := validateAndDeref(dst, src)
		if err != nil {
			return err
		}

		ctx := mergeCtxPool.Get().(*Context)
		ctx.SkipZeroFields = true
		ctx.prepare()

		plan, err := resolvePlan(ctx, dstType, srcVal.Type())
		if err != nil {
			ctx.reset()
			mergeCtxPool.Put(ctx)
			return err
		}
		err = plan.Copy(dstVal, srcVal, ctx)
		ctx.reset()
		mergeCtxPool.Put(ctx)
		return err
	}
	opts := make([]Option, 0, len(options)+1)
	opts = append(opts, WithSkipZeroFields(true))
	opts = append(opts, options...)
	return Copy(dst, src, opts...)
}

// SetDefaultTagName changes the struct tag key used for field configuration.
// It is safe to call at any time: cached plans are keyed by tag generation, so
// copies started afterwards use the new tag without ClearCache.
func SetDefaultTagName(tag string) {
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return
	}
	for {
		old := defaultTagState.Load()
		if defaultTagState.CompareAndSwap(old, &tagState{name: tag, gen: old.gen + 1}) {
			break
		}
	}
	globalCache.clear() // drop plans keyed by the old generation
	invalidatePlans()
}

// MustRegister pre-builds and validates the copy plan for the given (dst, src) type
// pair, panicking if the plan cannot be constructed. Call this in init() or main()
// to catch field mapping errors at startup rather than at runtime.
//
// It is a no-op if the plan is already cached from a previous call.
//
// Example:
//
//	func init() {
//	    fastcopier.MustRegister(&UserDTO{}, &UserEntity{})
//	    fastcopier.MustRegister(&OrderDTO{}, &OrderEntity{})
//	}
func MustRegister(dst, src any, options ...Option) {
	_, err := Inspect(dst, src, options...)
	if err != nil {
		panic(fmt.Sprintf("fastcopier.MustRegister: %v", err))
	}
}

// MustRegisterWithFields validates that a copy plan restricted to the named fields
// can be constructed for the given (dst, src) type pair, panicking if it cannot.
// Call this in init() or main() to catch field mapping errors for partial-copy
// operations at startup rather than at runtime.
//
// Note: because WithFields bypasses the global plan cache, callers still pay
// plan-build cost on each Copy call that uses WithFields. For hot paths, consider
// pre-registering the full plan with MustRegister and avoiding WithFields at runtime.
//
// Example:
//
//	func init() {
//	    fastcopier.MustRegisterWithFields(&UserDTO{}, &UserEntity{}, "Name", "Email")
//	}
func MustRegisterWithFields(dst, src any, fields ...string) {
	_, err := Inspect(dst, src, WithFields(fields...))
	if err != nil {
		panic(fmt.Sprintf("fastcopier.MustRegisterWithFields: %v", err))
	}
}

// ClearCache discards all cached copy plans. Useful in tests to force plan
// rebuilds after changing options or tag names. Not needed in production.
func ClearCache() {
	globalCache.clear()
	invalidatePlans()
}
