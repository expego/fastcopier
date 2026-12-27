package fastcopier

import (
	"fmt"
	"reflect"
	"strings"
)

// Values of FieldMapping.Action.
const (
	actionAssign   = "assign"
	actionConvert  = "convert"
	actionDeepCopy = "deep-copy"
	actionSkip     = "skip"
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

// InspectPlan describes what Copy does for a (dst, src) type pair: the fields it copies and the src fields it skips.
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

// Inspect returns the copy plan for (dst, src) without copying; it uses the plan cache like Copy and is safe for concurrent use.
func Inspect(dst, src any, options ...Option) (*InspectPlan, error) {
	_, srcVal, dstType, err := validateAndDeref(dst, src)
	if err != nil {
		return nil, err
	}

	ctx := newCall(options)
	plan, err := resolvePlan(ctx, dstType, srcVal.Type())
	ctx.release()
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
	case assignPlan, opaquePlan, chanPlan, convertPlan, skipPlan,
		*slicePlan, *mapPlan, *structToMapPlan, *mapToStructPlan, *ifaceSrcPlan, *ifaceDstPlan, *deferredPlan:
		ip.addWhole(srcType, dstType, planAction(pl))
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
	for _, fp := range sp.fields {
		srcField := srcType.FieldByIndex(fp.srcIndex)
		dstField := dstType.FieldByIndex(fp.dstIndex)

		ip.Fields = append(ip.Fields, FieldMapping{
			SrcField: fp.srcKey,
			DstField: fp.dstKey,
			SrcType:  srcField.Type.String(),
			DstType:  dstField.Type.String(),
			Action:   planAction(fp.elem),
		})
	}

	for _, sm := range sp.src.list {
		if dm := sp.dst.byKey[sm.key]; (dm == nil || dm.isRetagged()) && !sm.isMatched() {
			ip.Skipped = append(ip.Skipped, sm.key)
		}
	}
}

// planAction returns the action of a plan; a nil field plan is a plain Set.
func planAction(p plan) string {
	switch p.(type) {
	case nil, assignPlan, opaquePlan, chanPlan:
		return actionAssign
	case convertPlan:
		return actionConvert
	case skipPlan:
		return actionSkip
	default:
		return actionDeepCopy
	}
}
