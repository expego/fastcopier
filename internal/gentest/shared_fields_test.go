//go:build !fastcopier_no_gen

package gentest_test

import (
	"reflect"
	"testing"

	fastcopier "github.com/expego/fastcopier"

	"github.com/expego/fastcopier/internal/gentest"
)

// Issue #6: a cross-type copier must not clear a slice or map that dst and src share.
func TestGeneratedCrossTypeSharedFields(t *testing.T) {
	cases := map[string]func(x *gentest.PDeep) error{
		"PFull to its PBase": func(x *gentest.PDeep) error { return fastcopier.Copy(&x.PBase, &x.PFull) },
		"PBase to its PFull": func(x *gentest.PDeep) error { return fastcopier.Copy(&x.PFull, &x.PBase) },
		"nested to PBase":    func(x *gentest.PDeep) error { return fastcopier.Copy(&x.PBase, x) },
		"PBase to nested":    func(x *gentest.PDeep) error { return fastcopier.Copy(x, &x.PBase) },
	}
	want := gentest.PBase{F: []int{1}, M: map[string]int{"a": 1}}
	for name, cp := range cases {
		x := gentest.PDeep{PFull: gentest.PFull{PBase: gentest.PBase{F: []int{1}, M: map[string]int{"a": 1}}, X: 1}, Y: 2}
		if err := cp(&x); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !reflect.DeepEqual(x.PBase, want) || x.X != 1 || x.Y != 2 {
			t.Errorf("%s: got %+v, want PBase %+v, X 1, Y 2", name, x, want)
		}
	}
}

// A nested slice in place must survive when it shares its array with another field.
func TestGeneratedCrossTypeSharedNestedSlice(t *testing.T) {
	cases := map[string]func(x *gentest.PDeep) error{
		"PFull to its PBase": func(x *gentest.PDeep) error { return fastcopier.Copy(&x.PBase, &x.PFull) },
		"PBase to its PFull": func(x *gentest.PDeep) error { return fastcopier.Copy(&x.PFull, &x.PBase) },
		"nested to PBase":    func(x *gentest.PDeep) error { return fastcopier.Copy(&x.PBase, x) },
		"PBase to nested":    func(x *gentest.PDeep) error { return fastcopier.Copy(x, &x.PBase) },
	}
	for name, cp := range cases {
		s := []int{1, 2, 3}
		x := gentest.PDeep{PFull: gentest.PFull{PBase: gentest.PBase{F: s, N: gentest.Nested{Scores: s}}}}
		if err := cp(&x); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if want := []int{1, 2, 3}; !reflect.DeepEqual(x.F, want) || !reflect.DeepEqual(x.N.Scores, want) {
			t.Errorf("%s: got F %v, N.Scores %v, want %v for both", name, x.F, x.N.Scores, want)
		}
	}
}

// Generated copiers keep skipped fields at top level, in a nested struct and in slice elements, like the engine.
func TestGeneratedKeepsSkippedFields(t *testing.T) {
	seed := func() gentest.Tagged {
		return gentest.Tagged{Skip: 77, Inner: gentest.TaggedInner{A: 1, B: 99}, Rows: []gentest.TaggedInner{{A: 1, B: 98}}}
	}
	src := gentest.Tagged{Keep: 5, Skip: 3, Inner: gentest.TaggedInner{A: 10, B: 4}, Rows: []gentest.TaggedInner{{A: 20, B: 6}}}
	gen, eng := seed(), seed()
	if err := gentest.CopyTaggedToTagged(&gen, &src); err != nil {
		t.Fatal(err)
	}
	engineCopy(t, &eng, &src)
	if gen.Skip != 77 || gen.Inner != (gentest.TaggedInner{A: 10, B: 99}) || !reflect.DeepEqual(gen, eng) {
		t.Errorf("generated %+v, engine %+v; want Skip 77, Inner {10 99}", gen, eng)
	}
	sk := gentest.SkOut{In: gentest.SkIn{Keep: []int{7}}}
	if err := fastcopier.Copy(&sk, &gentest.SkOut{F: []int{1}, In: gentest.SkIn{G: []int{2}, Keep: []int{3}}}); err != nil ||
		!reflect.DeepEqual(sk.In.Keep, []int{7}) || !reflect.DeepEqual(sk.In.G, []int{2}) {
		t.Errorf("SkOut: got %+v, err %v; want In.Keep [7], In.G [2]", sk, err)
	}
}
