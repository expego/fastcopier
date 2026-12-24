package gentest_test

// Generated copiers must behave like the reflection engine on a pre-populated dst.
// The twin types below mirror gentest types but are unregistered, so Copy uses reflection.

import (
	"encoding/json"
	"testing"

	fastcopier "github.com/expego/fastcopier"

	"github.com/expego/fastcopier/internal/gentest"
)

type twinRenameSrc struct {
	Full   string `fastcopier:"Name"`
	Hidden int    `fastcopier:"-"`
	Plain  int
}

type twinRenameDst struct {
	Name   string
	Hidden int
	Plain  int
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestGeneratedMatchesReflection_CrossTypeRename(t *testing.T) {
	gen := gentest.TagRenameDst{Name: "old", Hidden: 99}
	if err := fastcopier.Copy(&gen, &gentest.TagRenameSrc{Full: "n", Hidden: 1, Plain: 2}); err != nil {
		t.Fatal(err)
	}
	refl := twinRenameDst{Name: "old", Hidden: 99}
	if err := fastcopier.Copy(&refl, &twinRenameSrc{Full: "n", Hidden: 1, Plain: 2}); err != nil {
		t.Fatal(err)
	}
	if mustJSON(t, gen) != mustJSON(t, refl) {
		t.Errorf("generated = %s, reflection = %s", mustJSON(t, gen), mustJSON(t, refl))
	}
}

// Merge bypasses generated copiers, so nested values of a generated type are merged field by field in both builds.
func TestMergeOnRegisteredType(t *testing.T) {
	alice := func(email string) gentest.Simple { return gentest.Simple{Name: "Alice", Age: 30, Email: email} }
	patch := gentest.Simple{Email: "new@example.com"}
	tests := []struct {
		name string
		run  func() (any, error)
		want any
	}{
		{"root", func() (any, error) {
			dst := alice("old@example.com")
			return dst, fastcopier.Merge(&dst, &patch)
		}, alice("new@example.com")},
		{"nested struct", func() (any, error) {
			dst := gentest.Nested{ID: 1, Profile: alice("old@example.com")}
			err := fastcopier.Merge(&dst, &gentest.Nested{Profile: patch})
			return dst, err
		}, gentest.Nested{ID: 1, Profile: alice("new@example.com")}},
		{"slice of structs", func() (any, error) {
			dst := gentest.Complex{Items: []gentest.Simple{alice("old@example.com")}}
			err := fastcopier.Merge(&dst, &gentest.Complex{Items: []gentest.Simple{patch}})
			return dst.Items, err
		}, []gentest.Simple{alice("new@example.com")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.run()
			if err != nil || mustJSON(t, got) != mustJSON(t, tt.want) {
				t.Errorf("Merge = %s, %v; want %s", mustJSON(t, got), err, mustJSON(t, tt.want))
			}
		})
	}
}

func TestWithFieldsOnRegisteredType(t *testing.T) {
	dst := gentest.Simple{Name: "Alice", Age: 30}
	src := gentest.Simple{Name: "Bob", Age: 40}
	if err := fastcopier.Copy(&dst, &src, fastcopier.WithFields("Name")); err != nil {
		t.Fatal(err)
	}
	if want := (gentest.Simple{Name: "Bob", Age: 30}); dst != want {
		t.Errorf("WithFields ignored by registered copier: dst = %+v, want %+v", dst, want)
	}
}

type TwinEmbBase struct {
	ID   int
	Name string
}

type twinPtrEmbed struct {
	*TwinEmbBase
	X int
}

func TestPtrEmbedMatchesReflection(t *testing.T) {
	cases := []struct {
		name     string
		srcBase  bool
		dstBase  bool
		wantNil  bool
		wantName string
	}{
		{"nil src, populated dst", false, true, false, "old"},
		{"populated src, nil dst", true, false, false, "new"},
		{"both nil", false, false, true, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gs, gd := gentest.PtrEmbed{X: 1}, gentest.PtrEmbed{X: 2}
			rs, rd := twinPtrEmbed{X: 1}, twinPtrEmbed{X: 2}
			if tc.srcBase {
				gs.EmbBase, rs.TwinEmbBase = &gentest.EmbBase{ID: 5, Name: "new"}, &TwinEmbBase{ID: 5, Name: "new"}
			}
			if tc.dstBase {
				gd.EmbBase, rd.TwinEmbBase = &gentest.EmbBase{ID: 6, Name: "old"}, &TwinEmbBase{ID: 6, Name: "old"}
			}
			if err := fastcopier.Copy(&gd, &gs); err != nil {
				t.Fatal(err)
			}
			if err := fastcopier.Copy(&rd, &rs); err != nil {
				t.Fatal(err)
			}
			if mustJSON(t, gd) != mustJSON(t, rd) {
				t.Errorf("generated = %s, reflection = %s", mustJSON(t, gd), mustJSON(t, rd))
			}
		})
	}
}

type twinHandles struct {
	ID   int
	C    chan int
	F    func() int
	Name string
}

func TestHandlesMatchReflection(t *testing.T) {
	for _, ignore := range []bool{false, true} {
		c := make(chan int, 1)
		f := func() int { return 42 }
		gd := gentest.Handles{ID: 1, Name: "old"}
		rd := twinHandles{ID: 1, Name: "old"}
		opt := fastcopier.WithIgnoreNonCopyableTypes(ignore)
		gerr := fastcopier.Copy(&gd, &gentest.Handles{ID: 2, C: c, F: f, Name: "new"}, opt)
		rerr := fastcopier.Copy(&rd, &twinHandles{ID: 2, C: c, F: f, Name: "new"}, opt)
		if gerr != nil || rerr != nil {
			t.Fatalf("ignore=%v: errors generated=%v reflection=%v", ignore, gerr, rerr)
		}
		if gd.ID != rd.ID || gd.Name != rd.Name || gd.C != rd.C || gd.F() != rd.F() {
			t.Errorf("ignore=%v: generated %+v != reflection %+v", ignore, gd, rd)
		}
	}
}

type (
	twinAltSrc gentest.AltTagSrc
	twinAltDst gentest.AltTagDst
)

// Run under both tag keys: the copier generated for `copier` tags may only serve that key.
func TestAltTagMatchesReflection(t *testing.T) {
	for _, tag := range []string{"fastcopier", "copier"} {
		opt := fastcopier.WithTagName(tag)
		gd, rd := gentest.AltTagDst{Name: "old", Hidden: 9}, twinAltDst{Name: "old", Hidden: 9}
		gerr := fastcopier.Copy(&gd, &gentest.AltTagSrc{Full: "n", Hidden: 1, Plain: 2}, opt)
		rerr := fastcopier.Copy(&rd, &twinAltSrc{Full: "n", Hidden: 1, Plain: 2}, opt)
		if gerr != nil || rerr != nil || mustJSON(t, gd) != mustJSON(t, rd) {
			t.Errorf("tag=%s: generated %s (%v) != reflection %s (%v)", tag, mustJSON(t, gd), gerr, mustJSON(t, rd), rerr)
		}
	}
}

// Copiers generated for `fastcopier` tags must fall back to reflection under another tag key.
func TestGeneratedCopierBypassedUnderOtherTag(t *testing.T) {
	opt := fastcopier.WithTagName("copier")
	gd, rd := gentest.TagRenameDst{Name: "old"}, twinRenameDst{Name: "old"}
	if err := fastcopier.Copy(&gd, &gentest.TagRenameSrc{Full: "n", Hidden: 1, Plain: 2}, opt); err != nil {
		t.Fatal(err)
	}
	if err := fastcopier.Copy(&rd, &twinRenameSrc{Full: "n", Hidden: 1, Plain: 2}, opt); err != nil {
		t.Fatal(err)
	}
	if mustJSON(t, gd) != mustJSON(t, rd) {
		t.Errorf("generated = %s, reflection = %s", mustJSON(t, gd), mustJSON(t, rd))
	}
}

// The twins are not registered, so Copy on them runs the reflection engine.
type (
	twinConvSrc gentest.ConvSrc
	twinConvDst gentest.ConvDst
)

func TestGeneratedMatchesReflection_FieldConversions(t *testing.T) {
	src := gentest.ConvSrc{Count: 1, Ratio: 2, Level: 3, Label: "n", Big: 1<<60 + 1<<36 + 1, Neg: -1, Huge: 1 << 40}
	gen := gentest.ConvDst{Count: 9, Ratio: 9, Level: 9, Name: "old"}
	refl := twinConvDst(gen)
	if err := fastcopier.Copy(&gen, &src); err != nil {
		t.Fatal(err)
	}
	if err := fastcopier.Copy(&refl, (*twinConvSrc)(&src)); err != nil {
		t.Fatal(err)
	}
	if twinConvDst(gen) != refl {
		t.Errorf("generated = %+v, reflection = %+v", gen, refl)
	}
}
