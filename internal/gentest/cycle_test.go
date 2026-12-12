//go:build !fastcopier_no_gen

package gentest_test

import (
	"errors"
	"reflect"
	"testing"

	fastcopier "github.com/expego/fastcopier"

	"github.com/expego/fastcopier/internal/gentest"
)

func TestGeneratedCyclesMatchEngine(t *testing.T) {
	n1, n2 := &gentest.CycNode{Val: 1}, &gentest.CycNode{Val: 2}
	n1.Next, n2.Next = n2, n1
	kid := gentest.CycKid{Val: 1, Kids: []gentest.CycKid{{Val: 2}}}
	kid.Kids[0].Kids = kid.Kids
	tree := gentest.CycTree{Name: "r", Sub: map[string]gentest.CycTree{"a": {Name: "a"}}}
	a := tree.Sub["a"]
	a.Sub = tree.Sub
	tree.Sub["a"] = a
	holder := gentest.CycHolder{Nodes: map[string]*gentest.CycNode{"a": n1}}

	cycCase(t, "CycNode", n1, nil)
	cycCase(t, "CycHolder", &holder, nil)
	cycCase(t, "CycKid", &kid, nil)
	cycCase(t, "CycTree", &tree, nil)

	// cycCase only compares routes, so pin the default outcome and the direct call here.
	for name, err := range map[string]error{
		"node":      fastcopier.Copy(&gentest.CycNode{}, n1),
		"kid":       fastcopier.Copy(&gentest.CycKid{}, &kid),
		"tree":      fastcopier.Copy(&gentest.CycTree{}, &tree),
		"direct":    gentest.CopyCycNodeToCycNode(&gentest.CycNode{}, n1),
		"directKid": gentest.CopyCycKidToCycKid(&gentest.CycKid{}, &kid),
	} {
		if !errors.Is(err, fastcopier.ErrCircularReference) {
			t.Errorf("%s: err = %v, want ErrCircularReference", name, err)
		}
	}
}

func TestGeneratedAcyclic(t *testing.T) {
	node := &gentest.CycNode{Val: 1, Next: &gentest.CycNode{Val: 2}}
	kid := gentest.CycKid{Val: 1, Kids: []gentest.CycKid{{Val: 2, Kids: []gentest.CycKid{{Val: 3}}}}}
	tree := gentest.CycTree{Name: "r", Sub: map[string]gentest.CycTree{"a": {Name: "a", Sub: map[string]gentest.CycTree{"b": {Name: "b"}}}}}

	var dn, dn2 gentest.CycNode
	var dk gentest.CycKid
	var dt gentest.CycTree
	for _, err := range []error{
		fastcopier.Copy(&dn, node), gentest.CopyCycNodeToCycNode(&dn2, node),
		fastcopier.Copy(&dk, &kid), fastcopier.Copy(&dk, &kid), fastcopier.Copy(&dt, &tree),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if !reflect.DeepEqual(dn, *node) || !reflect.DeepEqual(dn2, *node) || !reflect.DeepEqual(dk, kid) || !reflect.DeepEqual(dt, tree) {
		t.Errorf("copies differ: %+v %+v %+v", dn, dk, dt)
	}
	if dn.Next == node.Next {
		t.Error("pointee shared with src")
	}
}

func TestGeneratedCopyOntoReachableDst(t *testing.T) {
	eng := fastcopier.WithTagName("engine")

	t.Run("chain of two", func(t *testing.T) {
		mk := func() (dst, src *gentest.CycNode) {
			y := &gentest.CycNode{Val: 2}
			x := &gentest.CycNode{Val: 1, Next: y}
			return y, x
		}
		gd, gs := mk()
		ed, es := mk()
		if err := fastcopier.Copy(gd, gs); err != nil {
			t.Fatalf("generated: %v", err)
		}
		if err := fastcopier.Copy(ed, es, eng); err != nil {
			t.Fatalf("engine: %v", err)
		}
		if ed.Val != 1 || ed.Next == nil || ed.Next == ed || ed.Next.Val != 2 || ed.Next.Next != nil {
			t.Errorf("bad engine chain copy: %+v", ed)
		}
		if !reflect.DeepEqual(gd, ed) || gd.Next == gd {
			t.Errorf("generated differs from engine: gen %+v, engine %+v", gd, ed)
		}
	})

	t.Run("chain of three", func(t *testing.T) {
		mk := func() (dst, src *gentest.CycNode) {
			z := &gentest.CycNode{Val: 3}
			y := &gentest.CycNode{Val: 2, Next: z}
			x := &gentest.CycNode{Val: 1, Next: y}
			return z, x
		}
		gd, gs := mk()
		ed, es := mk()
		if err := fastcopier.Copy(gd, gs); err != nil {
			t.Fatalf("generated: %v", err)
		}
		if err := fastcopier.Copy(ed, es, eng); err != nil {
			t.Fatalf("engine: %v", err)
		}
		if ed.Val != 1 || ed.Next == nil || ed.Next.Val != 2 || ed.Next.Next == nil || ed.Next.Next.Val != 3 || ed.Next.Next.Next != nil {
			t.Errorf("bad engine 3-chain copy: %+v", ed)
		}
		if !reflect.DeepEqual(gd, ed) {
			t.Errorf("generated differs from engine: gen %+v, engine %+v", gd, ed)
		}
	})

	t.Run("two-value cycle", func(t *testing.T) {
		a, b := &gentest.CycNode{Val: 1}, &gentest.CycNode{Val: 2}
		a.Next, b.Next = b, a
		if err := fastcopier.Copy(a, b); !errors.Is(err, fastcopier.ErrCircularReference) {
			t.Fatalf("err = %v, want ErrCircularReference", err)
		}
		if a.Val != 1 || a.Next != b {
			t.Errorf("cycle error mutated dst: %+v", a)
		}
	})

	t.Run("slice of pointers", func(t *testing.T) {
		mk := func() (dst, src *gentest.CycPtrSlice) {
			y := &gentest.CycPtrSlice{Val: 2}
			x := &gentest.CycPtrSlice{Val: 1, Kids: []*gentest.CycPtrSlice{y}}
			return y, x
		}
		gd, gs := mk()
		ed, es := mk()
		if err := fastcopier.Copy(gd, gs); err != nil {
			t.Fatalf("generated: %v", err)
		}
		if err := fastcopier.Copy(ed, es, eng); err != nil {
			t.Fatalf("engine: %v", err)
		}
		if !reflect.DeepEqual(gd, ed) || gd.Kids[0] == gd {
			t.Errorf("generated differs from engine: gen %+v, engine %+v", gd, ed)
		}

		a, b := &gentest.CycPtrSlice{Val: 1}, &gentest.CycPtrSlice{Val: 2}
		a.Kids = []*gentest.CycPtrSlice{b}
		b.Kids = []*gentest.CycPtrSlice{{Val: 3}, a}
		if err := fastcopier.Copy(a, b); !errors.Is(err, fastcopier.ErrCircularReference) {
			t.Errorf("cycle: err = %v, want ErrCircularReference", err)
		}
		if a.Val != 1 || len(a.Kids) != 1 || a.Kids[0] != b {
			t.Errorf("cycle mutated a: %+v", a)
		}
	})

	t.Run("map of pointers", func(t *testing.T) {
		mk := func() (dst, src *gentest.CycPtrMap) {
			y := &gentest.CycPtrMap{Val: 2}
			x := &gentest.CycPtrMap{Val: 1, Kids: map[string]*gentest.CycPtrMap{"a": {Val: 3}, "y": y}}
			return y, x
		}
		gd, gs := mk()
		ed, es := mk()
		if err := fastcopier.Copy(gd, gs); err != nil {
			t.Fatalf("generated: %v", err)
		}
		if err := fastcopier.Copy(ed, es, eng); err != nil {
			t.Fatalf("engine: %v", err)
		}
		if !reflect.DeepEqual(gd, ed) || gd.Kids["y"] == gd {
			t.Errorf("generated differs from engine: gen %+v, engine %+v", gd, ed)
		}

		a, b := &gentest.CycPtrMap{Val: 1}, &gentest.CycPtrMap{Val: 2}
		a.Kids = map[string]*gentest.CycPtrMap{"b": b}
		b.Kids = map[string]*gentest.CycPtrMap{"a": a}
		if err := fastcopier.Copy(a, b); !errors.Is(err, fastcopier.ErrCircularReference) {
			t.Errorf("cycle: err = %v, want ErrCircularReference", err)
		}
		if a.Val != 1 || a.Kids["b"] != b {
			t.Errorf("cycle mutated a: %+v", a)
		}
	})

	t.Run("slice of structs", func(t *testing.T) {
		gx := &gentest.CycKid{Val: 1, Kids: []gentest.CycKid{{Val: 2}}}
		ex := &gentest.CycKid{Val: 1, Kids: []gentest.CycKid{{Val: 2}}}
		if err := fastcopier.Copy(&gx.Kids[0], gx); err != nil {
			t.Fatalf("generated: %v", err)
		}
		if err := fastcopier.Copy(&ex.Kids[0], ex, eng); err != nil {
			t.Fatalf("engine: %v", err)
		}
		if !reflect.DeepEqual(gx.Kids[0], ex.Kids[0]) {
			t.Errorf("generated differs from engine: gen %+v, engine %+v", gx.Kids[0], ex.Kids[0])
		}
	})

	t.Run("embedded dst nested slice aliasing sibling", func(t *testing.T) {
		mk := func() *gentest.PFull {
			s := []int{1, 2, 3}
			x := &gentest.PFull{X: 7}
			x.PBase.F, x.PBase.N.Scores = s, s
			return x
		}
		gx, ex := mk(), mk()
		if err := fastcopier.Copy(&gx.PBase, gx); err != nil {
			t.Fatalf("generated PFull->PBase: %v", err)
		}
		if err := fastcopier.Copy(&ex.PBase, ex, eng); err != nil {
			t.Fatalf("engine PFull->PBase: %v", err)
		}
		if !reflect.DeepEqual(gx, ex) {
			t.Errorf("PFull->PBase differs from engine:\ngen    %+v\nengine %+v", gx, ex)
		}

		gx2, ex2 := mk(), mk()
		if err := fastcopier.Copy(gx2, &gx2.PBase); err != nil {
			t.Fatalf("generated PBase->PFull: %v", err)
		}
		if err := fastcopier.Copy(ex2, &ex2.PBase, eng); err != nil {
			t.Fatalf("engine PBase->PFull: %v", err)
		}
		if !reflect.DeepEqual(gx2, ex2) {
			t.Errorf("PBase->PFull differs from engine:\ngen    %+v\nengine %+v", gx2, ex2)
		}
	})

	t.Run("direct field pointer reachability", func(t *testing.T) {
		t.Run("pointer to field", func(t *testing.T) {
			mk := func() (dst, src *gentest.ReachHolder) {
				y := &gentest.ReachHolder{F: &gentest.ReachNode{Val: 42}}
				x := &gentest.ReachHolder{F: &gentest.ReachNode{Val: 1, P: &y.F}}
				return y, x
			}
			gd, gs := mk()
			ed, es := mk()
			if err := fastcopier.Copy(gd, gs); err != nil {
				t.Fatalf("generated: %v", err)
			}
			if err := fastcopier.Copy(ed, es, eng); err != nil {
				t.Fatalf("engine: %v", err)
			}
			if !reflect.DeepEqual(gd, ed) {
				t.Errorf("generated differs from engine: gen %+v (*P=%+v), engine %+v (*P=%+v)", gd.F, *gd.F.P, ed.F, *ed.F.P)
			}
		})

		t.Run("self map field", func(t *testing.T) {
			mk := func() (dst, src *gentest.ReachMapHolder) {
				y := &gentest.ReachMapHolder{M: gentest.SelfMap{"old": nil}}
				x := &gentest.ReachMapHolder{M: gentest.SelfMap{"k": &y.M}}
				return y, x
			}
			gd, gs := mk()
			ed, es := mk()
			if err := fastcopier.Copy(gd, gs); err != nil {
				t.Fatalf("generated: %v", err)
			}
			if err := fastcopier.Copy(ed, es, eng); err != nil {
				t.Fatalf("engine: %v", err)
			}
			if !reflect.DeepEqual(gd, ed) {
				t.Errorf("generated differs from engine: gen %+v (*k=%+v), engine %+v (*k=%+v)", gd.M, *gd.M["k"], ed.M, *ed.M["k"])
			}
		})

		t.Run("self slice field", func(t *testing.T) {
			mk := func() (dst, src *gentest.ReachSliceHolder) {
				y := &gentest.ReachSliceHolder{S: gentest.SelfSlice{{Val: 42}}}
				x := &gentest.ReachSliceHolder{S: gentest.SelfSlice{{Val: 1, P: &y.S}, {Val: 2}}}
				return y, x
			}
			gd, gs := mk()
			ed, es := mk()
			if err := fastcopier.Copy(gd, gs); err != nil {
				t.Fatalf("generated: %v", err)
			}
			if err := fastcopier.Copy(ed, es, eng); err != nil {
				t.Fatalf("engine: %v", err)
			}
			if !reflect.DeepEqual(gd, ed) {
				t.Errorf("generated differs from engine: gen %+v (*P=%+v), engine %+v (*P=%+v)", gd.S, *gd.S[0].P, ed.S, *ed.S[0].P)
			}
		})
	})
}

func BenchmarkGeneratedReachable_CycNode(b *testing.B) {
	src := &gentest.CycNode{Val: 1, Next: &gentest.CycNode{Val: 2, Next: &gentest.CycNode{Val: 3}}}
	var dst gentest.CycNode
	b.ReportAllocs()
	for b.Loop() {
		if err := gentest.CopyCycNodeToCycNode(&dst, src); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGeneratedReachable_CycKid(b *testing.B) {
	src := &gentest.CycKid{Val: 1, Kids: []gentest.CycKid{{Val: 2}, {Val: 3}}}
	var dst gentest.CycKid
	b.ReportAllocs()
	for b.Loop() {
		if err := gentest.CopyCycKidToCycKid(&dst, src); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGeneratedReachable_PFullToPBase(b *testing.B) {
	src := &gentest.PFull{
		PBase: gentest.PBase{
			F: []int{1, 2, 3},
			M: map[string]int{"a": 1, "b": 2},
			N: gentest.Nested{ID: 1, Scores: []int{4, 5, 6}},
		},
		X: 9,
	}
	var dst gentest.PBase
	b.ReportAllocs()
	for b.Loop() {
		if err := gentest.CopyPFullToPBase(&dst, src); err != nil {
			b.Fatal(err)
		}
	}
}
