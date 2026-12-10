package gentest_test

import (
	"fmt"
	"math/rand"
	"testing"

	fastcopier "github.com/expego/fastcopier"
	"github.com/expego/fastcopier/internal/fuzzref"
	"github.com/expego/fastcopier/internal/gentest"
)

// Generated copiers document that they do not check dst/src overlap, so dst never aliases src
// here; the root package fuzz test covers aliasing on the reflection path.
// Excluded: Tagged (skip tags keep dst values), CycNode/CycHolder (cycles error by default).

type fzGen struct {
	b []byte
	i int
}

// n returns a value in [0,k); an exhausted input yields 0.
func (g *fzGen) n(k int) int {
	if g.i >= len(g.b) {
		return 0
	}
	v := int(g.b[g.i])
	g.i++
	return v % k
}

// slice returns nil, empty, or a sub-slice of a bigger array with spare, non-zero capacity.
func slice[T any](g *fzGen, mk func(i int) T) []T {
	switch g.n(5) {
	case 0:
		return nil
	case 1:
		return []T{}
	}
	arr := make([]T, 8)
	for i := range arr {
		arr[i] = mk(i + g.n(3))
	}
	lo := g.n(4)
	hi := lo + g.n(5)
	return arr[lo : hi : hi+g.n(8-hi+1)]
}

func simple(g *fzGen) gentest.Simple {
	return gentest.Simple{Name: fmt.Sprint("n", g.n(9)), Age: g.n(99), Score: float64(g.n(9)), Active: g.n(2) == 0}
}

func nested(g *fzGen) gentest.Nested {
	return gentest.Nested{
		ID:      g.n(50),
		Profile: simple(g),
		Tags:    slice(g, func(i int) string { return fmt.Sprint("t", i) }),
		Scores:  slice(g, func(i int) int { return 10 + i }),
	}
}

func complexVal(g *fzGen) gentest.Complex {
	c := gentest.Complex{ID: g.n(50), Name: fmt.Sprint("c", g.n(9)), Nested: nested(g)}
	c.Items = slice(g, func(i int) gentest.Simple { return gentest.Simple{Name: "i", Age: i} })
	switch g.n(3) {
	case 1:
		c.Metadata = map[string]string{}
	case 2:
		c.Metadata = map[string]string{"a": "1", "b": fmt.Sprint(g.n(9))}
	}
	return c
}

func refPtr(c gentest.Complex) *gentest.Complex {
	r := fuzzref.Ref(c).(gentest.Complex)
	return &r
}

type copyRoute struct {
	name string
	opts []fastcopier.Option
}

// Default routes to the generated copier; the others bypass it and run the reflection engine.
var routes = []copyRoute{
	{"generated", nil},
	{"reflect-tagname", []fastcopier.Option{fastcopier.WithTagName("fuzz")}},
	{"reflect-preserve", []fastcopier.Option{fastcopier.WithPreserveSharing(true)}},
}

func checkComplex(t *testing.T, data []byte) {
	t.Helper()
	for _, r := range routes {
		for prepop := 0; prepop < 2; prepop++ {
			g := &fzGen{b: data}
			src := complexVal(g)
			var dst gentest.Complex
			if prepop == 1 {
				dst = complexVal(g)
			}
			before := fuzzref.Dump(&src, fuzzref.Opts{Cap: true})
			want := fuzzref.Dump(refPtr(src), fuzzref.Opts{})
			if err := fastcopier.Copy(&dst, &src, r.opts...); err != nil {
				t.Fatalf("%s: %v", r.name, err)
			}
			if got := fuzzref.Dump(&dst, fuzzref.Opts{}); got != want {
				t.Fatalf("%s prepop=%d: dst != reference\nwant %s\ngot  %s\ninput %v", r.name, prepop, want, got, data)
			}
			if got := fuzzref.Dump(&src, fuzzref.Opts{Cap: true}); got != before {
				t.Fatalf("%s prepop=%d: src changed by Copy\nbefore %s\nafter  %s\ninput %v", r.name, prepop, before, got, data)
			}
			fuzzref.Scribble(&dst)
			if got := fuzzref.Dump(&src, fuzzref.Opts{Cap: true}); got != before {
				t.Fatalf("%s prepop=%d: mutating dst changed src\ninput %v", r.name, prepop, data)
			}
		}
		g := &fzGen{b: data}
		src := complexVal(g)
		before := fuzzref.Dump(&src, fuzzref.Opts{Cap: true})
		want := fuzzref.Dump(refPtr(src), fuzzref.Opts{})
		c, err := fastcopier.Clone(src, r.opts...)
		if err != nil {
			t.Fatal(err)
		}
		if got := fuzzref.Dump(&c, fuzzref.Opts{}); got != want {
			t.Fatalf("%s Clone != reference\nwant %s\ngot  %s\ninput %v", r.name, want, got, data)
		}
		fuzzref.Scribble(&c)
		if got := fuzzref.Dump(&src, fuzzref.Opts{Cap: true}); got != before {
			t.Fatalf("%s: mutating Clone changed src\ninput %v", r.name, data)
		}
	}
}

func checkDirect(t *testing.T, data []byte) {
	t.Helper()
	g := &fzGen{b: data}
	src := complexVal(g)
	dst := complexVal(g)
	before := fuzzref.Dump(&src, fuzzref.Opts{Cap: true})
	want := fuzzref.Dump(refPtr(src), fuzzref.Opts{})
	if err := gentest.CopyComplexToComplex(&dst, &src); err != nil {
		t.Fatal(err)
	}
	if got := fuzzref.Dump(&dst, fuzzref.Opts{}); got != want {
		t.Fatalf("direct: dst != reference\nwant %s\ngot  %s\ninput %v", want, got, data)
	}
	if got := fuzzref.Dump(&src, fuzzref.Opts{Cap: true}); got != before {
		t.Fatalf("direct: src changed\ninput %v", data)
	}
}

func fzSeeds() [][]byte {
	rng := rand.New(rand.NewSource(1))
	seeds := [][]byte{{}, {0}, make([]byte, 64)}
	for i := 0; i < 24; i++ {
		b := make([]byte, 20+rng.Intn(120))
		rng.Read(b)
		seeds = append(seeds, b)
	}
	return seeds
}

func FuzzDifferentialGenerated(f *testing.F) {
	for _, s := range fzSeeds() {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		checkComplex(t, data)
		checkDirect(t, data)
	})
}

// TestDifferentialSweep runs the same checks over a fixed pseudo-random corpus.
func TestDifferentialSweep(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	for i := 0; i < 2000; i++ {
		b := make([]byte, 10+rng.Intn(150))
		rng.Read(b)
		checkComplex(t, b)
		checkDirect(t, b)
	}
}
