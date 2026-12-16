package fastcopier

import (
	"errors"
	"fmt"
	"reflect"
)

// ── Map → Struct ──────────────────────────────────────────────────────────────

// mapToStructPlan copies map[string]V → struct.
type mapToStructPlan struct {
	dstFields     map[string]mapField
	requiredCount int
	track         bool // values can lead back to this map without a pointer
}

// mapField is a dst field with its plan for the map's static value type; plan is nil when that failed to build.
type mapField struct {
	*fieldMeta
	plan plan
}

func (p *mapToStructPlan) Copy(dstStruct, srcMap reflect.Value, ctx *Context) error {
	if !srcMap.IsValid() || srcMap.IsNil() {
		return nil
	}
	if p.track && srcMap.Len() > 0 {
		key := aggKeyOf(srcMap)
		skip, err := ctx.enterAgg(key)
		if err != nil {
			return err
		}
		if skip {
			dstStruct.SetZero()
			return nil
		}
		defer ctx.leaveAgg(key)
	}

	dstStructType := dstStruct.Type()
	var copied map[string]struct{}
	if p.requiredCount > 0 {
		copied = make(map[string]struct{}, p.requiredCount)
	}

	iter := srcMap.MapRange()
	var err error
	for iter.Next() {
		keyStr := iter.Key().String()
		srcVal := iter.Value()

		dm, ok := p.dstFields[keyStr]
		if !ok {
			continue
		}

		ep := dm.plan
		if ep == nil {
			if ep, err = p.buildEntryPlan(ctx, dstStructType, srcVal.Type(), dm.fieldMeta); err != nil {
				return err
			}
		}
		if err = ep.Copy(dstStruct, srcVal, ctx); err != nil {
			return err
		}
		if dm.required {
			copied[dm.key] = struct{}{}
		}
	}

	if p.requiredCount > 0 {
		for _, dm := range p.dstFields {
			if dm.required {
				if _, ok := copied[dm.key]; !ok {
					return newRequiredFieldError(dstStructType, dm.key)
				}
			}
		}
	}
	return nil
}

func (p *mapToStructPlan) init(ctx *Context, dstType, srcType reflect.Type) error {
	if srcType.Key().Kind() != reflect.String {
		if ctx.IgnoreNonCopyableTypes {
			return nil
		}
		return fmt.Errorf("%w: copying from 'map[%v]%v' to struct '%v' requires string key",
			ErrTypeNonCopyable, srcType.Key(), srcType.Elem(), dstType)
	}

	p.track = needsAggTrack(srcType.Elem())
	dkKeys, mapDkDirect, dkInhKeys, mapDkInherited := parseStructFields(dstType, ctx.effectiveTagName())
	p.dstFields = make(map[string]mapField, len(dkKeys)+len(dkInhKeys))

	for _, key := range append(dkKeys, dkInhKeys...) {
		dm := mapDkDirect[key]
		if dm == nil || dm.field.Anonymous {
			dm = mapDkInherited[key]
		}
		if dm == nil || dm.ignored || dm.done || dm.field.Anonymous || !dm.field.IsExported() {
			continue
		}
		// A build error is dropped here and returned by Copy if the map has the key.
		cp, _ := p.buildEntryPlan(ctx, dstType, srcType.Elem(), dm)
		p.dstFields[dm.key] = mapField{fieldMeta: dm, plan: cp}
		if dm.required {
			p.requiredCount++
		}
	}
	return nil
}

func (p *mapToStructPlan) buildEntryPlan(ctx *Context, dstStructType, srcValType reflect.Type, dm *fieldMeta) (plan, error) {
	if scalarKinds&(1<<srcValType.Kind()) > 0 {
		if srcValType == dm.field.Type {
			return makeVal2FieldPlan(dm, nil), nil
		}
		if srcValType.ConvertibleTo(dm.field.Type) {
			return makeVal2FieldPlan(dm, defaultConvertPlan), nil
		}
	}

	cp, err := resolvePlan(ctx, dm.field.Type, srcValType)
	if err != nil {
		if !dm.required {
			return defaultSkipPlan, nil
		}
		return nil, err
	}
	if ctx.IgnoreNonCopyableTypes && dm.required {
		if _, isSkip := cp.(skipPlan); isSkip {
			return nil, newRequiredFieldError(dstStructType, dm.key)
		}
	}
	return makeVal2FieldPlan(dm, cp), nil
}

func makeVal2FieldPlan(dm *fieldMeta, cp plan) plan {
	return &val2FieldPlan{
		elem:         cp,
		dstIndex:     dm.index,
		dstNilOnZero: dm.nilOnZero,
		required:     dm.required,
	}
}

// val2FieldPlan copies a map value (src) into a struct field (dst).
type val2FieldPlan struct {
	elem         plan
	dstIndex     []int
	dstNilOnZero bool
	required     bool
}

func (p *val2FieldPlan) Copy(dst, src reflect.Value, ctx *Context) (err error) {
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
			if p.required || errors.Is(err, ErrCircularReference) {
				return err
			}
			return nil
		}
	} else {
		dst.Set(src)
	}

	if p.dstNilOnZero {
		nilOnZeroValue(dst)
	}
	return nil
}
