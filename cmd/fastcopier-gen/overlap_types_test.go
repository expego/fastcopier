package main

import (
	"go/types"
	"strings"
	"testing"
)

func TestGenerate_MixedTypeOverlapUsesMixedHelper(t *testing.T) {
	const decls = `package mypkg
type Rec struct{ A [4]int }
type Holder struct {
	Recs []Rec
	Ints []int
}
`
	code, _ := genCross(t, decls, "Holder", "Holder")
	if !strings.Contains(string(code), "genrt.MixedSlicesOverlap(dst.Recs, src.Ints)") {
		t.Errorf("want mixed helper for Rec/int pair:\n%s", code)
	}
	assertCompiles(t, decls, code)
}

func TestCanAlias(t *testing.T) {
	i, s := types.Typ[types.Int], types.Typ[types.String]
	arr := types.NewArray(i, 4)
	rec := types.NewStruct([]*types.Var{types.NewField(0, nil, "A", arr, false)}, nil)
	flat := types.NewStruct([]*types.Var{types.NewField(0, nil, "N", i, false)}, nil)
	cases := []struct {
		name string
		a, b types.Type
		want bool
	}{
		{"identical", i, i, true},
		{"unrelated scalars", i, s, false},
		{"struct holding array of elem", rec, i, true},
		{"array of elem", arr, i, true},
		{"struct with a plain field is not sliceable as []int", flat, i, false},
		{"nested array", types.NewArray(arr, 2), i, true},
	}
	for _, c := range cases {
		if got := canAlias(c.a, c.b); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestGenerate_NewArrayWhenElementsCanHoldSrc(t *testing.T) {
	const decls = `package mypkg
type S struct{ Kids []S }
type D struct{ Own []S; Kids []D }
type P struct{ Next *Ps }
type Ps struct{ Ps []P }
`
	for pair, want := range map[[2]string]string{
		{"S", "S"}:   "to := make([]S, len(from))",
		{"S", "D"}:   "genrt.CopyInto(c, &dst.Kids, &src.Kids)", // D.Own has no src field and must stay
		{"Ps", "Ps"}: "to = to[:len(from)]",                     // only a struct pointer leads to the slice
	} {
		code, _ := genCross(t, decls, pair[0], pair[1])
		if !strings.Contains(string(code), want) {
			t.Errorf("%v: missing %q in:\n%s", pair, want, code)
		}
	}
}
