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
	return sliceSpan(v.FieldByIndex(f.index), f.elemSize)
}

// guardSlices blocks reuse of every dst array that overlaps another dst slice or any src slice.
func (ctx *Context) guardSlices(p *structPlan, dst, src reflect.Value) {
	ctx.guard.active = true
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
