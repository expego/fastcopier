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
	G  []string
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
		"fastcopier.SlicesOverlap(dst.F, src.F)",
		"fastcopier.SlicesOverlap(dst.F, dst.G)",
		"fastcopier.SlicesOverlap(dst.F, src.In.H)",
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
