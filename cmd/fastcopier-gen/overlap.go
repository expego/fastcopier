package main

import (
	"fmt"
	"go/types"
	"strings"
)

// maxOverlapChecks bounds the pairwise checks emitted per copier; beyond it dst slices are never reused.
const maxOverlapChecks = 64

// overlapPlan names the dst slice fields whose reuse depends on an overlap check, like the engine's slice guard.
type overlapPlan struct {
	vars   map[string]string // dst path -> variable name
	checks map[string]string // dst path -> boolean expression
	order  []string          // dst paths in declaration order
	used   map[string]bool
	never  bool // too many checks: never reuse
	dst    []sliceRef
	src    []sliceRef
	nested []string // declarations of the checks nestedResets emitted
}

// sliceRef is a slice field reachable by value, with its element type.
type sliceRef struct {
	path string
	elem types.Type
}

// slicePaths lists every slice field reachable from t through struct values.
func slicePaths(t types.Type, prefix string) []sliceRef {
	st, ok := t.Underlying().(*types.Struct)
	if !ok {
		return nil
	}
	var out []sliceRef
	for i := 0; i < st.NumFields(); i++ {
		f := st.Field(i)
		if f.Name() == "_" {
			continue
		}
		path := f.Name()
		if prefix != "" {
			path = prefix + "." + path
		}
		switch u := f.Type().Underlying().(type) {
		case *types.Slice:
			out = append(out, sliceRef{path, u.Elem()})
		case *types.Struct:
			out = append(out, slicePaths(f.Type(), path)...)
		}
	}
	return out
}

// canAlias reports whether safe Go can make a []a and a []b share memory: same element type,
// or one holds an array of the other by value so that array can be sliced.
func canAlias(a, b types.Type) bool {
	return types.Identical(a, b) || holdsArrayOf(a, b) || holdsArrayOf(b, a)
}

func holdsArrayOf(t, elem types.Type) bool {
	switch u := t.Underlying().(type) {
	case *types.Array:
		return types.Identical(u.Elem(), elem) || holdsArrayOf(u.Elem(), elem)
	case *types.Struct:
		for i := 0; i < u.NumFields(); i++ {
			if holdsArrayOf(u.Field(i).Type(), elem) {
				return true
			}
		}
	}
	return false
}

// overlapCall picks the single-type helper when both element types are identical.
func overlapCall(a, b sliceRef, aRoot, bRoot string) string {
	fn := "MixedSlicesOverlap"
	if types.Identical(a.elem, b.elem) {
		fn = "SlicesOverlap"
	}
	return fmt.Sprintf("genrt.%s(%s%s, %s%s)", fn, aRoot, a.path, bRoot, b.path)
}

func newOverlapPlan(dst, src types.Type) *overlapPlan {
	dp, sp := slicePaths(dst, ""), slicePaths(src, "")
	p := &overlapPlan{vars: map[string]string{}, checks: map[string]string{}, used: map[string]bool{}, dst: dp, src: sp}
	total := 0
	for i, d := range dp {
		var parts []string
		for _, s := range sp {
			if canAlias(d.elem, s.elem) {
				parts = append(parts, overlapCall(d, s, "dst.", "src."))
			}
		}
		for j, o := range dp {
			if j != i && canAlias(d.elem, o.elem) {
				parts = append(parts, overlapCall(d, o, "dst.", "dst."))
			}
		}
		if len(parts) == 0 {
			continue
		}
		total += len(parts)
		p.order = append(p.order, d.path)
		p.vars[d.path] = fmt.Sprintf("ov%d", i)
		p.checks[d.path] = fmt.Sprintf("cap(dst.%s) > 0 && (%s)", d.path, strings.Join(parts, " || "))
	}
	p.never = total > maxOverlapChecks
	return p
}

// expr returns the overlap condition for a dst slice path, marking its variable used.
func (p *overlapPlan) expr(dstPath string) string {
	if p.never {
		return "true"
	}
	v, ok := p.vars[dstPath]
	if !ok {
		return "false" // no slice that can share its array, or reached through a pointer
	}
	p.used[dstPath] = true
	return v
}

// nestedResets returns statements that drop, before the struct value at dstPrefix is copied from srcPrefix by
// another copier, every dst slice inside it whose array may be shared with a slice outside that struct: the
// other copier checks only its own struct's slices, so without this it would reuse the array and could write
// into src. Its own checks are left to it.
func (p *overlapPlan) nestedResets(dstPrefix, srcPrefix string) []string {
	var out []string
	for _, d := range p.dst {
		if !strings.HasPrefix(d.path, dstPrefix+".") {
			continue
		}
		cond := "true"
		if !p.never {
			var parts []string
			for _, s := range p.src {
				if !strings.HasPrefix(s.path, srcPrefix+".") && canAlias(d.elem, s.elem) {
					parts = append(parts, overlapCall(d, s, "dst.", "src."))
				}
			}
			for _, o := range p.dst {
				if !strings.HasPrefix(o.path, dstPrefix+".") && canAlias(d.elem, o.elem) {
					parts = append(parts, overlapCall(d, o, "dst.", "dst."))
				}
			}
			if len(parts) == 0 {
				continue
			}
			cond = fmt.Sprintf("ovn%d", len(p.nested))
			p.nested = append(p.nested, fmt.Sprintf("%s := cap(dst.%s) > 0 && (%s)", cond, d.path, strings.Join(parts, " || ")))
		}
		out = append(out, fmt.Sprintf("if %s {", cond), fmt.Sprintf("\tdst.%s = nil", d.path), "}")
	}
	return out
}

// prelude declares the variables the copy lines used, computed before any dst slice is rewritten.
func (p *overlapPlan) prelude() []string {
	var out []string
	for _, d := range p.order {
		if p.used[d] {
			out = append(out, fmt.Sprintf("%s := %s", p.vars[d], p.checks[d]))
		}
	}
	return append(out, p.nested...)
}
