package fastcopier

import "reflect"

// mapPlan copies map → map into a fresh dst map; only Merge keeps existing dst entries.
type mapPlan struct {
	keyEntry *mapEntryPlan
	valEntry *mapEntryPlan
	track    bool // values can lead back to this map without a pointer
	checkKey bool // a copied key can hold an unhashable value in an interface
	mayDrop  bool // WithIgnoreNonCopyableTypes can skip a key or value, which leaves its entry out
	// keyBuf/valBuf are set when MapIter.Key/Value would allocate per entry, so one reused buffer is cheaper.
	keyBuf, valBuf reflect.Type
	typed          typedMapFn // native copier for common flat map types
}

func (p *mapPlan) Copy(dst, src reflect.Value, ctx *copyCtx) error {
	if dst.CanAddr() && src.CanAddr() && dst.UnsafeAddr() == src.UnsafeAddr() { // sameAddr, which is too big to inline
		return nil // copying a map onto itself; the fresh dst map would empty src too
	}
	if src.IsNil() {
		dst.SetZero()
		return nil
	}
	if p.track && src.Len() > 0 {
		key := listKey(src)
		if !ctx.enter(key) {
			return ctx.cut(key, dst)
		}
		defer ctx.leave(key)
	}
	if p.typed != nil && (dst.IsNil() || !ctx.skipZeroFields) && p.typed(dst, src) {
		return nil
	}
	if !dst.IsNil() && ctx.skipZeroFields {
		return p.copyEntries(dst, src, ctx)
	}
	m := reflect.MakeMapWithSize(dst.Type(), src.Len())
	if err := p.copyEntries(m, src, ctx); err != nil {
		return err
	}
	dst.Set(m) // only now: src may reach dst
	return nil
}

func (p *mapPlan) copyEntries(dst, src reflect.Value, ctx *copyCtx) (err error) {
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
		if p.mayDrop && (p.keyEntry.drops(k, ctx) || p.valEntry.drops(v, ctx)) {
			continue
		}
		if p.keyEntry != nil {
			if k, err = p.keyEntry.copy(k, ctx); err != nil {
				return err
			}
			if p.checkKey && !hashable(k) {
				if _, err = nonCopyable(ctx, k.Type(), src.Type().Key()); err != nil {
					return ctx.own(err)
				}
				continue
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

// hashable reports whether a value of a map key type can be a key, which depends on the values in its interfaces.
// Value.Comparable judges an array by its elements, so it accepts an empty one of an unhashable type.
func hashable(v reflect.Value) bool {
	switch v.Kind() { //nolint:exhaustive
	case reflect.Interface:
		return v.IsNil() || v.Elem().Type().Comparable() && hashable(v.Elem())
	case reflect.Struct:
		for i := range v.NumField() {
			if !hashable(v.Field(i)) {
				return false
			}
		}
	case reflect.Array:
		for i := 0; i < v.Len() && needsAggTrack(v.Type().Elem()); i++ {
			if !hashable(v.Index(i)) {
				return false
			}
		}
	}
	return true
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

func (p *mapPlan) init(ctx *copyCtx, dstType, srcType reflect.Type) (err error) {
	srcKey, srcVal := srcType.Key(), srcType.Elem()

	if dstType == srcType && ctx.plainFlat(srcKey) && ctx.plainFlat(srcVal) {
		p.typed = typedMaps[srcType]
	}
	p.track = needsAggTrack(srcVal)
	p.checkKey = needsAggTrack(dstType.Key()) // also for one key type, as a registered copier may fill the interface
	if !pointerShaped(srcKey) {
		p.keyBuf = srcKey
	}
	if !pointerShaped(srcVal) {
		p.valBuf = srcVal
	}
	if p.keyEntry, err = newMapEntryPlan(ctx, dstType.Key(), srcKey); err != nil {
		return err
	}
	p.valEntry, err = newMapEntryPlan(ctx, dstType.Elem(), srcVal)
	p.mayDrop = p.keyEntry != nil && p.keyEntry.mayDrop || p.valEntry != nil && p.valEntry.mayDrop
	return err
}

// mapEntryPlan copies a map key or value into a freshly allocated reflect.Value.
type mapEntryPlan struct {
	dstType reflect.Type
	elem    plan
	mayDrop bool
}

// newMapEntryPlan returns nil when src can go into the map as it is.
func newMapEntryPlan(ctx *copyCtx, dstType, srcType reflect.Type) (*mapEntryPlan, error) {
	cp, err := resolvePlan(ctx, dstType, srcType)
	if err != nil || cp == plan(defaultAssignPlan) {
		return nil, err
	}
	return &mapEntryPlan{dstType: dstType, elem: cp, mayDrop: mayDrop(ctx, cp)}, nil
}

// drops reports whether src would be skipped, so that it must get no map entry.
func (e *mapEntryPlan) drops(src reflect.Value, ctx *copyCtx) bool {
	return e != nil && e.mayDrop && drops(ctx, e.elem, e.dstType, src)
}

func (e *mapEntryPlan) copy(src reflect.Value, ctx *copyCtx) (reflect.Value, error) {
	dst := reflect.New(e.dstType).Elem()
	return dst, ctx.copyDetached(e.elem, dst, src)
}

// scratchBuf is a map-iteration buffer kept on a pooled copyCtx.
type scratchBuf struct {
	t    reflect.Type
	v    reflect.Value
	busy bool
}

// maxScratchBufs bounds what a pooled copyCtx retains; a linear scan beats a map at this size.
const maxScratchBufs = 16

// takeBuf returns a zeroed addressable value of type t and a handle for giveBuf (-1: not retained).
func (ctx *copyCtx) takeBuf(t reflect.Type) (reflect.Value, int) {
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

// giveBuf zeroes the buffer so the pooled copyCtx does not pin source data, then frees it.
func (ctx *copyCtx) giveBuf(i int) {
	if i < 0 {
		return
	}
	ctx.bufs[i].v.SetZero()
	ctx.bufs[i].busy = false
}
