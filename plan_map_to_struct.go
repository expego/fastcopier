package fastcopier

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
)

// mapToStructPlan copies map[string]V → struct.
type mapToStructPlan struct {
	fields   []mapField // required ones first, so that one that fails leaves the others unwritten
	required int        // how many are required
	track    bool       // values can lead back to this map without a pointer
	lists    structPlan // only dst's slices, for guardSlices
}

// mapField fills one dst field from the map entry that has its key.
type mapField struct {
	fieldPlan
	key      reflect.Value
	required bool
	isArray  bool
	err      error // why the field cannot be copied; returned once the map has the key
}

func (p *mapToStructPlan) Copy(dst, src reflect.Value, ctx *copyCtx) error {
	if p.track && src.Len() > 0 {
		key := listKey(src)
		if !ctx.enter(key) {
			return ctx.cut(key, dst)
		}
		defer ctx.leave(key)
	}
	if len(p.lists.dstSlices) == 0 {
		return p.copyFields(dst, src, ctx)
	}
	outer := ctx.guard
	ctx.guardSlices(&p.lists, dst, src)
	if ctx.guard.n == 0 {
		ctx.guard = sliceGuard{} // structs in the values guard themselves
	}
	err := p.copyFields(dst, src, ctx)
	ctx.guard = outer
	return err
}

func (p *mapToStructPlan) copyFields(dst, src reflect.Value, ctx *copyCtx) (missing error) {
	if p.required > 1 && p.lacksKey(src) {
		dst = scratch(dst)
	}
	guard := ctx.guard
	shared := len(p.lists.dstSlices) > 0 && guard.n > 0
	for i := range p.fields {
		f := &p.fields[i]
		val := src.MapIndex(f.key)
		if !val.IsValid() {
			if f.required && missing == nil {
				missing = newRequiredFieldError(dst.Type(), f.key.String())
				if i == 0 {
					dst = scratch(dst) // nothing is written yet
				}
			}
			continue
		}
		made := len(ctx.memoKeys)
		err := ctx.own(f.err) // a build error, met only now that the map has the key
		if err == nil {
			if shared {
				ctx.guard = guard
				ctx.guard.active = f.isArray // a struct adds its own guard, but would end this one for later array elements
			}
			err = f.store(dst, val, ctx)
		}
		if err != nil && (f.required || !skippable(err)) {
			return atKey(ctx, err, dst, src, f)
		}
		if err != nil {
			ctx.forget(made)
		}
	}
	return missing
}

// lacksKey reports whether src has no entry for one of the required fields.
func (p *mapToStructPlan) lacksKey(src reflect.Value) bool {
	for i := range p.fields[:p.required] {
		if !src.MapIndex(p.fields[i].key).IsValid() {
			return true
		}
	}
	return false
}

// scratch stands in for a dst that must stay untouched, as the other entries can still hold errors to return.
func scratch(dst reflect.Value) reflect.Value { return reflect.New(dst.Type()).Elem() }

// atKey adds the map key and its field to the path of an engine error.
func atKey(ctx *copyCtx, err error, dst, src reflect.Value, f *mapField) error {
	if !ctx.owns(err) {
		return err
	}
	dstType, srcType := dst.Type(), src.Type()
	return ctx.own(fieldError(err, pathStep{srcType, f.key.String(), srcType.Elem()}, stepOf(dstType, dstType.FieldByIndex(f.dstIndex))))
}

// skippable reports whether err says that a value does not fit its field; other errors come from cycles and registered copiers.
func skippable(err error) bool {
	return errors.Is(err, ErrTypeNonCopyable) || errors.Is(err, ErrFieldRequireCopying)
}

func (p *mapToStructPlan) init(ctx *copyCtx, dstType, srcType reflect.Type) error {
	if srcType.Key().Kind() != reflect.String {
		if ctx.skipsPair() {
			return nil
		}
		return fmt.Errorf("%w: copying from 'map[%v]%v' to struct '%v' requires string key",
			ErrTypeNonCopyable, srcType.Key(), srcType.Elem(), dstType)
	}

	p.track = needsAggTrack(srcType.Elem())
	p.lists.initSlices(dstType, srcType, false)
	dst := parseStructFields(dstType, ctx.effectiveTagName(), true, nil)
	mask, restore := ctx.suspendMask()
	defer restore()
	if mask != nil {
		if err := checkMask(mask, dstType, srcType, dst); err != nil {
			return err
		}
	}
	for _, dm := range dst.list {
		switch {
		case !dm.field.IsExported():
		case selected(mask, dm.key):
			p.addField(ctx, dstType, srcType, dm)
		case dm.required:
			return newRequiredFieldError(dstType, dm.field.Name)
		}
	}
	for _, dm := range dst.lost {
		if dst.byKey[dm.key] == nil {
			return newRequiredFieldError(dstType, dm.key)
		}
	}
	return nil
}

// addField plans the copy of the map entry that fills dm's field.
func (p *mapToStructPlan) addField(ctx *copyCtx, dstType, srcType reflect.Type, dm *fieldMeta) {
	f := mapField{required: dm.required, key: reflect.ValueOf(dm.key).Convert(srcType.Key())}
	f.fieldPlan = fieldPlan{dstIndex: dm.index}
	f.isArray = dm.field.Type.Kind() == reflect.Array
	f.byValue = f.isArray || dm.field.Type.Kind() == reflect.Struct
	f.dstNilOnZero, f.dstKeepStructs = ctx.nilsOnZero(dm)
	f.elem, f.err = resolvePlan(ctx, dm.field.Type, srcType.Elem())
	switch {
	case f.err == nil && dm.required && f.elem == plan(defaultSkipPlan):
		f.err = newRequiredFieldError(dstType, dm.key)
	case f.elem == plan(defaultAssignPlan):
		f.elem = nil // a plain Set needs no call through the interface
	}
	if !f.required {
		p.fields = append(p.fields, f)
		return
	}
	p.fields = slices.Insert(p.fields, p.required, f)
	p.required++
}
