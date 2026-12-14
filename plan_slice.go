package fastcopier

import "reflect"

// slicePlan copies a slice or array to a slice or array.
type slicePlan struct {
	elem     plan
	fresh    freshCopier   // elem, when it can exploit the zero elements of a freshly allocated array
	bulkCopy bool          // true when items can be bulk-copied via reflect.Copy
	track    bool          // elements can lead back to this slice without a pointer
	empty    reflect.Value // shared zero-cap non-nil dst slice; avoids a header alloc per empty copy
	typed    typedSliceFn  // native copier for common flat slice types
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
		key := aggKeyOf(src)
		skip, err := ctx.enterAgg(key)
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
	if srcLen == 0 {
		p.resize(dst, src, 0, ctx)
		return nil
	}
	if reusable(dst, src, srcLen, ctx) {
		dst.SetLen(srcLen)
		return p.copyRange(dst, src, srcLen, ctx)
	}
	if !ctx.detached {
		return p.copyThenLink(dst, src, srcLen, ctx)
	}
	grow(dst, srcLen)
	if p.fresh != nil {
		return p.copyEachFresh(dst, src, srcLen, ctx)
	}
	return p.copyRange(dst, src, srcLen, ctx)
}

// copyThenLink gives dst its new array only once that is filled, as src may reach dst.
func (p *slicePlan) copyThenLink(dst, src reflect.Value, n int, ctx *Context) error {
	tmp, h := ctx.takeBuf(dst.Type()) // a pooled header avoids an allocation
	defer ctx.giveBuf(h)
	ctx.detached = true
	err := p.copyElems(tmp, src, n, ctx)
	ctx.detached = false
	if err == nil {
		dst.Set(tmp)
	}
	return err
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
	if !ok || !ctx.guard.active || len(sp.dstSlices) == 0 {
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
func (p *slicePlan) resize(dst, src reflect.Value, n int, ctx *Context) {
	switch {
	case n == 0 && dst.IsNil():
		dst.Set(p.empty)
	case reusable(dst, src, n, ctx):
		dst.SetLen(n)
	case n == 0:
		dst.Set(p.empty)
	default:
		grow(dst, n)
	}
}

// reusable reports whether dst's array can hold n elements and no other slice of the call shares it.
func reusable(dst, src reflect.Value, n int, ctx *Context) bool {
	return dst.Cap() >= n && !overlaps(dst, src) && !ctx.blocked(dst)
}

// grow gives dst a new array of n zero elements.
func grow(dst reflect.Value, n int) {
	dst.SetZero()
	dst.Grow(n)
	dst.SetLen(n)
	dst.SetCap(n)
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
	p.elem, err = resolvePlan(ctx, dstElem, srcElem)
	p.fresh, _ = p.elem.(freshCopier)
	return
}
