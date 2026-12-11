package main

import "testing"

func TestGenerate_PointerToQualifiedOrUnnamedPointeeCompiles(t *testing.T) {
	const decls = `package mypkg
import (
	"net/url"
	"time"
)
type Leaf struct{ V int }
type Holder struct {
	T *time.Time
	M *map[string]*Leaf
	S *[]Leaf
	U *url.URL
	A *[2]Leaf
	L *Leaf
}
`
	code, warn := genCross(t, decls, "Leaf", "Leaf", "Holder", "Holder")
	if len(code) == 0 {
		t.Fatalf("nothing generated: %s", warn)
	}
	assertCompiles(t, decls, code)
}
