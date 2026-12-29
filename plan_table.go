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
	modeCtx    planMode = iota // needs a pooled copyCtx
	modeNoCtx                  // never reads the copyCtx; call with nil
	modeAssign                 // plain dst.Set(src)
)

// tableEntry is immutable once it is in a table.
type tableEntry struct {
	key  planKey
	mode planMode
	plan plan
}

// planTable is an open-addressing table (load <= 0.5) that only gains entries; growing or resetting replaces it.
type planTable struct {
	tag   string // default struct tag its plans were built with
	gen   uint64 // a new generation starts empty; plans of an older one are never added to it
	n     int    // guarded by plansMu
	slots []atomic.Pointer[tableEntry]
}

const minTableSize = 16 // a power of two, like every table size

var (
	plans   atomic.Pointer[planTable]
	plansMu sync.Mutex // serialises writers
)

func init() {
	plans.Store(newPlanTable(DefaultTagName, 0, minTableSize))
}

func newPlanTable(tag string, gen uint64, size int) *planTable {
	return &planTable{tag: tag, gen: gen, slots: make([]atomic.Pointer[tableEntry], size)}
}

// get is the lock-free hit path.
func (t *planTable) get(key planKey) *tableEntry {
	mask := uint64(len(t.slots) - 1)
	for i := key.hash() & mask; ; i = (i + 1) & mask {
		e := t.slots[i].Load()
		if e == nil || e.key == key {
			return e
		}
	}
}

// put adds an entry whose key is not in t yet; t must have room for it.
func (t *planTable) put(e *tableEntry) {
	mask := uint64(len(t.slots) - 1)
	i := e.key.hash() & mask
	for t.slots[i].Load() != nil {
		i = (i + 1) & mask
	}
	t.slots[i].Store(e)
	t.n++
}

// grown returns a copy of t with twice the slots.
func (t *planTable) grown() *planTable {
	next := newPlanTable(t.tag, t.gen, 2*len(t.slots))
	for i := range t.slots {
		if e := t.slots[i].Load(); e != nil {
			next.put(e)
		}
	}
	return next
}

// publishPlans adds built to ref's plans of generation gen and reports false if that generation has ended.
// Copies may see only some of the plans, so every plan must be complete before the first one is added.
func publishPlans(ref *atomic.Pointer[planTable], gen uint64, built map[planKey]builtPlan) bool {
	plansMu.Lock()
	defer plansMu.Unlock()
	global := plans.Load()
	if global.gen != gen {
		return false
	}
	old := ref.Load()
	t := old
	if t == nil || t.gen != gen { // only a WithFieldTags table can lag behind the global one
		t = newPlanTable(global.tag, gen, minTableSize)
	}
	for key, b := range built {
		// A masked plan's key does not say which fields; a taken key means another call built the plan first.
		if key.flags&(1<<flagBitFieldMask) != 0 || t.get(key) != nil {
			continue
		}
		if (t.n+1)*2 > len(t.slots) {
			t = t.grown()
		}
		t.put(&tableEntry{key: key, mode: modeFor(b.plan), plan: b.plan})
	}
	if t != old {
		ref.Store(t)
	}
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
	plans.Store(newPlanTable(tag, old.gen+1, minTableSize))
}

// modeFor classifies a plan for calls without options.
func modeFor(p plan) planMode {
	switch p.(type) {
	case assignPlan, opaquePlan:
		return modeAssign
	case convertPlan, chanPlan:
		return modeNoCtx
	}
	if f, ok := p.(interface{ ctxFree() bool }); ok && f.ctxFree() {
		return modeNoCtx
	}
	return modeCtx
}
