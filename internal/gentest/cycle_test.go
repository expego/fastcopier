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
