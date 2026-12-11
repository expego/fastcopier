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
