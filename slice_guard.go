package fastcopier

import (
	"math/bits"
	"reflect"
	"slices"
	"sync"
)

// maxBlockedSpans bounds the per-call list of shared dst arrays; a guard counting more blocks every dst array.
const maxBlockedSpans = 8

// memSpan is a half-open address range [start, end).
type memSpan struct{ start, end uintptr }

func (s memSpan) overlaps(o memSpan) bool { return s.start < o.end && o.start < s.end }

// partOf reports whether s is smaller than o and inside it, as a slice of an array field is inside its struct.
func (s memSpan) partOf(o memSpan) bool { return s != o && o.start <= s.start && s.end <= o.end }

// holdsAddr reports whether a lies in s.
func (s memSpan) holdsAddr(a uintptr) bool { return s.start <= a && a < s.end }

// addrSpan returns the memory of v, which has the given size; empty when v is not addressable.
func addrSpan(v reflect.Value, size uintptr) memSpan {
	if !v.CanAddr() {
		return memSpan{}
	}
	return memSpan{v.UnsafeAddr(), v.UnsafeAddr() + size}
}

// sliceField locates a slice reachable from a struct through struct and array values only.
type sliceField struct {
	index    []int // field and array indexes
	elemSize uintptr
	elem     reflect.Type
	inArray  bool
}

// sliceGuard holds dst arrays that must not be reused because another slice in dst or src shares them.
type sliceGuard struct {
	active bool
	root   memSpan // the guarded dst struct
	src    memSpan // the src struct, when its slices were all compared with dst's; empty otherwise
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
		return append(out, sliceField{slices.Clone(index), t.Elem().Size(), t.Elem(), inArray})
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
	c := s.Cap()
	if c == 0 || elemSize == 0 {
		return memSpan{}
	}
	start := s.Pointer()
	return memSpan{start, start + uintptr(c)*elemSize}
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

// guardSlicesMax caps the slices per side compared through peer masks; at most 16, the width of a mask.
const guardSlicesMax = 16

// slicePeers marks, for one dst slice, the other dst slices and the src slices whose element types can share its array.
type slicePeers struct{ dst, src uint16 }

// guardSlices blocks reuse of every dst array that overlaps another dst slice, any src slice or an array field.
// It returns the number of dst slices holding capacity; structs beyond guardSlicesMax report 1, as they do not count.
func (ctx *Context) guardSlices(p *structPlan, dst, src reflect.Value) (live int) {
	g := &ctx.guard
	g.active = true
	g.root = addrSpan(dst, p.dstSize)
	srcRoot := addrSpan(src, p.srcSize)
	if p.detachAll && !sameAddr(dst, src) {
		g.n = maxBlockedSpans + 1
		ctx.detachShared(dst, nil)
		g.n = 0
		return 1
	}
	if !g.root.overlaps(srcRoot) {
		g.src = srcRoot // every slice header in it is in srcSlices, so reusable need not compare it again
	}
	if p.peers == nil {
		ctx.guardAll(p, dst, src, srcRoot)
		return 1
	}
	dspans, sspans := &ctx.spans[0], &ctx.spans[1] // every span read below is written first
	for i := range p.dstSlices {
		dspans[i] = p.dstSlices[i].span(dst)
		if dspans[i].start != 0 {
			live++
		}
	}
	// Nothing to reuse, or a lone dst array with no src slice to collide with.
	if live == 0 || (live == 1 && p.srcNeeded == 0 && !p.holdsArray) {
		return live
	}
	for m := p.srcNeeded; m != 0; m &= m - 1 {
		j := bits.TrailingZeros16(m)
		sspans[j] = p.srcSlices[j].span(src)
	}
	for i, d := range dspans[:len(p.dstSlices)] {
		if d.start == 0 || !p.peers[i].shares(d, dspans, sspans) && !p.inRoot(d, g.root, srcRoot) {
			continue
		}
		if !g.block(d) {
			break
		}
	}
	return live
}

// guardAll is guardSlices for structs too large for peer masks: it compares every pair.
func (ctx *Context) guardAll(p *structPlan, dst, src reflect.Value, srcRoot memSpan) {
	dspans, sspans := make([]memSpan, len(p.dstSlices)), make([]memSpan, len(p.srcSlices))
	for i := range dspans {
		dspans[i] = p.dstSlices[i].span(dst)
	}
	for j := range sspans {
		sspans[j] = p.srcSlices[j].span(src)
	}
	for i, d := range dspans {
		if d.start == 0 || !sharesSpan(dspans, i, sspans) && !p.inRoot(d, ctx.guard.root, srcRoot) {
			continue
		}
		if !ctx.guard.block(d) {
			break
		}
	}
}

// guardValues also blocks every dst array that overlaps a slice in the map src, held directly or in an interface.
func (ctx *Context) guardValues(p *structPlan, dst, src reflect.Value) {
	val, h := ctx.takeBuf(src.Type().Elem()) // MapIter.Value would allocate
	defer ctx.giveBuf(h)
	for iter := src.MapRange(); iter.Next(); {
		val.SetIterValue(iter)
		v := unwrapIface(val)
		if v.Kind() != reflect.Slice {
			continue
		}
		s := sliceSpan(v, v.Type().Elem().Size())
		for i := range p.dstSlices {
			if d := p.dstSlices[i].span(dst); d.overlaps(s) && !slices.Contains(ctx.guard.spans[:min(ctx.guard.n, maxBlockedSpans)], d) {
				ctx.guard.block(d)
			}
		}
	}
}

// inRoot reports whether d is part of the dst or src struct, as a slice of an array field is.
func (p *structPlan) inRoot(d, root, srcRoot memSpan) bool {
	return p.holdsArray && (d.partOf(root) || d.partOf(srcRoot))
}

// block adds d to the shared arrays; false once there are more than the guard tracks, which blocks them all.
func (g *sliceGuard) block(d memSpan) bool {
	g.n++
	if g.n > maxBlockedSpans {
		return false
	}
	g.spans[g.n-1] = d
	return true
}

func (pp slicePeers) shares(d memSpan, dspans, sspans *[guardSlicesMax]memSpan) bool {
	for m := pp.dst; m != 0; m &= m - 1 {
		if d.overlaps(dspans[bits.TrailingZeros16(m)]) {
			return true
		}
	}
	for m := pp.src; m != 0; m &= m - 1 {
		if d.overlaps(sspans[bits.TrailingZeros16(m)]) {
			return true
		}
	}
	return false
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

// covered reports whether the guard already compared dst's array with src's: both headers lie in its root structs.
// A registered copier may have pointed a header at other memory since, so it ends this.
func (ctx *Context) covered(dst, src reflect.Value) bool {
	g := &ctx.guard
	return g.src.start != 0 && !ctx.copierRan && src.Kind() == reflect.Slice && dst.CanAddr() && src.CanAddr() &&
		g.root.holdsAddr(dst.UnsafeAddr()) && g.src.holdsAddr(src.UnsafeAddr())
}

// peersOf lists the possible sharers of each dst slice and the src slices any of them needs.
func peersOf(dsts, srcs []sliceField) (peers []slicePeers, srcNeeded uint16) {
	peers = make([]slicePeers, len(dsts))
	for i, d := range dsts {
		for j, o := range dsts {
			if j != i && canShare(d.elem, o.elem) {
				peers[i].dst |= 1 << j
			}
		}
		for j, o := range srcs {
			if canShare(d.elem, o.elem) {
				peers[i].src |= 1 << j
			}
		}
		srcNeeded |= peers[i].src
	}
	return peers, srcNeeded
}

var shareCache sync.Map // [2]reflect.Type -> bool

// canShare reports whether slices of element types a and b can view one array without unsafe.
// That needs convertible slice types, or one type holding by value an array of the other (Items[0].Arr[:]).
func canShare(a, b reflect.Type) bool {
	if a == b {
		return true
	}
	key := [2]reflect.Type{a, b}
	if v, ok := shareCache.Load(key); ok {
		return v.(bool)
	}
	ok := sliceConvertible(a, b) ||
		holdsArrayOf(a, b, make(map[reflect.Type]bool)) || holdsArrayOf(b, a, make(map[reflect.Type]bool))
	shareCache.Store(key, ok)
	return ok
}

// sliceConvertible reports whether a []a converts to a []b, as when struct elements differ only in tags.
func sliceConvertible(a, b reflect.Type) bool {
	return reflect.SliceOf(a).ConvertibleTo(reflect.SliceOf(b))
}

// holdsArrayOf reports whether t is or holds by value, through struct fields and array elements, an array of e.
func holdsArrayOf(t, e reflect.Type, seen map[reflect.Type]bool) bool {
	if seen[t] {
		return false
	}
	seen[t] = true
	switch t.Kind() { //nolint:exhaustive
	case reflect.Array:
		return sliceConvertible(t.Elem(), e) || holdsArrayOf(t.Elem(), e, seen)
	case reflect.Struct:
		for field := range t.Fields() {
			if holdsArrayOf(field.Type, e, seen) {
				return true
			}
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
