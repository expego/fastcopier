package fastcopier

import "reflect"

// slicePlan copies a slice or array to a slice or array.
type slicePlan struct {
	elem     plan
	fresh    freshCopier   // elem, when it can exploit the zero elements of a freshly allocated array
	bulkCopy bool          // true when items can be bulk-copied via reflect.Copy
	track    bool          // elements can lead back to this slice without a pointer
	nested   bool          // dst's elements can hold src, so dst always gets a new array
	keep     bool          // the copy can leave parts of dst's elements alone, so a new array starts with them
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
	if reusable(dst, src, srcLen, ctx) && (!p.nested || ctx.detached) {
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
	if p.keep && reusable(dst, src, n, ctx) {
		tmp.Set(dst)
		ctx.detachShared(tmp, make(map[[2]any]reflect.Value))
	}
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

// copyRange copies the first n elements; struct elements get their own slice guard, as at a root,
// unless dst is an array inside the guarded struct, whose guard covers them.
func (p *slicePlan) copyRange(dst, src reflect.Value, n int, ctx *Context) error {
	sp, ok := p.elem.(*structPlan)
	if !ok || !ctx.guard.active || len(sp.dstSlices) == 0 || dst.Kind() == reflect.Array && ctx.guard.holds(dst) {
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
	// Flat elements hold no references, so one reflect.Copy of the array is a correct deep copy.
	if dstElem == srcElem && ctx.plainFlat(srcElem) &&
		!typeHasTag(srcElem, ctx.effectiveTagName(), make(map[reflect.Type]bool)) {
		p.bulkCopy = true
		if dstType == srcType {
			p.typed = typedSliceFor(srcType)
		}
		p.elem = defaultAssignPlan
		return nil
	}
	p.track = needsAggTrack(srcElem)
	held := memoByType(&heldCache, dstElem, func(t reflect.Type) map[reflect.Type]bool {
		return heldTypes(t, make(map[reflect.Type]bool))
	})
	if p.nested = held[srcElem]; p.nested {
		p.keep = ctx.SkipZeroFields || dstElem != srcElem
		for t := range held {
			p.keep = p.keep || t.Kind() == reflect.Struct && !canAssignWholeStruct(ctx, t, t, ctx.effectiveTagName())
		}
	}
	p.elem, err = resolvePlan(ctx, dstElem, srcElem)
	p.fresh, _ = p.elem.(freshCopier)
	return
}

// heldTypes adds to held every type that t holds by value or in slices, also slices behind a pointer or in a map.
// The value is true for an element type of such a slice or of an array.
func heldTypes(t reflect.Type, held map[reflect.Type]bool) map[reflect.Type]bool {
	if _, ok := held[t]; ok {
		return held
	}
	held[t] = false
	switch t.Kind() { //nolint:exhaustive
	case reflect.Struct:
		for field := range t.Fields() {
			heldTypes(field.Type, held)
		}
	case reflect.Slice, reflect.Array, reflect.Pointer, reflect.Map:
		if isList(t.Kind()) || t.Elem().Kind() != reflect.Struct {
			heldTypes(t.Elem(), held)
			held[t.Elem()] = held[t.Elem()] || isList(t.Kind())
		}
	}
	return held
}
