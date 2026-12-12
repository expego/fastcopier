package gentest_test

import (
	"fmt"
	"testing"

	fastcopier "github.com/expego/fastcopier"
	"github.com/expego/fastcopier/internal/fuzzref"
	"github.com/expego/fastcopier/internal/gentest"
)

// overlapVals builds x and a y whose fields may share x's arrays, maps and pointers.
func overlapVals(g *fzGen) (x gentest.PDeep, y gentest.PBase) {
	x.X, x.Y = g.n(9), g.n(9)
	x.F = slice(g, func(i int) int { return i })
	x.L = slice(g, func(i int) gentest.OvLeaf { return gentest.OvLeaf{V: i, Tags: []string{fmt.Sprint(i)}} })
	if g.n(2) == 1 {
		x.M = map[string]int{"a": g.n(9)}
	}
	if g.n(2) == 1 {
		n := &gentest.CycNode{Val: g.n(9)}
		switch g.n(3) {
		case 1:
			n.Next = n
		case 2:
			n.Next = &gentest.CycNode{Val: g.n(9), Next: n}
		}
		x.P = n
	}
	x.N = nested(g)
	if g.n(2) == 1 && len(x.F) > 0 {
		x.N.Scores = x.F
		if g.n(2) == 1 && cap(x.F) > 1 {
			x.N.Scores = x.F[1:]
		}
	}
	if g.n(2) == 1 {
		x.A = x.F
	}
	y = x.PBase
	if g.n(2) == 1 && cap(x.F) > 1 {
		y.F = x.F[1:1]
	}
	if g.n(2) == 1 {
		y.L, y.M, y.P = nil, nil, nil
	}
	return x, y
}

// The generated cross-type copiers must give the engine's result when dst and src share memory.
func FuzzOverlapGeneratedVsEngine(f *testing.F) {
	for _, s := range fzSeeds() {
		f.Add(s)
	}
	ops := []struct {
		name string
		run  func(x *gentest.PDeep, y *gentest.PBase, o ...fastcopier.Option) error
	}{
		{"PFull to its PBase", func(x *gentest.PDeep, _ *gentest.PBase, o ...fastcopier.Option) error {
			return fastcopier.Copy(&x.PBase, &x.PFull, o...)
		}},
		{"PBase to its PFull", func(x *gentest.PDeep, _ *gentest.PBase, o ...fastcopier.Option) error {
			return fastcopier.Copy(&x.PFull, &x.PBase, o...)
		}},
		{"PDeep to its PBase", func(x *gentest.PDeep, _ *gentest.PBase, o ...fastcopier.Option) error {
			return fastcopier.Copy(&x.PBase, x, o...)
		}},
		{"PBase to its PDeep", func(x *gentest.PDeep, _ *gentest.PBase, o ...fastcopier.Option) error {
			return fastcopier.Copy(x, &x.PBase, o...)
		}},
		{"PFull to a PBase sharing its arrays", func(x *gentest.PDeep, y *gentest.PBase, o ...fastcopier.Option) error {
			return fastcopier.Copy(y, &x.PFull, o...)
		}},
		{"PBase sharing arrays to PDeep", func(x *gentest.PDeep, y *gentest.PBase, o ...fastcopier.Option) error {
			return fastcopier.Copy(x, y, o...)
		}},
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		for _, op := range ops {
			var got [2]string
			// A tag the copiers were not generated for sends the second run to the engine.
			for i, opts := range [][]fastcopier.Option{nil, {fastcopier.WithTagName("fuzz")}} {
				x, y := overlapVals(&fzGen{b: data})
				err := op.run(&x, &y, opts...)
				got[i] = fmt.Sprint(err, fuzzref.Dump(&x, fuzzref.Opts{}), fuzzref.Dump(&y, fuzzref.Opts{}))
			}
			if got[0] != got[1] {
				t.Fatalf("%s: generated and engine differ\ngen    %s\nengine %s\ninput %v", op.name, got[0], got[1], data)
			}
		}
	})
}
