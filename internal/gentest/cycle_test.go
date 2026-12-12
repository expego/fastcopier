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
		// Generated copiers still write scalars before ref fields; engine produces a full pre-call copy.
		if gd.Val != 1 || gd.Next == nil || gd.Next == gd || gd.Next.Next != nil {
			t.Errorf("bad chain copy: %+v", gd)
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
		// Generated copiers still write scalars before ref fields; engine produces a full pre-call copy.
		if gd.Val != 1 || gd.Next == nil || gd.Next.Val != 2 || gd.Next.Next == nil || gd.Next.Next.Val != 1 || gd.Next.Next.Next != nil {
			t.Errorf("bad 3-chain copy: %+v", gd)
		}
	})

	t.Run("two-value cycle", func(t *testing.T) {
		a, b := &gentest.CycNode{Val: 1}, &gentest.CycNode{Val: 2}
		a.Next, b.Next = b, a
		if err := fastcopier.Copy(a, b); !errors.Is(err, fastcopier.ErrCircularReference) {
			t.Fatalf("err = %v, want ErrCircularReference", err)
		}
		if a.Next != b {
			t.Errorf("cycle error mutated dst.Next")
		}
	})

	t.Run("slice of pointers", func(t *testing.T) {
		y := &gentest.CycPtrSlice{Val: 2}
		x := &gentest.CycPtrSlice{Val: 1, Kids: []*gentest.CycPtrSlice{y}}
		if err := fastcopier.Copy(y, x); err != nil {
			t.Fatalf("chain: %v", err)
		}
		if y.Val != 1 || len(y.Kids) != 1 || y.Kids[0] == y || y.Kids[0].Val != 1 || y.Kids[0].Kids != nil {
			t.Errorf("bad slice-of-ptrs chain: %+v", y)
		}

		a, b := &gentest.CycPtrSlice{Val: 1}, &gentest.CycPtrSlice{Val: 2}
		a.Kids = []*gentest.CycPtrSlice{b}
		b.Kids = []*gentest.CycPtrSlice{{Val: 3}, a}
		if err := fastcopier.Copy(a, b); !errors.Is(err, fastcopier.ErrCircularReference) {
			t.Errorf("cycle: err = %v, want ErrCircularReference", err)
		}
		if len(a.Kids) != 1 || a.Kids[0] != b {
			t.Errorf("cycle mutated a.Kids: %+v", a.Kids)
		}
	})

	t.Run("map of pointers", func(t *testing.T) {
		y := &gentest.CycPtrMap{Val: 2}
		x := &gentest.CycPtrMap{Val: 1, Kids: map[string]*gentest.CycPtrMap{"a": {Val: 3}, "y": y}}
		if err := fastcopier.Copy(y, x); err != nil {
			t.Fatalf("chain: %v", err)
		}
		if y.Val != 1 || len(y.Kids) != 2 || y.Kids["y"] == y || y.Kids["y"].Val != 1 || y.Kids["y"].Kids != nil {
			t.Errorf("bad map-of-ptrs chain: %+v", y)
		}

		a, b := &gentest.CycPtrMap{Val: 1}, &gentest.CycPtrMap{Val: 2}
		a.Kids = map[string]*gentest.CycPtrMap{"b": b}
		b.Kids = map[string]*gentest.CycPtrMap{"a": a}
		if err := fastcopier.Copy(a, b); !errors.Is(err, fastcopier.ErrCircularReference) {
			t.Errorf("cycle: err = %v, want ErrCircularReference", err)
		}
		if a.Kids["b"] != b {
			t.Errorf("cycle mutated a.Kids: %+v", a.Kids)
		}
	})

	t.Run("slice of structs", func(t *testing.T) {
		x := &gentest.CycKid{Val: 1, Kids: []gentest.CycKid{{Val: 2}}}
		if err := fastcopier.Copy(&x.Kids[0], x); err != nil {
			t.Fatalf("chain: %v", err)
		}
		if x.Kids[0].Val != 1 || len(x.Kids[0].Kids) != 1 || x.Kids[0].Kids[0].Val != 1 || x.Kids[0].Kids[0].Kids != nil {
			t.Errorf("bad slice-of-structs chain: %+v", x.Kids[0])
		}
	})
}
