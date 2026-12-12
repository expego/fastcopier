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
	vars         map[string]string // dst path -> variable name
	checks       map[string]string // dst path -> boolean expression
	order        []string          // dst paths in declaration order
	used         map[string]bool
	never        bool // too many checks: never reuse
	dst          []sliceRef
	src          []sliceRef
	nested       []string // declarations of the checks nestedResets emitted
	nestedChecks int      // pairwise checks in nested, bounded apart from the others
}

// sliceRef is a slice field reachable by value, with its element type.
type sliceRef struct {
	path string
	elem types.Type
}

// slicePaths lists every slice field reachable from t through struct values. Unexported fields of
// another package than pkg are left out: generated code in pkg cannot name them.
func slicePaths(t types.Type, prefix string, pkg *types.Package) []sliceRef {
	st, ok := t.Underlying().(*types.Struct)
	if !ok {
		return nil
	}
	var out []sliceRef
	for i := 0; i < st.NumFields(); i++ {
		f := st.Field(i)
		if f.Name() == "_" || (!f.Exported() && f.Pkg() != pkg) {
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
			out = append(out, slicePaths(f.Type(), path, pkg)...)
		}
	}
	return out
}

// canAlias reports whether safe Go can make a []a and a []b share memory: same element type,
// or one holds an array of the other by value so that array can be sliced.
func canAlias(a, b types.Type) bool {
	return types.Identical(a, b) || holdsArrayOf(a, b) || holdsArrayOf(b, a)
}

// holdsValue reports whether a t holds an inner by value, so a *t and an *inner can share memory.
func holdsValue(t, inner types.Type) bool {
	switch u := t.Underlying().(type) {
	case *types.Array:
		return types.Identical(u.Elem(), inner) || holdsValue(u.Elem(), inner)
	case *types.Struct:
		for i := 0; i < u.NumFields(); i++ {
			if f := u.Field(i).Type(); types.Identical(f, inner) || holdsValue(f, inner) {
				return true
			}
		}
	}
	return false
}

// holdsByValue reports whether t is target or contains target by value through structs or arrays.
func holdsByValue(t, target types.Type) bool {
	return types.Identical(t, target) || holdsValue(t, target)
}

// canReach reports whether walking src through a reference or enclosing value can reach dst or a field of dst.
func canReach(src, dst types.Type) bool {
	return canReachWalk(src, dst, false, map[types.Type]bool{})
}

func canReachWalk(t, dst types.Type, viaRef bool, seen map[types.Type]bool) bool {
	if viaRef && types.Identical(t, dst) {
		return true
	}
	if !viaRef && !types.Identical(t, dst) && holdsByValue(t, dst) {
		return true
	}
	if seen[t] {
		return false
	}
	seen[t] = true
	switch u := t.Underlying().(type) {
	case *types.Interface:
		return true
	case *types.Pointer:
		e := u.Elem()
		if holdsByValue(dst, e) || holdsByValue(e, dst) {
			return true
		}
		return canReachWalk(e, dst, true, seen)
	case *types.Slice:
		e := u.Elem()
		if holdsByValue(e, dst) {
			return true
		}
		return canReachWalk(e, dst, true, seen)
	case *types.Map:
		return canReachWalk(u.Key(), dst, true, seen) || canReachWalk(u.Elem(), dst, true, seen)
	case *types.Array:
		return canReachWalk(u.Elem(), dst, viaRef, seen)
	case *types.Struct:
		for i := 0; i < u.NumFields(); i++ {
			if canReachWalk(u.Field(i).Type(), dst, viaRef, seen) {
				return true
			}
		}
	}
	return false
}

// allFieldsWritten reports whether copying st into dt overwrites every field of dt.
func allFieldsWritten(dt, st types.Type) bool {
	ds, ok1 := dt.Underlying().(*types.Struct)
	ss, ok2 := st.Underlying().(*types.Struct)
	if !ok1 || !ok2 {
		return false
	}
	written := map[string]fieldPair{}
	for _, fp := range matchStructFields(ds, ss) {
		written[fp.DstPath] = fp
	}
	return structFieldsCovered(ds, "", written)
}

func structFieldsCovered(ds *types.Struct, prefix string, written map[string]fieldPair) bool {
	for i := 0; i < ds.NumFields(); i++ {
		f := ds.Field(i)
		if !f.Exported() {
			return false
		}
		path := f.Name()
		if prefix != "" {
			path = prefix + "." + path
		}
		if fp, ok := written[path]; ok {
			if _, isStruct := f.Type().Underlying().(*types.Struct); isStruct && (!types.Identical(f.Type(), fp.SrcField.Type()) || !isFlatGoType(f.Type())) {
				if !allFieldsWritten(f.Type(), fp.SrcField.Type()) {
					return false
				}
			}
			continue
		}
		if f.Anonymous() {
			if emb, ok := f.Type().Underlying().(*types.Struct); ok && structFieldsCovered(emb, path, written) {
				continue
			}
		}
		return false
	}
	return true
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
	pkg := dst.(*types.Named).Obj().Pkg()
	dp, sp := slicePaths(dst, "", pkg), slicePaths(src, "", pkg)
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

// nestedWrites lists the dst slice paths under prefix that copying a struct value of type st into one
// of type dt writes: matched fields only, so fields skipped by tag or absent from src are left alone.
func nestedWrites(dt, st types.Type, prefix string) map[string]bool {
	out := map[string]bool{}
	ds, ok1 := dt.Underlying().(*types.Struct)
	ss, ok2 := st.Underlying().(*types.Struct)
	if !ok1 || !ok2 {
		return out
	}
	for _, fp := range matchStructFields(ds, ss) {
		path := prefix + "." + fp.DstPath
		switch fp.DstField.Type().Underlying().(type) {
		case *types.Slice:
			out[path] = true
		case *types.Struct:
			for k := range nestedWrites(fp.DstField.Type(), fp.SrcField.Type(), path) {
				out[k] = true
			}
		}
	}
	return out
}

// nestedResets returns statements that drop, before the struct value at dstPrefix is copied from srcPrefix by
// another copier, each dst slice in writes whose array may be shared with a slice outside that struct: the
// other copier checks only its own struct's slices, so without this it would reuse the array and could write
// into src. Its own checks are left to it. These checks have their own bound, so a struct with many outer
// slices does not cost the nested slices their reuse; past it a slice is dropped without a check.
func (p *overlapPlan) nestedResets(dstPrefix, srcPrefix string, writes map[string]bool) []string {
	var out []string
	for _, d := range p.dst {
		if !writes[d.path] {
			continue
		}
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
		cond := "true"
		if p.nestedChecks+len(parts) <= maxOverlapChecks {
			p.nestedChecks += len(parts)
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
