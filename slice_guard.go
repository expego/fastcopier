package fastcopier

import (
	"reflect"
	"slices"
)

// maxBlockedSpans bounds the per-call list of shared dst arrays; a guard counting more blocks every dst array.
const maxBlockedSpans = 8

// memSpan is a half-open address range [start, end).
type memSpan struct{ start, end uintptr }

func (s memSpan) overlaps(o memSpan) bool { return s.start < o.end && o.start < s.end }

// partOf reports whether s is smaller than o and inside it, as a slice of an array field is inside its struct.
func (s memSpan) partOf(o memSpan) bool { return s != o && o.start <= s.start && s.end <= o.end }

func structSpan(v reflect.Value) memSpan {
	if !v.CanAddr() {
		return memSpan{}
	}
	return memSpan{v.UnsafeAddr(), v.UnsafeAddr() + v.Type().Size()}
}

// sliceField locates a slice reachable from a struct through struct and array values only.
type sliceField struct {
	index    []int // field and array indexes
	elemSize uintptr
	inArray  bool
}

// sliceGuard holds dst arrays that must not be reused because another slice in dst or src shares them.
type sliceGuard struct {
	active bool
	root   memSpan // the guarded dst struct; only set when it or src has array fields
	n      int
	spans  [maxBlockedSpans]memSpan
}

// arraySlicesMax caps the slices compared in a struct with slices in array fields, as each is compared with all others.
const arraySlicesMax = 64

// collectSlices lists every slice of t reachable by value, exported or not.
// Expanding an array stops once the list is longer than arraySlicesMax. It sets arrays if t holds an array by value.
func collectSlices(t reflect.Type, index []int, inArray bool, out []sliceField, arrays *bool) []sliceField {
	last := len(index)
	switch t.Kind() { //nolint:exhaustive
	case reflect.Slice:
		return append(out, sliceField{slices.Clone(index), t.Elem().Size(), inArray})
	case reflect.Struct:
		index = append(index, 0)
		for i := range t.NumField() {
			index[last] = i
			out = collectSlices(t.Field(i).Type, index, inArray, out, arrays)
		}
	case reflect.Array:
		*arrays = true
		index = append(index, 0)
		for i := range t.Len() {
			index[last] = i
			n := len(out)
			out = collectSlices(t.Elem(), index, true, out, arrays)
			if len(out) == n || len(out) > arraySlicesMax {
				break
			}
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
	if len(f.index) == 1 { // the common case, kept off the loop
		return sliceSpan(v.Field(f.index[0]), f.elemSize)
	}
	for _, i := range f.index {
		if v.Kind() == reflect.Array {
			v = v.Index(i)
		} else {
			v = v.Field(i)
		}
	}
	return sliceSpan(v, f.elemSize)
}

// guardSlicesMax caps the struct size handled by the stack-array fast path.
const guardSlicesMax = 16

// guardSlices blocks reuse of every dst array that overlaps another dst slice, any src slice or an array field.
// It returns the number of dst slices holding capacity; structs beyond the stack arrays report 1, as they do not count.
func (ctx *Context) guardSlices(p *structPlan, dst, src reflect.Value) (live int) {
	ctx.guard.active = true
	var srcRoot memSpan
	if p.holdsArray {
		ctx.guard.root, srcRoot = structSpan(dst), structSpan(src)
	}
	if p.detachAll && !sameAddr(dst, src) {
		ctx.guard.n = maxBlockedSpans + 1
		ctx.detachShared(dst, nil)
		ctx.guard.n = 0
		return 1
	}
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
	if !big && (live == 0 || (live == 1 && ns == 0 && !p.holdsArray)) {
		return live
	}
	for j := range ns {
		sspans[j] = p.srcSlices[j].span(src)
	}
	for i, d := range dspans {
		if d.start == 0 || !sharesSpan(dspans, i, sspans) &&
			!(p.holdsArray && (d.partOf(ctx.guard.root) || d.partOf(srcRoot))) {
			continue
		}
		ctx.guard.n++
		if ctx.guard.n > maxBlockedSpans {
			break
		}
		ctx.guard.spans[ctx.guard.n-1] = d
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

// holds reports whether v lies inside the guarded struct itself.
func (g *sliceGuard) holds(v reflect.Value) bool {
	return g.root.start <= v.UnsafeAddr() && v.UnsafeAddr() < g.root.end
}

func (ctx *Context) unguardSlices() { ctx.guard = sliceGuard{} }

// blocked reports whether dst's array was found shared with another slice of this call.
func (ctx *Context) blocked(dst reflect.Value) bool {
	g := &ctx.guard
	if g.n == 0 || g.n > maxBlockedSpans {
		return g.n != 0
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

// detachShared gives each blocked slice in v, or every slice when own is set, its own copy of the elements.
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
		inPlace := own == nil
		if inPlace {
			own = make(map[[2]any]reflect.Value)
		}
		key := [2]any{v.Type(), listKey(v)}
		if c, ok := own[key]; ok {
			v.Set(c)
			return
		}
		c := reflect.MakeSlice(v.Type(), v.Cap(), v.Cap()) // a longer src can bring back elements past len
		reflect.Copy(c, v.Slice(0, v.Cap()))
		own[key] = c.Slice(0, v.Len())
		v.Set(own[key])
		if inPlace { // the array that holds v can be copied later, with v's new header
			own[[2]any{v.Type(), listKey(v)}] = own[key]
		}
		v = c
		fallthrough
	case reflect.Array:
		for i := 0; i < v.Len() && !isFlatType(v.Type().Elem()); i++ {
			ctx.detachShared(v.Index(i), own)
		}
	}
}
