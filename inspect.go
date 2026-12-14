package fastcopier

import (
	"fmt"
	"reflect"
	"strings"
)

// FieldMapping describes how a single field will be copied from source to destination.
type FieldMapping struct {
	// SrcField is the source struct field name (after tag resolution).
	SrcField string
	// DstField is the destination struct field name (after tag resolution).
	DstField string
	// SrcType is the Go type of the source field (e.g. "int32", "[]string").
	SrcType string
	// DstType is the Go type of the destination field.
	DstType string
	// Action describes what the copier will do: "assign", "convert", "deep-copy", or "skip".
	Action string
}

// InspectPlan is a human-readable description of what Copy will do for a given
// (dst, src) type pair. It lists every field that will be copied, how it will be
// copied, and which source fields have no matching destination (and will be silently
// skipped).
//
// Use Inspect at program startup to audit field mappings and catch mismatches early.
// This is especially useful for AI coding agents that need to reason about the
// mapping before executing it.
type InspectPlan struct {
	// SrcType is the fully-qualified type name of the source.
	SrcType string
	// DstType is the fully-qualified type name of the destination.
	DstType string
	// Fields lists every field that will be actively copied.
	Fields []FieldMapping
	// Skipped lists source field names that have no matching destination field.
	Skipped []string
}

// String returns a compact, human-readable summary of the plan.
func (p *InspectPlan) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Copy %s → %s\n", p.SrcType, p.DstType)
	for _, f := range p.Fields {
		if f.SrcType == f.DstType {
			fmt.Fprintf(&b, "  %-20s → %-20s  [%s]  %s\n", f.SrcField, f.DstField, f.SrcType, f.Action)
		} else {
			fmt.Fprintf(&b, "  %-20s → %-20s  %s → %s  [%s]\n", f.SrcField, f.DstField, f.SrcType, f.DstType, f.Action)
		}
	}
	if len(p.Skipped) > 0 {
		fmt.Fprintf(&b, "  skipped (no dst match): %v\n", p.Skipped)
	}
	return b.String()
}

// Inspect builds and returns the copy plan for the given (dst, src) pair without
// executing any copy. dst must be a non-nil pointer; src may be a value or pointer.
//
// The returned InspectPlan describes every field mapping, the action that will be
// taken (assign / convert / deep-copy / skip), and which source fields have no
// matching destination.
//
// Inspect is safe to call concurrently and uses the global plan cache, so repeated
// calls for the same type pair are cheap.
//
// Example:
//
//	plan, err := fastcopier.Inspect(&UserDTO{}, &UserEntity{})
//	if err != nil {
//	    log.Fatal(err)
//	}
//	fmt.Print(plan)
func Inspect(dst, src any, options ...Option) (*InspectPlan, error) {
	_, srcVal, dstType, err := validateAndDeref(dst, src)
	if err != nil {
		return nil, err
	}

	ctx := ctxPool.Get().(*Context)
	for _, opt := range options {
		opt(ctx)
	}
	ctx.prepare()

	plan, err := resolvePlan(ctx, dstType, srcVal.Type())
	ctx.reset()
	ctxPool.Put(ctx)
	if err != nil {
		return nil, err
	}

	ip := &InspectPlan{
		SrcType: srcVal.Type().String(),
		DstType: dstType.String(),
	}
	inspectPlan(plan, ip, srcVal.Type(), dstType)
	return ip, nil
}

// inspectPlan walks a plan tree and populates ip; plans it does not know, such as registered copiers, add no entry.
func inspectPlan(pl plan, ip *InspectPlan, srcType, dstType reflect.Type) {
	switch p := pl.(type) {
	case *structPlan:
		inspectStructPlan(p, ip, srcType, dstType)
	case assignPlan, opaquePlan:
		ip.addWhole(srcType, dstType, "assign")
	case convertPlan:
		ip.addWhole(srcType, dstType, "convert")
	case *slicePlan, *mapPlan, *structToMapPlan, *mapToStructPlan, *ifaceSrcPlan, *ifaceDstPlan, *deferredPlan:
		ip.addWhole(srcType, dstType, "deep-copy")
	case skipPlan:
		ip.addWhole(srcType, dstType, "skip")
	case *ptrPlan:
		inspectPlan(p.elem, ip, srcType.Elem(), dstType.Elem())
	case *derefPlan:
		inspectPlan(p.elem, ip, srcType.Elem(), dstType)
	case *addrPlan:
		inspectPlan(p.elem, ip, srcType, dstType.Elem())
	}
}

// addWhole records a mapping between two non-struct values, which have type names instead of field names.
func (p *InspectPlan) addWhole(srcType, dstType reflect.Type, action string) {
	src, dst := srcType.String(), dstType.String()
	p.Fields = append(p.Fields, FieldMapping{SrcField: src, DstField: dst, SrcType: src, DstType: dst, Action: action})
}

// inspectStructPlan walks a structPlan's field list and classifies each fieldPlan.
func inspectStructPlan(sp *structPlan, ip *InspectPlan, srcType, dstType reflect.Type) {
	// Build a set of src field names covered by the plan.
	coveredSrcNames := make(map[string]struct{}, len(sp.fields))

	for _, rawPlan := range sp.fields {
		fp, ok := rawPlan.(*fieldPlan)
		if !ok {
			continue
		}

		// Resolve types via index (needed for Action classification).
		srcField := srcType.FieldByIndex(fp.srcIndex)
		dstField := dstType.FieldByIndex(fp.dstIndex)

		coveredSrcNames[srcField.Name] = struct{}{}

		ip.Fields = append(ip.Fields, FieldMapping{
			SrcField: fp.srcKey,
			DstField: fp.dstKey,
			SrcType:  srcField.Type.String(),
			DstType:  dstField.Type.String(),
			Action:   classifyPlan(fp.elem, srcField.Type),
		})
	}

	// Direct fields are listed before promoted ones; a direct field hides a promoted one with the same key.
	for _, srcFields := range []map[string]*fieldMeta{sp.srcDirect, sp.srcInherited} {
		for key, sm := range srcFields {
			_, covered := coveredSrcNames[sm.field.Name]
			hidden := lookupField(sp.srcDirect, sp.srcInherited, key) != sm
			if !covered && !hidden && lookupField(sp.dstDirect, sp.dstInherited, key) == nil {
				ip.Skipped = append(ip.Skipped, key)
			}
		}
	}
}

// classifyPlan returns a human-readable action string for a field-level plan.
func classifyPlan(p plan, srcType reflect.Type) string {
	if p == nil {
		// nil elem in fieldPlan means a direct Set (same type, flat).
		// Struct fields report "deep-copy" even when implemented as a single Set,
		// because conceptually copying a struct is a deep copy operation.
		if srcType.Kind() == reflect.Struct {
			return "deep-copy"
		}
		return "assign"
	}
	switch p.(type) {
	case assignPlan:
		return "assign"
	case convertPlan:
		return "convert"
	case skipPlan:
		return "skip"
	default:
		// Pointer plans, slice plans, struct plans, map plans — all are deep-copy.
		return "deep-copy"
	}
}
