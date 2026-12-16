package main

import (
	"fmt"
	"go/types"
	"maps"
	"slices"
	"strings"

	"golang.org/x/tools/go/types/typeutil"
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
	dstType      types.Type
	srcType      types.Type
	cross        bool // dst and src types differ, so the copier has no dst == src guard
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

// slicePaths adds to out every slice reachable from t through struct and array values. Unexported fields of
// another package than pkg are left out: generated code in pkg cannot name them.
// Expanding an array stops once the list is too long for any pair that uses it.
func slicePaths(t types.Type, path string, pkg *types.Package, out []sliceRef) []sliceRef {
	switch u := t.Underlying().(type) {
	case *types.Slice:
		return append(out, sliceRef{path, u.Elem()})
	case *types.Struct:
		for f := range u.Fields() {
			if f.Name() != "_" && (f.Exported() || f.Pkg() == pkg) {
				out = slicePaths(f.Type(), joinPath(path, f.Name()), pkg, out)
			}
		}
	case *types.Array:
		for i := range u.Len() {
			n := len(out)
			out = slicePaths(u.Elem(), indexPath(path, i), pkg, out)
			if len(out) == n || len(out) > maxOverlapChecks {
				break
			}
		}
	}
	return out
}

func joinPath(path, field string) string {
	if path == "" {
		return field
	}
	return path + "." + field
}

func indexPath(path string, i int64) string { return fmt.Sprintf("%s[%d]", path, i) }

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

// holdsListOf mirrors the engine's rule for always giving dst a new array: src may live in dst's array
// when elements of type dst can hold a slice or array of elem, also behind a slice, map or pointer.
func holdsListOf(dst, elem types.Type) bool {
	var seen typeutil.Map
	var holds func(t types.Type) bool
	holds = func(t types.Type) bool {
		if seen.Set(t, true) != nil {
			return false
		}
		switch u := t.Underlying().(type) {
		case *types.Struct:
			for f := range u.Fields() {
				if holds(f.Type()) {
					return true
				}
			}
		case *types.Slice, *types.Array:
			e := elemOf(u)
			return types.Identical(e, elem) || holds(e)
		case *types.Pointer, *types.Map:
			_, isStruct := elemOf(u).Underlying().(*types.Struct)
			return !isStruct && holds(elemOf(u))
		}
		return false
	}
	return holds(dst)
}

func elemOf(t types.Type) types.Type { return t.Underlying().(interface{ Elem() types.Type }).Elem() }

// hasSkipTag reports whether t reaches a struct field that copies leave alone, with deep also behind slices and maps.
func hasSkipTag(t types.Type, deep bool, seen map[types.Type]bool) bool {
	if seen[t] {
		return false
	}
	seen[t] = true
	switch u := t.Underlying().(type) {
	case *types.Struct:
		for i := range u.NumFields() {
			if _, skip := fieldKey(u.Field(i), u.Tag(i)); skip || hasSkipTag(u.Field(i).Type(), deep, seen) {
				return true
			}
		}
	case *types.Array, *types.Pointer:
		return hasSkipTag(elemOf(u), deep, seen)
	case *types.Slice, *types.Map:
		return deep && hasSkipTag(elemOf(u), deep, seen)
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
	dp, sp := slicePaths(dst, "", pkg, nil), slicePaths(src, "", pkg, nil)
	p := &overlapPlan{vars: map[string]string{}, checks: map[string]string{}, used: map[string]bool{}, dst: dp, src: sp, dstType: dst, srcType: src, cross: !types.Identical(dst, src)}
	total := 0
	for i, d := range dp {
		parts := p.sharedBy(d, "", "")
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

// sharedBy returns the checks of dst slice d against the slices outside dstPath and srcPath, and against array fields.
func (p *overlapPlan) sharedBy(d sliceRef, dstPath, srcPath string) []string {
	var parts []string
	for _, s := range p.src {
		if !within(s.path, srcPath) && canAlias(d.elem, s.elem) {
			parts = append(parts, overlapCall(d, s, "dst.", "src."))
		}
	}
	for _, o := range p.dst {
		if o.path != d.path && !within(o.path, dstPath) && canAlias(d.elem, o.elem) {
			parts = append(parts, overlapCall(d, o, "dst.", "dst."))
		}
	}
	if holdsArrayOf(p.dstType, d.elem) || holdsArrayOf(p.srcType, d.elem) {
		parts = append(parts, fmt.Sprintf("genrt.PointsInto(dst.%s, dst, src)", d.path))
	}
	return parts
}

// overlapReason reports why dst<-src must stay on the engine, or returns "". Past the check limit dst slices
// are dropped unchecked, which must not lose what the copy leaves alone in their elements.
func overlapReason(dst, src *types.Named) string {
	p := newOverlapPlan(dst, src)
	writes := nestedWrites(dst, src, "", "")
	for _, r := range slices.Concat(p.dst, p.src) {
		from, written := writes[r.path]
		inArray := strings.Contains(r.path, "[") && (p.never || max(len(p.dst), len(p.src)) > maxOverlapChecks)
		if inArray || p.never && written && (from == "" || hasSkipTag(r.elem, true, map[types.Type]bool{})) {
			return fmt.Sprintf("too many slices to check whether %s shares its array", r.path)
		}
	}
	return ""
}

// reuse returns the condition for reusing the array at a dst slice path, marking its variable used.
func (p *overlapPlan) reuse(dstPath string) string {
	if p.never {
		return "false"
	}
	v, ok := p.vars[dstPath]
	if !ok {
		return "true" // no slice that can share its array, or reached through a pointer
	}
	p.used[dstPath] = true
	return "!" + v
}

// nestedWrites maps the dst slice paths that copying a value of type st at srcPath into one of type dt at
// dstPath writes to their src paths, or to "" when the slice types differ. It lists matched fields only,
// so fields skipped by tag or absent from src are left alone.
func nestedWrites(dt, st types.Type, dstPath, srcPath string) map[string]string {
	out := map[string]string{}
	switch d := dt.Underlying().(type) {
	case *types.Slice:
		if !types.Identical(dt, st) {
			srcPath = ""
		}
		out[dstPath] = srcPath
	case *types.Struct:
		if types.Identical(dt, st) && !hasSkipTag(dt, false, map[types.Type]bool{}) {
			for f := range d.Fields() { // the engine copies fields hidden by another with their key too
				if f.Exported() || f.Anonymous() {
					maps.Copy(out, nestedWrites(f.Type(), f.Type(), joinPath(dstPath, f.Name()), joinPath(srcPath, f.Name())))
				}
			}
		} else if s, ok := st.Underlying().(*types.Struct); ok {
			for _, fp := range matchStructFields(d, s) {
				maps.Copy(out, nestedWrites(fp.DstField.Type(), fp.SrcField.Type(), joinPath(dstPath, fp.DstPath), joinPath(srcPath, fp.SrcPath)))
			}
		}
	case *types.Array:
		if _, ok := st.Underlying().(*types.Array); !ok {
			break // mismatchReason reports it
		}
		for i := range d.Len() {
			n := len(out)
			maps.Copy(out, nestedWrites(d.Elem(), elemOf(st), indexPath(dstPath, i), indexPath(srcPath, i)))
			if len(out) == n {
				break
			}
		}
	}
	return out
}

// nestedResets returns statements that drop, before the value at dstPath is copied from srcPath by another
// copier or the engine, each dst slice in it whose array may be shared with a slice outside that value: the
// other copier checks only the slices it is given, so without this it would reuse the array and could write
// into src. Its own checks are left to it. These checks have their own bound, so a struct with many outer
// slices does not cost the nested slices their reuse; past it a slice is dropped without a check.
func (p *overlapPlan) nestedResets(dt, st types.Type, dstPath, srcPath string) []string {
	var out []string
	if a, ok := dt.Underlying().(*types.Array); ok { // each element is copied on its own
		for i := range a.Len() {
			out = append(out, p.nestedResets(a.Elem(), elemOf(st), indexPath(dstPath, i), indexPath(srcPath, i))...)
		}
		return out
	}
	writes := nestedWrites(dt, st, dstPath, srcPath)
	for _, d := range p.dst {
		from, written := writes[d.path]
		if !written {
			continue
		}
		parts := p.sharedBy(d, dstPath, srcPath)
		if len(parts) == 0 {
			continue
		}
		cond := "true"
		if p.nestedChecks+len(parts) <= maxOverlapChecks {
			p.nestedChecks += len(parts)
			cond = fmt.Sprintf("ovn%d", len(p.nested))
			p.nested = append(p.nested, fmt.Sprintf("%s := cap(dst.%s) > 0 && (%s)", cond, d.path, strings.Join(parts, " || ")))
		}
		// Both paths can name one slice when the two types share memory; dropping it would lose the data.
		if p.cross && from != "" {
			cond += fmt.Sprintf(" && &dst.%s != &src.%s", d.path, from)
		}
		out = append(out, fmt.Sprintf("if %s {", cond), fmt.Sprintf("\tdst.%s = nil", d.path), "}")
	}
	return out
}

func within(path, outer string) bool { return path == outer || strings.HasPrefix(path, outer+".") }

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
