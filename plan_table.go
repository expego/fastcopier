package fastcopier

import (
	"reflect"
	"sync"
	"sync/atomic"
)

// planMode says how much of the Copy machinery a table hit needs.
type planMode uint8

const (
	modeCtx    planMode = iota // needs a pooled Context
	modeNoCtx                  // never reads the Context; call with nil
	modeAssign                 // plain dst.Set(src)
)

// defaultFlags is ctx.flags of an option-free call.
const defaultFlags uint8 = 1 << flagBitCopyBetweenPtrAndValue

type tableEntry struct {
	key  planKey
	mode planMode
	plan plan // nil marks an empty slot
}

// planTable is an immutable open-addressing table (load <= 0.5); writers copy it.
type planTable struct {
	mask  uint64
	n     int
	slots []tableEntry
}

var (
	tablePtr  atomic.Pointer[planTable]
	tableMu   sync.Mutex
	planEpoch atomic.Uint64 // counts invalidations; plans of an older epoch are never published
)

func (k planKey) hash() uint64 {
	return typeHash(k.dstType)*2654435761 ^ typeHash(k.srcType)*2246822519 ^ uint64(k.flags)*374761393 ^ uint64(k.tagGen)*668265263
}

// tableGet is the lock-free hit path: one atomic load and a short probe.
func tableGet(key planKey) *tableEntry {
	t := tablePtr.Load()
	if t == nil {
		return nil
	}
	for i := key.hash() & t.mask; ; i = (i + 1) & t.mask {
		e := &t.slots[i]
		if e.plan == nil {
			return nil
		}
		if e.key == key {
			return e
		}
	}
}

// lookupDefault finds the plan for an option-free call.
func lookupDefault(dst, src reflect.Type) *tableEntry {
	return tableGet(planKey{dst, src, defaultFlags, defaultTagState.Load().gen})
}

// publishPlans adds built to the table, unless an invalidation happened since epoch was read; then it reports false.
func publishPlans(epoch uint64, built map[planKey]builtPlan) bool {
	tableMu.Lock()
	defer tableMu.Unlock()
	if planEpoch.Load() != epoch {
		return false
	}
	old := tablePtr.Load()
	if old == nil {
		old = &planTable{}
	}
	size := max(16, len(old.slots))
	for size < (old.n+len(built))*2 {
		size *= 2
	}
	next := &planTable{mask: uint64(size - 1), slots: make([]tableEntry, size)}
	for _, e := range old.slots {
		if e.plan != nil {
			next.put(e)
		}
	}
	for key, b := range built {
		next.put(tableEntry{key: key, mode: modeFor(b.plan), plan: b.plan})
	}
	tablePtr.Store(next)
	return true
}

func (t *planTable) put(e tableEntry) {
	i := e.key.hash() & t.mask
	for t.slots[i].plan != nil && t.slots[i].key != e.key {
		i = (i + 1) & t.mask
	}
	if t.slots[i].plan == nil {
		t.n++
	}
	t.slots[i] = e
}

// resetPlans drops all cached plans: outer plans bake in nested plans, so a registry change must rebuild them.
func resetPlans() {
	tableMu.Lock()
	defer tableMu.Unlock()
	planEpoch.Add(1)
	tablePtr.Store(nil)
}

// modeFor classifies plans under default flags.
func modeFor(p plan) planMode {
	switch p.(type) {
	case assignPlan, opaquePlan:
		return modeAssign
	case convertPlan, chanPlan:
		return modeNoCtx
	}
	if f, ok := p.(interface{ CtxFree() bool }); ok && f.CtxFree() {
		return modeNoCtx
	}
	return modeCtx
}
