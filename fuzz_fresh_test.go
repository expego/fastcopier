package fastcopier_test

import (
	"testing"
	"time"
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
	hm map[string]int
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

var (
	famFresh = fzFam[FzFresh]{
		fill:      func(w *fzWorld, r *FzFresh, top *topPools, isSrc bool) { w.fillFresh(r, top, isSrc) },
		setSelf:   func(r *FzFresh) { r.Self = r },
		clearSelf: func(r *FzFresh) { r.Self = nil },
		dropIface: func(r *FzFresh) { dropIfaceInts(&r.I) },
		cap0:      func(w *fzWorld, r *FzFresh) { w.fillCap0(r) },
	}
	famHid = fzFam[FzFreshHid]{
		fill: func(w *fzWorld, r *FzFreshHid, top *topPools, isSrc bool) {
			w.fillFresh(&r.FzFresh, top, isSrc)
			r.hs, r.hn, r.hp = top.ints.pick(w.g), w.g.n(9), w.ptr()
			if w.g.n(2) == 0 {
				r.hm = map[string]int{"x": w.g.n(9)}
			}
		},
		setSelf:   func(r *FzFreshHid) { r.Self = &r.FzFresh },
		clearSelf: func(r *FzFreshHid) { r.Self = nil },
		dropIface: func(r *FzFreshHid) { dropIfaceInts(&r.I) },
		cap0: func(w *fzWorld, r *FzFreshHid) {
			w.fillCap0(&r.FzFresh)
			r.hs, r.hn = emptyOrNil[int](w.g), w.g.n(9)
		},
	}
)

func checkFreshAll(t *testing.T, data []byte) map[string]int {
	t.Helper()
	st := map[string]int{}
	checkFam(t, famFresh, data, st)
	checkFam(t, famHid, data, st)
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
	sweep(t, 99, 1500, 30, 250, checkFreshAll, "fresh-cap", "exact-reuse", "dst-cap0", "node-cycle", "self-root")
}

func FuzzDifferentialHidden(f *testing.F) {
	for _, s := range fzSeeds() {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data []byte) { checkFam(t, famHid, data, map[string]int{}) })
}
