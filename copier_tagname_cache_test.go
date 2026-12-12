package fastcopier_test

import (
	"sync"
	"testing"

	fastcopier "github.com/expego/fastcopier"
)

type tnAltSrc struct {
	Name string `alt:"Title"`
	Desc string
}

type tnAltDst struct {
	Title string
	Name  string
	Desc  string
}

type tnAltOuterSrc struct{ In tnAltSrc }

type tnAltOuterDst struct{ In tnAltDst }

// An Option may set the exported Context.TagName directly. Plans built under that tag must not be
// stored in the global cache, whose key has no tag name, or later calls without it reuse them.
func TestCustomOptionTagNameStaysOutOfGlobalCache(t *testing.T) {
	fastcopier.ClearCache()
	defer fastcopier.ClearCache()
	altTag := func(ctx *fastcopier.Context) { ctx.TagName = "alt" }

	var a tnAltDst
	if err := fastcopier.Copy(&a, &tnAltSrc{Name: "n", Desc: "d"}, altTag); err != nil {
		t.Fatal(err)
	}
	if a != (tnAltDst{Title: "n", Desc: "d"}) {
		t.Fatalf("with alt tag: got %+v", a)
	}
	var b tnAltDst
	if err := fastcopier.Copy(&b, &tnAltSrc{Name: "n", Desc: "d"}); err != nil {
		t.Fatal(err)
	}
	if b != (tnAltDst{Name: "n", Desc: "d"}) {
		t.Errorf("default after alt tag: got %+v, want {Name:n Desc:d}", b)
	}

	// The same holds for plans of nested fields.
	var c tnAltOuterDst
	if err := fastcopier.Copy(&c, &tnAltOuterSrc{In: tnAltSrc{Name: "n"}}, altTag); err != nil {
		t.Fatal(err)
	}
	var d tnAltOuterDst
	if err := fastcopier.Copy(&d, &tnAltOuterSrc{In: tnAltSrc{Name: "n"}}); err != nil {
		t.Fatal(err)
	}
	if d.In != (tnAltDst{Name: "n"}) {
		t.Errorf("nested default after alt tag: got %+v, want {Name:n}", d.In)
	}
}

type tnTagged struct {
	A string `json:"B"`
	B string
}

// One WithTagName Option shared by goroutines must not race (run with -race).
func TestWithTagNameSharedOptionNoRace(t *testing.T) {
	opts := []fastcopier.Option{fastcopier.WithTagName(" json ")}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				var d tnTagged
				if err := fastcopier.Copy(&d, &tnTagged{A: "a", B: "b"}, opts...); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
}

type tnMasked struct {
	Name string
	Desc string
}

// WithFields followed by WithGlobalCache(true) must not leave a field-masked plan in the global cache.
func TestWithFieldsStaysOutOfGlobalCache(t *testing.T) {
	fastcopier.ClearCache()
	defer fastcopier.ClearCache()
	type wrap struct{ In tnMasked }
	s := tnMasked{Name: "n", Desc: "d"}

	var a tnMasked
	if err := fastcopier.Copy(&a, &s, fastcopier.WithFields("Name"), fastcopier.WithGlobalCache(true)); err != nil {
		t.Fatal(err)
	}
	if a != (tnMasked{Name: "n"}) {
		t.Fatalf("with mask: got %+v", a)
	}
	var b tnMasked
	if err := fastcopier.Copy(&b, &s); err != nil {
		t.Fatal(err)
	}
	if b != s {
		t.Errorf("default after masked copy: got %+v, want %+v", b, s)
	}

	var c, d wrap
	if err := fastcopier.Copy(&c, &wrap{In: s}, fastcopier.WithFields("In"), fastcopier.WithGlobalCache(true)); err != nil {
		t.Fatal(err)
	}
	if err := fastcopier.Copy(&d, &wrap{In: s}); err != nil {
		t.Fatal(err)
	}
	if d.In != s {
		t.Errorf("nested default after masked copy: got %+v, want %+v", d.In, s)
	}
}
