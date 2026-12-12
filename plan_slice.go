package fastcopier

import "reflect"

// slicePlan copies a slice or array to a slice or array.
type slicePlan struct {
	elem        Plan
	fresh       freshCopier   // elem, when it can exploit the zero elements of a freshly allocated array
	bulkCopy    bool          // true when items can be bulk-copied via reflect.Copy
	track       bool          // elements can lead back to this slice without a pointer
	mayReachDst bool          // elements can reach dst, so Copy builds a fresh slice or array before storing
	empty       reflect.Value // shared zero-cap non-nil dst slice; avoids a header alloc per empty copy
	typed       typedSliceFn  // native copier for common flat slice types
}

func (p *slicePlan) Copy(dst, src reflect.Value, ctx *Context) error {
	if dst.Kind() != reflect.Slice {
		return p.copyToArray(dst, src, ctx)
	}
	if dst.CanAddr() && src.CanAddr() && dst.UnsafeAddr() == src.UnsafeAddr() {
		return nil // copying a slice onto itself; resize would clear src too
	}
	if src.Kind() == reflect.Slice && src.IsNil() {
		dst.SetZero()
		return nil
	}
	srcLen := src.Len()

	if p.bulkCopy {
		if p.typed != nil && p.typed(dst, src, ctx) {
			return nil
		}
		p.resize(dst, src, srcLen, ctx)
		reflect.Copy(dst, src)
		return nil
	}

	if p.track && srcLen > 0 && src.Kind() == reflect.Slice {
		key, skip, err := ctx.enterAgg(aggKeyOf(src))
		if err != nil {
			return err
		}
		if skip {
			dst.SetZero()
			return nil
		}
		defer ctx.leaveAgg(key)
	}
	return p.copyElems(dst, src, srcLen, ctx)
}

func (p *slicePlan) copyElems(dst, src reflect.Value, srcLen int, ctx *Context) error {
	if p.mayReachDst {
		if srcLen == 0 {
			dst.Set(p.empty)
			return nil
		}
		tmp := reflect.MakeSlice(dst.Type(), srcLen, srcLen)
		var err error
		if p.fresh != nil {
			err = p.copyEachFresh(tmp, src, srcLen, ctx)
		} else {
			err = p.copyEach(tmp, src, srcLen, ctx)
		}
		if err == nil {
			dst.Set(tmp)
		}
		return err
	}
	if p.resize(dst, src, srcLen, ctx) && p.fresh != nil {
		return p.copyEachFresh(dst, src, srcLen, ctx)
	}
	return p.copyRange(dst, src, srcLen, ctx)
}

func (p *slicePlan) copyFresh(dst, src reflect.Value, ctx *Context) error {
	if dst.Kind() != reflect.Slice {
		return p.copyToArrayFresh(dst, src, ctx)
	}
	if !p.mayReachDst || (src.Kind() == reflect.Slice && src.IsNil()) {
		return p.Copy(dst, src, ctx)
	}
	srcLen := src.Len()
	if srcLen == 0 {
		dst.Set(p.empty)
		return nil
	}
	if p.track && src.Kind() == reflect.Slice {
		key, skip, err := ctx.enterAgg(aggKeyOf(src))
		if err != nil {
			return err
		}
		if skip {
			dst.SetZero()
			return nil
		}
		defer ctx.leaveAgg(key)
	}
	// dst is a fresh slice field; SetZero+Grow allocates a new backing array without MakeSlice's header box.
	dst.SetZero()
	dst.Grow(srcLen)
	dst.SetLen(srcLen)
	dst.SetCap(srcLen)
	if p.fresh != nil {
		return p.copyEachFresh(dst, src, srcLen, ctx)
	}
	return p.copyEach(dst, src, srcLen, ctx)
}

// copyEachFresh copies into elements of a newly allocated array: no reuse, so no guard.
func (p *slicePlan) copyEachFresh(dst, src reflect.Value, n int, ctx *Context) error {
	for i := range n {
		if err := p.fresh.copyFresh(dst.Index(i), src.Index(i), ctx); err != nil {
			return err
		}
	}
	return nil
}

// copyRange copies the first n elements; struct elements get their own slice guard, as at a root.
func (p *slicePlan) copyRange(dst, src reflect.Value, n int, ctx *Context) error {
	sp, ok := p.elem.(*structPlan)
	if !ok || !ctx.guard.active || ctx.guard.blockAll || len(sp.dstSlices) == 0 {
		return p.copyEach(dst, src, n, ctx)
	}
	outer := ctx.guard
	ctx.guard = sliceGuard{}
	err := p.copyEach(dst, src, n, ctx)
	ctx.guard = outer
	return err
}

func (p *slicePlan) copyEach(dst, src reflect.Value, n int, ctx *Context) error {
	for i := range n {
		if err := p.elem.Copy(dst.Index(i), src.Index(i), ctx); err != nil {
			return err
		}
	}
	return nil
}

// resize sets dst to length n, reusing its array when cap allows and no other slice of the call shares it.
// Grow avoids the header box reflect.MakeSlice allocates; an empty result stays non-nil so JSON keeps `[]`.
// It reports whether a new array was allocated, whose elements are all zero.
func (p *slicePlan) resize(dst, src reflect.Value, n int, ctx *Context) (allocated bool) {
	if n == 0 && dst.IsNil() {
		dst.Set(p.empty)
		return false
	}
	if dst.Cap() >= n && !overlaps(dst, src) && !ctx.blocked(dst) {
		dst.SetLen(n)
		return false
	}
	if n == 0 {
		dst.Set(p.empty)
		return false
	}
	dst.SetZero()
	dst.Grow(n)
	dst.SetLen(n)
	dst.SetCap(n)
	return true
}

// overlaps reports whether dst's array shares memory with src's, so reusing it would write into src.
func overlaps(dst, src reflect.Value) bool {
	s, ok := memRange(src)
	if !ok {
		return false
	}
	d, ok := memRange(dst)
	return ok && d.overlaps(s)
}

// memRange returns the address range of a slice's capacity or an addressable array.
func memRange(v reflect.Value) (memSpan, bool) {
	size := v.Type().Elem().Size()
	switch {
	case v.Kind() == reflect.Slice:
		s := sliceSpan(v, size)
		return s, s.start != 0
	case v.Kind() == reflect.Array && v.Len() > 0 && v.CanAddr():
		start := v.UnsafeAddr()
		return memSpan{start, start + uintptr(v.Len())*size}, true
	}
	return memSpan{}, false
}

// copyToArray copies up to min(srcLen, dstLen) elements and zeroes the rest.
func (p *slicePlan) copyToArray(dst, src reflect.Value, ctx *Context) error {
	if p.mayReachDst {
		tmp := reflect.New(dst.Type()).Elem()
		if err := p.copyToArrayFresh(tmp, src, ctx); err != nil {
			return err
		}
		dst.Set(tmp)
		return nil
	}
	srcLen, dstLen := src.Len(), dst.Len()
	copyLen := min(dstLen, srcLen)
	if err := p.copyRange(dst, src, copyLen, ctx); err != nil {
		return err
	}
	if i := copyLen; i < dstLen {
		zeroVal := reflect.Zero(dst.Type().Elem())
		for ; i < dstLen; i++ {
			dst.Index(i).Set(zeroVal)
		}
	}
	return nil
}

func (p *slicePlan) copyToArrayFresh(dst, src reflect.Value, ctx *Context) error {
	copyLen := min(dst.Len(), src.Len())
	if p.fresh != nil {
		return p.copyEachFresh(dst, src, copyLen, ctx)
	}
	return p.copyEach(dst, src, copyLen, ctx)
}

func (p *slicePlan) init(ctx *Context, dstType, srcType reflect.Type) (err error) {
	dstElem, srcElem := dstType.Elem(), srcType.Elem()
	if dstType.Kind() == reflect.Slice {
		p.empty = reflect.MakeSlice(dstType, 0, 0)
	}
	// Bulk-copy path: same element type and flat (no heap-allocated fields).
	// This covers scalars (string, int, float64, …), flat arrays, and flat structs.
	// reflect.Copy is equivalent to a single memcpy of the backing array, which is a
	// correct deep copy when the element type contains no pointers.
	if dstElem == srcElem && isFlatType(srcElem) &&
		!typeHasTag(srcElem, ctx.effectiveTagName(), make(map[reflect.Type]bool)) {
		p.bulkCopy = true
		if dstType == srcType {
			p.typed = typedSliceFor(srcType)
		}
		p.elem = defaultAssignPlan
		return nil
	}
	p.track = needsAggTrack(srcElem)
	p.mayReachDst = canReach(srcElem, dstType) || canReach(srcElem, dstElem)
	p.elem, err = resolvePlan(ctx, dstElem, srcElem)
	p.fresh, _ = p.elem.(freshCopier)
	return
}
