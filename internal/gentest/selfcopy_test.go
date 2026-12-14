//go:build !fastcopier_no_gen

package gentest_test

import (
	"errors"
	"reflect"
	"testing"

	fastcopier "github.com/expego/fastcopier"

	"github.com/expego/fastcopier/internal/gentest"
)

// Copy(&x, &x) through a generated same-type copier must leave x unchanged, as the engine does.
func TestGeneratedSelfCopy(t *testing.T) {
	mk := func() gentest.Complex {
		return gentest.Complex{ID: 1, Name: "c",
			Nested:   gentest.Nested{ID: 2, Tags: []string{"a"}, Scores: []int{1, 2}},
			Items:    []gentest.Simple{{Name: "s"}},
			Metadata: map[string]string{"k": "v"}}
	}
	for name, cp := range map[string]func(d, s *gentest.Complex) error{
		"generated": func(d, s *gentest.Complex) error { return fastcopier.Copy(d, s) },
		"direct":    gentest.CopyComplexToComplex,
	} {
		x := mk()
		if err := cp(&x, &x); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(x, mk()) {
			t.Errorf("%s: self-copy changed x:\n got  %+v\n want %+v", name, x, mk())
		}
	}
}

// A stack overflow is fatal for the whole test binary, so run one case with -run when debugging.
func TestGeneratedOverlappingCopy(t *testing.T) {
	full := func() *gentest.PFull {
		f := []int{1, 2}
		return &gentest.PFull{X: 1, PBase: gentest.PBase{
			F: f, M: map[string]int{"a": 1}, P: &gentest.CycNode{Val: 1},
			Ls: []gentest.OvLeaf{{V: 1, Tags: []string{"t"}}},
			Ns: map[string]*gentest.CycNode{"n": {Val: 2}},
			In: gentest.OvNestInner{G: f[:1]}, // shares F's array, so the outer copier drops it
		}}
	}
	// Every Val is 1: fields of dst itself are overwritten while src is read.
	chain := func(n int) (first *gentest.CycNode) {
		for range n {
			first = &gentest.CycNode{Val: 1, Next: first}
		}
		return first
	}
	ring := func() *gentest.CycNode {
		n := chain(2)
		n.Next.Next = n
		return n
	}
	kid := func(v int, kids ...gentest.CycKid) gentest.CycKid { return gentest.CycKid{Val: v, Kids: kids} }

	for name, tt := range map[string]struct {
		build func() (dst, src, root any)
		want  any // root after the copy
		err   error
	}{
		"embedded from parent": {func() (_, _, _ any) { x := full(); return &x.PBase, x, x }, full(), nil},
		"parent from embedded": {func() (_, _, _ any) { x := full(); return x, &x.PBase, x }, full(), nil},
		"twin":                 {func() (_, _, _ any) { x := full(); return (*gentest.PTwin)(&x.PBase), &x.PBase, x }, full(), nil},
		"next from node":       {func() (_, _, _ any) { n := chain(2); return n.Next, n, n }, chain(3), nil},
		"node from next":       {func() (_, _, _ any) { n := chain(3); return n, n.Next, n }, chain(2), nil},
		"ring next from node":  {func() (_, _, _ any) { n := ring(); return n.Next, n, n.Next }, chain(3), fastcopier.ErrCircularReference},
		"ring node from next":  {func() (_, _, _ any) { n := ring(); return n, n.Next, n }, chain(3), fastcopier.ErrCircularReference},
		"element from parent": {func() (_, _, _ any) { k := kid(1, kid(1), kid(2)); return &k.Kids[0], &k, k },
			kid(1, kid(1, kid(1), kid(2)), kid(2)), nil},
		"parent from element": {func() (_, _, _ any) { k := kid(1, kid(1, kid(2), kid(3)), kid(4)); return &k, &k.Kids[0], &k },
			&gentest.CycKid{Val: 1, Kids: []gentest.CycKid{kid(2), kid(3)}}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			dst, src, _ := tt.build()
			if err := fastcopier.Copy(dst, src); !errors.Is(err, tt.err) {
				t.Fatalf("err = %v, want %v", err, tt.err)
			}
			dst, src, root := tt.build()
			if err := fastcopier.Copy(dst, src, fastcopier.WithCircularReferencePolicy(fastcopier.CircularRefSkip)); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(root, tt.want) {
				t.Errorf("got  %+v\nwant %+v", root, tt.want)
			}
		})
	}
}
