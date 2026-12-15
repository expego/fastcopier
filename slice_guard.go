package fastcopier

import "reflect"

// maxBlockedSpans bounds the per-call list of shared dst arrays; beyond it no dst array is reused.
const maxBlockedSpans = 8

// memSpan is a half-open address range [start, end).
type memSpan struct{ start, end uintptr }

func (s memSpan) overlaps(o memSpan) bool { return s.start < o.end && o.start < s.end }

// sliceField locates a slice field reachable from a struct through struct values only.
type sliceField struct {
	index    []int
	elemSize uintptr
}

// sliceGuard holds dst arrays that must not be reused because another slice in dst or src shares them.
type sliceGuard struct {
	active   bool
	blockAll bool
	n        int
	spans    [maxBlockedSpans]memSpan
}

// collectSlices lists every slice field of t reachable by value, exported or not.
func collectSlices(t reflect.Type, index []int, out []sliceField) []sliceField {
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		path := append(append(make([]int, 0, len(index)+1), index...), i)
		switch f.Type.Kind() { //nolint:exhaustive
		case reflect.Slice:
			out = append(out, sliceField{index: path, elemSize: f.Type.Elem().Size()})
		case reflect.Struct:
			out = collectSlices(f.Type, path, out)
		}
	}
	return out
}

// sliceSpan returns the memory behind a slice's capacity; empty when it has none.
func sliceSpan(s reflect.Value, elemSize uintptr) memSpan {
	if s.Cap() == 0 || elemSize == 0 {
		return memSpan{}
	}
	start := s.Pointer()
	return memSpan{start, start + uintptr(s.Cap())*elemSize}
}

func (f *sliceField) span(v reflect.Value) memSpan {
	if len(f.index) == 1 {
		return sliceSpan(v.Field(f.index[0]), f.elemSize)
	}
	return sliceSpan(v.FieldByIndex(f.index), f.elemSize)
}

// guardSlicesMax caps the struct size handled by the stack-array fast path.
const guardSlicesMax = 16

// guardSlices blocks reuse of every dst array that overlaps another dst slice or any src slice.
// It returns the number of dst slices holding capacity; structs beyond the stack arrays report 1, as they do not count.
func (ctx *Context) guardSlices(p *structPlan, dst, src reflect.Value) (live int) {
	ctx.guard.active = true
	nd, ns := len(p.dstSlices), len(p.srcSlices)
	var dbuf, sbuf [guardSlicesMax]memSpan
	dspans, sspans := dbuf[:min(nd, guardSlicesMax)], sbuf[:min(ns, guardSlicesMax)]
	big := nd > guardSlicesMax || ns > guardSlicesMax
	if big {
		dspans, sspans = make([]memSpan, nd), make([]memSpan, ns)
	}
	for i := range nd {
		dspans[i] = p.dstSlices[i].span(dst)
		if dspans[i].start != 0 {
			live++
		}
	}
	// Nothing to reuse, or a lone dst array with no src slice to collide with.
	if !big && (live == 0 || (live == 1 && ns == 0)) {
		return live
	}
	for j := range ns {
		sspans[j] = p.srcSlices[j].span(src)
	}
	for i, d := range dspans {
		if d.start == 0 || !sharesSpan(dspans, i, sspans) {
			continue
		}
		if ctx.guard.n == maxBlockedSpans {
			ctx.guard.blockAll = true
			break
		}
		ctx.guard.spans[ctx.guard.n] = d
		ctx.guard.n++
	}
	if big {
		return 1
	}
	return live
}

func sharesSpan(dspans []memSpan, i int, sspans []memSpan) bool {
	d := dspans[i]
	for j, o := range dspans {
		if j != i && d.overlaps(o) {
			return true
		}
	}
	for _, o := range sspans {
		if d.overlaps(o) {
			return true
		}
	}
	return false
}

func (ctx *Context) unguardSlices() { ctx.guard = sliceGuard{} }

// blocked reports whether dst's array was found shared with another slice of this call.
func (ctx *Context) blocked(dst reflect.Value) bool {
	g := &ctx.guard
	if g.n == 0 && !g.blockAll {
		return false
	}
	if g.blockAll {
		return true
	}
	d, ok := memRange(dst)
	if !ok {
		return false
	}
	for i := 0; i < g.n; i++ {
		if d.overlaps(g.spans[i]) {
			return true
		}
	}
	return false
}

// detachShared gives each blocked slice in v its own copy of the elements, as code that ignores the guard may write there.
// Slices inside those elements are shared too, so they are copied as well; own maps each slice header to its copy and ends cycles.
func (ctx *Context) detachShared(v reflect.Value, own map[[2]any]reflect.Value) {
	switch v.Kind() { //nolint:exhaustive
	case reflect.Struct:
		for i := range v.NumField() {
			ctx.detachShared(v.Field(i), own)
		}
	case reflect.Slice:
		if v.Cap() == 0 || !v.CanSet() || (own == nil && !ctx.blocked(v)) {
			return
		}
		if own == nil {
			own = make(map[[2]any]reflect.Value)
		}
		key := [2]any{v.Type(), aggKeyOf(v)}
		if c, ok := own[key]; ok {
			v.Set(c)
			return
		}
		c := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
		reflect.Copy(c, v)
		own[key] = c
		v.Set(c)
		fallthrough
	case reflect.Array:
		for i := 0; i < v.Len() && !isFlatType(v.Type().Elem()); i++ {
			ctx.detachShared(v.Index(i), own)
		}
	}
}

// setSrc records where the root src lives, looking through a pointer variable.
func (ctx *Context) setSrc(src reflect.Value) {
	if v := reflect.Indirect(src); v.CanAddr() {
		ctx.src = v.UnsafeAddr()
	}
}

// holdsSrc reports whether the root src is an element, or part of one, of the array behind slice dst.
func (ctx *Context) holdsSrc(dst reflect.Value) bool {
	d := sliceSpan(dst, dst.Type().Elem().Size())
	return d.start <= ctx.src && ctx.src < d.end
}
