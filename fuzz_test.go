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
	for a := 0; a < n; a++ {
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
	for i := 0; i < 4; i++ {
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

// build returns a src and a dst prepared for mode; both come only from data, so equal inputs are reproducible.
func build(data []byte, mode fzMode, preserve bool) (*FzRoot, *FzRoot, *fzWorld) {
	w := newWorld(data, preserve)
	src := &FzRoot{}
	top := newTop(1000)
	w.fill(src, top, true)
	if preserve && w.g.n(3) == 0 {
		src.Self = src
		w.g.hit("self-root")
	}
	switch mode {
	case modeOwn:
		dst := &FzRoot{}
		w.fill(dst, newTop(9000), false)
		w.g.hit("dst-own")
		return src, dst, w
	case modeAlias:
		dst := &FzRoot{}
		w.fill(dst, top, false)
		w.g.hit("dst-alias-src-arrays")
		return src, dst, w
	case modeShallow:
		cp := *src
		w.g.hit("dst-shallow")
		return src, &cp, w
	case modeSelf:
		if _, ok := src.I.([]int); ok {
			src.I = nil // a self-copied interface slice is replaced by an equal one without the spare capacity
		}
		return src, src, w
	}
	return src, &FzRoot{}, w
}

func fzOptions(preserve bool) []fastcopier.Option {
	if preserve {
		return []fastcopier.Option{fastcopier.WithPreserveSharing(true)}
	}
	return nil
}

func checkRoot(t *testing.T, data []byte, mode fzMode, preserve bool) map[string]int {
	t.Helper()
	src, dst, w := build(data, mode, preserve)
	before := fuzzref.Dump(src, fuzzref.Opts{Cap: true, Graph: preserve})
	plain := fuzzref.Dump(src, fuzzref.Opts{})
	var want string
	if !preserve {
		ref := fuzzref.Ref(*src).(FzRoot)
		want = fuzzref.Dump(&ref, fuzzref.Opts{})
		if want != plain {
			t.Fatalf("reference copy disagrees with src dump:\nref %s\nsrc %s", want, plain)
		}
	}
	if err := fastcopier.Copy(dst, src, fzOptions(preserve)...); err != nil {
		t.Fatalf("mode %d: %v", mode, err)
	}
	if got := fuzzref.Dump(src, fuzzref.Opts{Cap: true, Graph: preserve}); got != before {
		t.Fatalf("mode %d: src changed by Copy\nbefore %s\nafter  %s\ninput %v", mode, before, got, data)
	}
	if mode == modeSelf {
		return w.g.st
	}
	assertDst(t, data, mode, preserve, src, dst, want, before)
	return w.g.st
}

func assertDst(t *testing.T, data []byte, mode fzMode, preserve bool, src, dst *FzRoot, want, before string) {
	t.Helper()
	if !preserve {
		if got := fuzzref.Dump(dst, fuzzref.Opts{}); got != want {
			t.Fatalf("mode %d: dst != reference\nwant %s\ngot  %s\ninput %v", mode, want, got, data)
		}
	} else {
		assertPreserved(t, data, mode, src, dst)
	}
	sp := fuzzref.Pointers(src)
	for p := range fuzzref.Pointers(dst) {
		if _, ok := sp[p]; ok {
			t.Fatalf("mode %d: dst points into src (%#x)\ninput %v", mode, p, data)
		}
	}
	fuzzref.Scribble(dst)
	if got := fuzzref.Dump(src, fuzzref.Opts{Cap: true, Graph: preserve}); got != before {
		t.Fatalf("mode %d: mutating dst changed src\nbefore %s\nafter  %s\ninput %v", mode, before, got, data)
	}
}

func assertPreserved(t *testing.T, data []byte, mode fzMode, src, dst *FzRoot) {
	t.Helper()
	g := fuzzref.Opts{Graph: true}
	if a, b := fuzzref.Dump(src, g), fuzzref.Dump(dst, g); a != b {
		t.Fatalf("mode %d: pointer graph differs\nsrc %s\ndst %s\ninput %v", mode, a, b, data)
	}
	p := fuzzref.Opts{}
	if a, b := fuzzref.Dump(src, p), fuzzref.Dump(dst, p); a != b {
		t.Fatalf("mode %d: values differ\nsrc %s\ndst %s\ninput %v", mode, a, b, data)
	}
}

func checkClone(t *testing.T, data []byte) {
	t.Helper()
	src, _, _ := build(data, modeFresh, false)
	want := fuzzref.Dump(src, fuzzref.Opts{})
	before := fuzzref.Dump(src, fuzzref.Opts{Cap: true})
	c, err := fastcopier.Clone(*src)
	if err != nil {
		t.Fatal(err)
	}
	if got := fuzzref.Dump(&c, fuzzref.Opts{}); got != want {
		t.Fatalf("Clone != src\nwant %s\ngot  %s\ninput %v", want, got, data)
	}
	fuzzref.Scribble(&c)
	if got := fuzzref.Dump(src, fuzzref.Opts{Cap: true}); got != before {
		t.Fatalf("mutating Clone changed src\ninput %v", data)
	}
}

func checkAll(t *testing.T, data []byte) map[string]int {
	t.Helper()
	st := map[string]int{}
	merge := func(m map[string]int) {
		for k, v := range m {
			st[k] += v
		}
	}
	for m := fzMode(0); m < numModes; m++ {
		merge(checkRoot(t, data, m, false))
		merge(checkRoot(t, data, m, true))
	}
	checkClone(t, data)
	return st
}

func fzSeeds() [][]byte {
	rng := rand.New(rand.NewSource(1))
	seeds := [][]byte{{}, {0}, {1}, make([]byte, 64)}
	for i := 0; i < 24; i++ {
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

// TestDifferentialSweep is the deterministic run that must hit every aliasing pattern.
func TestDifferentialSweep(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	total := map[string]int{}
	for i := 0; i < 1500; i++ {
		b := make([]byte, 30+rng.Intn(250))
		rng.Read(b)
		for k, v := range checkAll(t, b) {
			total[k] += v
		}
	}
	for _, k := range []string{"fresh-cap", "exact-reuse", "rows-dup", "dst-own", "dst-alias-src-arrays", "dst-shallow", "node-cycle", "self-root"} {
		if total[k] == 0 {
			t.Errorf("pattern %q never generated", k)
		}
	}
}

func TestDifferentialHidden(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	for i := 0; i < 500; i++ {
		b := make([]byte, 20+rng.Intn(100))
		rng.Read(b)
		checkHid(t, b)
	}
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
