package fastcopier

import "reflect"

// slicePlan copies a slice or array to a slice or array.
type slicePlan struct {
	elem     Plan
	bulkCopy bool          // true when items can be bulk-copied via reflect.Copy
	track    bool          // elements can lead back to this slice without a pointer
	empty    reflect.Value // shared zero-cap non-nil dst slice; avoids a header alloc per empty copy
}

func (p *slicePlan) Copy(dst, src reflect.Value, ctx *Context) error {
	if dst.Kind() != reflect.Slice {
		return p.copyToArray(dst, src, ctx)
	}
	if src.Kind() == reflect.Slice && src.IsNil() {
		dst.SetZero()
		return nil
	}
	srcLen := src.Len()

	if p.bulkCopy {
		p.resize(dst, srcLen)
		reflect.Copy(dst, src)
		return nil
	}

	if p.track && srcLen > 0 && src.Kind() == reflect.Slice {
		key, skip, err := ctx.enterAgg(src)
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
	p.resize(dst, srcLen)
	for i := 0; i < srcLen; i++ {
		if err := p.elem.Copy(dst.Index(i), src.Index(i), ctx); err != nil {
			return err
		}
	}
	return nil
}

// resize sets dst to length n, reusing its array when cap allows; Grow avoids the header box reflect.MakeSlice allocates.
// A nil dst with n == 0 becomes empty non-nil so JSON keeps `[]`.
func (p *slicePlan) resize(dst reflect.Value, n int) {
	if n == 0 && dst.IsNil() {
		dst.Set(p.empty)
		return
	}
	if dst.Cap() >= n {
		dst.SetLen(n)
		return
	}
	dst.SetZero()
	dst.Grow(n)
	dst.SetLen(n)
	dst.SetCap(n)
}

// copyToArray copies up to min(srcLen, dstLen) elements and zeroes the rest.
func (p *slicePlan) copyToArray(dst, src reflect.Value, ctx *Context) error {
	srcLen, dstLen := src.Len(), dst.Len()
	copyLen := srcLen
	if dstLen < copyLen {
		copyLen = dstLen
	}
	i := 0
	for ; i < copyLen; i++ {
		if err := p.elem.Copy(dst.Index(i), src.Index(i), ctx); err != nil {
			return err
		}
	}
	if i < dstLen {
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
		p.elem = defaultAssignPlan
		return nil
	}
	p.track = needsAggTrack(srcElem)
	p.elem, err = resolvePlan(ctx, dstElem, srcElem)
	return
}
