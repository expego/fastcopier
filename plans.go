package fastcopier

import (
	"fmt"
	"reflect"
)

// plan executes a copy from src to dst using the provided per-call copyCtx.
type plan interface {
	Copy(dst, src reflect.Value, ctx *copyCtx) error
}

// skipPlan is a no-op that silently ignores non-copyable fields.
type skipPlan struct{}

func (skipPlan) Copy(_, _ reflect.Value, _ *copyCtx) error { return nil }

var defaultSkipPlan = skipPlan{}

// assignPlan sets dst to src, as one Set copies the value or, for a func or channel, shares it.
type assignPlan struct{}

func (assignPlan) Copy(dst, src reflect.Value, _ *copyCtx) error { dst.Set(src); return nil }

var defaultAssignPlan = assignPlan{}

// opaquePlan copies a struct whose fields are all unexported (e.g. time.Time) as one value.
type opaquePlan struct{}

func (opaquePlan) Copy(dst, src reflect.Value, ctx *copyCtx) error {
	if ctx.skipZeroFields && src.IsZero() {
		return nil
	}
	dst.Set(src)
	return nil
}

var defaultOpaquePlan = opaquePlan{}

// convertPlan copies src to dst with a type conversion.
type convertPlan struct{}

func (convertPlan) Copy(dst, src reflect.Value, _ *copyCtx) error {
	switch { // Convert allocates its result, so values of one kind are set directly
	case src.CanInt() && dst.CanInt():
		dst.SetInt(src.Int())
	case src.CanUint() && dst.CanUint():
		dst.SetUint(src.Uint())
	case src.Kind() == reflect.Float32 && dst.Kind() == reflect.Float32:
		dst.Set(src.Convert(dst.Type())) // SetFloat goes through float64, which changes a signaling NaN
	case src.CanFloat() && dst.CanFloat():
		dst.SetFloat(src.Float())
	case src.Kind() == reflect.String && dst.Kind() == reflect.String:
		dst.SetString(src.String())
	case dst.Kind() == reflect.Interface:
		dst.Set(src)
	default:
		dst.Set(src.Convert(dst.Type()))
	}
	return nil
}

var defaultConvertPlan = convertPlan{}

// maxPathDepth is how many in-progress values a copyCtx tracks linearly before spilling to a map.
const maxPathDepth = 16

// pathKey identifies a pointer, map or slice being copied. The address is not enough, as a value and its first part share one.
type pathKey struct {
	addr uintptr
	kind uintptr // the type of a pointer, the element size of a map or slice
	len  int     // pointerLen for a pointer
}

const pointerLen = -1

func pointerKey(v reflect.Value) pathKey { return pathKey{v.Pointer(), typePtr(v.Type()), pointerLen} }

// listKey is the pathKey of a map or slice.
func listKey(v reflect.Value) pathKey {
	return pathKey{v.Pointer(), v.Type().Elem().Size(), v.Len()}
}

// enter records key as being copied; callers must pair it with leave. It reports false if key already is, which closes a cycle.
func (ctx *copyCtx) enter(key pathKey) bool {
	if ctx.onPath(key) || ctx.skipZeroFields && ctx.runaway() {
		return false
	}
	if ctx.depth < maxPathDepth {
		ctx.path[ctx.depth] = key
		ctx.depth++
		return true
	}
	if ctx.deepPath == nil {
		ctx.deepPath = make(map[pathKey]bool, 4)
	}
	ctx.deepPath[key] = true
	return true
}

func (ctx *copyCtx) onPath(key pathKey) bool {
	for i := range ctx.path[:ctx.depth] {
		if ctx.path[i] == key {
			return true
		}
	}
	return len(ctx.deepPath) > 0 && ctx.deepPath[key]
}

// leave undoes enter; key is on the stack top or, past maxPathDepth, in the map.
func (ctx *copyCtx) leave(key pathKey) {
	if ctx.depth > 0 && ctx.path[ctx.depth-1] == key {
		ctx.depth--
		return
	}
	delete(ctx.deepPath, key)
}

// cycleError returns the error for the cycle that key closes, or nil if the caller's policy is to skip it.
func (ctx *copyCtx) cycleError(key pathKey) error {
	switch {
	case ctx.watch.endless: // cutting would go on for as long as src grows
		return fmt.Errorf("%w: Merge adds to its own source, which shares memory with the destination", ErrCircularReference)
	case ctx.circularRef == CircularRefSkip:
		return nil
	case key.len == pointerLen:
		return fmt.Errorf("%w: pointer cycle", ErrCircularReference)
	}
	return fmt.Errorf("%w: map or slice cycle", ErrCircularReference)
}

// cut ends the copy of a value that closes a cycle: dst becomes zero, or the copy fails.
func (ctx *copyCtx) cut(key pathKey, dst reflect.Value) error {
	err := ctx.cycleError(key)
	if err == nil {
		dst.SetZero()
	}
	return err
}

// memoKey identifies a src pointee by address and both types: a struct and its first field share an address.
type memoKey struct {
	ptr     uintptr
	srcType reflect.Type
	dstType reflect.Type
}

// remember records the pointer to the dst copy of a src pointee for the rest of this call; key must be new.
func (ctx *copyCtx) remember(key memoKey, dst reflect.Value) {
	if ctx.memo == nil {
		ctx.memo = make(map[memoKey]reflect.Value, 8)
	}
	ctx.memo[key] = dst
	ctx.memoKeys = append(ctx.memoKeys, key)
}

// forget drops all but the first n copies after an error that does not end the call, as the later ones can lead to a half-built one.
func (ctx *copyCtx) forget(n int) {
	for _, key := range ctx.memoKeys[n:] {
		delete(ctx.memo, key)
	}
	ctx.memoKeys = ctx.memoKeys[:n]
}

// ptrPlan copies *T → *T with a fresh pointee; only Merge writes through an existing dst pointer.
type ptrPlan struct {
	elem    plan
	fresh   freshCopier // elem, when it can exploit the zero pointee allocated here
	special bool        // share or mayDrop, so that a plain copy tests one flag
	share   bool        // reuse one dst copy per src pointee instead of cycle checks
	mayDrop bool        // the pointee can be a skipped value, which must not leave a pointer to nothing
	track   bool        // the pointee can lead back to this pointer
	typed   typedPtrFn  // native copier for common scalars
}

func (p *ptrPlan) Copy(dst, src reflect.Value, ctx *copyCtx) error {
	if p.special {
		if p.mayDrop && drops(ctx, p, dst.Type(), src) {
			return nil
		}
		if p.share {
			return p.copyShared(dst, src, ctx)
		}
	}
	if src.IsNil() {
		dst.SetZero()
		return nil
	}
	if p.typed != nil {
		p.typed(dst, src.Elem(), false)
		return nil
	}
	if p.track {
		key := pointerKey(src)
		if !ctx.enter(key) {
			return ctx.cut(key, dst)
		}
		defer ctx.leave(key)
	}
	src = src.Elem()
	if !dst.IsNil() && ctx.skipZeroFields {
		return ctx.mergeInto(p.elem, dst.Elem(), src)
	}
	// src may reach dst, so the pointee is linked only once it is complete.
	v := reflect.New(dst.Type().Elem())
	if ctx.skipZeroFields {
		ctx.watch.note(v)
	}
	outer := ctx.detached
	ctx.detached = true
	var err error
	if p.fresh != nil {
		err = p.fresh.copyFresh(v.Elem(), src, ctx)
	} else {
		err = p.elem.Copy(v.Elem(), src, ctx)
	}
	ctx.detached = outer
	if err == nil {
		dst.Set(v)
	}
	return err
}

// copyShared records the dst pointee before recursing so a cycle closes on the in-progress copy.
func (p *ptrPlan) copyShared(dst, src reflect.Value, ctx *copyCtx) error {
	if sameAddr(dst, src) {
		return nil // copying a pointer onto itself; keeping it also keeps sharing with sibling fields
	}
	if src.IsNil() {
		dst.SetZero()
		return nil
	}
	key := memoKey{ptr: src.Pointer(), srcType: src.Type().Elem(), dstType: dst.Type().Elem()}
	if ptr, ok := ctx.memo[key]; ok {
		dst.Set(ptr)
		return nil
	}
	v := reflect.New(key.dstType)
	ctx.remember(key, v)
	if err := ctx.copyDetached(p.elem, v.Elem(), src.Elem()); err != nil {
		return err // a caller that skips it calls forget
	}
	dst.Set(v)
	return nil
}

func (p *ptrPlan) init(ctx *copyCtx, dstType, srcType reflect.Type) (err error) {
	p.share = ctx.sharing()
	p.track = !isFlatType(srcType.Elem())
	if p.elem, err = resolvePlan(ctx, dstType.Elem(), srcType.Elem()); err != nil {
		return err
	}
	p.fresh, _ = p.elem.(freshCopier)
	p.typed = typedPtrFor(ctx, p.elem, dstType, srcType.Elem())
	p.mayDrop = mayDrop(ctx, p.elem)
	p.special = p.share || p.mayDrop
	return nil
}

// derefPlan copies *T → V (dereferences src pointer).
type derefPlan struct {
	elem    plan
	track   bool // the pointee can lead back to this pointer
	endless bool // src never ends in a value, as in type P *P, and elem leads back to this plan
}

func (p *derefPlan) Copy(dst, src reflect.Value, ctx *copyCtx) error {
	if src.IsNil() {
		dst.SetZero()
		return nil
	}
	if p.track {
		key := pointerKey(src)
		if !ctx.enter(key) {
			return ctx.cut(key, dst)
		}
		defer ctx.leave(key)
	}
	src = src.Elem()
	return p.elem.Copy(dst, src, ctx)
}

func (p *derefPlan) init(ctx *copyCtx, dstType, srcType reflect.Type) (err error) {
	p.track = !isFlatType(srcType.Elem())
	p.endless = onlyPointers(srcType)
	p.elem, err = resolvePlan(ctx, dstType, srcType.Elem())
	return
}

// addrPlan copies V → *T with a fresh pointee; only Merge writes through an existing dst pointer.
type addrPlan struct {
	elem  plan
	typed typedPtrFn // native copier for common scalars
}

func (p *addrPlan) Copy(dst, src reflect.Value, ctx *copyCtx) error {
	if p.typed != nil {
		p.typed(dst, src, false)
		return nil
	}
	// A map that closes a cycle is cut here, so that dst gets nil and not a pointer to an empty value.
	if src.Kind() == reflect.Map && ctx.circularRef == CircularRefSkip && ctx.onPath(listKey(src)) {
		dst.SetZero()
		return nil
	}
	if !dst.IsNil() && ctx.skipZeroFields {
		return ctx.mergeInto(p.elem, dst.Elem(), src)
	}
	v := reflect.New(dst.Type().Elem())
	if ctx.skipZeroFields {
		ctx.watch.note(v)
	}
	if err := ctx.copyDetached(p.elem, v.Elem(), src); err != nil {
		return err
	}
	dst.Set(v)
	return nil
}

func (p *addrPlan) init(ctx *copyCtx, dstType, srcType reflect.Type) (err error) {
	p.elem, err = resolvePlan(ctx, dstType.Elem(), srcType)
	p.typed = typedPtrFor(ctx, p.elem, dstType, srcType)
	return
}

// deferredPlan stands in for a plan that is still being built when a type refers back to itself.
type deferredPlan struct{ plan plan }

func (p *deferredPlan) Copy(dst, src reflect.Value, ctx *copyCtx) error {
	return p.plan.Copy(dst, src, ctx)
}

func (p *deferredPlan) copyFresh(dst, src reflect.Value, ctx *copyCtx) error {
	return copyPlanFresh(p.plan, dst, src, ctx)
}

// realPlan returns the plan p stands in for, or p itself. Until the build ends, the plan of a stand-in is nil.
func realPlan(p plan) plan {
	if d, ok := p.(*deferredPlan); ok {
		return d.plan
	}
	return p
}

// copyPlanFresh runs p on a zero dst, using its fresh-dst path when it has one.
func copyPlanFresh(p plan, dst, src reflect.Value, ctx *copyCtx) error {
	if fc, ok := p.(freshCopier); ok {
		return fc.copyFresh(dst, src, ctx)
	}
	return p.Copy(dst, src, ctx)
}

// mergeInto runs p on an old dst pointee, which src may reach even if the pointer to it lies in new memory.
func (ctx *copyCtx) mergeInto(p plan, dst, src reflect.Value) error {
	outer := ctx.detached
	ctx.detached = false
	err := p.Copy(dst, src, ctx)
	ctx.detached = outer
	return err
}

// copyDetached runs p on a zero dst that is linked into the caller's dst only after it returns.
func (ctx *copyCtx) copyDetached(p plan, dst, src reflect.Value) error {
	outer := ctx.detached
	ctx.detached = true
	err := copyPlanFresh(p, dst, src, ctx)
	ctx.detached = outer
	return err
}

// unwrapIface follows interfaces down to the concrete value, which is invalid when one is nil.
func unwrapIface(v reflect.Value) reflect.Value {
	for v.Kind() == reflect.Interface {
		v = v.Elem()
	}
	return v
}

// ifaceSrcPlan copies from an interface src to a concrete dst.
type ifaceSrcPlan struct{}

func (p *ifaceSrcPlan) Copy(dst, src reflect.Value, ctx *copyCtx) error {
	if src = unwrapIface(src); !src.IsValid() {
		dst.SetZero()
		return nil
	}
	plan, err := resolvePlan(ctx, dst.Type(), src.Type())
	if err != nil {
		return ctx.own(err)
	}
	return plan.Copy(dst, src, ctx)
}

// ifaceDstPlan copies a concrete src into an interface dst (clones the value first).
type ifaceDstPlan struct {
	check bool // src is an interface type whose values may not implement dst's
}

func (p *ifaceDstPlan) Copy(dst, src reflect.Value, ctx *copyCtx) error {
	if src.Kind() == reflect.Interface && sameAddr(dst, src) {
		return nil // copying an interface onto itself; replacing its value would break sharing with sibling fields
	}
	boxed := src.Kind() == reflect.Interface
	if src = unwrapIface(src); !src.IsValid() {
		dst.SetZero()
		return nil
	}
	srcType := src.Type()
	if p.check && !srcType.AssignableTo(dst.Type()) {
		_, err := nonCopyable(ctx, dst.Type(), srcType)
		return ctx.own(err)
	}
	plan, err := resolvePlan(ctx, srcType, srcType)
	if err != nil {
		return ctx.own(err)
	}
	switch plan.(type) {
	case assignPlan, opaquePlan:
		// Set shares a box, which never changes, and copies a variable. Part of any other value would keep all of it in memory.
		if boxed || src.CanAddr() {
			dst.Set(src)
			return nil
		}
	}
	cloned := reflect.New(srcType).Elem()
	if err = ctx.copyDetached(plan, cloned, src); err != nil {
		return err
	}
	dst.Set(cloned)
	return nil
}
