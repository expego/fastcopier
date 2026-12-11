package fastcopier_test

import (
	"math/rand"
	"testing"
	"time"

	fastcopier "github.com/expego/fastcopier"
	"github.com/expego/fastcopier/internal/fuzzref"
)

// Reference semantics (see internal/fuzzref): exported fields are deep-copied, unexported fields
// travel with the whole struct and stay shared, all-unexported structs (time.Time) are values.
//
// Documented limits deliberately NOT asserted (README "Copy semantics"):
//   - shared pointers are not preserved unless WithPreserveSharing(true);
//   - a dst slice sharing memory with src is only de-aliased for slices reachable through struct
//     values, so generated dst never shares a nested slice (rows of [][]T, map values, interface
//     contents, slices inside array elements, slices inside different slice elements) with src
//     or with another dst slice;
//   - unexported pointers/slices/maps stay shared with src, so they are never mutated or
//     checked for independence;
//   - preserve-sharing covers pointers only: pointers into fields/elements of other values are
//     never generated, and cycles are only built under WithPreserveSharing(true).

// FzLeaf is a flat struct (bulk-copy path).
type FzLeaf struct {
	N int
	S string
}

// FzNode forms DAGs, and cycles under preserve-sharing.
type FzNode struct {
	V    int
	Next *FzNode
}

// FzInner holds two slices that may alias each other.
type FzInner struct {
	A, B []int
	L    FzLeaf
}

// FzEmb is embedded in FzRoot and promotes its fields.
type FzEmb struct {
	EA []int
	EP *FzLeaf
}

// FzRoot is the rich fixture; every field is exported.
type FzRoot struct {
	ID      int
	T       time.Time
	Leaf    FzLeaf
	P, Q    *FzLeaf
	Node    *FzNode
	Self    *FzRoot
	Ints    []int
	Ints2   []int
	Strs    []string
	Leaves  []FzLeaf
	Leaves2 []FzLeaf
	Inners  []FzInner
	Rows    [][]int
	Arr     [3]int
	ArrS    [2][]int
	PS      []*FzLeaf
	Inner   FzInner
	Inner2  FzInner
	M       map[string]*FzLeaf
	MS      map[string][]int
	MI      map[string]int
	I       any
	FzEmb
}

// FzHid mixes exported and unexported fields (whole-struct Set path).
type FzHid struct {
	Ints  []int
	P     *FzLeaf
	Inner FzInner
	hs    []int
	hp    *FzLeaf
	hm    map[string]int
	hn    int
}

type fzGen struct {
	b  []byte
	i  int
	st map[string]int
}

// n returns a value in [0,k); an exhausted input yields 0 so truncated inputs stay valid.
func (g *fzGen) n(k int) int {
	if g.i >= len(g.b) {
		return 0
	}
	v := int(g.b[g.i])
	g.i++
	return v % k
}

func (g *fzGen) hit(name string) { g.st[name]++ }

type slicePool[T any] struct {
	arrs [][]T
	prev [][]T
}

func newSlicePool[T any](n, size int, mk func(a, i int) T) *slicePool[T] {
	p := &slicePool[T]{}
	for a := range n {
		arr := make([]T, size)
		for i := range arr {
			arr[i] = mk(a, i)
		}
		p.arrs = append(p.arrs, arr)
	}
	return p
}

// pick returns nil, empty, a fresh slice with spare capacity, an exact earlier slice, or a
// random sub-slice of a pool array (so picks overlap each other).
func (p *slicePool[T]) pick(g *fzGen) []T {
	switch g.n(9) {
	case 0:
		return nil
	case 1:
		return []T{}
	case 2:
		l := g.n(4)
		g.hit("fresh-cap")
		return make([]T, l, l+g.n(4))
	case 3:
		if len(p.prev) > 0 {
			g.hit("exact-reuse")
			return p.prev[g.n(len(p.prev))]
		}
	}
	arr := p.arrs[g.n(len(p.arrs))]
	lo := g.n(len(arr))
	hi := lo + g.n(len(arr)-lo+1)
	var s []T
	if g.n(2) == 0 {
		s = arr[lo : hi : hi+g.n(len(arr)-hi+1)]
	} else {
		s = arr[lo:hi]
	}
	p.prev = append(p.prev, s)
	return s
}

type topPools struct {
	ints   *slicePool[int]
	strs   *slicePool[string]
	leaves *slicePool[FzLeaf]
	inners *slicePool[FzInner]
}

func newTop(seed int) *topPools {
	return &topPools{
		ints: newSlicePool(3, 8, func(a, i int) int { return seed + a*100 + i }),
		strs: newSlicePool(2, 6, func(a, i int) string {
			return string(rune('a' + seed/1000 + a*6 + i))
		}),
		leaves: newSlicePool(2, 6, func(a, i int) FzLeaf { return FzLeaf{seed + a*10 + i, "l"} }),
		inners: newSlicePool(2, 4, func(a, i int) FzInner {
			in := FzInner{A: make([]int, 3, 5), L: FzLeaf{seed + a*10 + i, "e"}}
			for k := range in.A {
				in.A[k] = seed + a*100 + i*10 + k
			}
			if i%2 == 0 {
				in.B = in.A[1:2]
			}
			return in
		}),
	}
}

type fzWorld struct {
	g        *fzGen
	preserve bool
	ptrs     []*FzLeaf
	nodes    []*FzNode
	srcNest  *slicePool[int]
}

func (w *fzWorld) ptr() *FzLeaf {
	if k := w.g.n(5); k > 0 {
		return w.ptrs[k-1]
	}
	return nil
}

func freshInts(g *fzGen, base int) []int {
	if g.n(4) == 0 {
		return nil
	}
	l := g.n(4)
	s := make([]int, l, l+g.n(4))
	full := s[:cap(s)]
	for i := range full {
		full[i] = base + i
	}
	return s
}

func (w *fzWorld) inner(top *topPools) FzInner {
	return FzInner{A: top.ints.pick(w.g), B: top.ints.pick(w.g), L: FzLeaf{w.g.n(5), "x"}}
}

// fill populates r. src fills may alias freely in nested positions; dst fills use fresh
// nested slices because nested dst aliasing is a documented undetected case.
func (w *fzWorld) fill(r *FzRoot, top *topPools, isSrc bool) {
	g := w.g
	r.ID = g.n(50)
	if g.n(2) == 0 {
		r.T = time.Unix(int64(g.n(1000)), 0).UTC()
	}
	r.Leaf = FzLeaf{g.n(9), "leaf"}
	r.P, r.Q = w.ptr(), w.ptr()
	if k := g.n(4); k > 0 {
		r.Node = w.nodes[k-1]
	}
	r.Ints, r.Ints2, r.Strs = top.ints.pick(g), top.ints.pick(g), top.strs.pick(g)
	r.Leaves, r.Leaves2 = top.leaves.pick(g), top.leaves.pick(g)
	r.Inners = top.inners.pick(g)
	r.Inner, r.Inner2 = w.inner(top), w.inner(top)
	r.EA, r.EP = top.ints.pick(g), w.ptr()
	r.Arr = [3]int{g.n(9), g.n(9), g.n(9)}
	w.fillNested(r, isSrc)
}

func (w *fzWorld) nestedInts(isSrc bool) []int {
	if isSrc {
		return w.srcNest.pick(w.g)
	}
	return freshInts(w.g, 7000)
}

func (w *fzWorld) fillNested(r *FzRoot, isSrc bool) {
	g := w.g
	if k := g.n(4); k > 0 {
		r.Rows = make([][]int, k-1, k-1+g.n(3))
		for i := range r.Rows {
			r.Rows[i] = w.nestedInts(isSrc)
			if isSrc && i > 0 && g.n(3) == 0 {
				r.Rows[i] = r.Rows[i-1]
				g.hit("rows-dup")
			}
		}
	}
	r.ArrS = [2][]int{w.nestedInts(isSrc), w.nestedInts(isSrc)}
	if k := g.n(4); k > 0 {
		r.PS = make([]*FzLeaf, k-1, k+g.n(3))
		for i := range r.PS {
			r.PS[i] = w.ptr()
		}
	}
	if g.n(2) == 0 {
		r.M = map[string]*FzLeaf{"a": w.ptr(), "b": w.ptr()}
	}
	if g.n(2) == 0 {
		r.MS = map[string][]int{"a": w.nestedInts(isSrc), "b": w.nestedInts(isSrc)}
	}
	if g.n(2) == 0 {
		r.MI = map[string]int{"a": g.n(9)}
	}
	switch g.n(5) {
	case 1:
		r.I = w.ptr()
	case 2:
		r.I = w.nestedInts(isSrc)
	case 3:
		r.I = g.n(9)
	case 4:
		r.I = FzLeaf{g.n(9), "i"}
	}
}

// Mode selects how dst relates to src before the copy.
type fzMode int

const (
	modeFresh   fzMode = iota // zero dst
	modeOwn                   // pre-populated dst with its own arrays
	modeAlias                 // pre-populated dst whose top-level slices share src's arrays
	modeShallow               // dst := src (every slice, map and pointer aliased)
	modeSelf                  // dst == src
	numModes
)

func newWorld(data []byte, preserve bool) *fzWorld {
	w := &fzWorld{g: &fzGen{b: data, st: map[string]int{}}, preserve: preserve}
	for i := range 4 {
		w.ptrs = append(w.ptrs, &FzLeaf{100 + i, "p"})
	}
	w.nodes = []*FzNode{{V: 1}, {V: 2}, {V: 3}}
	w.nodes[0].Next, w.nodes[1].Next = w.nodes[1], w.nodes[2]
	if preserve && len(data) > 0 && data[0]%2 == 1 {
		w.nodes[2].Next = w.nodes[0]
		w.g.hit("node-cycle")
	}
	w.srcNest = newSlicePool(2, 6, func(a, i int) int { return 5000 + a*10 + i })
	return w
}

// fzFam describes one fixture type to the generic checks below.
type fzFam[T any] struct {
	fill      func(w *fzWorld, r *T, top *topPools, isSrc bool)
	setSelf   func(r *T) // r.Self = r
	clearSelf func(r *T)
	dropIface func(r *T)             // self-copy swaps an interface []int for an equal one without spare capacity
	cap0      func(w *fzWorld, r *T) // nil when the family has no cap-0 dst mode
}

func (f fzFam[T]) modes() fzMode {
	if f.cap0 != nil {
		return fzModeCap0 + 1
	}
	return numModes
}

// build returns a src and a dst prepared for mode; both come only from data, so equal inputs are reproducible.
func (f fzFam[T]) build(data []byte, mode fzMode, preserve bool) (*T, *T, *fzWorld) {
	w := newWorld(data, preserve)
	src, dst, top := new(T), new(T), newTop(1000)
	f.fill(w, src, top, true)
	if preserve && w.g.n(3) == 0 {
		f.setSelf(src)
		w.g.hit("self-root")
	}
	switch mode {
	case modeOwn:
		f.fill(w, dst, newTop(9000), false)
		w.g.hit("dst-own")
	case modeAlias:
		f.fill(w, dst, top, false)
		w.g.hit("dst-alias-src-arrays")
	case modeShallow:
		*dst = *src
		w.g.hit("dst-shallow")
	case modeSelf:
		f.dropIface(src)
		dst = src
	case fzModeCap0:
		f.cap0(w, dst)
		w.g.hit("dst-cap0")
	}
	return src, dst, w
}

func fzOptions(preserve bool) []fastcopier.Option {
	if preserve {
		return []fastcopier.Option{fastcopier.WithPreserveSharing(true)}
	}
	return nil
}

func checkMode[T any](t *testing.T, f fzFam[T], data []byte, mode fzMode, preserve bool) map[string]int {
	t.Helper()
	src, dst, w := f.build(data, mode, preserve)
	opts := fuzzref.Opts{Cap: true, Graph: preserve}
	before := fuzzref.Dump(src, opts)
	var want string
	if !preserve {
		ref := fuzzref.Ref(*src).(T)
		want = fuzzref.Dump(&ref, fuzzref.Opts{})
		if plain := fuzzref.Dump(src, fuzzref.Opts{}); want != plain {
			t.Fatalf("reference copy disagrees with src dump:\nref %s\nsrc %s", want, plain)
		}
	}
	if err := fastcopier.Copy(dst, src, fzOptions(preserve)...); err != nil {
		t.Fatalf("%T mode %d: %v", src, mode, err)
	}
	if got := fuzzref.Dump(src, opts); got != before {
		t.Fatalf("%T mode %d: src changed by Copy\nbefore %s\nafter  %s\ninput %v", src, mode, before, got, data)
	}
	if mode != modeSelf {
		assertDst(t, data, mode, preserve, src, dst, want, before)
	}
	return w.g.st
}

func assertDst[T any](t *testing.T, data []byte, mode fzMode, preserve bool, src, dst *T, want, before string) {
	t.Helper()
	if !preserve {
		if got := fuzzref.Dump(dst, fuzzref.Opts{}); got != want {
			t.Fatalf("%T mode %d: dst != reference\nwant %s\ngot  %s\ninput %v", src, mode, want, got, data)
		}
	} else {
		g := fuzzref.Opts{Graph: true}
		if a, b := fuzzref.Dump(src, g), fuzzref.Dump(dst, g); a != b {
			t.Fatalf("%T mode %d: pointer graph differs\nsrc %s\ndst %s\ninput %v", src, mode, a, b, data)
		}
		if a, b := fuzzref.Dump(src, fuzzref.Opts{}), fuzzref.Dump(dst, fuzzref.Opts{}); a != b {
			t.Fatalf("%T mode %d: values differ\nsrc %s\ndst %s\ninput %v", src, mode, a, b, data)
		}
	}
	sp := fuzzref.Pointers(src)
	for p := range fuzzref.Pointers(dst) {
		if _, ok := sp[p]; ok {
			t.Fatalf("%T mode %d: dst points into src (%#x)\ninput %v", src, mode, p, data)
		}
	}
	fuzzref.Scribble(dst)
	if got := fuzzref.Dump(src, fuzzref.Opts{Cap: true, Graph: preserve}); got != before {
		t.Fatalf("%T mode %d: mutating dst changed src\nbefore %s\nafter  %s\ninput %v", src, mode, before, got, data)
	}
}

func checkClone[T any](t *testing.T, f fzFam[T], data []byte, preserve bool) {
	t.Helper()
	src, _, _ := f.build(data, modeFresh, preserve)
	f.clearSelf(src) // Clone takes src by value, so a pointer to the original root is not the root
	opts := fuzzref.Opts{Cap: true, Graph: preserve}
	before := fuzzref.Dump(src, opts)
	c, err := fastcopier.Clone(*src, fzOptions(preserve)...)
	if err != nil {
		t.Fatal(err)
	}
	if preserve {
		g := fuzzref.Opts{Graph: true}
		if a, b := fuzzref.Dump(src, g), fuzzref.Dump(&c, g); a != b {
			t.Fatalf("%T Clone graph differs\nsrc %s\ndst %s\ninput %v", src, a, b, data)
		}
	} else {
		ref := fuzzref.Ref(*src).(T)
		if want, got := fuzzref.Dump(&ref, fuzzref.Opts{}), fuzzref.Dump(&c, fuzzref.Opts{}); got != want {
			t.Fatalf("%T Clone != reference\nwant %s\ngot  %s\ninput %v", src, want, got, data)
		}
	}
	fuzzref.Scribble(&c)
	if got := fuzzref.Dump(src, opts); got != before {
		t.Fatalf("%T mutating Clone changed src\ninput %v", src, data)
	}
}

func checkFam[T any](t *testing.T, f fzFam[T], data []byte, st map[string]int) {
	t.Helper()
	for m := fzMode(0); m < f.modes(); m++ {
		for _, preserve := range []bool{false, true} {
			for k, v := range checkMode(t, f, data, m, preserve) {
				st[k] += v
			}
		}
	}
	checkClone(t, f, data, false)
	checkClone(t, f, data, true)
}

var famRoot = fzFam[FzRoot]{
	fill:      func(w *fzWorld, r *FzRoot, top *topPools, isSrc bool) { w.fill(r, top, isSrc) },
	setSelf:   func(r *FzRoot) { r.Self = r },
	clearSelf: func(r *FzRoot) { r.Self = nil },
	dropIface: func(r *FzRoot) { dropIfaceInts(&r.I) },
}

func dropIfaceInts(i *any) {
	if _, ok := (*i).([]int); ok {
		*i = nil
	}
}

func checkAll(t *testing.T, data []byte) map[string]int {
	t.Helper()
	st := map[string]int{}
	checkFam(t, famRoot, data, st)
	return st
}

func fzSeeds() [][]byte {
	rng := rand.New(rand.NewSource(1))
	seeds := [][]byte{{}, {0}, {1}, make([]byte, 64)}
	for range 24 {
		b := make([]byte, 40+rng.Intn(200))
		rng.Read(b)
		seeds = append(seeds, b)
	}
	return seeds
}

func FuzzDifferentialReflect(f *testing.F) {
	for _, s := range fzSeeds() {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data []byte) { checkAll(t, data) })
}

// sweep runs check over a fixed pseudo-random corpus and requires every named pattern to be generated.
func sweep(t *testing.T, seed int64, n, minLen, spread int, check func(*testing.T, []byte) map[string]int, patterns ...string) {
	t.Helper()
	rng := rand.New(rand.NewSource(seed))
	total := map[string]int{}
	for range n {
		b := make([]byte, minLen+rng.Intn(spread))
		rng.Read(b)
		for k, v := range check(t, b) {
			total[k] += v
		}
	}
	for _, k := range patterns {
		if total[k] == 0 {
			t.Errorf("pattern %q never generated", k)
		}
	}
}

// TestDifferentialSweep is the deterministic run that must hit every aliasing pattern.
func TestDifferentialSweep(t *testing.T) {
	sweep(t, 42, 1500, 30, 250, checkAll, "fresh-cap", "exact-reuse", "rows-dup", "dst-own", "dst-alias-src-arrays", "dst-shallow", "node-cycle", "self-root")
}

func TestDifferentialHidden(t *testing.T) {
	sweep(t, 7, 500, 20, 100, func(t *testing.T, b []byte) map[string]int { checkHid(t, b); return nil })
}

func FuzzDifferentialHidden(f *testing.F) {
	for _, s := range fzSeeds() {
		f.Add(s)
	}
	f.Fuzz(checkHid)
}

func buildHid(g *fzGen, top *topPools, ptrs []*FzLeaf) FzHid {
	h := FzHid{Ints: top.ints.pick(g), Inner: FzInner{A: top.ints.pick(g), B: top.ints.pick(g)}}
	h.hs, h.hn = top.ints.pick(g), g.n(9)
	if k := g.n(5); k > 0 {
		h.P, h.hp = ptrs[k-1], ptrs[(k+1)%4]
	}
	if g.n(2) == 0 {
		h.hm = map[string]int{"x": g.n(9)}
	}
	return h
}

// checkHid covers whole-struct Set: unexported fields must survive and stay shared, exported ones deep-copied.
func checkHid(t *testing.T, data []byte) {
	t.Helper()
	for mode := modeFresh; mode <= modeShallow; mode++ {
		g := &fzGen{b: data, st: map[string]int{}}
		ptrs := []*FzLeaf{{N: 1}, {N: 2}, {N: 3}, {N: 4}}
		top := newTop(1000)
		src := buildHid(g, top, ptrs)
		var dst FzHid
		switch mode {
		case modeOwn:
			dst = buildHid(g, newTop(9000), ptrs)
		case modeAlias:
			dst = buildHid(g, top, ptrs)
		case modeShallow:
			dst = src
		}
		before := fuzzref.Dump(&src, fuzzref.Opts{Cap: true})
		want := fuzzref.Dump(fuzzref.Ref(src), fuzzref.Opts{})
		exported := fuzzref.Dump(&src, fuzzref.Opts{Graph: true})
		if err := fastcopier.Copy(&dst, &src); err != nil {
			t.Fatal(err)
		}
		if got := fuzzref.Dump(&src, fuzzref.Opts{Cap: true}); got != before {
			t.Fatalf("mode %d: src changed\nbefore %s\nafter  %s\ninput %v", mode, before, got, data)
		}
		if got := fuzzref.Dump(dst, fuzzref.Opts{}); got != want {
			t.Fatalf("mode %d: dst != reference\nwant %s\ngot  %s\ninput %v", mode, want, got, data)
		}
		fuzzref.Scribble(&dst)
		// Unexported hs/hp/hm are shared with src by design, so only exported state is compared.
		if got := fuzzref.Dump(&src, fuzzref.Opts{Graph: true}); got != exported {
			t.Fatalf("mode %d: mutating dst changed src's exported state\ninput %v", mode, data)
		}
	}
}
