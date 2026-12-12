//go:build !fastcopier_no_gen

package gentest_test

import (
	"errors"
	"fmt"
	"math/rand"
	"reflect"
	"testing"

	fastcopier "github.com/expego/fastcopier"
	"github.com/expego/fastcopier/internal/fuzzref"
	"github.com/expego/fastcopier/internal/gentest"
)

func taggedInner(g *fzGen) gentest.TaggedInner {
	return gentest.TaggedInner{A: 1 + g.n(9), B: 1 + g.n(9)}
}

func simplePtr(g *fzGen) *gentest.Simple {
	if g.n(2) == 0 {
		return nil
	}
	s := simple(g)
	return &s
}

func taggedVal(g *fzGen) gentest.Tagged {
	t := gentest.Tagged{
		Keep:    1 + g.n(50),
		Skip:    1 + g.n(50),
		Renamed: fmt.Sprint("r", g.n(9)),
		Inner:   taggedInner(g),
		Rows:    slice(g, func(i int) gentest.TaggedInner { return gentest.TaggedInner{A: 1 + i, B: 20 + i} }),
		Ptr:     simplePtr(g),
		Nil:     simplePtr(g),
		Tags:    slice(g, func(i int) string { return fmt.Sprint("t", i) }),
	}
	switch g.n(3) {
	case 1:
		t.Meta = map[string]string{}
	case 2:
		t.Meta = map[string]string{"a": "1", "b": fmt.Sprint(g.n(9))}
	}
	return t
}

// wantTagged is the documented outcome: skip-tagged fields keep dst, everything else is deep-copied,
// and a dst slice with enough capacity is reused in place (so skipped fields inside it survive).
func wantTagged(dst, src *gentest.Tagged) gentest.Tagged {
	w := gentest.Tagged{
		Keep:    src.Keep,
		Skip:    dst.Skip,
		Renamed: src.Renamed,
		Inner:   gentest.TaggedInner{A: src.Inner.A, B: dst.Inner.B},
	}
	if src.Rows != nil {
		w.Rows = make([]gentest.TaggedInner, len(src.Rows))
		reuse := dst.Rows != nil && cap(dst.Rows) >= len(src.Rows)
		for i, r := range src.Rows {
			w.Rows[i].A = r.A
			if reuse {
				w.Rows[i].B = dst.Rows[:cap(dst.Rows)][i].B
			}
		}
	}
	if src.Ptr != nil {
		p := *src.Ptr
		w.Ptr = &p
	}
	if src.Nil != nil {
		p := *src.Nil
		w.Nil = &p
	}
	if src.Meta != nil {
		w.Meta = make(map[string]string, len(src.Meta))
		for k, v := range src.Meta {
			w.Meta[k] = v
		}
	}
	if src.Tags != nil {
		w.Tags = append([]string{}, src.Tags...)
	}
	return w
}

func checkTagged(t *testing.T, data []byte) {
	t.Helper()
	copies := []struct {
		name string
		do   func(dst, src *gentest.Tagged) error
	}{
		{"generated", func(d, s *gentest.Tagged) error { return fastcopier.Copy(d, s) }},
		{"direct", gentest.CopyTaggedToTagged},
		{"reflect-preserve", func(d, s *gentest.Tagged) error {
			return fastcopier.Copy(d, s, fastcopier.WithPreserveSharing(true))
		}},
	}
	for _, c := range copies {
		g := &fzGen{b: data}
		src, dst := taggedVal(g), taggedVal(g)
		before := fuzzref.Dump(&src, fuzzref.Opts{Cap: true})
		want := wantTagged(&dst, &src)
		if err := c.do(&dst, &src); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if !reflect.DeepEqual(dst, want) {
			t.Fatalf("%s: dst != oracle\nwant %s\ngot  %s\ninput %v", c.name,
				fuzzref.Dump(&want, fuzzref.Opts{}), fuzzref.Dump(&dst, fuzzref.Opts{}), data)
		}
		if got := fuzzref.Dump(&src, fuzzref.Opts{Cap: true}); got != before {
			t.Fatalf("%s: src changed\ninput %v", c.name, data)
		}
		fuzzref.Scribble(&dst)
		if got := fuzzref.Dump(&src, fuzzref.Opts{Cap: true}); got != before {
			t.Fatalf("%s: mutating dst changed src\ninput %v", c.name, data)
		}
		x := taggedVal(&fzGen{b: data})
		xBefore := fuzzref.Dump(&x, fuzzref.Opts{Cap: true})
		if err := c.do(&x, &x); err != nil {
			t.Fatalf("%s self-copy: %v", c.name, err)
		}
		if got := fuzzref.Dump(&x, fuzzref.Opts{Cap: true}); got != xBefore {
			t.Fatalf("%s: Copy(&x, &x) changed x\nbefore %s\nafter  %s\ninput %v", c.name, xBefore, got, data)
		}
	}
	checkTaggedClone(t, data)
}

func checkTaggedClone(t *testing.T, data []byte) {
	t.Helper()
	for _, opts := range [][]fastcopier.Option{nil, {fastcopier.WithPreserveSharing(true)}} {
		src := taggedVal(&fzGen{b: data})
		want := wantTagged(&gentest.Tagged{}, &src)
		got, err := fastcopier.Clone(src, opts...)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Clone(preserve=%t): != oracle\nwant %s\ngot  %s\ninput %v", opts != nil,
				fuzzref.Dump(&want, fuzzref.Opts{}), fuzzref.Dump(&got, fuzzref.Opts{}), data)
		}
	}
}

// cycPool builds up to four nodes whose Next links may close cycles or self-loops.
func cycPool(g *fzGen) []*gentest.CycNode {
	pool := make([]*gentest.CycNode, 1+g.n(4))
	for i := range pool {
		pool[i] = &gentest.CycNode{Val: i + 1}
	}
	for _, n := range pool {
		if j := g.n(len(pool)+1) - 1; j >= 0 {
			n.Next = pool[j]
		}
	}
	return pool
}

func cycHolder(g *fzGen) gentest.CycHolder {
	pool := cycPool(g)
	h := gentest.CycHolder{}
	switch g.n(3) {
	case 1:
		h.Nodes = map[string]*gentest.CycNode{}
	case 2:
		h.Nodes = map[string]*gentest.CycNode{}
		for i := range 1 + g.n(3) {
			var n *gentest.CycNode
			if k := g.n(len(pool) + 1); k < len(pool) {
				n = pool[k]
			}
			h.Nodes[fmt.Sprint("k", i)] = n
		}
	}
	return h
}

// cycKid builds a slice tree, optionally closing a slice cycle through Kids.
func cycKid(g *fzGen) gentest.CycKid {
	root := gentest.CycKid{Val: 1, Kids: []gentest.CycKid{{Val: 2}, {Val: 3, Kids: []gentest.CycKid{{Val: 4}}}}}
	switch g.n(4) {
	case 1:
		root.Kids[0].Kids = root.Kids
	case 2:
		root.Kids[1].Kids[0].Kids = root.Kids[1].Kids
	case 3:
		root.Kids = nil
	}
	return root
}

// cycCase runs generated and engine copies of one value under each policy and compares them.
func cycCase[T any](t *testing.T, name string, src *T, data []byte) {
	t.Helper()
	engine := fastcopier.WithTagName("fuzz")
	skip := fastcopier.WithCircularReferencePolicy(fastcopier.CircularRefSkip)
	var gd, ed T
	gErr := fastcopier.Copy(&gd, src)
	eErr := fastcopier.Copy(&ed, src, engine)
	if errors.Is(gErr, fastcopier.ErrCircularReference) != errors.Is(eErr, fastcopier.ErrCircularReference) ||
		(gErr == nil) != (eErr == nil) {
		t.Fatalf("%s default: generated err %v, engine err %v\ninput %v", name, gErr, eErr, data)
	}
	if gErr == nil && fuzzref.Dump(&gd, fuzzref.Opts{}) != fuzzref.Dump(&ed, fuzzref.Opts{}) {
		t.Fatalf("%s default: results differ\ninput %v", name, data)
	}
	var gs, es T
	if err := fastcopier.Copy(&gs, src, skip); err != nil {
		t.Fatalf("%s skip generated: %v\ninput %v", name, err, data)
	}
	if err := fastcopier.Copy(&es, src, skip, engine); err != nil {
		t.Fatalf("%s skip engine: %v\ninput %v", name, err, data)
	}
	if g, e := fuzzref.Dump(&gs, fuzzref.Opts{}), fuzzref.Dump(&es, fuzzref.Opts{}); g != e {
		t.Fatalf("%s skip: generated != engine\ngenerated %s\nengine    %s\ninput %v", name, g, e, data)
	}
}

func checkCycles(t *testing.T, data []byte) {
	t.Helper()
	pool := cycPool(&fzGen{b: data})
	node := *pool[0]
	cycCase(t, "CycNode", &node, data)
	holder := cycHolder(&fzGen{b: data})
	cycCase(t, "CycHolder", &holder, data)
	kid := cycKid(&fzGen{b: data})
	cycCase(t, "CycKid", &kid, data)

	// Copy(&x, &x) through the generated copier leaves the graph as it was.
	self := cycHolder(&fzGen{b: data})
	selfBefore := fuzzref.Dump(&self, fuzzref.Opts{Graph: true})
	if err := fastcopier.Copy(&self, &self); err != nil {
		t.Fatalf("self-copy: %v\ninput %v", err, data)
	}
	if got := fuzzref.Dump(&self, fuzzref.Opts{Graph: true}); got != selfBefore {
		t.Fatalf("self-copy changed the graph\nbefore %s\nafter  %s\ninput %v", selfBefore, got, data)
	}

	// Preserve rebuilds the graph instead of reporting or cutting it.
	var pd gentest.CycHolder
	if err := fastcopier.Copy(&pd, &holder, fastcopier.WithPreserveSharing(true)); err != nil {
		t.Fatalf("preserve: %v\ninput %v", err, data)
	}
	if g, w := fuzzref.Dump(&pd, fuzzref.Opts{Graph: true}), fuzzref.Dump(&holder, fuzzref.Opts{Graph: true}); g != w {
		t.Fatalf("preserve: graph differs\nwant %s\ngot  %s\ninput %v", w, g, data)
	}
}

func FuzzDifferentialGeneratedTagged(f *testing.F) {
	for _, s := range fzSeeds() {
		f.Add(s)
	}
	f.Fuzz(checkTagged)
}

func FuzzDifferentialGeneratedCycles(f *testing.F) {
	for _, s := range fzSeeds() {
		f.Add(s)
	}
	f.Fuzz(checkCycles)
}

func TestTaggedAndCycleSweep(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	for range 2000 {
		b := make([]byte, 10+rng.Intn(150))
		rng.Read(b)
		checkTagged(t, b)
		checkCycles(t, b)
	}
}
