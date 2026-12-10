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
// It returns the number of dst slices holding capacity; the slow path reports 1, as it does not count.
func (ctx *Context) guardSlices(p *structPlan, dst, src reflect.Value) (live int) {
	ctx.guard.active = true
	nd, ns := len(p.dstSlices), len(p.srcSlices)
	if nd > guardSlicesMax || ns > guardSlicesMax {
		ctx.guardSlicesSlow(p, dst, src)
		return 1
	}
	var dspans, sspans [guardSlicesMax]memSpan
	for i := 0; i < nd; i++ {
		dspans[i] = p.dstSlices[i].span(dst)
		if dspans[i].start != 0 {
			live++
		}
	}
	// Nothing to reuse, or a lone dst array with no src slice to collide with.
	if live == 0 || (live == 1 && ns == 0) {
		return live
	}
	for j := 0; j < ns; j++ {
		sspans[j] = p.srcSlices[j].span(src)
	}
	for i := 0; i < nd; i++ {
		d := dspans[i]
		if d.start == 0 || !sharesSpan(&dspans, nd, i, &sspans, ns) {
			continue
		}
		if ctx.guard.n == maxBlockedSpans {
			ctx.guard.blockAll = true
			return live
		}
		ctx.guard.spans[ctx.guard.n] = d
		ctx.guard.n++
	}
	return live
}

func sharesSpan(dspans *[guardSlicesMax]memSpan, nd, i int, sspans *[guardSlicesMax]memSpan, ns int) bool {
	d := dspans[i]
	for j := 0; j < nd; j++ {
		if j != i && d.overlaps(dspans[j]) {
			return true
		}
	}
	for j := 0; j < ns; j++ {
		if d.overlaps(sspans[j]) {
			return true
		}
	}
	return false
}

// guardSlicesSlow handles structs with more slices than the stack arrays hold.
func (ctx *Context) guardSlicesSlow(p *structPlan, dst, src reflect.Value) {
	for i := range p.dstSlices {
		d := p.dstSlices[i].span(dst)
		if d.start == 0 || !p.sharesMemory(dst, src, i, d) {
			continue
		}
		if ctx.guard.n == maxBlockedSpans {
			ctx.guard.blockAll = true
			return
		}
		ctx.guard.spans[ctx.guard.n] = d
		ctx.guard.n++
	}
}

func (p *structPlan) sharesMemory(dst, src reflect.Value, i int, d memSpan) bool {
	for j := range p.dstSlices {
		if j != i && d.overlaps(p.dstSlices[j].span(dst)) {
			return true
		}
	}
	for j := range p.srcSlices {
		if d.overlaps(p.srcSlices[j].span(src)) {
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
