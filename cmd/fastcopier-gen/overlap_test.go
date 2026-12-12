package main

import (
	"strings"
	"testing"
)

func TestGenerate_SliceReuseGuardedByOverlap(t *testing.T) {
	const decls = `package mypkg
type Leaf struct{ V int }
type Inner struct{ H []int }
type Holder struct {
	F  []int
	G  []int
	Ls []Leaf
	In Inner
}
`
	code, warn := genCross(t, decls, "Holder", "Holder")
	if warn != "" {
		t.Fatalf("unexpected warning %q", warn)
	}
	src := string(code)
	for _, want := range []string{
		"genrt.SlicesOverlap(dst.F, src.F)",
		"genrt.SlicesOverlap(dst.F, dst.G)",
		"genrt.SlicesOverlap(dst.F, src.In.H)",
		"cap(dst.Ls) >= len(src.Ls) && !ov2",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("missing %q in:\n%s", want, src)
		}
	}
	assertCompiles(t, decls, code)
}

func TestNewOverlapPlan_TooManyChecksNeverReuses(t *testing.T) {
	var b strings.Builder
	b.WriteString("package mypkg\ntype Big struct {\n")
	for _, n := range []string{"A", "B", "C", "D", "E", "F", "G"} {
		b.WriteString("\t" + n + " []int\n")
	}
	b.WriteString("}\n")
	code, _ := genCross(t, b.String(), "Big", "Big")
	if !strings.Contains(string(code), "&& !true {") {
		t.Errorf("expected reuse disabled, got:\n%s", code)
	}
	assertCompiles(t, b.String(), code)
}

func TestGenerate_NestedStructSlicesDroppedOnOuterOverlap(t *testing.T) {
	const decls = `package mypkg
type Inner struct{ H []int; S []string }
type Holder struct {
	F  []int
	In Inner
}
`
	code, _ := genCross(t, decls, "Holder", "Holder")
	src := string(code)
	// Only the checks against slices outside In: Inner's own copy checks In.H against src.In.H.
	for _, want := range []string{
		"ovn0 := cap(dst.In.H) > 0 && (genrt.SlicesOverlap(dst.In.H, src.F) || genrt.SlicesOverlap(dst.In.H, dst.F))",
		"if ovn0 {\n\t\tdst.In.H = nil\n\t}",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("missing %q in:\n%s", want, src)
		}
	}
	if strings.Contains(src, "dst.In.S = nil") {
		t.Errorf("In.S cannot share an array with a slice outside In, but is dropped:\n%s", src)
	}
	assertCompiles(t, decls, code)
}

func TestGenerate_SameTypeSelfCopyGuard(t *testing.T) {
	const decls = `package mypkg
type Holder struct {
	F []int
	M map[string]int
	P *int
}
type Other struct {
	F []int
}
`
	code, _ := genCross(t, decls, "Holder", "Holder")
	if !strings.Contains(string(code), "{\n\tif dst == src {\n\t\treturn nil\n\t}") {
		t.Errorf("same-type copier has no dst == src guard:\n%s", code)
	}
	assertCompiles(t, decls, code)
	cross, _ := genCross(t, decls, "Other", "Holder")
	if strings.Contains(string(cross), "dst == src") {
		t.Errorf("cross-type copier must not compare dst and src:\n%s", cross)
	}
}

func TestGenerate_NestedResetOnlyWrittenSlices(t *testing.T) {
	const decls = `package mypkg
type Inner struct {
	G    []int
	Keep []int ` + "`fastcopier:\"-\"`" + `
}
type Holder struct {
	F  []int
	In Inner
}
`
	code, _ := genCross(t, decls, "Holder", "Holder")
	src := string(code)
	if !strings.Contains(src, "dst.In.G = nil") {
		t.Errorf("written slice In.G is not dropped on overlap:\n%s", src)
	}
	if strings.Contains(src, "dst.In.Keep = nil") {
		t.Errorf("slice skipped by tag is dropped:\n%s", src)
	}
	assertCompiles(t, decls, code)
}

func TestGenerate_ForeignUnexportedSlicesNotNamed(t *testing.T) {
	const decls = `package mypkg
import "bytes"
type TwoBuf struct {
	F       []byte
	In, Out bytes.Buffer
}
`
	code, _ := genCross(t, decls, "TwoBuf", "TwoBuf")
	if strings.Contains(string(code), ".buf") {
		t.Errorf("generated code names bytes.Buffer's unexported field:\n%s", code)
	}
	assertCompiles(t, decls, code)
}

func TestGenerate_SharedFieldGuardOnlyWhenOneTypeHoldsTheOther(t *testing.T) {
	const decls = `package mypkg
type Base struct {
	F []int
	M map[string]int
}
type Full struct {
	Base
	X int
}
type Other struct {
	F []int
	M map[string]int
}
`
	code, _ := genCross(t, decls, "Full", "Base")
	for _, want := range []string{"if &dst.F != &src.Base.F {", "if &dst.M != &src.Base.M {"} {
		if !strings.Contains(string(code), want) {
			t.Errorf("missing %q in:\n%s", want, code)
		}
	}
	assertCompiles(t, decls, code)
	other, _ := genCross(t, decls, "Other", "Base")
	if strings.Contains(string(other), "&dst.") {
		t.Errorf("unrelated types cannot share a field, so no guard:\n%s", other)
	}
}

func TestGenerate_ReachableDstCopiesIntoLocalFirst(t *testing.T) {
	const decls = `package mypkg
type Leaf struct {
	Tags []string
}
type NonReach struct {
	P *Leaf
	M map[string]*Leaf
	S []Leaf
}
type Reach struct {
	Next *Reach
	Kids []Reach
	Ptrs []*Reach
	More []*Reach
	ByK  map[string]*Reach
}
type EmbInner struct {
	Next *EmbInner
}
type EmbOuter struct {
	EmbInner
	X int
}
type EmbFlat struct {
	Next *EmbInner
	X    int
}
`
	nr, _ := genCross(t, decls, "NonReach", "NonReach")
	nrSrc := string(nr)
	for _, want := range []string{"dst.P = new(Leaf)", "dst.M = make(map[string]*Leaf", "dst.S = make([]Leaf"} {
		if !strings.Contains(nrSrc, want) {
			t.Errorf("non-reaching type changed, missing %q in:\n%s", want, nrSrc)
		}
	}
	assertCompiles(t, decls, nr)

	r, _ := genCross(t, decls, "Reach", "Reach")
	rSrc := string(r)
	for _, want := range []string{
		"v := new(Reach)",
		"dst.Next = v",
		"s := make([]Reach, len(src.Kids))",
		"dst.Kids = s",
		"var v []*Reach",
		"dst.Ptrs = v",
		"dst.More = v",
		"m := make(map[string]*Reach, len(src.ByK))",
		"dst.ByK = m",
	} {
		if !strings.Contains(rSrc, want) {
			t.Errorf("missing %q in:\n%s", want, rSrc)
		}
	}
	assertCompiles(t, decls, r)

	emb, _ := genCross(t, decls, "EmbFlat", "EmbOuter")
	if !strings.Contains(string(emb), "v := new(EmbInner)") || !strings.Contains(string(emb), "dst.EmbInner.Next = v") {
		t.Errorf("promoted self-pointer should copy into local first:\n%s", emb)
	}
	assertCompiles(t, decls, emb)
}
