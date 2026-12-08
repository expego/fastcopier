package gentest_test

// Generated copiers must behave like the reflection engine on a pre-populated dst.
// The twin types below mirror gentest types but are unregistered, so Copy uses reflection.

import (
	"encoding/json"
	"errors"
	"testing"
	"unsafe"

	fastcopier "github.com/expego/fastcopier"

	"github.com/expego/fastcopier/internal/gentest"
)

type twinSimple struct {
	Name   string
	Age    int
	Email  string
	Score  float64
	Active bool
}

type twinInner struct {
	A int
	B int `fastcopier:"-"`
}

type twinTagged struct {
	Keep    int
	Skip    int    `fastcopier:"-"`
	Renamed string `fastcopier:"Label"`
	Inner   twinInner
	Rows    []twinInner
	Ptr     *twinSimple
	Nil     *twinSimple
	Meta    map[string]string
	Tags    []string
}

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

// outcome captures the copied value plus what happened to the old dst and src data.
type outcome struct {
	JSON       string
	OldMapKeys int  // entries in the pre-populated map after the copy
	OldPtrKept bool // dst.Ptr still points at the old pointee
	OldPtrAge  int  // old pointee's Age after the copy
	SrcAliased bool // mutating src afterwards changed dst
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func runGenerated(t *testing.T) outcome {
	t.Helper()
	oldPtr, oldMap := &gentest.Simple{Age: 5}, map[string]string{"stale": "x"}
	dst := gentest.Tagged{
		Skip: 99, Ptr: oldPtr, Nil: &gentest.Simple{Age: 8}, Meta: oldMap,
		Rows: []gentest.TaggedInner{{A: 7, B: 7}, {A: 7, B: 7}}, Tags: []string{"a", "b", "c"},
	}
	src := gentest.Tagged{
		Keep: 1, Skip: 2, Renamed: "r", Inner: gentest.TaggedInner{A: 3, B: 4},
		Rows: []gentest.TaggedInner{{A: 5, B: 6}}, Ptr: &gentest.Simple{Age: 9},
		Meta: map[string]string{"k": "v"}, Tags: []string{"t"},
	}
	if err := fastcopier.Copy(&dst, &src); err != nil {
		t.Fatal(err)
	}
	got := outcome{JSON: mustJSON(t, dst), OldMapKeys: len(oldMap), OldPtrKept: dst.Ptr == oldPtr, OldPtrAge: oldPtr.Age}
	src.Ptr.Age, src.Meta["k"], src.Tags[0], src.Rows[0].A = -1, "z", "z", -1
	got.SrcAliased = mustJSON(t, dst) != got.JSON
	return got
}

func runReflection(t *testing.T) outcome {
	t.Helper()
	oldPtr, oldMap := &twinSimple{Age: 5}, map[string]string{"stale": "x"}
	dst := twinTagged{
		Skip: 99, Ptr: oldPtr, Nil: &twinSimple{Age: 8}, Meta: oldMap,
		Rows: []twinInner{{A: 7, B: 7}, {A: 7, B: 7}}, Tags: []string{"a", "b", "c"},
	}
	src := twinTagged{
		Keep: 1, Skip: 2, Renamed: "r", Inner: twinInner{A: 3, B: 4},
		Rows: []twinInner{{A: 5, B: 6}}, Ptr: &twinSimple{Age: 9},
		Meta: map[string]string{"k": "v"}, Tags: []string{"t"},
	}
	if err := fastcopier.Copy(&dst, &src); err != nil {
		t.Fatal(err)
	}
	got := outcome{JSON: mustJSON(t, dst), OldMapKeys: len(oldMap), OldPtrKept: dst.Ptr == oldPtr, OldPtrAge: oldPtr.Age}
	src.Ptr.Age, src.Meta["k"], src.Tags[0], src.Rows[0].A = -1, "z", "z", -1
	got.SrcAliased = mustJSON(t, dst) != got.JSON
	return got
}

func TestGeneratedMatchesReflection_PrepopulatedDst(t *testing.T) {
	gen, refl := runGenerated(t), runReflection(t)
	if gen != refl {
		t.Errorf("generated and reflection diverge:\n generated  = %+v\n reflection = %+v", gen, refl)
	}
	if gen.OldMapKeys != 1 || gen.OldPtrKept || gen.OldPtrAge != 5 || gen.SrcAliased {
		t.Errorf("Copy must replace dst map/pointer and not alias src: %+v", gen)
	}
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

func TestMergeOnRegisteredType(t *testing.T) {
	dst := gentest.Simple{Name: "Alice", Age: 30, Email: "old@example.com"}
	if err := fastcopier.Merge(&dst, &gentest.Simple{Email: "new@example.com"}); err != nil {
		t.Fatal(err)
	}
	want := gentest.Simple{Name: "Alice", Age: 30, Email: "new@example.com"}
	if dst != want {
		t.Errorf("Merge via registered copier lost merge semantics: dst = %+v, want %+v", dst, want)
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

// ── option and shape semantics the generator must leave to reflection ───────

type twinNilOnZero struct {
	Name string
	Ptr  *int     `fastcopier:",nilonzero"`
	Rows []string `fastcopier:",nilonzero"`
}

func TestNilOnZeroMatchesReflection(t *testing.T) {
	zero, oldA, oldB := 0, 1, 1
	gen := gentest.NilOnZero{Ptr: &oldA, Rows: []string{"old"}}
	if err := fastcopier.Copy(&gen, &gentest.NilOnZero{Name: "n", Ptr: &zero, Rows: []string{}}); err != nil {
		t.Fatal(err)
	}
	refl := twinNilOnZero{Ptr: &oldB, Rows: []string{"old"}}
	if err := fastcopier.Copy(&refl, &twinNilOnZero{Name: "n", Ptr: &zero, Rows: []string{}}); err != nil {
		t.Fatal(err)
	}
	if mustJSON(t, gen) != mustJSON(t, refl) || gen.Ptr != nil || gen.Rows != nil {
		t.Errorf("generated = %s, reflection = %s; nilonzero must nil Ptr and Rows", mustJSON(t, gen), mustJSON(t, refl))
	}
}

type twinRequiredSrc struct{ ID int }

type twinRequiredDst struct {
	ID   int
	Code string `fastcopier:",required"`
}

func TestRequiredMatchesReflection(t *testing.T) {
	genErr := fastcopier.Copy(&gentest.RequiredDst{}, &gentest.RequiredSrc{ID: 1})
	reflErr := fastcopier.Copy(&twinRequiredDst{}, &twinRequiredSrc{ID: 1})
	if !errors.Is(reflErr, fastcopier.ErrFieldRequireCopying) || !errors.Is(genErr, fastcopier.ErrFieldRequireCopying) {
		t.Errorf("generated err = %v, reflection err = %v; both must wrap ErrFieldRequireCopying", genErr, reflErr)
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

type twinRawHolder struct {
	ID  int
	Raw unsafe.Pointer
}

func TestRawHolderMatchesReflection(t *testing.T) {
	x := 1
	for _, ignore := range []bool{false, true} {
		opt := fastcopier.WithIgnoreNonCopyableTypes(ignore)
		gd, rd := gentest.RawHolder{ID: 1}, twinRawHolder{ID: 1}
		gerr := fastcopier.Copy(&gd, &gentest.RawHolder{ID: 2, Raw: unsafe.Pointer(&x)}, opt)
		rerr := fastcopier.Copy(&rd, &twinRawHolder{ID: 2, Raw: unsafe.Pointer(&x)}, opt)
		if (gerr == nil) != (rerr == nil) || gd.ID != rd.ID {
			t.Errorf("ignore=%v: generated (err=%v ID=%d) != reflection (err=%v ID=%d)", ignore, gerr, gd.ID, rerr, rd.ID)
		}
	}
}

type twinAltSrc struct {
	Full   string `copier:"Name"`
	Hidden int    `copier:"-"`
	Plain  int
}

type twinAltDst struct {
	Name   string
	Hidden int
	Plain  int
}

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

// ── cross-type pairs whose field types differ ───────────────────────────────

type twinLevel int

type twinConvSrc struct {
	Count int
	Ratio int
	Level twinLevel
	Label string `fastcopier:"Name"`
}

type twinConvDst struct {
	Count int64
	Ratio float64
	Level int
	Name  string
}

func TestGeneratedMatchesReflection_FieldConversions(t *testing.T) {
	gen := gentest.ConvDst{Count: 9, Ratio: 9, Level: 9, Name: "old"}
	refl := twinConvDst{Count: 9, Ratio: 9, Level: 9, Name: "old"}
	if err := fastcopier.Copy(&gen, &gentest.ConvSrc{Count: 1, Ratio: 2, Level: 3, Label: "n"}); err != nil {
		t.Fatal(err)
	}
	if err := fastcopier.Copy(&refl, &twinConvSrc{Count: 1, Ratio: 2, Level: 3, Label: "n"}); err != nil {
		t.Fatal(err)
	}
	if mustJSON(t, gen) != mustJSON(t, refl) {
		t.Errorf("generated = %s, reflection = %s", mustJSON(t, gen), mustJSON(t, refl))
	}
}

type twinStrSrc struct{ Code int }
type twinStrDst struct{ Code string }
type twinPtrValSrc struct{ N *int }
type twinPtrValDst struct{ N int }
type twinValPtrSrc struct{ N int }
type twinValPtrDst struct{ N *int }
type twinSliceSrc struct{ Vals []int }
type twinSliceDst struct{ Vals []int64 }

func TestSkippedMismatchedPairsStayOnReflection(t *testing.T) {
	one := 1
	t.Run("int to string", func(t *testing.T) {
		gen, refl := gentest.StrDst{Code: "old"}, twinStrDst{Code: "old"}
		errG := fastcopier.Copy(&gen, &gentest.StrSrc{Code: 65})
		errR := fastcopier.Copy(&refl, &twinStrSrc{Code: 65})
		if (errG == nil) != (errR == nil) || mustJSON(t, gen) != mustJSON(t, refl) {
			t.Errorf("generated = %s (%v), reflection = %s (%v)", mustJSON(t, gen), errG, mustJSON(t, refl), errR)
		}
	})
	t.Run("pointer to value", func(t *testing.T) {
		gen, refl := gentest.PtrValDst{N: 7}, twinPtrValDst{N: 7}
		errG := fastcopier.Copy(&gen, &gentest.PtrValSrc{N: &one})
		errR := fastcopier.Copy(&refl, &twinPtrValSrc{N: &one})
		if (errG == nil) != (errR == nil) || mustJSON(t, gen) != mustJSON(t, refl) {
			t.Errorf("generated = %s (%v), reflection = %s (%v)", mustJSON(t, gen), errG, mustJSON(t, refl), errR)
		}
	})
	t.Run("value to pointer errors", func(t *testing.T) {
		gen, refl := gentest.ValPtrDst{N: &one}, twinValPtrDst{N: &one}
		errG := fastcopier.Copy(&gen, &gentest.ValPtrSrc{N: 5})
		errR := fastcopier.Copy(&refl, &twinValPtrSrc{N: 5})
		if !errors.Is(errG, fastcopier.ErrTypeNonCopyable) || !errors.Is(errR, fastcopier.ErrTypeNonCopyable) {
			t.Errorf("both must fail with ErrTypeNonCopyable: generated %v, reflection %v", errG, errR)
		}
		if mustJSON(t, gen) != mustJSON(t, refl) {
			t.Errorf("dst after error: generated %s, reflection %s", mustJSON(t, gen), mustJSON(t, refl))
		}
	})
	t.Run("slice elements", func(t *testing.T) {
		gen, refl := gentest.SliceDst{Vals: []int64{9, 9, 9}}, twinSliceDst{Vals: []int64{9, 9, 9}}
		errG := fastcopier.Copy(&gen, &gentest.SliceSrc{Vals: []int{1, 2}})
		errR := fastcopier.Copy(&refl, &twinSliceSrc{Vals: []int{1, 2}})
		if (errG == nil) != (errR == nil) || mustJSON(t, gen) != mustJSON(t, refl) {
			t.Errorf("generated = %s (%v), reflection = %s (%v)", mustJSON(t, gen), errG, mustJSON(t, refl), errR)
		}
	})
}

func TestGeneratedMatchesReflection_EmptySlices(t *testing.T) {
	tests := []struct {
		name    string
		prefill bool
	}{
		{"nil dst", false},
		{"populated dst", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gen := gentest.Tagged{}
			refl := twinTagged{}
			if tt.prefill {
				gen = gentest.Tagged{Rows: []gentest.TaggedInner{{A: 1}}, Tags: []string{"a"}}
				refl = twinTagged{Rows: []twinInner{{A: 1}}, Tags: []string{"a"}}
			}
			gsrc := gentest.Tagged{Rows: []gentest.TaggedInner{}, Tags: []string{}}
			rsrc := twinTagged{Rows: []twinInner{}, Tags: []string{}}
			if err := fastcopier.Copy(&gen, &gsrc); err != nil {
				t.Fatal(err)
			}
			if err := fastcopier.Copy(&refl, &rsrc); err != nil {
				t.Fatal(err)
			}
			g, r := mustJSON(t, gen), mustJSON(t, refl)
			if g != r {
				t.Errorf("generated = %s, reflection = %s", g, r)
			}
			if gen.Tags == nil || gen.Rows == nil {
				t.Errorf("empty non-nil src must give empty non-nil dst: %s", g)
			}
		})
	}
}
