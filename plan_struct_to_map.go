package fastcopier

import (
	"errors"
	"fmt"
	"reflect"
)

var strType = reflect.TypeFor[string]()

// structToMapPlan copies struct → map[string]V into a fresh map; only Merge keeps existing dst entries.
type structToMapPlan struct {
	fields []mapEntry
	masked [][]int // src fields the field mask leaves out, for Inspect
}

// mapEntry fills the map entry of one src field.
type mapEntry struct {
	key      reflect.Value
	val      *mapEntryPlan
	srcIndex []int
}

func (p *structToMapPlan) Copy(dst, src reflect.Value, ctx *copyCtx) error {
	m := dst
	if dst.IsNil() || !ctx.skipZeroFields {
		m = reflect.MakeMapWithSize(dst.Type(), len(p.fields))
	}
	for i := range p.fields {
		e := &p.fields[i]
		val, err := src.FieldByIndexErr(e.srcIndex)
		if err != nil || ctx.skipZeroFields && val.IsZero() {
			continue // err: the field is behind a nil embedded pointer
		}
		if e.val.drops(val, ctx) {
			continue
		}
		if e.val != nil {
			if val, err = e.val.copy(val, ctx); err != nil {
				return atEntry(ctx, err, dst, src, e)
			}
		}
		m.SetMapIndex(e.key, val)
	}
	dst.Set(m) // only now: src may reach dst
	return nil
}

// mayDrop reports at plan build whether drops can be true for some value; a plan that is not built yet counts as one that can.
func mayDrop(ctx *copyCtx, el plan) bool {
	if !ctx.ignoreNonCopyableTypes {
		return false
	}
	for range maxPtrChain {
		switch p := realPlan(el).(type) {
		case nil, skipPlan, *ifaceSrcPlan:
			return true
		case *ifaceDstPlan:
			return p.check
		case *derefPlan:
			el = p.elem
		case *ptrPlan:
			el = p.elem
		default:
			return false
		}
	}
	return false // a loop never drops
}

// drops reports whether el would leave a dst of dstType untouched, so that the value gets no map entry.
func drops(ctx *copyCtx, el plan, dstType reflect.Type, src reflect.Value) bool {
	for range maxPtrChain {
		switch p := realPlan(el).(type) {
		case skipPlan:
			return true
		case *derefPlan:
			if p.endless || src.IsNil() {
				return false
			}
			el, src = p.elem, src.Elem()
		case *ptrPlan:
			if src.IsNil() {
				return false
			}
			el, src, dstType = p.elem, src.Elem(), dstType.Elem()
		case *ifaceDstPlan:
			v := unwrapIface(src)
			return p.check && v.IsValid() && !v.Type().AssignableTo(dstType)
		case *ifaceSrcPlan:
			if src = unwrapIface(src); !src.IsValid() {
				return false
			}
			var err error
			if el, err = resolvePlan(ctx, dstType, src.Type()); err != nil {
				return false // the copy itself reports err
			}
		default:
			return false
		}
	}
	return false // a loop, which the copy itself reports
}

// atEntry adds the src field and its map key to the path of an engine error.
func atEntry(ctx *copyCtx, err error, dst, src reflect.Value, e *mapEntry) error {
	if !ctx.owns(err) {
		return err
	}
	srcType, dstType := src.Type(), dst.Type()
	return ctx.own(fieldError(err, stepOf(srcType, srcType.FieldByIndex(e.srcIndex)), pathStep{dstType, unwrapIface(e.key).String(), dstType.Elem()}))
}

func (p *structToMapPlan) init(ctx *copyCtx, dstType, srcType reflect.Type) error {
	keyType, valType := dstType.Key(), dstType.Elem()
	if !strType.ConvertibleTo(keyType) {
		if ctx.skipsPair() {
			return nil
		}
		return fmt.Errorf("%w: copying struct '%v' to 'map[%v]%v' requires string key",
			ErrTypeNonCopyable, srcType, keyType, valType)
	}
	mask, restore := ctx.suspendMask()
	defer restore()
	src := parseStructFields(srcType, ctx.effectiveTagName(), true, nil)
	if mask != nil {
		if err := checkMask(mask, dstType, srcType, src); err != nil {
			return err
		}
	}
	for _, sm := range src.list {
		if !sm.field.IsExported() {
			continue
		}
		if !selected(mask, sm.key) {
			p.masked = append(p.masked, sm.index)
			continue
		}
		val, err := newMapEntryPlan(ctx, valType, sm.field.Type)
		if err != nil {
			if _, ok := errors.AsType[*CopyError](err); ok {
				err = fieldError(err, stepOf(srcType, *sm.field), pathStep{dstType, sm.key, valType})
			}
			return err
		}
		if sm.required && val != nil && val.elem == plan(defaultSkipPlan) {
			return newRequiredFieldError(srcType, sm.field.Name)
		}
		p.fields = append(p.fields, mapEntry{key: reflect.ValueOf(sm.key).Convert(keyType), val: val, srcIndex: sm.index})
	}
	return nil
}
