package fastcopier

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// kindSet is a bitmask of reflect.Kinds.
type kindSet uint32

func kindsOf(kinds ...reflect.Kind) (set kindSet) {
	for _, k := range kinds {
		set |= 1 << k
	}
	return set
}

var (
	// scalarKinds are copied by one Set. Funcs are among them because they are shared, like channels.
	scalarKinds = kindsOf(reflect.Bool, reflect.String, reflect.Func,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64, reflect.Complex64, reflect.Complex128)
	flatKinds = scalarKinds | kindsOf(reflect.Struct, reflect.Array)
	loopKinds = kindsOf(reflect.Interface, reflect.Map, reflect.Slice)
	intKinds  = kindsOf(reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr)
	// nillableKinds are those the nilonzero tag option applies to.
	nillableKinds = kindsOf(reflect.Pointer, reflect.Interface, reflect.Slice, reflect.Map)

	kindsCache sync.Map // reflect.Type -> kindSet
)

// kindsIn returns the kinds of t and of all values it holds in struct fields and array elements.
func kindsIn(t reflect.Type) kindSet {
	if v, ok := kindsCache.Load(t); ok {
		return v.(kindSet)
	}
	set := kindsOf(t.Kind())
	switch t.Kind() { //nolint:exhaustive
	case reflect.Struct:
		for field := range t.Fields() {
			set |= kindsIn(field.Type)
		}
	case reflect.Array:
		set |= kindsIn(t.Elem())
	}
	kindsCache.Store(t, set)
	return set
}

// isFlatType reports whether one reflect.Value.Set is a correct deep copy of t.
func isFlatType(t reflect.Type) bool { return kindsIn(t)&^flatKinds == 0 }

// needsAggTrack reports whether a value of type t can reach a map, slice or
// interface without crossing a pointer; cycles through pointers are caught by ptrPlan.
func needsAggTrack(t reflect.Type) bool { return kindsIn(t)&loopKinds != 0 }

const (
	// flagBit* are bit positions in copyCtx.flags, which is part of every plan key.
	flagBitFieldMask              = 0 // plans above the outermost struct of a masked call; never published
	flagBitCopyBetweenPtrAndValue = 1
	flagBitNilOnZero              = 2
	flagBitIgnoreNonCopyableTypes = 3
	flagBitSkipZeroFields         = 5 // flat shortcuts must not assign structs whole: zero checks are per field
	flagBitPreserveSharing        = 7 // sharing plans bypass registered copiers
)

// defaultFlags is ctx.flags of an option-free call.
const defaultFlags uint8 = 1 << flagBitCopyBetweenPtrAndValue

func (ctx *copyCtx) prepare() {
	t := plans.Load()
	ctx.defTag, ctx.planGen = t.tag, t.gen
	// Plans built under a per-call tag key must not be published, as their key does not hold it.
	ctx.private = ctx.tagName != ""

	// Built in a local and stored once: prepare must stay within the inlining budget.
	var f uint8
	if ctx.fieldMask != nil {
		f |= 1 << flagBitFieldMask
	}
	if ctx.nilOnZero {
		f |= 1 << flagBitNilOnZero
	}
	if ctx.copyBetweenPtrAndValue {
		f |= 1 << flagBitCopyBetweenPtrAndValue
	}
	if ctx.ignoreNonCopyableTypes {
		f |= 1 << flagBitIgnoreNonCopyableTypes
	}
	if ctx.skipZeroFields {
		f |= 1 << flagBitSkipZeroFields
	} else if ctx.preserveSharing {
		f |= 1 << flagBitPreserveSharing
	}
	ctx.flags = f
}

// sharing reports whether this call preserves pointer sharing; Merge semantics take precedence.
func (ctx *copyCtx) sharing() bool { return ctx.flags&(1<<flagBitPreserveSharing) != 0 }

// dropMask ends the field mask: plans resolved from here on copy in full and have the usual keys.
func (ctx *copyCtx) dropMask() {
	ctx.fieldMask = nil
	ctx.flags &^= 1 << flagBitFieldMask
}

// suspendMask drops the mask for the plans below one struct and returns it; restore brings it back.
func (ctx *copyCtx) suspendMask() (mask map[string]struct{}, restore func()) {
	mask, flags := ctx.fieldMask, ctx.flags
	ctx.maskUsed = ctx.maskUsed || mask != nil
	ctx.dropMask()
	return mask, func() { ctx.fieldMask, ctx.flags = mask, flags }
}

// skipsPair reports whether a non-copyable pair is skipped, which also does what a field mask on it asks: nothing else is copied.
func (ctx *copyCtx) skipsPair() bool {
	ctx.maskUsed = ctx.maskUsed || ctx.ignoreNonCopyableTypes && ctx.fieldMask != nil
	return ctx.ignoreNonCopyableTypes
}

// selected reports whether mask lets the field with key be copied.
func selected(mask map[string]struct{}, key string) bool {
	_, ok := mask[key]
	return ok || mask == nil
}

// checkMask fails if a name in mask is the key of no exported field on any side, as it would silently copy nothing.
func checkMask(mask map[string]struct{}, dstType, srcType reflect.Type, sides ...structFields) error {
	var unknown []string
	for name := range mask {
		has := func(s structFields) bool { m := s.byKey[name]; return m != nil && m.field.IsExported() }
		if !slices.ContainsFunc(sides, has) {
			unknown = append(unknown, strconv.Quote(name))
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	slices.Sort(unknown)
	who := fmt.Sprintf("%v has", srcType)
	switch {
	case len(sides) > 1 && srcType != dstType:
		who = fmt.Sprintf("%v and %v have", srcType, dstType)
	case srcType.Kind() == reflect.Map:
		who = fmt.Sprintf("%v has", dstType)
	}
	return fmt.Errorf("%w: WithFields: %s no field %s", ErrValueInvalid, who, strings.Join(unknown, ", "))
}

// resolveRoot is resolvePlan for the root pair; it fails if WithFields met no struct, as everything would be copied.
func resolveRoot(ctx *copyCtx, dstType, srcType reflect.Type) (plan, error) {
	p, err := resolvePlan(ctx, dstType, srcType)
	if err == nil && ctx.fieldMask != nil && !ctx.maskUsed {
		return nil, fmt.Errorf("%w: WithFields: no struct with fields to select in %v → %v", ErrValueInvalid, srcType, dstType)
	}
	return p, err
}

// resolvePlan returns the plan for (dstType, srcType), building it on first use.
func resolvePlan(ctx *copyCtx, dstType, srcType reflect.Type) (plan, error) {
	key := keyFor(dstType, srcType, ctx.flags)
	if !ctx.private {
		if e := ctx.cachedPlan(key); e != nil {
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
	return ctx.buildPlan(key, dstType, srcType)
}

// builtPlan is a plan only its copyCtx can see. Until its build ends, plan is nil or a deferredPlan that stands in for it.
type builtPlan struct {
	plan plan
	n    int // position in build order
}

// buildPlan builds key's plan; the outermost build publishes all plans it needed at once.
func (ctx *copyCtx) buildPlan(key planKey, dstType, srcType reflect.Type) (plan, error) {
	if ctx.built == nil {
		ctx.built = make(map[planKey]builtPlan, 8)
	}
	outermost, n := !ctx.building, len(ctx.built)
	ctx.building = true
	ctx.built[key] = builtPlan{n: n}

	p, err := newPlan(ctx, dstType, srcType)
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
		for _, b := range ctx.built {
			if sp, ok := b.plan.(*structPlan); ok {
				sp.finish()
			}
		}
		if err == nil && !ctx.private && publishPlans(ctx.planRef(), ctx.planGen, ctx.built) {
			clear(ctx.built)
		}
	}
	return p, err
}

// registeredPlanFor finds a user-registered copier, which outranks the reflection engine.
// Merge, WithFields, sharing and field tags cannot be honoured by registered functions, so they skip it.
func registeredPlanFor(ctx *copyCtx, dstType, srcType reflect.Type) (plan, bool) {
	if ctx.skipZeroFields || ctx.fieldMask != nil || ctx.sharing() {
		return nil, false
	}
	if ctx.virtualTags(dstType, srcType) != nil {
		return nil, false
	}
	p, ok := customRegistry.Load(customKey{dstType: dstType, srcType: srcType})
	if !ok {
		return nil, false
	}
	return p.(plan), true
}

// plainFlat reports whether one Set copies a t-to-t pair: t is flat and no registered copier applies to it or inside it.
// It is checked at every plan build and not remembered by type, as a copier can be registered at any time.
func (ctx *copyCtx) plainFlat(t reflect.Type) bool {
	if flat := isFlatType(t); !flat || !customRegistry.flat.Load() {
		return flat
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

// zeroCheckNeeded reports whether t must be walked, as one Set would copy a struct's zero or masked fields too.
func (ctx *copyCtx) zeroCheckNeeded(t reflect.Type) bool {
	return (ctx.skipZeroFields || ctx.fieldMask != nil) && kindsIn(t)&kindsOf(reflect.Struct) != 0
}

// plainCopy reports whether one Set is all it takes to copy a t-to-t pair under tag.
func (ctx *copyCtx) plainCopy(t reflect.Type, tag string) bool {
	return ctx.plainFlat(t) && !ctx.zeroCheckNeeded(t) && !typeHasTag(t, tag)
}

// newPlan builds the plan for one type pair.
func newPlan(ctx *copyCtx, dstType, srcType reflect.Type) (plan, error) {
	if p, ok := registeredPlanFor(ctx, dstType, srcType); ok {
		return p, nil
	}
	dstKind, srcKind := dstType.Kind(), srcType.Kind()
	switch {
	case scalarKinds&(1<<srcKind) > 0 && (dstKind != reflect.Pointer || !ctx.copyBetweenPtrAndValue):
		return newScalarPlan(ctx, dstType, srcType)
	case srcKind == reflect.Chan && dstKind == reflect.Chan && srcType.AssignableTo(dstType):
		return defaultAssignPlan, nil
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
		return initMapPlan(ctx, dstType, srcType)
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
	init(ctx *copyCtx, dstType, srcType reflect.Type) error
}

func initPlan(ctx *copyCtx, dstType, srcType reflect.Type, p buildablePlan) (plan, error) {
	if err := p.init(ctx, dstType, srcType); err != nil {
		return nil, err
	}
	return p, nil
}

// initMapPlan builds a map to map plan, whose values have no outermost struct to mask.
func initMapPlan(ctx *copyCtx, dstType, srcType reflect.Type) (plan, error) {
	used := ctx.maskUsed
	_, restore := ctx.suspendMask()
	ctx.maskUsed = used
	defer restore()
	return initPlan(ctx, dstType, srcType, &mapPlan{})
}

// newScalarPlan handles scalar and func source types.
func newScalarPlan(ctx *copyCtx, dstType, srcType reflect.Type) (plan, error) {
	if dstType == srcType {
		return defaultAssignPlan, nil
	}
	// reflect converts an integer to the string of that rune, which no caller means.
	runeConv := dstType.Kind() == reflect.String && intKinds&(1<<srcType.Kind()) != 0
	if srcType.ConvertibleTo(dstType) && !runeConv {
		if dstType.Kind() == reflect.Interface && !ctx.plainFlat(srcType) {
			return &ifaceDstPlan{}, nil
		}
		return defaultConvertPlan, nil
	}
	return nonCopyable(ctx, dstType, srcType)
}

// newPointerPlan handles pairs where at least one side is a pointer.
func newPointerPlan(ctx *copyCtx, dstType, srcType reflect.Type) (plan, error) {
	toPointer, fromPointer := dstType.Kind() == reflect.Pointer, srcType.Kind() == reflect.Pointer
	switch {
	case toPointer && fromPointer:
		p := &ptrPlan{}
		err := p.init(ctx, dstType, srcType)
		return unlessSkipped(p, p.elem, err)
	case !ctx.copyBetweenPtrAndValue || toPointer && onlyPointers(dstType):
		return nonCopyable(ctx, dstType, srcType)
	case fromPointer:
		p := &derefPlan{}
		err := p.init(ctx, dstType, srcType)
		return unlessSkipped(p, p.elem, err)
	}
	p := &addrPlan{}
	err := p.init(ctx, dstType, srcType)
	return unlessSkipped(p, p.elem, err)
}

// unlessSkipped returns p, or the skip plan of its pointee, as a skipped value must not leave a pointer to nothing.
func unlessSkipped(p, elem plan, err error) (plan, error) {
	if err != nil || elem == plan(defaultSkipPlan) {
		return elem, err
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
func newStructPlan(ctx *copyCtx, dstType, srcType reflect.Type) (plan, error) {
	// Reflection cannot set unexported fields one by one, so all-unexported types are copied whole.
	if dstType == srcType && isOpaqueStruct(srcType) {
		return defaultOpaquePlan, nil
	}
	// One Set deep-copies a flat type; Merge, WithFields and tags decide per field.
	tag := ctx.effectiveTagName()
	if canAssignWholeStruct(ctx, dstType, srcType, tag) && ctx.plainFlat(srcType) && !typeHasTag(srcType, tag) {
		return defaultAssignPlan, nil
	}

	return initPlan(ctx, dstType, srcType, &structPlan{})
}

func nonCopyable(ctx *copyCtx, dstType, srcType reflect.Type) (plan, error) {
	if ctx.skipsPair() {
		return defaultSkipPlan, nil
	}
	return nil, newCopyError(ErrTypeNonCopyable, srcType, dstType)
}
