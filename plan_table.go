package fastcopier

import (
	"reflect"
	"sync"
	"sync/atomic"
	"unsafe"
)

// planKey identifies a plan: the two types by address and the option flags it was built with.
type planKey struct {
	dst, src uintptr
	flags    uint8
}

func keyFor(dst, src reflect.Type, flags uint8) planKey {
	return planKey{dst: typePtr(dst), src: typePtr(src), flags: flags}
}

// typePtr returns the address of t's type descriptor, which is unique per type and never freed.
func typePtr(t reflect.Type) uintptr {
	type iface struct{ _, data uintptr }
	return (*iface)(unsafe.Pointer(&t)).data
}

func (k planKey) hash() uint64 {
	h := uint64(k.dst)*11400714819323198485 ^ uint64(k.src)*14029467366897019727 ^ uint64(k.flags)*374761393
	return h ^ h>>30
}

// planMode says how much of the Copy machinery a table hit needs.
type planMode uint8

const (
	modeCtx    planMode = iota // needs a pooled Context
	modeNoCtx                  // never reads the Context; call with nil
	modeAssign                 // plain dst.Set(src)
)

type tableEntry struct {
	key  planKey
	mode planMode
	plan plan // nil marks an empty slot
}

// planTable is an immutable open-addressing table (load <= 0.5); writers replace it.
type planTable struct {
	tag   string // default struct tag its plans were built with
	gen   uint64 // a new generation starts empty; plans of an older one are never added to it
	n     int
	slots []tableEntry
}

const minTableSize = 16 // a power of two, like every table size

var (
	plans   atomic.Pointer[planTable]
	plansMu sync.Mutex // serialises writers
)

func init() {
	plans.Store(&planTable{tag: DefaultTagName, slots: make([]tableEntry, minTableSize)})
}

// get is the lock-free hit path.
func (t *planTable) get(key planKey) *tableEntry {
	mask := uint64(len(t.slots) - 1)
	for i := key.hash() & mask; ; i = (i + 1) & mask {
		e := &t.slots[i]
		if e.plan == nil {
			return nil
		}
		if e.key == key {
			return e
		}
	}
}

func (t *planTable) put(e tableEntry) {
	mask := uint64(len(t.slots) - 1)
	i := e.key.hash() & mask
	for t.slots[i].plan != nil && t.slots[i].key != e.key {
		i = (i + 1) & mask
	}
	if t.slots[i].plan == nil {
		t.n++
	}
	t.slots[i] = e
}

// publishPlans adds built to the plans of generation gen and reports false if that generation has ended.
func publishPlans(gen uint64, built map[planKey]builtPlan) bool {
	plansMu.Lock()
	defer plansMu.Unlock()
	old := plans.Load()
	if old.gen != gen {
		return false
	}
	size := len(old.slots)
	for size < (old.n+len(built))*2 {
		size *= 2
	}
	next := &planTable{tag: old.tag, gen: gen, slots: make([]tableEntry, size)}
	for _, e := range old.slots {
		if e.plan != nil {
			next.put(e)
		}
	}
	for key, b := range built {
		next.put(tableEntry{key: key, mode: modeFor(b.plan), plan: b.plan})
	}
	plans.Store(next)
	return true
}

// resetPlans drops all plans: outer plans bake in nested plans, so a registry change must rebuild them.
func resetPlans() { resetPlansForTag("") }

// resetPlansForTag is resetPlans that also changes the default tag, unless tag is empty.
func resetPlansForTag(tag string) {
	plansMu.Lock()
	defer plansMu.Unlock()
	old := plans.Load()
	if tag == "" {
		tag = old.tag
	}
	plans.Store(&planTable{tag: tag, gen: old.gen + 1, slots: make([]tableEntry, minTableSize)})
}

// modeFor classifies a plan for calls without options.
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
