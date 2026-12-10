package main

import (
	"go/types"
	"testing"
)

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
