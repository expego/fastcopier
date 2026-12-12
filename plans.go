package fastcopier

import (
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"
)

// Plan executes a copy from src to dst using the provided per-call Context.
type Plan interface {
	Copy(dst, src reflect.Value, ctx *Context) error
}

// ── Leaf plans ────────────────────────────────────────────────────────────────

// skipPlan is a no-op that silently ignores non-copyable fields.
type skipPlan struct{}

func (skipPlan) Copy(_, _ reflect.Value, _ *Context) error { return nil }

var defaultSkipPlan = skipPlan{}

// assignPlan copies src directly to dst (identical types).
type assignPlan struct{}

func (assignPlan) Copy(dst, src reflect.Value, _ *Context) error { dst.Set(src); return nil }

var defaultAssignPlan = assignPlan{}

// opaquePlan copies a struct whose fields are all unexported (e.g. time.Time) as one value.
type opaquePlan struct{}

func (opaquePlan) Copy(dst, src reflect.Value, ctx *Context) error {
	if ctx.SkipZeroFields && src.IsZero() {
		return nil
	}
	dst.Set(src)
	return nil
}

var defaultOpaquePlan = opaquePlan{}

// convertPlan copies src to dst with a type conversion.
type convertPlan struct{}

func (convertPlan) Copy(dst, src reflect.Value, _ *Context) error {
	dst.Set(src.Convert(dst.Type()))
	return nil
}

var defaultConvertPlan = convertPlan{}

// chanPlan copies a channel by reference.
type chanPlan struct{}

func (chanPlan) Copy(dst, src reflect.Value, _ *Context) error { dst.Set(src); return nil }

var defaultChanPlan = chanPlan{}

// ── Circular reference helper ─────────────────────────────────────────────────

// maxPathDepth is how many in-progress pointers or aggregates a Context tracks linearly before spilling to a map.
const maxPathDepth = 16

// ptrKey identifies an in-progress pointer by address and type: a struct and its first field share an address.
type ptrKey struct {
	ptr uintptr
	typ uint32 // typeID of the pointer type
}

var (
	typeIDs  sync.Map // reflect.Type -> uint32
	typeIDMu sync.Mutex
	nextType uint32
)

// typeID returns a small stable id per type, so path keys compare as integers without pinning interface values.
func typeID(t reflect.Type) uint32 {
	if id, ok := typeIDs.Load(t); ok {
		return id.(uint32)
	}
	typeIDMu.Lock()
	defer typeIDMu.Unlock()
	if id, ok := typeIDs.Load(t); ok {
		return id.(uint32)
	}
	nextType++
	typeIDs.Store(t, nextType)
	return nextType
}

func (ctx *Context) cycle() (skip bool, err error) {
	if ctx.CircularRef == CircularRefSkip {
		return true, nil
	}
	return false, fmt.Errorf("%w: pointer cycle", ErrCircularReference)
}

func (ctx *Context) onPath(key ptrKey) bool {
	for i, p := range ctx.ptrPath[:ctx.nPtr] {
		if p == key.ptr && ctx.ptrTyp[i] == key.typ {
			return true
		}
	}
	return false
}

// enterPtr marks a non-nil src pointer as in progress; callers must defer leavePtr(key) unless skip or err is set.
func (ctx *Context) enterPtr(src reflect.Value, typ uint32) (key ptrKey, skip bool, err error) {
	if src.IsNil() {
		return ptrKey{}, false, nil
	}
	key = ptrKey{src.Pointer(), typ}
	if ctx.onPath(key) || ctx.visited[key] {
		skip, err = ctx.cycle()
		return key, skip, err
	}
	if ctx.nPtr < maxPathDepth {
		ctx.ptrPath[ctx.nPtr] = key.ptr
		ctx.ptrTyp[ctx.nPtr] = key.typ
		ctx.nPtr++
		return key, false, nil
	}
	if ctx.visited == nil {
		ctx.visited = make(map[ptrKey]bool, 4)
	}
	ctx.visited[key] = true
	return key, false, nil
}

// leavePtr undoes enterPtr; a pointer is on the stack top or, past maxPathDepth, in the map.
func (ctx *Context) leavePtr(key ptrKey) {
	if ctx.nPtr > 0 && ctx.ptrPath[ctx.nPtr-1] == key.ptr && ctx.ptrTyp[ctx.nPtr-1] == key.typ {
		ctx.nPtr--
		return
	}
	delete(ctx.visited, key)
}

// memoKey identifies a src pointee by address and both types: a struct and its first field share an address.
type memoKey struct {
	ptr     uintptr
	srcType reflect.Type
	dstType reflect.Type
}

// remember records the dst copy of a src pointee for the rest of this call.
func (ctx *Context) remember(key memoKey, dst reflect.Value) {
	if ctx.memo == nil {
		ctx.memo = make(map[memoKey]reflect.Value, 8)
	}
	ctx.memo[key] = dst
}

// aggKey identifies a map or slice instance on the current copy path.
type aggKey struct {
	ptr  uintptr
	n    int
	kind reflect.Kind
}

// enterAgg records a non-empty map or slice as in-progress; callers must defer leaveAgg unless skip or err is set.
func (ctx *Context) enterAgg(key aggKey) (aggKey, bool, error) {
	if ctx.aggOnPath(key) {
		if ctx.CircularRef == CircularRefSkip {
			return key, true, nil
		}
		return key, false, fmt.Errorf("%w: map or slice cycle", ErrCircularReference)
	}
	if ctx.nAgg < maxPathDepth {
		ctx.aggPath[ctx.nAgg] = key
		ctx.nAgg++
		return key, false, nil
	}
	if ctx.visitedAgg == nil {
		ctx.visitedAgg = make(map[aggKey]struct{}, 4)
	}
	ctx.visitedAgg[key] = struct{}{}
	return key, false, nil
}

func (ctx *Context) aggOnPath(key aggKey) bool {
	for _, k := range ctx.aggPath[:ctx.nAgg] {
		if k == key {
			return true
		}
	}
	_, seen := ctx.visitedAgg[key]
	return seen
}

func (ctx *Context) leaveAgg(key aggKey) {
	if ctx.nAgg > 0 && ctx.aggPath[ctx.nAgg-1] == key {
		ctx.nAgg--
		return
	}
	delete(ctx.visitedAgg, key)
}

var aggCache sync.Map // map[reflect.Type]bool

// needsAggTrack reports whether a value of type t can reach a map, slice or
// interface without crossing a pointer; cycles through pointers are caught by ptrPlan.
func needsAggTrack(t reflect.Type) bool {
	if v, ok := aggCache.Load(t); ok {
		return v.(bool)
	}
	result := computeAggTrack(t)
	aggCache.Store(t, result)
	return result
}

func computeAggTrack(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Interface, reflect.Map, reflect.Slice:
		return true
	case reflect.Array:
		return needsAggTrack(t.Elem())
	case reflect.Struct:
		for field := range t.Fields() {
			if needsAggTrack(field.Type) {
				return true
			}
		}
	}
	return false
}

// canReach reports whether walking src through a reference (or a distinct enclosing value) can reach dst.
func canReach(src, dst reflect.Type) bool {
	return canReachWalk(src, dst, false, make(map[reflect.Type]bool))
}

func canReachWalk(t, dst reflect.Type, viaRef bool, seen map[reflect.Type]bool) bool {
	if viaRef && t == dst {
		return true
	}
	if !viaRef && t != dst && holdsByValue(t, dst) {
		return true
	}
	if seen[t] {
		return false
	}
	seen[t] = true
	switch t.Kind() {
	case reflect.Interface:
		return true
	case reflect.Pointer:
		e := t.Elem()
		if holdsByValue(dst, e) || holdsByValue(e, dst) {
			return true
		}
		return canReachWalk(e, dst, true, seen)
	case reflect.Slice:
		e := t.Elem()
		if holdsByValue(e, dst) {
			return true
		}
		return canReachWalk(e, dst, true, seen)
	case reflect.Map:
		return canReachWalk(t.Key(), dst, true, seen) || canReachWalk(t.Elem(), dst, true, seen)
	case reflect.Array:
		return canReachWalk(t.Elem(), dst, viaRef, seen)
	case reflect.Struct:
		for field := range t.Fields() {
			if canReachWalk(field.Type, dst, viaRef, seen) {
				return true
			}
		}
	}
	return false
}

// holdsByValue reports whether t is target or contains target by value through structs or arrays.
func holdsByValue(t, target reflect.Type) bool {
	if t == target {
		return true
	}
	switch t.Kind() {
	case reflect.Array:
		return holdsByValue(t.Elem(), target)
	case reflect.Struct:
		for field := range t.Fields() {
			if holdsByValue(field.Type, target) {
				return true
			}
		}
	}
	return false
}

// ── Pointer plans ─────────────────────────────────────────────────────────────

// ptrPlan copies *T → *T with a fresh pointee; only Merge writes through an existing dst pointer.
type ptrPlan struct {
	elem  Plan
	fresh freshCopier // elem, when it can exploit the zero pointee allocated here
	share bool        // reuse one dst copy per src pointee instead of cycle checks
	src   uint32      // typeID of the src pointer type
}

func (p *ptrPlan) Copy(dst, src reflect.Value, ctx *Context) error {
	if p.share {
		return p.copyShared(dst, src, ctx)
	}
	key, skip, err := ctx.enterPtr(src, p.src)
	if err != nil {
		return err
	}
	if skip {
		dst.Set(reflect.Zero(dst.Type()))
		return nil
	}
	if !src.IsNil() {
		defer ctx.leavePtr(key)
	}
	src = src.Elem()
	if !src.IsValid() {
		dst.Set(reflect.Zero(dst.Type()))
		return nil
	}
	if dst.IsNil() || !ctx.SkipZeroFields {
		// dst is set after the copy: src may reach dst, and writing it first makes the walk follow its own fresh copies forever.
		v := reflect.New(dst.Type().Elem())
		if p.fresh != nil {
			err = p.fresh.copyFresh(v.Elem(), src, ctx)
		} else {
			err = p.elem.Copy(v.Elem(), src, ctx)
		}
		if err == nil {
			dst.Set(v)
		}
		return err
	}
	return p.elem.Copy(dst.Elem(), src, ctx)
}

// copyShared records the dst pointee before recursing so a cycle closes on the in-progress copy.
func (p *ptrPlan) copyShared(dst, src reflect.Value, ctx *Context) error {
	if dst.CanAddr() && src.CanAddr() && dst.UnsafeAddr() == src.UnsafeAddr() {
		return nil // copying a pointer onto itself; keeping it also keeps sharing with sibling fields
	}
	if src.IsNil() {
		dst.SetZero()
		return nil
	}
	key := memoKey{ptr: src.Pointer(), srcType: src.Type().Elem(), dstType: dst.Type().Elem()}
	if v, ok := ctx.memo[key]; ok {
		dst.Set(v)
		return nil
	}
	v := reflect.New(key.dstType)
	ctx.remember(key, v)
	var err error
	if p.fresh != nil {
		err = p.fresh.copyFresh(v.Elem(), src.Elem(), ctx)
	} else {
		err = p.elem.Copy(v.Elem(), src.Elem(), ctx)
	}
	if err == nil {
		dst.Set(v) // after the copy, as in Copy
	}
	return err
}

func (p *ptrPlan) init(ctx *Context, dstType, srcType reflect.Type) (err error) {
	p.share = ctx.sharing()
	p.src = typeID(srcType)
	p.elem, err = resolvePlan(ctx, dstType.Elem(), srcType.Elem())
	p.fresh, _ = p.elem.(freshCopier)
	return
}

// derefPlan copies *T → V (dereferences src pointer).
type derefPlan struct {
	elem Plan
	src  uint32 // typeID of the src pointer type
}

func (p *derefPlan) Copy(dst, src reflect.Value, ctx *Context) error {
	key, skip, err := ctx.enterPtr(src, p.src)
	if err != nil {
		return err
	}
	if skip {
		dst.Set(reflect.Zero(dst.Type()))
		return nil
	}
	if !src.IsNil() {
		defer ctx.leavePtr(key)
	}
	src = src.Elem()
	if !src.IsValid() {
		dst.Set(reflect.Zero(dst.Type()))
		return nil
	}
	return p.elem.Copy(dst, src, ctx)
}

func (p *derefPlan) init(ctx *Context, dstType, srcType reflect.Type) (err error) {
	p.src = typeID(srcType)
	p.elem, err = resolvePlan(ctx, dstType, srcType.Elem())
	return
}

// addrPlan copies V → *T with a fresh pointee; only Merge writes through an existing dst pointer.
type addrPlan struct {
	elem Plan
}

func (p *addrPlan) Copy(dst, src reflect.Value, ctx *Context) error {
	if dst.IsNil() || !ctx.SkipZeroFields {
		v := reflect.New(dst.Type().Elem())
		if err := copyPlanFresh(p.elem, v.Elem(), src, ctx); err != nil {
			return err
		}
		dst.Set(v)
		return nil
	}
	return p.elem.Copy(dst.Elem(), src, ctx)
}

func (p *addrPlan) init(ctx *Context, dstType, srcType reflect.Type) (err error) {
	p.elem, err = resolvePlan(ctx, dstType.Elem(), srcType)
	return
}

// deferredPlan breaks circular plan-build references by looking up the real plan at copy time.
type deferredPlan struct {
	dstType reflect.Type
	srcType reflect.Type
	// real memoises the lookup: the enclosing plan tree is only reached under the flags it was built with.
	real atomic.Pointer[deferredReal]
}

// deferredReal is a resolved plan tagged with the plan epoch it was resolved in.
type deferredReal struct {
	plan  Plan
	epoch uint64
}

func (p *deferredPlan) Copy(dst, src reflect.Value, ctx *Context) error {
	plan, err := p.target(ctx)
	if err != nil {
		return err
	}
	return plan.Copy(dst, src, ctx)
}

func (p *deferredPlan) copyFresh(dst, src reflect.Value, ctx *Context) error {
	plan, err := p.target(ctx)
	if err != nil {
		return err
	}
	return copyPlanFresh(plan, dst, src, ctx)
}

// target returns the real plan, resolving it on first use in the current epoch.
func (p *deferredPlan) target(ctx *Context) (Plan, error) {
	epoch := planEpoch.Load()
	if r := p.real.Load(); r != nil && r.epoch == epoch {
		return r.plan, nil
	}
	plan, err := resolvePlan(ctx, p.dstType, p.srcType)
	if err != nil {
		return nil, err
	}
	p.real.Store(&deferredReal{plan: plan, epoch: epoch})
	return plan, nil
}

// copyPlanFresh runs plan on a zero dst, using its fresh-dst path when it has one.
func copyPlanFresh(plan Plan, dst, src reflect.Value, ctx *Context) error {
	if fc, ok := plan.(freshCopier); ok {
		return fc.copyFresh(dst, src, ctx)
	}
	return plan.Copy(dst, src, ctx)
}

// ── Interface plans ───────────────────────────────────────────────────────────

// ifaceSrcPlan copies from an interface src to a concrete dst.
type ifaceSrcPlan struct{}

func (p *ifaceSrcPlan) init(_ *Context, _, _ reflect.Type) error { return nil }

func (p *ifaceSrcPlan) Copy(dst, src reflect.Value, ctx *Context) error {
	for src.Kind() == reflect.Interface {
		src = src.Elem()
		if !src.IsValid() {
			dst.Set(reflect.Zero(dst.Type()))
			return nil
		}
	}
	plan, err := resolvePlan(ctx, dst.Type(), src.Type())
	if err != nil {
		return err
	}
	return plan.Copy(dst, src, ctx)
}

// ifaceDstPlan copies a concrete src into an interface dst (clones the value first).
type ifaceDstPlan struct{}

func (p *ifaceDstPlan) init(_ *Context, _, _ reflect.Type) error { return nil }

func (p *ifaceDstPlan) Copy(dst, src reflect.Value, ctx *Context) error {
	if src.Kind() == reflect.Interface && dst.CanAddr() && src.CanAddr() && dst.UnsafeAddr() == src.UnsafeAddr() {
		return nil // copying an interface onto itself; replacing its value would break sharing with sibling fields
	}
	for src.Kind() == reflect.Interface {
		src = src.Elem()
		if !src.IsValid() {
			dst.Set(reflect.Zero(dst.Type()))
			return nil
		}
	}
	srcType := src.Type()
	cloned := reflect.New(srcType).Elem()
	plan, err := resolvePlan(ctx, srcType, srcType)
	if err != nil {
		return err
	}
	if err = copyPlanFresh(plan, cloned, src, ctx); err != nil {
		return err
	}
	dst.Set(cloned)
	return nil
}

func aggKeyOf(v reflect.Value) aggKey {
	return aggKey{ptr: v.Pointer(), n: v.Len(), kind: v.Kind()}
}
