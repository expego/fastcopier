package fastcopier

import (
	"reflect"
	"slices"
	"sync"
	"unsafe"
)

// planKey uniquely identifies a plan for a (dstType, srcType, flags) triple.
type planKey struct {
	dstType reflect.Type
	srcType reflect.Type
	flags   uint8
	tagGen  uint32 // default-tag generation; see SetDefaultTagName
}

// planCache is the interface satisfied by both shardedCache (global, concurrent-safe)
// and simpleCache (per-call, lock-free).
type planCache interface {
	get(key planKey) plan
	// publish stores finished plans whose nested plans are all finished too.
	publish(epoch uint64, group []pendingPlan)
}

// pendingPlan is a plan that one Context is building; no other goroutine sees it before publish.
type pendingPlan struct {
	key  planKey
	plan plan // nil until its own init succeeded
	low  int  // oldest index in Context.pending this plan relies on
}

// ── Sharded plan cache (global) ───────────────────────────────────────────────

const numShards = 64

type planShard struct {
	mu sync.RWMutex
	m  map[planKey]plan
}

type shardedCache [numShards]planShard

func newShardedCache() *shardedCache {
	sc := &shardedCache{}
	for i := range sc {
		sc[i].m = make(map[planKey]plan, 4)
	}
	return sc
}

// typeHash returns a stable hash for a reflect.Type using its interface data pointer.
// reflect.Type values for the same type are always the same pointer, so this is
// both allocation-free and collision-free for distinct types.
func typeHash(t reflect.Type) uint64 {
	// reflect.Type is an interface; extract the data pointer for a stable identity hash.
	type iface struct{ _, data uintptr }
	p := (*iface)(unsafe.Pointer(&t))
	// Mix with a Fibonacci-hashing constant for good bit distribution.
	h := uint64(p.data) * 11400714819323198485
	return h ^ (h >> 30)
}

func (sc *shardedCache) shard(key planKey) *planShard {
	h := typeHash(key.dstType)*2654435761 ^ typeHash(key.srcType)*2246822519 ^ uint64(key.flags)*374761393
	return &sc[h&(numShards-1)]
}

func (sc *shardedCache) get(key planKey) plan {
	s := sc.shard(key)
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.m[key]
}

// publish skips plans whose build overlapped an invalidation. The check holds the shard lock:
// resetPlans bumps the epoch before it clears a shard, so it removes any plan stored just before.
func (sc *shardedCache) publish(epoch uint64, group []pendingPlan) {
	for i := range group {
		s := sc.shard(group[i].key)
		s.mu.Lock()
		if epoch%2 == 0 && planEpoch.Load() == epoch {
			s.m[group[i].key] = group[i].plan
		}
		s.mu.Unlock()
	}
}

func (sc *shardedCache) clear() {
	for i := range sc {
		sc[i].mu.Lock()
		sc[i].m = make(map[planKey]plan, 4)
		sc[i].mu.Unlock()
	}
}

var globalCache = newShardedCache()

// ── Simple per-call cache (lock-free) ─────────────────────────────────────────

// simpleCache serves one call that cannot use the global cache, so it needs no lock and no shards.
type simpleCache map[planKey]plan

func (c simpleCache) get(key planKey) plan { return c[key] }

func (c simpleCache) publish(_ uint64, group []pendingPlan) {
	for i := range group {
		c[group[i].key] = group[i].plan
	}
}

// Results of isFlatType, needsAggTrack and heldTypes per type, to avoid repeated field traversal.
var flatCache, aggCache, heldCache sync.Map

// isFlatType reports whether one reflect.Value.Set is a correct deep copy of t.
// Func fields count as flat because funcs are shared; slices, maps, pointers, interfaces and channels never do.
func isFlatType(t reflect.Type) bool { return memoByType(&flatCache, t, computeFlatType) }

// memoByType returns f(t), remembered in cache; f must depend on nothing but t.
func memoByType[V any](cache *sync.Map, t reflect.Type, f func(reflect.Type) V) V {
	if v, ok := cache.Load(t); ok {
		return v.(V)
	}
	result := f(t)
	cache.Store(t, result)
	return result
}

func computeFlatType(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Struct:
		for field := range t.Fields() {
			if !isFlatType(field.Type) {
				return false
			}
		}
		return true
	case reflect.Array:
		return isFlatType(t.Elem())
	default:
		return scalarKinds&(1<<t.Kind()) > 0
	}
}

var (
	// scalarKinds is a bitmask for O(1) primitive-kind checks.
	scalarKinds = func() uint32 {
		n := uint32(0)
		for _, k := range []reflect.Kind{
			reflect.Bool,
			reflect.String,
			reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
			reflect.Float32, reflect.Float64,
			reflect.Complex64, reflect.Complex128,
			reflect.Uintptr,
			// reflect.Func: functions are copied by reference (same as channels).
			// Including Func here lets isFlatType treat func fields as flat (no heap traversal needed).
			reflect.Func,
		} {
			n |= 1 << k
		}
		return n
	}()
)

const (
	// flagBit* are bit positions in Context.flags, which is part of every plan key; bits 0, 2, 4 and 6 are free.
	flagBitCopyBetweenPtrAndValue = 1
	flagBitIgnoreNonCopyableTypes = 3
	// flagBitSkipZeroFields separates cached plans for Merge/SkipZeroFields from
	// regular Copy plans.  The flat-struct fast path must be skipped when this flag
	// is set so that per-field zero checks are evaluated at runtime.
	flagBitSkipZeroFields = 5
	// flagBitPreserveSharing keeps sharing plans, which bypass registered copiers, apart from plain ones.
	flagBitPreserveSharing = 7
)

func (ctx *Context) prepare() {
	ts := defaultTagState.Load()
	ctx.defTag, ctx.tagGen = ts.name, ts.gen
	// Plans built under a per-call tag key or field mask must not land in the global cache, which is
	// keyed by neither.
	if ctx.UseGlobalCache && ctx.TagName == "" && ctx.fieldMask == nil {
		ctx.cache = globalCache
	} else {
		ctx.cache = make(simpleCache, 8)
	}

	// Built in a local and stored once: prepare must stay within the inlining budget.
	var f uint8
	if ctx.CopyBetweenPtrAndValue {
		f |= 1 << flagBitCopyBetweenPtrAndValue
	}
	if ctx.IgnoreNonCopyableTypes {
		f |= 1 << flagBitIgnoreNonCopyableTypes
	}
	if ctx.SkipZeroFields {
		f |= 1 << flagBitSkipZeroFields
	} else if ctx.PreserveSharing {
		f |= 1 << flagBitPreserveSharing
	}
	ctx.flags = f
}

// sharing reports whether this call preserves pointer sharing; Merge semantics take precedence.
func (ctx *Context) sharing() bool { return ctx.flags&(1<<flagBitPreserveSharing) != 0 }

func (ctx *Context) keyFor(dstType, srcType reflect.Type) planKey {
	return planKey{dstType: dstType, srcType: srcType, flags: ctx.flags, tagGen: ctx.tagGen}
}

// resolvePlan returns the plan for (dstType, srcType), building it on first use.
func resolvePlan(ctx *Context, dstType, srcType reflect.Type) (plan, error) {
	eligible := ctx.tableEligible()
	if eligible {
		if e := tableGet(dstType, srcType, ctx.flags, ctx.tagGen); e != nil {
			return e.plan, nil
		}
	}
	top := len(ctx.pending) == 0
	if top {
		ctx.epoch = planEpoch.Load() // before any registry or cache read, so a later invalidation is noticed
	}
	p, err := resolvePlanSlow(ctx, dstType, srcType)
	// Only outermost results are stored: nested builds would turn first use into repeated table copies.
	if err == nil && top && eligible {
		tableInsert(ctx.epoch, dstType, srcType, ctx.flags, ctx.tagGen, p)
	}
	return p, err
}

// tableEligible reports whether ctx's plans are fully described by the table key.
func (ctx *Context) tableEligible() bool {
	return ctx.fieldMask == nil && ctx.TagName == "" && ctx.cache == planCache(globalCache)
}

// registeredPlanFor finds a user-registered copier, which outranks the reflection engine.
// Merge, WithFields and sharing cannot be honoured by registered functions, so they skip it.
func registeredPlanFor(ctx *Context, dstType, srcType reflect.Type) (plan, bool) {
	if ctx.SkipZeroFields || ctx.fieldMask != nil || ctx.sharing() {
		return nil, false
	}
	p, ok := customRegistry.Load(customKey{dstType: dstType, srcType: srcType})
	if !ok || !registeredPlanApplies(p.(plan), ctx) {
		return nil, false
	}
	return p.(plan), true
}

// plainFlat reports whether one Set copies a t-to-t pair: t is flat and no registered copier applies to it or inside it.
// It is checked at every plan build and not remembered by type, as a copier can be registered at any time.
func (ctx *Context) plainFlat(t reflect.Type) bool {
	if !isFlatType(t) || !customRegistry.flat.Load() {
		return isFlatType(t)
	}
	if _, ok := registeredPlanFor(ctx, t, t); ok {
		return false
	}
	switch t.Kind() { //nolint:exhaustive
	case reflect.Array:
		return ctx.plainFlat(t.Elem())
	case reflect.Struct:
		for field := range t.Fields() {
			if (field.IsExported() || field.Anonymous) && !ctx.plainFlat(field.Type) {
				return false
			}
		}
	}
	return true
}

func resolvePlanSlow(ctx *Context, dstType, srcType reflect.Type) (plan, error) {
	if p, ok := registeredPlanFor(ctx, dstType, srcType); ok {
		return p, nil
	}

	key := ctx.keyFor(dstType, srcType)
	if p := ctx.cache.get(key); p != nil {
		return p, nil
	}

	dstKind, srcKind := dstType.Kind(), srcType.Kind()

	// Scalars and funcs — no caching needed (stateless singletons), except for the pointer a value is put behind.
	scalar := scalarKinds&(1<<srcKind) > 0
	if scalar && (dstKind != reflect.Pointer || !ctx.CopyBetweenPtrAndValue) {
		return resolveScalarPlan(ctx, dstType, srcType)
	}

	// Channel: share reference.
	if srcKind == reflect.Chan && dstKind == reflect.Chan && srcType.AssignableTo(dstType) {
		return defaultChanPlan, nil
	}

	// Interface dst / src: plans that dispatch at run time.
	if dstKind == reflect.Interface {
		fits := srcType.AssignableTo(dstType)
		if !fits && srcKind != reflect.Interface {
			return nonCopyable(ctx, dstType, srcType)
		}
		return &ifaceDstPlan{check: !fits}, nil
	}
	if srcKind == reflect.Interface {
		return &ifaceSrcPlan{}, nil
	}

	if i, ok := ctx.building[key]; ok {
		b := &ctx.pending[i]
		ctx.low = min(ctx.low, b.low)
		if b.plan != nil {
			return b.plan, nil
		}
		toValue := func(q pendingPlan) bool { return q.key.dstType.Kind() != reflect.Pointer }
		if srcKind != reflect.Pointer && !slices.ContainsFunc(ctx.pending[i:], toValue) {
			return nonCopyable(ctx, dstType, srcType) // type P *P never ends in a value
		}
		return &deferredPlan{dstType: dstType, srcType: srcType}, nil
	}
	return ctx.buildPending(key)
}

// buildPending builds key's plan and publishes it once everything it relies on is finished.
// Plans in a cycle wait for the oldest of them, as in Tarjan's algorithm; if that one fails, all are dropped.
func (ctx *Context) buildPending(key planKey) (plan, error) {
	idx, outerLow := len(ctx.pending), ctx.low
	if ctx.building == nil {
		ctx.building = make(map[planKey]int, 4)
	}
	ctx.building[key] = idx
	ctx.pending = append(ctx.pending, pendingPlan{key: key, low: idx})
	ctx.low = idx

	p, err := newPlan(ctx, key)
	if err == nil {
		ctx.pending[idx].plan, ctx.pending[idx].low = p, ctx.low
		if ctx.low < idx {
			ctx.low = min(ctx.low, outerLow)
			return p, nil
		}
		ctx.cache.publish(ctx.epoch, ctx.pending[idx:])
	}
	for i := idx; i < len(ctx.pending); i++ {
		delete(ctx.building, ctx.pending[i].key)
	}
	clear(ctx.pending[idx:]) // a pooled Context must not keep dropped plans alive
	ctx.pending, ctx.low = ctx.pending[:idx], outerLow
	return p, err
}

// newPlan builds the plan for a pair that has nested plans or is worth caching.
func newPlan(ctx *Context, key planKey) (plan, error) {
	dstKind, srcKind := key.dstType.Kind(), key.srcType.Kind()
	switch {
	case srcKind == reflect.Pointer || dstKind == reflect.Pointer:
		return newPointerPlan(ctx, key, dstKind, srcKind)
	case srcKind == reflect.Struct && dstKind == reflect.Struct:
		return newStructPlan(ctx, key)
	case srcKind == reflect.Struct && dstKind == reflect.Map:
		return initPlan(ctx, key, &structToMapPlan{})
	case srcKind == reflect.Map && dstKind == reflect.Map:
		return initPlan(ctx, key, &mapPlan{})
	case srcKind == reflect.Map && dstKind == reflect.Struct:
		return initPlan(ctx, key, &mapToStructPlan{})
	case isList(srcKind) && isList(dstKind):
		return initPlan(ctx, key, &slicePlan{})
	}
	return nonCopyable(ctx, key.dstType, key.srcType)
}

func isList(k reflect.Kind) bool { return k == reflect.Slice || k == reflect.Array }

// buildablePlan is a plan that resolves its nested plans in init.
type buildablePlan interface {
	plan
	init(ctx *Context, dstType, srcType reflect.Type) error
}

func initPlan(ctx *Context, key planKey, p buildablePlan) (plan, error) {
	if err := p.init(ctx, key.dstType, key.srcType); err != nil {
		return nil, err
	}
	return p, nil
}

// resolveScalarPlan handles scalar and func source types.
func resolveScalarPlan(ctx *Context, dstType, srcType reflect.Type) (plan, error) {
	if dstType == srcType {
		return defaultAssignPlan, nil
	}
	if srcType.ConvertibleTo(dstType) {
		if dstType.Kind() == reflect.Interface && !ctx.plainFlat(srcType) {
			return &ifaceDstPlan{}, nil
		}
		return defaultConvertPlan, nil
	}
	return nonCopyable(ctx, dstType, srcType)
}

// newPointerPlan handles pairs where at least one side is a pointer.
func newPointerPlan(ctx *Context, key planKey, dstKind, srcKind reflect.Kind) (plan, error) {
	switch {
	case srcKind == dstKind:
		return initPlan(ctx, key, &ptrPlan{})
	case !ctx.CopyBetweenPtrAndValue:
		return nonCopyable(ctx, key.dstType, key.srcType)
	case srcKind == reflect.Pointer:
		return initPlan(ctx, key, &derefPlan{})
	default:
		p := &addrPlan{}
		if err := p.init(ctx, key.dstType, key.srcType); err != nil || p.elem == plan(defaultSkipPlan) {
			return p.elem, err // a skipped value must not leave a pointer to nothing
		}
		return p, nil
	}
}

// newStructPlan handles struct → struct.
func newStructPlan(ctx *Context, key planKey) (plan, error) {
	dstType, srcType := key.dstType, key.srcType
	// Reflection cannot set unexported fields one by one, so all-unexported types are copied whole.
	if dstType == srcType && isOpaqueStruct(srcType) {
		return defaultOpaquePlan, nil
	}
	// A flat type has no heap-allocated fields, so one Set is a correct deep copy.
	// Merge, WithFields and tags decide per field, so they cannot use it.
	if dstType == srcType && ctx.plainFlat(srcType) &&
		ctx.flags&(1<<flagBitSkipZeroFields) == 0 &&
		ctx.fieldMask == nil &&
		!typeHasTag(srcType, ctx.effectiveTagName(), make(map[reflect.Type]bool)) {
		return defaultAssignPlan, nil
	}

	return initPlan(ctx, key, &structPlan{})
}

func nonCopyable(ctx *Context, dstType, srcType reflect.Type) (plan, error) {
	if ctx.IgnoreNonCopyableTypes {
		return defaultSkipPlan, nil
	}
	return nil, newCopyError(ErrTypeNonCopyable, srcType, dstType)
}
