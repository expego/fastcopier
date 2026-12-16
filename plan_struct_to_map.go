package fastcopier

import (
	"fmt"
	"reflect"
)

// ── Struct → Map ──────────────────────────────────────────────────────────────

// structToMapPlan copies struct → map[string]V into a fresh map; only Merge keeps existing dst entries.
type structToMapPlan struct {
	fields []mapEntry
}

// mapEntry fills the map entry of one src field.
type mapEntry struct {
	key      reflect.Value
	val      *mapEntryPlan
	srcIndex []int
}

func (p *structToMapPlan) Copy(dst, src reflect.Value, ctx *Context) error {
	m := dst
	if dst.IsNil() || !ctx.SkipZeroFields {
		m = reflect.MakeMapWithSize(dst.Type(), len(p.fields))
	}
	for i := range p.fields {
		e := &p.fields[i]
		val, err := src.FieldByIndexErr(e.srcIndex)
		if err != nil || ctx.SkipZeroFields && val.IsZero() {
			continue // err: the field is behind a nil embedded pointer
		}
		if e.val != nil {
			if val, err = e.val.copy(val, ctx); err != nil {
				return err
			}
		}
		m.SetMapIndex(e.key, val)
	}
	dst.Set(m) // only now: src may reach dst
	return nil
}

func (p *structToMapPlan) init(ctx *Context, dstType, srcType reflect.Type) error {
	keyType, valType := dstType.Key(), dstType.Elem()
	if !strType.ConvertibleTo(keyType) {
		if ctx.IgnoreNonCopyableTypes {
			return nil
		}
		return fmt.Errorf("%w: copying struct '%v' to 'map[%v]%v' requires string key",
			ErrTypeNonCopyable, srcType, keyType, valType)
	}
	for _, sm := range parseStructFields(srcType, ctx.effectiveTagName(), true).list {
		if !sm.field.IsExported() {
			continue
		}
		val, err := newMapEntryPlan(ctx, valType, sm.field.Type)
		if err != nil {
			return err
		}
		if sm.required && val != nil && val.elem == plan(defaultSkipPlan) {
			return newRequiredFieldError(srcType, sm.field.Name)
		}
		p.fields = append(p.fields, mapEntry{key: reflect.ValueOf(sm.key).Convert(keyType), val: val, srcIndex: sm.index})
	}
	return nil
}
