package fastcopier

import "reflect"

// mapPlan copies map → map into a fresh dst map; only Merge keeps existing dst entries.
type mapPlan struct {
	keyEntry *mapEntryPlan
	valEntry *mapEntryPlan
	track    bool // values can lead back to this map without a pointer
	// keyBuf/valBuf are set when MapIter.Key/Value would allocate per entry, so one reused buffer is cheaper.
	keyBuf, valBuf reflect.Type
	typed          typedMapFn // native copier for common flat map types
}

func (p *mapPlan) Copy(dst, src reflect.Value, ctx *Context) error {
	if dst.CanAddr() && src.CanAddr() && dst.UnsafeAddr() == src.UnsafeAddr() {
		return nil // copying a map onto itself; the fresh dst map would empty src too
	}
	if src.IsNil() {
		dst.Set(reflect.Zero(dst.Type()))
		return nil
	}
	if p.track && src.Len() > 0 {
		key, skip, err := ctx.enterAgg(aggKeyOf(src))
		if err != nil {
			return err
		}
		if skip {
			dst.Set(reflect.Zero(dst.Type()))
			return nil
		}
		defer ctx.leaveAgg(key)
	}
	if p.typed != nil && (dst.IsNil() || !ctx.SkipZeroFields) && p.typed(dst, src) {
		return nil
	}
	if dst.IsNil() || !ctx.SkipZeroFields {
		// Store into dst only after all entries are read so src stays intact if it reaches dst.
		m := reflect.MakeMapWithSize(dst.Type(), src.Len())
		if err := p.copyEntries(m, src, ctx); err != nil {
			return err
		}
		dst.Set(m)
		return nil
	}
	return p.copyEntries(dst, src, ctx)
}

func (p *mapPlan) copyEntries(dst, src reflect.Value, ctx *Context) (err error) {
	var kBuf, vBuf reflect.Value
	if p.keyBuf != nil && src.Len() > 0 {
		var h int
		kBuf, h = ctx.takeBuf(p.keyBuf)
		defer ctx.giveBuf(h)
	}
	if p.valBuf != nil && src.Len() > 0 {
		var h int
		vBuf, h = ctx.takeBuf(p.valBuf)
		defer ctx.giveBuf(h)
	}
	iter := src.MapRange()
	for iter.Next() {
		k, v := iterEntry(iter, kBuf, vBuf)
		if p.keyEntry != nil {
			if k, err = p.keyEntry.copy(k, ctx); err != nil {
				return err
			}
		}
		if p.valEntry != nil {
			if v, err = p.valEntry.copy(v, ctx); err != nil {
				return err
			}
		}
		dst.SetMapIndex(k, v)
	}
	return nil
}

// iterEntry reads the current entry into kBuf/vBuf when valid, else via the allocating accessors.
func iterEntry(iter *reflect.MapIter, kBuf, vBuf reflect.Value) (k, v reflect.Value) {
	if kBuf.IsValid() {
		kBuf.SetIterKey(iter)
		k = kBuf
	} else {
		k = iter.Key()
	}
	if vBuf.IsValid() {
		vBuf.SetIterValue(iter)
		v = vBuf
	} else {
		v = iter.Value()
	}
	return k, v
}

// pointerShaped reports whether MapIter can return values of t without allocating.
func pointerShaped(t reflect.Type) bool {
	switch t.Kind() { //nolint:exhaustive
	case reflect.Pointer, reflect.Map, reflect.Chan, reflect.Func, reflect.UnsafePointer:
		return true
	}
	return false
}

func (p *mapPlan) init(ctx *Context, dstType, srcType reflect.Type) error {
	srcKey, srcVal := srcType.Key(), srcType.Elem()
	dstKey, dstVal := dstType.Key(), dstType.Elem()

	if dstType == srcType {
		p.typed = typedMapFor(srcType)
	}
	needKey, needVal := true, true
	p.track = needsAggTrack(srcVal)
	if !pointerShaped(srcKey) {
		p.keyBuf = srcKey
	}
	if !pointerShaped(srcVal) {
		p.valBuf = srcVal
	}

	if scalarKinds&(1<<srcKey.Kind()) > 0 {
		if srcKey == dstKey {
			needKey = false
		} else if srcKey.ConvertibleTo(dstKey) {
			p.keyEntry = &mapEntryPlan{dstType: dstKey, elem: defaultConvertPlan}
			needKey = false
		}
	}
	if scalarKinds&(1<<srcVal.Kind()) > 0 {
		if srcVal == dstVal {
			needVal = false
		} else if srcVal.ConvertibleTo(dstVal) {
			p.valEntry = &mapEntryPlan{dstType: dstVal, elem: defaultConvertPlan}
			needVal = false
		}
	}

	if needKey {
		cp, err := resolvePlan(ctx, dstKey, srcKey)
		if err != nil {
			return err
		}
		p.keyEntry = &mapEntryPlan{dstType: dstKey, elem: cp}
	}
	if needVal {
		cp, err := resolvePlan(ctx, dstVal, srcVal)
		if err != nil {
			return err
		}
		p.valEntry = &mapEntryPlan{dstType: dstVal, elem: cp}
	}
	return nil
}

// mapEntryPlan copies a map key or value into a freshly allocated reflect.Value.
type mapEntryPlan struct {
	dstType reflect.Type
	elem    Plan
}

func (e *mapEntryPlan) copy(src reflect.Value, ctx *Context) (reflect.Value, error) {
	dst := reflect.New(e.dstType).Elem()
	return dst, copyPlanFresh(e.elem, dst, src, ctx)
}

// scratchBuf is a map-iteration buffer kept on a pooled Context.
type scratchBuf struct {
	t    reflect.Type
	v    reflect.Value
	busy bool
}

// maxScratchBufs bounds what a pooled Context retains; a linear scan beats a map at this size.
const maxScratchBufs = 16

// takeBuf returns a zeroed addressable value of type t and a handle for giveBuf (-1: not retained).
func (ctx *Context) takeBuf(t reflect.Type) (reflect.Value, int) {
	for i := range ctx.bufs {
		if b := &ctx.bufs[i]; !b.busy && b.t == t {
			b.busy = true
			return b.v, i
		}
	}
	v := reflect.New(t).Elem()
	if len(ctx.bufs) >= maxScratchBufs {
		return v, -1
	}
	ctx.bufs = append(ctx.bufs, scratchBuf{t: t, v: v, busy: true})
	return v, len(ctx.bufs) - 1
}

// giveBuf zeroes the buffer so the pooled Context does not pin source data, then frees it.
func (ctx *Context) giveBuf(i int) {
	if i < 0 {
		return
	}
	ctx.bufs[i].v.SetZero()
	ctx.bufs[i].busy = false
}
