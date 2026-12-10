package fastcopier_test

import (
	"math/rand"
	"testing"
	"time"

	fastcopier "github.com/expego/fastcopier"
	"github.com/expego/fastcopier/internal/fuzzref"
)

// FzFresh has no array of slices and no tags, so structPlan.freshOK holds at the root.
type FzFresh struct {
	ID     int
	T      time.Time
	Leaf   FzLeaf
	P      *FzLeaf
	Node   *FzNode
	Self   *FzFresh
	Ints   []int
	Strs   []string
	Leaves []FzLeaf
	Inners []FzInner
	Rows   [][]int
	PS     []*FzLeaf
	Arr    [3]int
	Inner  FzInner
	M      map[string]*FzLeaf
	MS     map[string][]int
	MI     map[string]int
	I      any
	FzEmb
}

// FzFreshHid adds unexported fields, which takes the assignWhole path.
type FzFreshHid struct {
	FzFresh
	hs []int
	hp *FzLeaf
	hn int
}

// fzModeCap0 is a dst with scalars, pointers and maps set but every slice at cap 0.
const fzModeCap0 fzMode = numModes

func (w *fzWorld) fillFresh(r *FzFresh, top *topPools, isSrc bool) {
	g := w.g
	r.ID = g.n(50)
	if g.n(2) == 0 {
		r.T = time.Unix(int64(g.n(1000)), 0).UTC()
	}
	r.Leaf = FzLeaf{g.n(9), "leaf"}
	r.P = w.ptr()
	if k := g.n(4); k > 0 {
		r.Node = w.nodes[k-1]
	}
	r.Ints, r.Strs = top.ints.pick(g), top.strs.pick(g)
	r.Leaves, r.Inners = top.leaves.pick(g), top.inners.pick(g)
	r.Inner = w.inner(top)
	r.EA, r.EP = top.ints.pick(g), w.ptr()
	r.Arr = [3]int{g.n(9), g.n(9), g.n(9)}
	if k := g.n(4); k > 0 {
		r.Rows = make([][]int, k-1, k-1+g.n(3))
		for i := range r.Rows {
			r.Rows[i] = w.nestedInts(isSrc)
		}
	}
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

// emptyOrNil yields a slice of cap 0, the only kind a dynamic-fresh dst may hold.
func emptyOrNil[T any](g *fzGen) []T {
	if g.n(2) == 0 {
		return nil
	}
	return []T{}
}

func (w *fzWorld) fillCap0(r *FzFresh) {
	g := w.g
	r.ID, r.Leaf = 900+g.n(9), FzLeaf{g.n(9), "dst"}
	r.P, r.EP = &FzLeaf{N: 800}, &FzLeaf{N: 801}
	r.Node = &FzNode{V: 77}
	r.Arr = [3]int{g.n(9), 1, 2}
	r.Ints, r.EA, r.Strs = emptyOrNil[int](g), emptyOrNil[int](g), emptyOrNil[string](g)
	r.Leaves, r.Inners = emptyOrNil[FzLeaf](g), emptyOrNil[FzInner](g)
	r.Rows, r.PS = emptyOrNil[[]int](g), emptyOrNil[*FzLeaf](g)
	r.Inner = FzInner{A: emptyOrNil[int](g), B: emptyOrNil[int](g), L: FzLeaf{N: 5}}
	r.M = map[string]*FzLeaf{"stale": {N: 1}}
	r.MS = map[string][]int{"stale": {1}}
	r.MI = map[string]int{"stale": 1}
	r.I = g.n(9)
}

// fzFam abstracts over FzFresh and FzFreshHid.
type fzFam[T any] struct {
	root func(r *T) *FzFresh
	hid  func(w *fzWorld, r *T, top *topPools, dstCap0 bool)
}

var (
	famFresh = fzFam[FzFresh]{root: func(r *FzFresh) *FzFresh { return r }}
	famHid   = fzFam[FzFreshHid]{
		root: func(r *FzFreshHid) *FzFresh { return &r.FzFresh },
		hid: func(w *fzWorld, r *FzFreshHid, top *topPools, dstCap0 bool) {
			if dstCap0 {
				r.hs, r.hn = emptyOrNil[int](w.g), w.g.n(9)
				return
			}
			r.hs, r.hn = top.ints.pick(w.g), w.g.n(9)
			r.hp = w.ptr()
		},
	}
)

func (f fzFam[T]) fill(w *fzWorld, r *T, top *topPools, isSrc bool) {
	w.fillFresh(f.root(r), top, isSrc)
	if f.hid != nil {
		f.hid(w, r, top, false)
	}
}

func (f fzFam[T]) build(data []byte, mode fzMode, preserve bool) (*T, *T, *fzWorld) {
	w := newWorld(data, preserve)
	src, top := new(T), newTop(1000)
	f.fill(w, src, top, true)
	if preserve && w.g.n(3) == 0 {
		f.root(src).Self = f.root(src)
		w.g.hit("self-root")
	}
	switch mode {
	case modeOwn:
		dst := new(T)
		f.fill(w, dst, newTop(9000), false)
		return src, dst, w
	case modeAlias:
		dst := new(T)
		f.fill(w, dst, top, false)
		return src, dst, w
	case modeShallow:
		cp := *src
		return src, &cp, w
	case modeSelf:
		if r := f.root(src); r.I != nil {
			if _, ok := r.I.([]int); ok {
				r.I = nil // self-copy replaces an interface slice with an equal one without spare capacity
			}
		}
		return src, src, w
	case fzModeCap0:
		dst := new(T)
		w.fillCap0(f.root(dst))
		if f.hid != nil {
			f.hid(w, dst, nil, true)
		}
		w.g.hit("dst-cap0")
		return src, dst, w
	}
	return src, new(T), w
}

func checkFreshMode[T any](t *testing.T, f fzFam[T], data []byte, mode fzMode, preserve bool) map[string]int {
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
		assertFreshDst(t, data, mode, preserve, src, dst, want, before)
	}
	return w.g.st
}

func assertFreshDst[T any](t *testing.T, data []byte, mode fzMode, preserve bool, src, dst *T, want, before string) {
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

func checkFreshClone[T any](t *testing.T, f fzFam[T], data []byte, preserve bool) {
	t.Helper()
	src, _, _ := f.build(data, modeFresh, preserve)
	f.root(src).Self = nil // Clone takes src by value, so a pointer to the original root is not the root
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

func checkFreshFam[T any](t *testing.T, f fzFam[T], data []byte, st map[string]int) {
	t.Helper()
	for m := fzMode(0); m <= fzModeCap0; m++ {
		for _, preserve := range []bool{false, true} {
			for k, v := range checkFreshMode(t, f, data, m, preserve) {
				st[k] += v
			}
		}
	}
	checkFreshClone(t, f, data, false)
	checkFreshClone(t, f, data, true)
}

func checkFreshAll(t *testing.T, data []byte) map[string]int {
	t.Helper()
	st := map[string]int{}
	checkFreshFam(t, famFresh, data, st)
	checkFreshFam(t, famHid, data, st)
	return st
}

func FuzzDifferentialFreshRoot(f *testing.F) {
	for _, s := range fzSeeds() {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data []byte) { checkFreshAll(t, data) })
}

// TestDifferentialFreshRootSweep makes plain go test exercise the freshOK root deterministically.
func TestDifferentialFreshRootSweep(t *testing.T) {
	rng := rand.New(rand.NewSource(99))
	total := map[string]int{}
	for range 1500 {
		b := make([]byte, 30+rng.Intn(250))
		rng.Read(b)
		for k, v := range checkFreshAll(t, b) {
			total[k] += v
		}
	}
	for _, k := range []string{"fresh-cap", "exact-reuse", "dst-cap0", "node-cycle", "self-root"} {
		if total[k] == 0 {
			t.Errorf("pattern %q never generated", k)
		}
	}
}
