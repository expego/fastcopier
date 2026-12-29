package fastcopier

import (
	"errors"
	"fmt"
	"reflect"
)

// mapToStructPlan copies map[string]V → struct.
type mapToStructPlan struct {
	fields []mapField
	track  bool // values can lead back to this map without a pointer
}

// mapField fills one dst field from the map entry that has its key.
type mapField struct {
	fieldPlan
	key      reflect.Value
	required bool
	err      error // why the field cannot be copied; returned once the map has the key
}

func (p *mapToStructPlan) Copy(dst, src reflect.Value, ctx *Context) error {
	if src.IsNil() {
		return nil
	}
	if p.track && src.Len() > 0 {
		key := listKey(src)
		if !ctx.enter(key) {
			return ctx.cut(key, dst)
		}
		defer ctx.leave(key)
	}
	return p.copyFields(dst, src, ctx)
}

func (p *mapToStructPlan) copyFields(dst, src reflect.Value, ctx *Context) (missing error) {
	mark := ctx.mark()
	for i := range p.fields {
		f := &p.fields[i]
		val := src.MapIndex(f.key)
		if !val.IsValid() {
			if f.required && missing == nil {
				missing = newRequiredFieldError(dst.Type(), f.dstKey)
			}
			continue
		}
		err := ctx.own(f.err) // a build error, met only now that the map has the key
		if err == nil {
			err = f.store(dst, val, ctx)
		}
		if err != nil && (f.required || !skippable(err)) {
			return atKey(ctx, err, dst, src, f)
		}
		if err != nil {
			ctx.unwind(mark)
		}
	}
	return missing
}

// atKey adds the map key and its field to the path of an engine error.
func atKey(ctx *Context, err error, dst, src reflect.Value, f *mapField) error {
	if !ctx.owns(err) {
		return err
	}
	dstType := dst.Type()
	return ctx.own(fieldError(err, src.Type(), dstType, f.dstKey, dstType.FieldByIndex(f.dstIndex).Name))
}

// skippable reports whether err says that a value does not fit its field; other errors come from cycles and registered copiers.
func skippable(err error) bool {
	return errors.Is(err, ErrTypeNonCopyable) || errors.Is(err, ErrFieldRequireCopying)
}

func (p *mapToStructPlan) init(ctx *Context, dstType, srcType reflect.Type) error {
	if srcType.Key().Kind() != reflect.String {
		if ctx.ignoreNonCopyableTypes {
			return nil
		}
		return fmt.Errorf("%w: copying from 'map[%v]%v' to struct '%v' requires string key",
			ErrTypeNonCopyable, srcType.Key(), srcType.Elem(), dstType)
	}

	p.track = needsAggTrack(srcType.Elem())
	dst := parseStructFields(dstType, ctx.effectiveTagName(), true, nil)
	for _, dm := range dst.list {
		if !dm.field.IsExported() {
			continue
		}
		f := mapField{required: dm.required, key: reflect.ValueOf(dm.key).Convert(srcType.Key())}
		f.fieldPlan = fieldPlan{dstIndex: dm.index, dstKey: dm.key}
		f.dstNilOnZero, f.dstKeepStructs = ctx.nilsOnZero(dm)
		f.elem, f.err = resolvePlan(ctx, dm.field.Type, srcType.Elem())
		switch {
		case f.err == nil && dm.required && f.elem == plan(defaultSkipPlan):
			f.err = newRequiredFieldError(dstType, dm.key)
		case f.elem == plan(defaultAssignPlan):
			f.elem = nil // a plain Set needs no call through the interface
		}
		p.fields = append(p.fields, f)
	}
	for _, dm := range dst.lost {
		if dst.byKey[dm.key] == nil {
			return newRequiredFieldError(dstType, dm.key)
		}
	}
	return nil
}
