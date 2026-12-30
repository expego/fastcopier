package fastcopier

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// Values of FieldMapping.Action: a plain set, a type conversion, a copy by a plan of its own, and no copy.
const (
	ActionAssign   = "assign"
	ActionConvert  = "convert"
	ActionDeepCopy = "deep-copy"
	ActionSkip     = "skip"
)

// FieldMapping describes how a single field will be copied from source to destination.
type FieldMapping struct {
	// SrcField is the dotted path of Go field names to the source field, as in CopyError.SrcField, or a type name for a non-struct pair.
	SrcField string
	// DstField is the same path to the destination field.
	DstField string
	// SrcType is the Go type of the source field (e.g. "int32", "[]string").
	SrcType string
	// DstType is the Go type of the destination field.
	DstType string
	// Action is what the copier will do: ActionAssign, ActionConvert, ActionDeepCopy or ActionSkip.
	Action string
}

// InspectPlan describes what Copy does for a (dst, src) type pair: the fields it copies and the src fields it skips.
type InspectPlan struct {
	// SrcType is the fully-qualified type name of the source.
	SrcType string
	// DstType is the fully-qualified type name of the destination.
	DstType string
	// Fields lists the planned fields, each followed by the fields of a struct pair inside it; see Inspect.
	Fields []FieldMapping
	// Skipped lists the paths of exported src fields, at any depth, that have no effect on dst; fields tagged "-" in src are left out.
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
		fmt.Fprintf(&b, "  skipped (not copied): %v\n", p.Skipped)
	}
	return b.String()
}

// Inspect returns the copy plan for (dst, src) without copying; it uses the plan cache like Copy and is safe for concurrent use.
//
// A struct pair of two different types is expanded once, at its first place; a later or recursive place is one entry.
// The struct pair WithFields applies to does not count as that place.
// An embedded pair whose promoted fields are also copied elsewhere counts as a pair of its own.
// Same-type pairs, registered copiers, struct↔map pairs and interfaces, whose contents are unknown before a copy, are one entry too.
// Skipped still names what a same-type pair leaves out.
func Inspect(dst, src any, options ...Option) (*InspectPlan, error) {
	_, srcVal, dstType, err := validateAndDeref(dst, src)
	if err != nil {
		return nil, err
	}

	ctx := newCall(options)
	plan, err := resolveRoot(ctx, dstType, srcVal.Type())
	masked := ctx.fieldMask != nil
	ctx.release()
	if err != nil {
		return nil, err
	}

	ip := &InspectPlan{
		SrcType: srcVal.Type().String(),
		DstType: dstType.String(),
	}
	w := &inspector{ip: ip, seen: map[walkKey]bool{}, masked: masked}
	w.root(plan, dstType, srcVal.Type())
	return ip, nil
}

// inspector walks a built plan without changing it.
type inspector struct {
	ip     *InspectPlan
	seen   map[walkKey]bool // pairs already walked, which bounds recursive and wide type graphs
	masked bool             // WithFields applies to the next struct pair
	quiet  bool             // inside a same-type pair, which adds no entries to Fields
}

// walkKey is a pair and what makes one place of it list other fields than the next.
type walkKey struct {
	customKey
	copied string // the src fields in it that the structs around it copy themselves
	masked bool
}

// fieldPath locates a struct pair below the root, as prefixes like "Items.Leaf.".
type fieldPath struct{ src, dst string }

// root adds the entry for the root pair; plans it does not know, such as registered copiers, add none.
func (w *inspector) root(pl plan, dstType, srcType reflect.Type) {
	switch p := pl.(type) {
	case *structPlan:
		w.seen[walkKey{customKey: customKey{dstType: dstType, srcType: srcType}, masked: w.masked}] = true
		w.structFields(p, dstType, srcType, fieldPath{}, nil)
	case assignPlan, opaquePlan, chanPlan, convertPlan, skipPlan,
		*slicePlan, *mapPlan, *structToMapPlan, *mapToStructPlan, *ifaceSrcPlan, *ifaceDstPlan, *deferredPlan:
		w.ip.addWhole(srcType, dstType, planAction(pl))
		w.nested(pl, dstType, srcType, fieldPath{}, nil)
	case *ptrPlan:
		w.root(p.elem, dstType.Elem(), srcType.Elem())
	case *derefPlan:
		w.root(p.elem, dstType, srcType.Elem())
	case *addrPlan:
		w.root(p.elem, dstType.Elem(), srcType)
	}
}

// nested adds the fields of the struct pairs pl leads to; copied holds the src fields the structs around it copy themselves.
func (w *inspector) nested(pl plan, dstType, srcType reflect.Type, at fieldPath, copied [][]int) {
	key := walkKey{customKey: customKey{dstType: dstType, srcType: srcType}, masked: w.masked}
	if w.seen[key] {
		return
	}
	if len(copied) > 0 {
		if key.copied = fmt.Sprint(copied); w.seen[key] {
			return
		}
	}
	w.seen[key] = true
	outer := w.quiet
	defer func() { w.quiet = outer }()
	w.quiet = outer || dstType == srcType && !w.masked
	switch p := realPlan(pl).(type) {
	case *structPlan:
		w.structFields(p, dstType, srcType, at, copied)
	case *ptrPlan:
		w.nested(p.elem, dstType.Elem(), srcType.Elem(), at, copied)
	case *derefPlan:
		w.nested(p.elem, dstType, srcType.Elem(), at, copied)
	case *addrPlan:
		w.nested(p.elem, dstType.Elem(), srcType, at, copied)
	case *structToMapPlan:
		for _, index := range p.masked {
			w.ip.Skipped = append(w.ip.Skipped, at.src+selectorPath(srcType, index))
		}
	case *slicePlan:
		w.nested(p.elem, dstType.Elem(), srcType.Elem(), at, nil)
	case *mapPlan:
		w.masked = false
		if p.keyEntry != nil {
			w.nested(p.keyEntry.elem, dstType.Key(), srcType.Key(), at, nil)
		}
		if p.valEntry != nil {
			w.nested(p.valEntry.elem, dstType.Elem(), srcType.Elem(), at, nil)
		}
	}
}

// addWhole records a mapping between two non-struct values, which have type names instead of field names.
func (p *InspectPlan) addWhole(srcType, dstType reflect.Type, action string) {
	src, dst := srcType.String(), dstType.String()
	p.Fields = append(p.Fields, FieldMapping{SrcField: src, DstField: dst, SrcType: src, DstType: dst, Action: action})
}

// structFields records the src fields a structPlan leaves out, then lists its fields, each followed by what is inside it.
func (w *inspector) structFields(sp *structPlan, dstType, srcType reflect.Type, at fieldPath, copied [][]int) {
	w.masked = false
	for _, fp := range sp.fields {
		copied = append(copied, fp.srcIndex)
	}
	if !sp.assignWhole { // a whole Set leaves nothing out
		scan := skipScan{w: w, root: srcType, at: at.src, tag: sp.tagName, copied: copied, open: map[reflect.Type]bool{srcType: true}}
		scan.fields(srcType, nil)
	}
	for _, fp := range sp.fields {
		srcField, dstField := srcType.FieldByIndex(fp.srcIndex), dstType.FieldByIndex(fp.dstIndex)
		src, dst := at.src+selectorPath(srcType, fp.srcIndex), at.dst+selectorPath(dstType, fp.dstIndex)

		if !w.quiet {
			w.ip.Fields = append(w.ip.Fields, FieldMapping{
				SrcField: src,
				DstField: dst,
				SrcType:  srcField.Type.String(),
				DstType:  dstField.Type.String(),
				Action:   planAction(fp.elem),
			})
		}
		w.nested(fp.elem, dstField.Type, srcField.Type, fieldPath{src + ".", dst + "."}, below(copied, fp.srcIndex))
	}
}

// below returns the rest of each index path that leads through parent, sorted so that equal sets are equal in a walkKey.
func below(paths [][]int, parent []int) (rest [][]int) {
	for _, p := range paths {
		if len(p) > len(parent) && slices.Equal(p[:len(parent)], parent) {
			rest = append(rest, p[len(parent):])
		}
	}
	slices.SortFunc(rest, slices.Compare)
	return slices.CompactFunc(rest, slices.Equal)
}

// selectorPath names the field at index as a Go selector does: bare if promoted, dotted if ambiguous or shadowed.
func selectorPath(t reflect.Type, index []int) string {
	name := t.FieldByIndex(index).Name
	if f, ok := t.FieldByName(name); ok && slices.Equal(f.Index, index) {
		return name
	}
	names := make([]string, len(index))
	for i := range index {
		names[i] = t.FieldByIndex(index[:i+1]).Name
	}
	return strings.Join(names, ".")
}

// skipScan finds the exported fields of one src struct that no field plan copies.
type skipScan struct {
	w      *inspector
	root   reflect.Type
	at     string
	tag    string
	copied [][]int
	open   map[reflect.Type]bool // embedded types on the way down, as one can embed itself
}

// fields reports the left-out fields of t, found at index in root, and whether it copied or reported any.
func (s *skipScan) fields(t reflect.Type, index []int) (found bool) {
	for i := range t.NumField() {
		sf, idx := t.Field(i), append(slices.Clone(index), i)
		m := fieldMeta{field: &sf}
		applyTag(&m, s.tag, nil)
		sub := derefType(sf.Type)
		switch {
		case m.ignored:
		case slices.ContainsFunc(s.copied, func(c []int) bool { return slices.Equal(c, idx) }):
			found = true
		case sf.Anonymous && sub.Kind() == reflect.Struct:
			found = s.embedded(sf, sub, idx) || found
		case sf.IsExported():
			s.report(idx)
			found = true
		}
	}
	return found
}

// embedded scans an embedded struct and names it itself only if it has no field to name.
func (s *skipScan) embedded(sf reflect.StructField, t reflect.Type, index []int) bool {
	if s.open[t] {
		return false
	}
	s.open[t] = true
	defer delete(s.open, t)
	if s.fields(t, index) {
		return true
	}
	if sf.IsExported() {
		s.report(index)
	}
	return sf.IsExported()
}

func (s *skipScan) report(index []int) {
	s.w.ip.Skipped = append(s.w.ip.Skipped, s.at+selectorPath(s.root, index))
}

// planAction returns the action of a plan; a nil field plan is a plain Set.
func planAction(p plan) string {
	switch p.(type) {
	case nil, assignPlan, opaquePlan, chanPlan:
		return ActionAssign
	case convertPlan:
		return ActionConvert
	case skipPlan:
		return ActionSkip
	default:
		return ActionDeepCopy
	}
}
