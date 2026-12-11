package main

import (
	"strings"
	"testing"
)

func TestGenerate_MapWithReferenceKeysCopiesKeys(t *testing.T) {
	const decls = `package mypkg
type K struct{ V int }
type Holder struct {
	P map[*K]int
	S map[string]int
}
`
	code, _ := genCross(t, decls, "Holder", "Holder")
	src := string(code)
	if !strings.Contains(src, "dst.P[dstKey] = dstVal") || strings.Contains(src, "dst.S[dstKey]") {
		t.Errorf("only the pointer-keyed map must copy keys:\n%s", src)
	}
	assertCompiles(t, decls, code)
}
