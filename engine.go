package fastcopier

import (
	"maps"
	"reflect"
	"sync"
	"unsafe"
)

// planKey uniquely identifies a plan for a (dstType, srcType, flags) triple.
type planKey struct {
	dstType reflect.Type
	srcType reflect.Type
	flags   uint8
	tagGen  uint32 // default-tag generation; see SetDefaultTagName
}

// typeHash returns a stable hash for a reflect.Type using its interface data pointer.
// reflect.Type values for the same type are always the same pointer, so this is
// both allocation-free and collision-free for distinct types.
func typeHash(t reflect.Type) uint64 {
	// reflect.Type is an interface; extract the data pointer for a stable identity hash.
	type iface struct{ _, data uintptr }
	p := (*iface)(unsafe.Pointer(&t))
	// Mix with a Fibonacci-hashing constant for good bit distribution.
	h := uint64(p.data) * 11400714819323198485
	return h ^ (h >> 30)
}

// Results of isFlatType, needsAggTrack and heldTypes per type, to avoid repeated field traversal.
var flatCache, aggCache, heldCache sync.Map

// isFlatType reports whether one reflect.Value.Set is a correct deep copy of t.
// Func fields count as flat because funcs are shared; slices, maps, pointers, interfaces and channels never do.
func isFlatType(t reflect.Type) bool { return memoByType(&flatCache, t, computeFlatType) }

// memoByType returns f(t), remembered in cache; f must depend on nothing but t.
func memoByType[V any](cache *sync.Map, t reflect.Type, f func(reflect.Type) V) V {
	if v, ok := cache.Load(t); ok {
		return v.(V)
	}
	result := f(t)
	cache.Store(t, result)
	return result
}

func computeFlatType(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Struct:
		for field := range t.Fields() {
			if !isFlatType(field.Type) {
				return false
			}
		}
		return true
	case reflect.Array:
		return isFlatType(t.Elem())
	default:
		return scalarKinds&(1<<t.Kind()) > 0
	}
}

var (
	// scalarKinds is a bitmask for O(1) primitive-kind checks.
	scalarKinds = func() uint32 {
		n := uint32(0)
		for _, k := range []reflect.Kind{
			reflect.Bool,
			reflect.String,
			reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
			reflect.Float32, reflect.Float64,
			reflect.Complex64, reflect.Complex128,
			reflect.Uintptr,
			// reflect.Func: functions are copied by reference (same as channels).
			// Including Func here lets isFlatType treat func fields as flat (no heap traversal needed).
			reflect.Func,
		} {
			n |= 1 << k
		}
		return n
	}()
)

const (
	// flagBit* are bit positions in Context.flags, which is part of every plan key; bits 0, 2, 4 and 6 are free.
	flagBitCopyBetweenPtrAndValue = 1
	flagBitIgnoreNonCopyableTypes = 3
	// flagBitSkipZeroFields separates cached plans for Merge/SkipZeroFields from
	// regular Copy plans.  The flat-struct fast path must be skipped when this flag
	// is set so that per-field zero checks are evaluated at runtime.
	flagBitSkipZeroFields = 5
	// flagBitPreserveSharing keeps sharing plans, which bypass registered copiers, apart from plain ones.
	flagBitPreserveSharing = 7
)

func (ctx *Context) prepare() {
	ts := defaultTagState.Load()
	ctx.defTag, ctx.tagGen = ts.name, ts.gen
	// Plans built under a per-call tag key or field mask must not be published, as their key holds neither.
	ctx.private = !ctx.UseGlobalCache || ctx.TagName != "" || ctx.fieldMask != nil

	// Built in a local and stored once: prepare must stay within the inlining budget.
	var f uint8
	if ctx.CopyBetweenPtrAndValue {
		f |= 1 << flagBitCopyBetweenPtrAndValue
	}
	if ctx.IgnoreNonCopyableTypes {
		f |= 1 << flagBitIgnoreNonCopyableTypes
	}
	if ctx.SkipZeroFields {
		f |= 1 << flagBitSkipZeroFields
	} else if ctx.PreserveSharing {
		f |= 1 << flagBitPreserveSharing
	}
	ctx.flags = f
}

// sharing reports whether this call preserves pointer sharing; Merge semantics take precedence.
func (ctx *Context) sharing() bool { return ctx.flags&(1<<flagBitPreserveSharing) != 0 }

func (ctx *Context) keyFor(dstType, srcType reflect.Type) planKey {
	return planKey{dstType: dstType, srcType: srcType, flags: ctx.flags, tagGen: ctx.tagGen}
}

// resolvePlan returns the plan for (dstType, srcType), building it on first use.
func resolvePlan(ctx *Context, dstType, srcType reflect.Type) (plan, error) {
	key := ctx.keyFor(dstType, srcType)
	if !ctx.private {
		if e := tableGet(key); e != nil {
			return e.plan, nil
		}
	}
	if b, ok := ctx.built[key]; ok {
		if b.plan == nil {
			b.plan = &deferredPlan{}
			ctx.built[key] = b
		}
		return b.plan, nil
	}
	return ctx.buildPlan(key)
}

// builtPlan is a plan only its Context can see. Until its build ends, plan is nil or a deferredPlan that stands in for it.
type builtPlan struct {
	plan plan
	n    int // position in build order
}

// buildPlan builds key's plan; the outermost build publishes all plans it needed at once.
func (ctx *Context) buildPlan(key planKey) (plan, error) {
	if ctx.built == nil {
		ctx.built = make(map[planKey]builtPlan, 8)
	}
	outermost, n := !ctx.building, len(ctx.built)
	if n == 0 { // plans kept from an unpublished build keep their old epoch
		ctx.epoch = planEpoch.Load() // before any registry or table read, so a later invalidation is noticed
	}
	ctx.building = true
	ctx.built[key] = builtPlan{n: n}

	p, err := newPlan(ctx, key.dstType, key.srcType)
	if err != nil {
		// Later plans may defer to this one, so they go too.
		maps.DeleteFunc(ctx.built, func(_ planKey, b builtPlan) bool { return b.n >= n })
	} else {
		if d, ok := ctx.built[key].plan.(*deferredPlan); ok {
			d.plan = p
		}
		ctx.built[key] = builtPlan{plan: p, n: n}
	}
	if outermost {
		ctx.building = false
		if err == nil && !ctx.private && publishPlans(ctx.epoch, ctx.built) {
			clear(ctx.built)
		}
	}
	return p, err
}

// registeredPlanFor finds a user-registered copier, which outranks the reflection engine.
// Merge, WithFields and sharing cannot be honoured by registered functions, so they skip it.
func registeredPlanFor(ctx *Context, dstType, srcType reflect.Type) (plan, bool) {
	if ctx.SkipZeroFields || ctx.fieldMask != nil || ctx.sharing() {
		return nil, false
	}
	p, ok := customRegistry.Load(customKey{dstType: dstType, srcType: srcType})
	if !ok || !registeredPlanApplies(p.(plan), ctx) {
		return nil, false
	}
	return p.(plan), true
}

// plainFlat reports whether one Set copies a t-to-t pair: t is flat and no registered copier applies to it or inside it.
// It is checked at every plan build and not remembered by type, as a copier can be registered at any time.
func (ctx *Context) plainFlat(t reflect.Type) bool {
	if !isFlatType(t) || !customRegistry.flat.Load() {
		return isFlatType(t)
	}
	if _, ok := registeredPlanFor(ctx, t, t); ok {
		return false
	}
	switch t.Kind() { //nolint:exhaustive
	case reflect.Array:
		return ctx.plainFlat(t.Elem())
	case reflect.Struct:
		for field := range t.Fields() {
			if (field.IsExported() || field.Anonymous) && !ctx.plainFlat(field.Type) {
				return false
			}
		}
	}
	return true
}

// newPlan builds the plan for one type pair.
func newPlan(ctx *Context, dstType, srcType reflect.Type) (plan, error) {
	if p, ok := registeredPlanFor(ctx, dstType, srcType); ok {
		return p, nil
	}
	dstKind, srcKind := dstType.Kind(), srcType.Kind()
	switch {
	case scalarKinds&(1<<srcKind) > 0 && (dstKind != reflect.Pointer || !ctx.CopyBetweenPtrAndValue):
		return newScalarPlan(ctx, dstType, srcType)
	case srcKind == reflect.Chan && dstKind == reflect.Chan && srcType.AssignableTo(dstType):
		return defaultChanPlan, nil
	case dstKind == reflect.Interface && (srcKind == reflect.Interface || srcType.AssignableTo(dstType)):
		return &ifaceDstPlan{check: !srcType.AssignableTo(dstType)}, nil
	case dstKind == reflect.Interface:
		return nonCopyable(ctx, dstType, srcType)
	case srcKind == reflect.Interface:
		return &ifaceSrcPlan{}, nil
	case srcKind == reflect.Pointer || dstKind == reflect.Pointer:
		return newPointerPlan(ctx, dstType, srcType)
	case srcKind == reflect.Struct && dstKind == reflect.Struct:
		return newStructPlan(ctx, dstType, srcType)
	case srcKind == reflect.Struct && dstKind == reflect.Map:
		return initPlan(ctx, dstType, srcType, &structToMapPlan{})
	case srcKind == reflect.Map && dstKind == reflect.Map:
		return initPlan(ctx, dstType, srcType, &mapPlan{})
	case srcKind == reflect.Map && dstKind == reflect.Struct:
		return initPlan(ctx, dstType, srcType, &mapToStructPlan{})
	case isList(srcKind) && isList(dstKind):
		return initPlan(ctx, dstType, srcType, &slicePlan{})
	}
	return nonCopyable(ctx, dstType, srcType)
}

func isList(k reflect.Kind) bool { return k == reflect.Slice || k == reflect.Array }

// buildablePlan is a plan that resolves its nested plans in init.
type buildablePlan interface {
	plan
	init(ctx *Context, dstType, srcType reflect.Type) error
}

func initPlan(ctx *Context, dstType, srcType reflect.Type, p buildablePlan) (plan, error) {
	if err := p.init(ctx, dstType, srcType); err != nil {
		return nil, err
	}
	return p, nil
}

// newScalarPlan handles scalar and func source types.
func newScalarPlan(ctx *Context, dstType, srcType reflect.Type) (plan, error) {
	if dstType == srcType {
		return defaultAssignPlan, nil
	}
	if srcType.ConvertibleTo(dstType) {
		if dstType.Kind() == reflect.Interface && !ctx.plainFlat(srcType) {
			return &ifaceDstPlan{}, nil
		}
		return defaultConvertPlan, nil
	}
	return nonCopyable(ctx, dstType, srcType)
}

// newPointerPlan handles pairs where at least one side is a pointer.
func newPointerPlan(ctx *Context, dstType, srcType reflect.Type) (plan, error) {
	toPointer, fromPointer := dstType.Kind() == reflect.Pointer, srcType.Kind() == reflect.Pointer
	switch {
	case toPointer && fromPointer:
		return initPlan(ctx, dstType, srcType, &ptrPlan{})
	case !ctx.CopyBetweenPtrAndValue || toPointer && onlyPointers(dstType):
		return nonCopyable(ctx, dstType, srcType)
	case fromPointer:
		return initPlan(ctx, dstType, srcType, &derefPlan{})
	}
	p := &addrPlan{}
	if err := p.init(ctx, dstType, srcType); err != nil || p.elem == plan(defaultSkipPlan) {
		return p.elem, err // a skipped value must not leave a pointer to nothing
	}
	return p, nil
}

// onlyPointers reports whether following t never ends in a value, as in type P *P.
func onlyPointers(t reflect.Type) bool {
	seen := map[reflect.Type]bool{}
	for t.Kind() == reflect.Pointer && !seen[t] {
		seen[t] = true
		t = t.Elem()
	}
	return t.Kind() == reflect.Pointer
}

// newStructPlan handles struct → struct.
func newStructPlan(ctx *Context, dstType, srcType reflect.Type) (plan, error) {
	// Reflection cannot set unexported fields one by one, so all-unexported types are copied whole.
	if dstType == srcType && isOpaqueStruct(srcType) {
		return defaultOpaquePlan, nil
	}
	// A flat type has no heap-allocated fields, so one Set is a correct deep copy.
	// Merge, WithFields and tags decide per field, so they cannot use it.
	if dstType == srcType && ctx.plainFlat(srcType) &&
		ctx.flags&(1<<flagBitSkipZeroFields) == 0 &&
		ctx.fieldMask == nil &&
		!typeHasTag(srcType, ctx.effectiveTagName(), make(map[reflect.Type]bool)) {
		return defaultAssignPlan, nil
	}

	return initPlan(ctx, dstType, srcType, &structPlan{})
}

func nonCopyable(ctx *Context, dstType, srcType reflect.Type) (plan, error) {
	if ctx.IgnoreNonCopyableTypes {
		return defaultSkipPlan, nil
	}
	return nil, newCopyError(ErrTypeNonCopyable, srcType, dstType)
}
