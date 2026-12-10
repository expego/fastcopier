package fastcopier

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
)

// ── Struct → Struct ───────────────────────────────────────────────────────────

// structPlan copies one struct to another by running a list of per-field plans.
//
// The four parsed field maps (srcDirect, srcInherited, dstDirect, dstInherited)
// are stored here rather than re-computed on every Inspect call. They are
// populated once during init and are read-only afterwards, so they are safe to
// read from multiple goroutines without locking.
type structPlan struct {
	tagName      string
	fields       []Plan
	deepFields   []*fieldPlan
	dstSlices    []sliceField
	srcSlices    []sliceField
	assignWhole  bool
	srcDirect    map[string]*fieldMeta
	srcInherited map[string]*fieldMeta
	dstDirect    map[string]*fieldMeta
	dstInherited map[string]*fieldMeta
}

func (p *structPlan) Copy(dst, src reflect.Value, ctx *Context) error {
	if ctx.guard.active || len(p.dstSlices) == 0 {
		return p.copy(dst, src, ctx)
	}
	// The outermost struct checks once which dst arrays are shared; nested copies inherit that.
	ctx.guardSlices(p, dst, src)
	err := p.copy(dst, src, ctx)
	ctx.unguardSlices()
	return err
}

func (p *structPlan) copy(dst, src reflect.Value, ctx *Context) error {
	if p.assignWhole {
		// Copying a value onto itself is already complete. Clearing deep fields
		// below would otherwise also clear the source.
		if dst.CanAddr() && src.CanAddr() && dst.UnsafeAddr() == src.UnsafeAddr() {
			return nil
		}

		dst.Set(src)
		// The whole-struct assignment aliases slices, maps, pointers, and
		// interfaces. Clear all of them before running their deep-copy plans so
		// no plan can accidentally reuse source-owned storage.
		for _, fp := range p.deepFields {
			fieldSetZero(dst, fp.dstIndex)
		}
		for _, fp := range p.deepFields {
			if err := fp.Copy(dst, src, ctx); err != nil {
				return err
			}
		}
		return nil
	}

	for _, fp := range p.fields {
		if err := fp.Copy(dst, src, ctx); err != nil {
			return err
		}
	}
	return nil
}

func (p *structPlan) init(ctx *Context, dstType, srcType reflect.Type) error {
	p.tagName = ctx.effectiveTagName()
	dstDirectKeys, mapDstDirect, dstInhKeys, mapDstInherited := parseStructFields(dstType, p.tagName)
	srcDirectKeys, mapSrcDirect, srcInhKeys, mapSrcInherited := parseStructFields(srcType, p.tagName)

	// Store parsed field maps for use by Inspect, avoiding a second parse there.
	p.srcDirect = mapSrcDirect
	p.srcInherited = mapSrcInherited
	p.dstDirect = mapDstDirect
	p.dstInherited = mapDstInherited

	p.fields = make([]Plan, 0, len(dstDirectKeys)+len(dstInhKeys))
	p.dstSlices = collectSlices(dstType, nil, nil)
	p.srcSlices = collectSlices(srcType, nil, nil)
	// Slice fields copied field by field keep dst's arrays for reuse; a whole Set would replace them.
	p.assignWhole = canAssignWholeStruct(ctx, dstType, srcType, p.tagName) &&
		(len(p.dstSlices) == 0 || hasUnexported(dstType))

	for _, key := range append(srcDirectKeys, srcInhKeys...) {
		if err := p.initField(ctx, dstType, srcType, key); err != nil {
			return err
		}
	}

	for _, dm := range mapDstDirect {
		if !dm.done && dm.required {
			return fmt.Errorf("%w: struct field '%v[%s]' requires copying",
				ErrFieldRequireCopying, dstType, dm.field.Name)
		}
	}
	for _, dm := range mapDstInherited {
		if !dm.done && dm.required {
			return fmt.Errorf("%w: struct field '%v[%s]' requires copying",
				ErrFieldRequireCopying, dstType, dm.field.Name)
		}
	}
	return nil
}

// initField plans the copy of one src field key, skipping masked, ignored or unexported pairs.
func (p *structPlan) initField(ctx *Context, dstType, srcType reflect.Type, key string) error {
	if ctx.fieldMask != nil {
		if _, ok := ctx.fieldMask[key]; !ok {
			return nil
		}
	}

	sm := p.srcDirect[key]
	if sm == nil {
		sm = p.srcInherited[key]
	}
	if sm == nil || sm.ignored || sm.done || !sm.field.IsExported() {
		return nil
	}

	dm := p.dstDirect[key]
	if dm == nil {
		dm = p.dstInherited[key]
	}
	if dm == nil || dm.ignored || dm.done || !dm.field.IsExported() {
		if sm.required {
			return fmt.Errorf("%w: struct field '%v[%s]' requires copying",
				ErrFieldRequireCopying, srcType, sm.field.Name)
		}
		return nil
	}

	fp, err := p.buildFieldPlan(ctx, dstType, srcType, dm, sm)
	if err != nil {
		return err
	}
	p.fields = append(p.fields, fp)
	if p.assignWhole {
		if field, ok := fp.(*fieldPlan); ok && field.elem != nil {
			p.deepFields = append(p.deepFields, field)
		}
	}
	dm.markDone()
	sm.markDone()
	return nil
}

// canAssignWholeStruct reports whether one whole-struct Set plus deep copies of heap fields is correct.
// Only the Set carries unexported fields over; renaming tags match a type to itself, but skip tags must be honoured.
func canAssignWholeStruct(ctx *Context, dstType, srcType reflect.Type, tagName string) bool {
	if dstType != srcType ||
		ctx.SkipZeroFields ||
		ctx.fieldMask != nil {
		return false
	}
	return !typeHasSkipTag(srcType, tagName, make(map[reflect.Type]bool))
}

// hasUnexported reports whether t has an unexported field, which only a whole-struct Set copies.
func hasUnexported(t reflect.Type) bool {
	for i := 0; i < t.NumField(); i++ {
		if !t.Field(i).IsExported() {
			return true
		}
	}
	return false
}

// isOpaqueStruct reports whether t is a struct with fields, all of them unexported.
func isOpaqueStruct(t reflect.Type) bool {
	if t.NumField() == 0 {
		return false
	}
	for i := 0; i < t.NumField(); i++ {
		if t.Field(i).IsExported() {
			return false
		}
	}
	return true
}

// typeHasTag reports whether t, looking through pointers and arrays, has a struct field carrying tagName.
func typeHasTag(t reflect.Type, tagName string, visiting map[reflect.Type]bool) bool {
	return findTag(t, tagName, false, visiting)
}

// typeHasSkipTag reports whether t, looking through pointers and arrays, has a field tagged to be skipped.
func typeHasSkipTag(t reflect.Type, tagName string, visiting map[reflect.Type]bool) bool {
	return findTag(t, tagName, true, visiting)
}

func findTag(t reflect.Type, tagName string, skipOnly bool, visiting map[reflect.Type]bool) bool {
	for t.Kind() == reflect.Pointer || t.Kind() == reflect.Array {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct || visiting[t] {
		return false
	}
	visiting[t] = true
	defer delete(visiting, t)

	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		if v, ok := field.Tag.Lookup(tagName); ok && (!skipOnly || strings.Split(v, ",")[0] == "-") {
			return true
		}
		if findTag(field.Type, tagName, skipOnly, visiting) {
			return true
		}
	}
	return false
}

func (p *structPlan) buildFieldPlan(ctx *Context, dstStructType, srcStructType reflect.Type, dm, sm *fieldMeta) (Plan, error) {
	df, sf := dm.field, sm.field

	// Same type and flat: a direct Set is a correct deep copy, no inner plan needed.
	if sf.Type == df.Type &&
		isFlatType(sf.Type) &&
		!typeHasTag(sf.Type, p.tagName, make(map[reflect.Type]bool)) {
		return makeFieldPlan(dm, sm, nil), nil
	}
	if scalarKinds&(1<<sf.Type.Kind()) > 0 {
		if sf.Type.ConvertibleTo(df.Type) {
			return makeFieldPlan(dm, sm, defaultConvertPlan), nil
		}
	}

	cp, err := resolvePlan(ctx, df.Type, sf.Type)
	if err != nil {
		if !dm.required && !sm.required && !df.IsExported() {
			return defaultSkipPlan, nil
		}
		// Wrap with field-level context, preserving the original error sentinel.
		// Use errors.As to extract the underlying sentinel if it's already a CopyError.
		var ce *CopyError
		if errors.As(err, &ce) {
			return nil, newFieldCopyError(ce.Err, srcStructType, dstStructType, sf.Name, df.Name)
		}
		return nil, newFieldCopyError(err, srcStructType, dstStructType, sf.Name, df.Name)
	}
	if ctx.IgnoreNonCopyableTypes && (sm.required || dm.required) {
		if _, isSkip := cp.(skipPlan); isSkip {
			if dm.required {
				return nil, fmt.Errorf("%w: struct field '%v[%s]' requires copying",
					ErrFieldRequireCopying, dstStructType, dm.field.Name)
			}
			return nil, fmt.Errorf("%w: struct field '%v[%s]' requires copying",
				ErrFieldRequireCopying, srcStructType, sm.field.Name)
		}
	}
	return makeFieldPlan(dm, sm, cp), nil
}

// makeFieldPlan builds a fieldPlan that copies a single field from src to dst.
//
// fieldMeta fields used:
//   - dm.index, sm.index  — reflect index path to the field within its struct
//   - dm.nilOnZero        — whether to nil the dst field when its value is zero
//   - dm.key, sm.key      — tag-resolved names stored for Inspect/audit use
//
// fieldMeta fields intentionally ignored here (consulted earlier in buildFieldPlan):
//   - dm/sm.required   — evaluated in init() and buildFieldPlan() before this call
//   - dm/sm.ignored    — filtered out before makeFieldPlan is ever reached
//   - dm/sm.renamed    — informational only; the resolved key is already in dm/sm.key
//   - dm/sm.done       — managed by init() to prevent duplicate processing
//   - dm/sm.field      — the reflect.StructField is only needed for type resolution
//     and error messages in buildFieldPlan, not at copy time
func makeFieldPlan(dm, sm *fieldMeta, cp Plan) Plan {
	return &fieldPlan{
		elem:         cp,
		dstIndex:     dm.index,
		dstNilOnZero: dm.nilOnZero,
		srcIndex:     sm.index,
		srcKey:       sm.key,
		dstKey:       dm.key,
	}
}

// fieldPlan copies a single src field to a dst field within their parent structs.
type fieldPlan struct {
	elem         Plan
	dstIndex     []int
	dstNilOnZero bool
	srcIndex     []int
	// srcKey and dstKey are the tag-resolved field keys stored at plan-build time,
	// used by Inspect to avoid re-parsing struct tags.
	srcKey string
	dstKey string
}

func (p *fieldPlan) Copy(dst, src reflect.Value, ctx *Context) (err error) {
	if len(p.srcIndex) == 1 {
		src = src.Field(p.srcIndex[0])
	} else {
		src, err = src.FieldByIndexErr(p.srcIndex)
		if err != nil {
			fieldSetZero(dst, p.dstIndex)
			return nil //nolint:nilerr
		}
	}

	// SkipZeroFields: skip this field if the source value is the zero value.
	if ctx.SkipZeroFields && src.IsZero() {
		return nil
	}

	if len(p.dstIndex) == 1 {
		dst = dst.Field(p.dstIndex[0])
	} else {
		dst = fieldByIndexInit(dst, p.dstIndex)
	}

	if p.elem != nil {
		if err = p.elem.Copy(dst, src, ctx); err != nil {
			return err
		}
	} else {
		dst.Set(src)
	}

	if p.dstNilOnZero {
		nilOnZeroValue(dst)
	}
	return nil
}
