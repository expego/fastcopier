//go:build !fastcopier_no_gen

package gentest_test

import (
	"errors"
	"reflect"
	"testing"

	fastcopier "github.com/expego/fastcopier"

	"github.com/expego/fastcopier/internal/gentest"
)

type twinKid struct {
	Val  int
	Kids []twinKid
}

type twinTree struct {
	Name string
	Sub  map[string]twinTree
}

func kidVals(k []gentest.CycKid) []int {
	var out []int
	for i := 0; len(k) > 0 && i < 6; i++ {
		out = append(out, k[0].Val)
		k = k[0].Kids
	}
	return out
}

func twinKidVals(k []twinKid) []int {
	var out []int
	for i := 0; len(k) > 0 && i < 6; i++ {
		out = append(out, k[0].Val)
		k = k[0].Kids
	}
	return out
}

func TestGeneratedSliceCycleMatchesEngine(t *testing.T) {
	g := gentest.CycKid{Val: 1, Kids: []gentest.CycKid{{Val: 2}}}
	g.Kids[0].Kids = g.Kids
	tw := twinKid{Val: 1, Kids: []twinKid{{Val: 2}}}
	tw.Kids[0].Kids = tw.Kids

	var gd gentest.CycKid
	var td twinKid
	if err := fastcopier.Copy(&td, &tw); !errors.Is(err, fastcopier.ErrCircularReference) {
		t.Fatalf("engine: err = %v, want ErrCircularReference", err)
	}
	if err := fastcopier.Copy(&gd, &g); !errors.Is(err, fastcopier.ErrCircularReference) {
		t.Errorf("generated: err = %v, want ErrCircularReference", err)
	}
	if err := gentest.CopyCycKidToCycKid(&gd, &g); !errors.Is(err, fastcopier.ErrCircularReference) {
		t.Errorf("direct: err = %v, want ErrCircularReference", err)
	}

	skip := fastcopier.WithCircularReferencePolicy(fastcopier.CircularRefSkip)
	gd, td = gentest.CycKid{}, twinKid{}
	if err := fastcopier.Copy(&td, &tw, skip); err != nil {
		t.Fatal(err)
	}
	if err := fastcopier.Copy(&gd, &g, skip); err != nil {
		t.Fatal(err)
	}
	if got, want := kidVals(gd.Kids), twinKidVals(td.Kids); !reflect.DeepEqual(got, want) {
		t.Errorf("skip: generated %v, engine %v", got, want)
	}
}

func TestGeneratedMapCycleMatchesEngine(t *testing.T) {
	g := gentest.CycTree{Name: "r", Sub: map[string]gentest.CycTree{"a": {Name: "a"}}}
	a := g.Sub["a"]
	a.Sub = g.Sub
	g.Sub["a"] = a
	tw := twinTree{Name: "r", Sub: map[string]twinTree{"a": {Name: "a"}}}
	ta := tw.Sub["a"]
	ta.Sub = tw.Sub
	tw.Sub["a"] = ta

	var gd gentest.CycTree
	var td twinTree
	if err := fastcopier.Copy(&td, &tw); !errors.Is(err, fastcopier.ErrCircularReference) {
		t.Fatalf("engine: err = %v, want ErrCircularReference", err)
	}
	if err := fastcopier.Copy(&gd, &g); !errors.Is(err, fastcopier.ErrCircularReference) {
		t.Errorf("generated: err = %v, want ErrCircularReference", err)
	}

	skip := fastcopier.WithCircularReferencePolicy(fastcopier.CircularRefSkip)
	gd, td = gentest.CycTree{}, twinTree{}
	if err := fastcopier.Copy(&td, &tw, skip); err != nil {
		t.Fatal(err)
	}
	if err := fastcopier.Copy(&gd, &g, skip); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(shape(gd), twinShape(td)) {
		t.Errorf("skip: generated %v, engine %v", shape(gd), twinShape(td))
	}
}

func shape(t gentest.CycTree) []string {
	out := []string{t.Name}
	if s, ok := t.Sub["a"]; ok {
		out = append(out, s.Name)
		if s.Sub == nil {
			out = append(out, "nil")
		}
	}
	return out
}

func twinShape(t twinTree) []string {
	out := []string{t.Name}
	if s, ok := t.Sub["a"]; ok {
		out = append(out, s.Name)
		if s.Sub == nil {
			out = append(out, "nil")
		}
	}
	return out
}

func TestGeneratedAggAcyclic(t *testing.T) {
	g := gentest.CycKid{Val: 1, Kids: []gentest.CycKid{{Val: 2, Kids: []gentest.CycKid{{Val: 3}}}}}
	var d gentest.CycKid
	if err := fastcopier.Copy(&d, &g); err != nil || !reflect.DeepEqual(d, g) {
		t.Errorf("kid: %v %+v", err, d)
	}
	tr := gentest.CycTree{Name: "r", Sub: map[string]gentest.CycTree{"a": {Name: "a", Sub: map[string]gentest.CycTree{"b": {Name: "b"}}}}}
	var dt gentest.CycTree
	if err := fastcopier.Copy(&dt, &tr); err != nil || !reflect.DeepEqual(dt, tr) {
		t.Errorf("tree: %v %+v", err, dt)
	}
}
