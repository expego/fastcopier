package fastcopier

import (
	"reflect"
	"sync"
	"sync/atomic"
)

// planMode says how much of the Copy machinery a table hit needs.
type planMode uint8

const (
	modeCtx     planMode = iota // needs a pooled Context
	modeNoCtx                   // never reads the Context; call with nil
	modeAssign                  // plain dst.Set(src)
	modeBridged                 // genrt bridgedPlan; call copyFn directly
)

// defaultFlags is ctx.flags of an option-free call.
const defaultFlags uint8 = 1 << flagBitCopyBetweenPtrAndValue

type tableEntry struct {
	dst, src reflect.Type
	flags    uint8
	tagGen   uint32
	mode     planMode
	plan     plan // nil marks an empty slot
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
	planEpoch atomic.Uint64 // bumped on every invalidation; inserts from an older epoch are dropped
)

func tableHash(dst, src reflect.Type, flags uint8, tagGen uint32) uint64 {
	return typeHash(dst)*2654435761 ^ typeHash(src)*2246822519 ^ uint64(flags)*374761393 ^ uint64(tagGen)*668265263
}

// tableGet is the lock-free hit path: one atomic load and a short probe.
func tableGet(dst, src reflect.Type, flags uint8, tagGen uint32) *tableEntry {
	t := tablePtr.Load()
	if t == nil {
		return nil
	}
	for i := tableHash(dst, src, flags, tagGen) & t.mask; ; i = (i + 1) & t.mask {
		e := &t.slots[i]
		if e.plan == nil {
			return nil
		}
		if e.dst == dst && e.src == src && e.flags == flags && e.tagGen == tagGen {
			return e
		}
	}
}

// lookupDefault finds the plan for an option-free call.
func lookupDefault(dst, src reflect.Type) *tableEntry {
	return tableGet(dst, src, defaultFlags, defaultTagState.Load().gen)
}

// tableInsert publishes p unless an invalidation happened since epoch was read.
func tableInsert(epoch uint64, dst, src reflect.Type, flags uint8, tagGen uint32, p plan) {
	tableMu.Lock()
	defer tableMu.Unlock()
	if planEpoch.Load() != epoch {
		return
	}
	e := tableEntry{dst: dst, src: src, flags: flags, tagGen: tagGen, plan: p}
	if flags == defaultFlags {
		e.mode = modeFor(p)
	}
	old := tablePtr.Load()
	size := 16
	if old != nil {
		size = len(old.slots)
		if (old.n+1)*2 > size {
			size *= 2
		}
	}
	next := &planTable{mask: uint64(size - 1), slots: make([]tableEntry, size)}
	if old != nil {
		for i := range old.slots {
			if old.slots[i].plan != nil {
				next.put(old.slots[i])
			}
		}
	}
	next.put(e)
	tablePtr.Store(next)
}

func (t *planTable) put(e tableEntry) {
	i := tableHash(e.dst, e.src, e.flags, e.tagGen) & t.mask
	for ; t.slots[i].plan != nil; i = (i + 1) & t.mask {
		if s := &t.slots[i]; s.dst == e.dst && s.src == e.src && s.flags == e.flags && s.tagGen == e.tagGen {
			*s = e
			return
		}
	}
	t.slots[i] = e
	t.n++
}

// invalidatePlans drops the table; callers change the registry or plan cache first.
func invalidatePlans() {
	tableMu.Lock()
	planEpoch.Add(1)
	tablePtr.Store(nil)
	tableMu.Unlock()
}

// modeFor classifies plans under default flags.
func modeFor(p plan) planMode {
	switch q := p.(type) {
	case assignPlan, opaquePlan:
		return modeAssign
	case convertPlan, chanPlan:
		return modeNoCtx
	case *bridgedPlan:
		if q.noCtx {
			return modeNoCtx
		}
		return modeBridged
	}
	if f, ok := p.(interface{ ctxFree() bool }); ok && f.ctxFree() {
		return modeNoCtx
	}
	return modeCtx
}
