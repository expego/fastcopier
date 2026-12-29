package fastcopier

import (
	"fmt"
	"reflect"
	"strings"
	"sync"
)

// ctxPool reuses Context objects to reduce per-call allocations.
var ctxPool = sync.Pool{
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

// CircularRefPolicy controls what happens when a pointer cycle is detected during copying.
type CircularRefPolicy int

const (
	// CircularRefError returns ErrCircularReference when a cycle is detected (default).
	CircularRefError CircularRefPolicy = iota
	// CircularRefSkip silently zeroes the back-reference instead of returning an error.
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

	// SkipZeroFields leaves dst fields alone where src is zero (PATCH semantics); Merge sets it.
	SkipZeroFields bool

	// PreserveSharing keeps shared pointers shared and rebuilds cycles, except under SkipZeroFields (Merge).
	PreserveSharing bool

	// TagName overrides the struct tag key for this call; empty means the package default.
	TagName string

	// fieldTags, when non-nil, holds the virtual tags of WithFieldTags and the plans built with them.
	fieldTags *fieldTagSet

	// nilOnZero tags every nillable dst field ",nilonzero".
	nilOnZero bool

	// fieldMask, when non-nil, names the keys (after tag resolution) copied in the outermost struct.
	fieldMask map[string]struct{}

	// path holds the values being copied, to find cycles: the first maxPathDepth in order, deeper ones in deepPath with their position.
	path     [maxPathDepth]pathKey
	depth    int
	deepPath map[pathKey]int

	// memo maps each src pointee to its dst copy when PreserveSharing is on (lazy-initialised).
	memo map[memoKey]reflect.Value

	// built holds the plans this Context has built but not published; building is set during a build.
	built    map[planKey]builtPlan
	building bool
	private  bool // this call's plans are never published

	// bufs holds zeroed scratch values for map iteration; it deliberately survives reset for reuse.
	bufs []scratchBuf

	guard sliceGuard

	// pathErr is the engine's last CopyError of this call, the only one whose path may grow.
	pathErr *CopyError

	// copierRan is set once a registered copier ran in this call: it can repoint slice headers the guard checked.
	copierRan bool

	// detached is set while filling fresh memory not yet linked into dst, which src therefore cannot reach.
	detached bool

	flags uint8

	// defTag and planGen snapshot the plan table's default tag and generation at prepare.
	defTag  string
	planGen uint64

	// spans is guardSlices scratch for dst and src; it holds addresses only, so reset skips it.
	spans [2][guardSlicesMax]memSpan
}

func newContext() *Context {
	ctx := new(Context)
	ctx.reset()
	return ctx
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

// WithNilOnZero treats every nillable dst struct field as tagged ",nilonzero", so a pointer to a meaningful zero also becomes nil, unless the field is tagged ",keepzero".
func WithNilOnZero(flag bool) Option {
	return func(ctx *Context) { ctx.nilOnZero = flag }
}

// Copy deep-copies src, a value or pointer, into dst, a non-nil pointer.
func Copy(dst, src any, options ...Option) error { return copyRoot(dst, src, options, false) }

// copyRoot is Copy; with fresh, dst is known to be a zero value that src cannot reach.
func copyRoot(dst, src any, options []Option, fresh bool) error {
	dstVal, srcVal, dstType, err := validateAndDeref(dst, src)
	if err != nil {
		return err
	}
	var p plan
	if len(options) == 0 {
		if e := plans.Load().get(keyFor(dstType, srcVal.Type(), defaultFlags)); e != nil {
			switch e.mode {
			case modeAssign:
				dstVal.Set(srcVal)
				return nil
			case modeNoCtx:
				return e.plan.Copy(dstVal, srcVal, nil)
			}
			p = e.plan
		}
	}

	ctx := newCall(options)
	if ctx.sharing() && srcVal.CanAddr() {
		// A pointer back to the root src must resolve to dst itself.
		ctx.remember(memoKey{ptr: srcVal.UnsafeAddr(), srcType: srcVal.Type(), dstType: dstType}, dstVal.Addr())
	}
	if p == nil {
		p, err = resolvePlan(ctx, dstType, srcVal.Type())
		ctx.dropMask() // plans resolved at run time are below the outermost struct
	}
	switch {
	case err != nil:
	case fresh:
		err = ctx.copyDetached(p, dstVal, srcVal)
	default:
		err = p.Copy(dstVal, srcVal, ctx)
	}
	ctx.release()
	return err
}

// newCall takes a Context from the pool; release returns it.
func newCall(options []Option) *Context {
	ctx := ctxPool.Get().(*Context)
	for _, opt := range options {
		opt(ctx)
	}
	ctx.prepare()
	return ctx
}

func (ctx *Context) release() {
	ctx.reset()
	ctxPool.Put(ctx)
}

// validateAndDeref checks a root (dst, src) pair and dereferences both sides once; dstType is dst's element type.
func validateAndDeref(dst, src any) (dstVal, srcVal reflect.Value, dstType reflect.Type, err error) {
	if dst == nil || src == nil {
		err = fmt.Errorf("%w: source and destination must be non-nil", ErrValueInvalid)
		return
	}
	dstVal, srcVal = reflect.ValueOf(dst), reflect.ValueOf(src)
	if dstVal.Kind() != reflect.Pointer {
		err = fmt.Errorf("%w: destination must be a pointer", ErrTypeInvalid)
		return
	}
	if dstVal = dstVal.Elem(); !dstVal.IsValid() {
		err = fmt.Errorf("%w: destination must be non-nil", ErrValueInvalid)
		return
	}
	if srcVal.Kind() == reflect.Pointer {
		if srcVal = srcVal.Elem(); !srcVal.IsValid() {
			err = fmt.Errorf("%w: source must be non-nil", ErrValueInvalid)
			return
		}
	}
	dstType = dstVal.Type()
	return
}

// reset restores option defaults and drops per-call references so the Context can be pooled.
func (ctx *Context) reset() {
	ctx.depth = 0
	clear(ctx.deepPath)
	if len(ctx.memo) > maxPooledMemo {
		ctx.memo = nil // don't pin a huge table in the pool
	} else if len(ctx.memo) > 0 {
		clear(ctx.memo) // drops every src/dst reference
	}
	if ctx.guard.active {
		ctx.guard = sliceGuard{} // only left set if a copy panicked
	}
	ctx.fieldMask = nil
	ctx.nilOnZero = false
	ctx.fieldTags = nil
	ctx.TagName = ""
	ctx.SkipZeroFields = false
	ctx.PreserveSharing = false
	ctx.IgnoreNonCopyableTypes = false
	ctx.CircularRef = CircularRefError
	ctx.CopyBetweenPtrAndValue = true
	ctx.UseGlobalCache = true
	ctx.flags = 0
	ctx.detached = false
	ctx.copierRan = false
	ctx.pathErr = nil
	ctx.defTag = ""
	ctx.building = false // only left set if a build panicked
	if len(ctx.built) > 0 {
		clear(ctx.built)
	}
}

// effectiveTagName returns the tag name to use for this context.
func (ctx *Context) effectiveTagName() string {
	if ctx.TagName != "" {
		return ctx.TagName
	}
	if ctx.defTag != "" {
		return ctx.defTag
	}
	return plans.Load().tag
}

// WithCircularReferencePolicy sets the behaviour when a pointer cycle is detected.
func WithCircularReferencePolicy(p CircularRefPolicy) Option {
	return func(ctx *Context) { ctx.CircularRef = p }
}

// WithTagName sets the struct tag key for this call, bypassing the global plan cache.
func WithTagName(tag string) Option {
	tag = strings.TrimSpace(tag) // once, here: the returned Option may be shared across goroutines
	return func(ctx *Context) {
		if tag != "" {
			ctx.TagName = tag
			ctx.UseGlobalCache = false
		}
	}
}

// WithFields restricts the outermost struct to the named keys and rebuilds its plan on every call, so keep it out of hot loops.
func WithFields(fields ...string) Option {
	return func(ctx *Context) {
		if len(fields) == 0 {
			return
		}
		ctx.fieldMask = make(map[string]struct{}, len(fields))
		for _, f := range fields {
			ctx.fieldMask[f] = struct{}{}
		}
	}
}

// WithSkipZeroFields copies only non-zero src fields (PATCH semantics, as in Merge).
func WithSkipZeroFields(skip bool) Option {
	return func(ctx *Context) { ctx.SkipZeroFields = skip }
}

// Clone returns a deep copy of src.
func Clone[T any](src T, options ...Option) (T, error) {
	if len(options) == 0 {
		t := reflect.TypeFor[T]()
		if e := plans.Load().get(keyFor(t, t, defaultFlags)); e != nil {
			if e.mode == modeAssign {
				return src, nil // flat, tag-free: the by-value parameter already is the deep copy
			}
			if p, ok := e.plan.(*registeredFuncPlan[T, T]); ok {
				return cloneRegistered(p, src)
			}
		}
	}
	box := &cloneBox[T]{src: src}
	err := copyRoot(&box.dst, &box.src, options, true)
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

// Map copies src into a new []Dst, as in Map[UserDTO](users); options that bypass the plan cache rebuild the plan on each call.
func Map[Dst, Src any](src []Src, options ...Option) ([]Dst, error) {
	var dst []Dst
	if err := copyRoot(&dst, &src, options, true); err != nil {
		return nil, err
	}
	return dst, nil
}

// Merge copies only the non-zero fields of src into dst: Copy with WithSkipZeroFields(true).
func Merge(dst, src any, options ...Option) error {
	return Copy(dst, src, append(mergeOptions, options...)...)
}

// mergeOptions has no spare capacity, so append copies it; a plain Merge allocates nothing.
var mergeOptions = []Option{WithSkipZeroFields(true)}

// SetDefaultTagName changes the default struct tag key and drops cached plans; it is safe at any time.
func SetDefaultTagName(tag string) {
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return
	}
	resetPlansForTag(tag)
}

// MustRegister builds and caches the plan for (dst, src), panicking if it fails; options that bypass the cache only validate it.
func MustRegister(dst, src any, options ...Option) {
	mustRegister("MustRegister", dst, src, options...)
}

// MustRegisterWithFields is MustRegister with WithFields: only the plans below the outermost struct are cached.
func MustRegisterWithFields(dst, src any, fields ...string) {
	mustRegister("MustRegisterWithFields", dst, src, WithFields(fields...))
}

func mustRegister(name string, dst, src any, options ...Option) {
	if _, err := Inspect(dst, src, options...); err != nil {
		panic(fmt.Sprintf("fastcopier.%s: %v", name, err))
	}
}

// ClearCache discards all cached copy plans.
func ClearCache() { resetPlans() }
