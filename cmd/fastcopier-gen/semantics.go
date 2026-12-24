package main

import (
	"fmt"
	"go/types"
	"reflect"
	"slices"
	"strings"
)

// unsupportedReason explains why dst<-src must stay on the reflection engine, or returns "".
func unsupportedReason(dst, src *types.Named) string {
	for _, n := range []string{"fastcopier", "genrt"} {
		if dst.Obj().Pkg().Scope().Lookup(n) != nil {
			return "the package declares " + n + ", the name of a package the generated code imports"
		}
	}
	if types.Identical(dst, src) && hasUnexportedField(dst.Underlying().(*types.Struct)) {
		return "unexported fields: only the engine's whole-struct copy carries them over"
	}
	if types.Identical(dst, src) && hasShadowedKey(dst.Underlying().(*types.Struct)) {
		return "two fields share one key: the engine's result depends on whether it assigns the struct whole"
	}
	for _, n := range []*types.Named{dst, src} {
		if n.TypeParams().Len() > 0 {
			return "generic type; only its instances can be copied"
		}
		st := n.Underlying().(*types.Struct)
		if r := structReason(st, map[*types.Struct]bool{}); r != "" {
			return fmt.Sprintf("%s: %s", n.Obj().Name(), r)
		}
	}
	if r := overlapReason(dst, src); r != "" {
		return r
	}
	return mismatchReason(dst, src)
}

// structReason walks st like the engine's field discovery and reports the first construct generated code cannot mirror.
func structReason(st *types.Struct, seen map[*types.Struct]bool) string {
	if seen[st] {
		return ""
	}
	seen[st] = true
	for i := 0; i < st.NumFields(); i++ {
		f := st.Field(i)
		if _, _, ignored := tagKey(f, st.Tag(i)); ignored {
			continue
		}
		if r := optionReason(f, st.Tag(i)); r != "" {
			return r
		}
		if f.Exported() && hasBasic(f.Type(), types.UnsafePointer, false, map[types.Type]bool{}) { // the engine rejects it
			return fmt.Sprintf("field %s has a non-copyable type", f.Name())
		}
		if r := embeddedReason(f, seen); r != "" {
			return r
		}
	}
	return ""
}

// hasShadowedKey reports whether two direct fields resolve to the same matching key.
func hasShadowedKey(st *types.Struct) bool {
	seen := map[string]bool{}
	for i := 0; i < st.NumFields(); i++ {
		key, _, ignored := tagKey(st.Field(i), st.Tag(i))
		if ignored {
			continue
		}
		if seen[key] {
			return true
		}
		seen[key] = true
	}
	return false
}

func hasUnexportedField(st *types.Struct) bool {
	for field := range st.Fields() {
		if !field.Exported() {
			return true
		}
	}
	return false
}

// optionReason flags the tag options whose semantics only the engine implements.
func optionReason(f *types.Var, tag string) string {
	val, _ := reflect.StructTag(tag).Lookup(tagName)
	_, opts, _ := strings.Cut(val, ",")
	for o := range strings.SplitSeq(opts, ",") {
		switch {
		case o == "required":
			return fmt.Sprintf("field %s uses the required option", f.Name())
		case o == "nilonzero" && isNillable(f.Type()):
			return fmt.Sprintf("field %s uses the nilonzero option", f.Name())
		}
	}
	return ""
}

func isNillable(t types.Type) bool {
	switch t.Underlying().(type) {
	case *types.Pointer, *types.Interface, *types.Slice, *types.Map:
		return true
	}
	return false
}

// embeddedReason rejects promotion through an exported embedded pointer (nil would panic) and recurses into embedded values.
func embeddedReason(f *types.Var, seen map[*types.Struct]bool) string {
	st := embeddedStruct(f)
	if st == nil {
		return ""
	}
	if _, isPtr := f.Type().(*types.Pointer); isPtr {
		if f.Exported() {
			return fmt.Sprintf("promotes fields through embedded pointer %s", f.Name())
		}
		return "" // the engine does not promote through unexported embedded pointers
	}
	return structReason(st, seen)
}

// hasBasic reports whether t leads to a value of the basic kind, with unexported also through unexported fields.
// Without it, it still looks into unexported embedded struct values, whose exported fields the engine copies.
func hasBasic(t types.Type, kind types.BasicKind, unexported bool, seen map[types.Type]bool) bool {
	if seen[t] {
		return false
	}
	seen[t] = true
	switch u := t.Underlying().(type) {
	case *types.Basic:
		return u.Kind() == kind
	case *types.Pointer, *types.Slice, *types.Array:
		return hasBasic(elemOf(u), kind, unexported, seen)
	case *types.Map:
		return hasBasic(u.Key(), kind, unexported, seen) || hasBasic(u.Elem(), kind, unexported, seen)
	case *types.Struct:
		for field := range u.Fields() {
			_, isPtr := field.Type().Underlying().(*types.Pointer)
			if (field.Exported() || unexported || field.Embedded() && !isPtr) && hasBasic(field.Type(), kind, unexported, seen) {
				return true
			}
		}
	}
	return false
}

// checkResolved rejects a type that the package's errors left incomplete, as its missing parts would pass for flat.
func checkResolved(n *types.Named) error {
	for f := range n.Underlying().(*types.Struct).Fields() {
		if hasBasic(f.Type(), types.Invalid, true, map[types.Type]bool{}) {
			return fmt.Errorf("%s: field %s has a type that does not resolve; fix the errors that go build reports for it", n.Obj().Name(), f.Name())
		}
	}
	return nil
}

// mismatchReason reports why a field whose dst and src types differ cannot be generated exactly like the engine, or "".
func mismatchReason(dst, src *types.Named) string {
	for _, fp := range matchFields(dst, src) {
		st, dt := fp.SrcField.Type(), fp.DstField.Type()
		if pkg := dst.Obj().Pkg(); !fp.dst.nameable(pkg) || !fp.src.nameable(pkg) {
			return fmt.Sprintf("field %s is promoted through an unexported field of another package", fp.DstField.Name())
		}
		if types.Identical(st, dt) || convertibleScalar(st, dt) || slicesOf(st, dt, src, dst) {
			continue
		}
		return fmt.Sprintf("field %s: %s -> %s is left to the engine", fp.DstField.Name(), st, dt)
	}
	return ""
}

// convertibleScalar is true where Go conversion and reflect.Convert agree; int-to-string is excluded.
func convertibleScalar(st, dt types.Type) bool {
	sb, ok1 := st.Underlying().(*types.Basic)
	db, ok2 := dt.Underlying().(*types.Basic)
	if !ok1 || !ok2 || sb.Kind() == types.UnsafePointer || db.Kind() == types.UnsafePointer {
		return false
	}
	si, di := sb.Info(), db.Info()
	const textOrBool = types.IsString | types.IsBoolean
	switch {
	case si&types.IsComplex != 0 || di&types.IsComplex != 0:
		return si&types.IsComplex != 0 && di&types.IsComplex != 0
	case si&types.IsNumeric != 0 && di&types.IsNumeric != 0:
		return true
	}
	return si&textOrBool != 0 && si&textOrBool == di&textOrBool
}

// viaKind returns the 64-bit kind reflect.Convert goes through from st to dt where skipping it can change the result, or Invalid.
func viaKind(st, dt types.Type) types.BasicKind {
	sb, db := st.Underlying().(*types.Basic), dt.Underlying().(*types.Basic)
	switch k := db.Kind(); {
	case sb.Info()&types.IsFloat != 0 && db.Info()&types.IsInteger != 0 && k != types.Int64 && k != types.Uint64:
		if db.Info()&types.IsUnsigned != 0 {
			return types.Uint64
		}
		return types.Int64
	case k == types.Float32 && slices.Contains([]types.BasicKind{types.Int, types.Int64, types.Uint, types.Uint64, types.Uintptr}, sb.Kind()):
		return types.Float64
	}
	return types.Invalid
}

// slicesOf reports whether st and dt are slices of src and dst, whose copier then copies the elements.
func slicesOf(st, dt types.Type, src, dst *types.Named) bool {
	s, ok1 := st.Underlying().(*types.Slice)
	d, ok2 := dt.Underlying().(*types.Slice)
	return ok1 && ok2 && types.Identical(s.Elem(), src) && types.Identical(d.Elem(), dst)
}
