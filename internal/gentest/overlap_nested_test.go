//go:build !fastcopier_no_gen

package gentest_test

import (
	"reflect"
	"testing"

	fastcopier "github.com/expego/fastcopier"

	"github.com/expego/fastcopier/internal/gentest"
)

// twinOvNestEngine is not registered, so Copy on it runs the reflection engine.
type twinOvNestEngine gentest.OvNestEngine

// A nested struct value's dst slice that shares src's array must not be reused: the nested
// copier only checks its own struct, so the outer copier has to drop that slice first.
func TestGeneratedNestedSliceAliasingSrcSibling(t *testing.T) {
	t.Run("nested generated copier", func(t *testing.T) {
		run := func(cp func(d, s *gentest.OvNestOuter) error) (src, dst gentest.OvNestOuter) {
			src = gentest.OvNestOuter{F: []int{1, 2, 3}, In: gentest.OvNestInner{G: []int{7, 8, 9}}}
			dst = gentest.OvNestOuter{In: gentest.OvNestInner{G: src.F[:0:3]}}
			if err := cp(&dst, &src); err != nil {
				t.Fatal(err)
			}
			return src, dst
		}
		// A tag other than the one the copiers were generated for keeps the engine away from the
		// registered OvNestInner copier too.
		es, ed := run(func(d, s *gentest.OvNestOuter) error {
			return fastcopier.Copy(d, s, fastcopier.WithTagName("engine-only"))
		})
		for name, cp := range map[string]func(d, s *gentest.OvNestOuter) error{
			"generated": func(d, s *gentest.OvNestOuter) error { return fastcopier.Copy(d, s) },
			"direct":    gentest.CopyOvNestOuterToOvNestOuter,
		} {
			gs, gd := run(cp)
			if !reflect.DeepEqual(gs.F, []int{1, 2, 3}) {
				t.Errorf("%s: src.F = %v, want [1 2 3]", name, gs.F)
			}
			if !reflect.DeepEqual(es, gs) || !reflect.DeepEqual(ed, gd) {
				t.Errorf("%s differs from engine: src %+v vs %+v, dst %+v vs %+v", name, gs, es, gd, ed)
			}
		}
	})
	t.Run("nested engine copy", func(t *testing.T) {
		run := func(cp func(d, s *gentest.OvNestEngine) error) (src, dst gentest.OvNestEngine) {
			src = gentest.OvNestEngine{F: []int{1, 2, 3}, In: gentest.OvNestPlain{G: []int{7, 8, 9}}}
			dst = gentest.OvNestEngine{In: gentest.OvNestPlain{G: src.F[:0:3]}}
			if err := cp(&dst, &src); err != nil {
				t.Fatal(err)
			}
			return src, dst
		}
		es, ed := run(func(d, s *gentest.OvNestEngine) error {
			return fastcopier.Copy((*twinOvNestEngine)(d), (*twinOvNestEngine)(s))
		})
		gs, gd := run(func(d, s *gentest.OvNestEngine) error { return fastcopier.Copy(d, s) })
		if !reflect.DeepEqual(gs.F, []int{1, 2, 3}) {
			t.Errorf("src.F = %v, want [1 2 3]", gs.F)
		}
		if !reflect.DeepEqual(es, gs) || !reflect.DeepEqual(ed, gd) {
			t.Errorf("generated differs from engine: src %+v vs %+v, dst %+v vs %+v", gs, es, gd, ed)
		}
	})
	t.Run("context copier nested in an engine copy", func(t *testing.T) {
		type outer struct {
			E  []int
			In gentest.OvSlices
		}
		src := outer{E: []int{1, 2, 3}, In: gentest.OvSlices{G: []int{7, 8, 9}}}
		dst := outer{In: gentest.OvSlices{G: src.E[:0]}}
		if err := fastcopier.Copy(&dst, &src); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(src.E, []int{1, 2, 3}) || !reflect.DeepEqual(dst, src) {
			t.Errorf("src %+v, dst %+v", src, dst)
		}
	})
	t.Run("array field and slices of slices", func(t *testing.T) {
		mk := func() gentest.OvNestArr {
			return gentest.OvNestArr{F: []int{1, 2}, In: [2]gentest.OvNestInner{{G: []int{3, 4}}, {G: []int{5, 6}}}, R: [][]int{{7}}, S: [][]int{{8}}}
		}
		for i := range 4 {
			src, dst := mk(), mk()
			dst.In[1].G = [][]int{src.F, src.In[0].G, dst.F, dst.In[0].G}[i][:0]
			dst.S = [][][]int{src.R, dst.R}[i/2][:0]
			if err := fastcopier.Copy(&dst, &src); err != nil || !reflect.DeepEqual(src, mk()) || !reflect.DeepEqual(dst, src) {
				t.Errorf("case %d: err = %v, src %+v, dst %+v", i, err, src, dst)
			}
		}
	})
	t.Run("slices of array fields", func(t *testing.T) {
		mk := func() *gentest.OvArr {
			v := &gentest.OvArr{F: []int{1, 2}, Arr: [2]int{3, 4}}
			v.In.G, v.Plain.G, v.Matrix[1].Row = []int{5}, []int{6}, [2]int{7, 8}
			return v
		}
		for name, cp := range map[string]func(d, s *gentest.OvArr) error{
			"Copy":   func(d, s *gentest.OvArr) error { return fastcopier.Copy(d, s) },
			"direct": gentest.CopyOvArrToOvArr,
		} {
			for i := range 12 {
				src, dst := mk(), mk()
				from := []*gentest.OvArr{src, dst}[i%2]
				*[]*[]int{&dst.F, &dst.In.G, &dst.Plain.G}[i/2%3] = [][]int{from.Arr[:0], from.Matrix[1].Row[:0]}[i/6]
				if err := cp(dst, src); err != nil || !reflect.DeepEqual(src, mk()) || !reflect.DeepEqual(dst, src) {
					t.Errorf("%s, case %d: err = %v, src %+v, dst %+v", name, i, err, src, dst)
				}
			}
		}
	})
	t.Run("no overlap keeps reuse", func(t *testing.T) {
		buf := make([]int, 0, 8)
		dst := gentest.OvNestOuter{In: gentest.OvNestInner{G: buf}}
		src := gentest.OvNestOuter{F: []int{1}, In: gentest.OvNestInner{G: []int{7, 8}}}
		if err := fastcopier.Copy(&dst, &src); err != nil {
			t.Fatal(err)
		}
		if &dst.In.G[0] != &buf[:1][0] {
			t.Error("dst.In.G was reallocated although it shares no array with src")
		}
	})
}

// Only the nested slices the nested copy writes may be dropped: a slice skipped by tag keeps its value,
// both above the generator's check limit (NvOut) and when it shares an array with an outer slice (SkOut).
func TestGeneratedNestedResetSkipsTaggedOutSlices(t *testing.T) {
	t.Run("above the check limit", func(t *testing.T) {
		d := gentest.NvOut{In: gentest.NvIn{Keep: []string{"mine"}}}
		if err := fastcopier.Copy(&d, &gentest.NvOut{A: []string{"a"}}); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(d.In.Keep, []string{"mine"}) {
			t.Errorf("d.In.Keep = %v, want [mine]", d.In.Keep)
		}
	})
	t.Run("sharing an array with an outer slice", func(t *testing.T) {
		buf := []int{1, 2, 3, 4}
		d := gentest.SkOut{F: buf[:2], In: gentest.SkIn{Keep: buf[2:4]}}
		if err := fastcopier.Copy(&d, &gentest.SkOut{F: []int{8, 9}}); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(d.In.Keep, []int{3, 4}) || !reflect.DeepEqual(d.F, []int{8, 9}) {
			t.Errorf("d = %+v, want F [8 9] and In.Keep [3 4]", d)
		}
	})
}

// The nested checks have their own limit: past the outer one, a nested slice that shares no array
// with an outer slice is still reused.
func TestGeneratedNestedSliceReuseAboveOuterLimit(t *testing.T) {
	buf := make([]string, 0, 8)
	d := gentest.RuOut{In: gentest.RuIn{T: buf}}
	s := gentest.RuOut{A: []string{"a"}, B: []string{"b"}, C: []string{"c"}, D: []string{"d"}, E: []string{"e"},
		In: gentest.RuIn{T: []string{"t"}}}
	if err := fastcopier.Copy(&d, &s); err != nil {
		t.Fatal(err)
	}
	if &d.In.T[0] != &buf[:1][0] {
		t.Error("d.In.T was reallocated although it shares no array with another slice")
	}
	if allocs := testing.AllocsPerRun(100, func() { _ = fastcopier.Copy(&d, &s) }); allocs > 5 {
		t.Errorf("allocs per copy = %v, want at most 5 (one per outer slice)", allocs)
	}
}

// Struct values from another package with unexported slices compile and copy like the engine.
func TestGeneratedForeignUnexportedSlices(t *testing.T) {
	var s gentest.TwoBuf
	s.In.WriteString("in")
	s.Out.WriteString("out")
	s.X.SetInt64(7)
	var d gentest.TwoBuf
	if err := fastcopier.Copy(&d, &s); err != nil {
		t.Fatal(err)
	}
	if d.In.String() != "in" || d.Out.String() != "out" || d.X.Int64() != 7 {
		t.Errorf("got In %q Out %q X %v", d.In.String(), d.Out.String(), &d.X)
	}
}
