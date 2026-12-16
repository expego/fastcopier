# FastCopier — Architecture & Algorithm

## Overview

FastCopier is a two-phase deep-copy engine:

1. **Plan phase** — inspect source/destination types once, build a tree of `plan` objects, cache it.
2. **Execute phase** — on every subsequent call, just run the cached plan tree against live values.

---

## Entry Point Flow

```
fastcopier.Copy(&dst, src)
        │
        ▼
validateAndDeref()
  ├── dst must be non-nil pointer        → ErrValueInvalid / ErrTypeInvalid
  ├── src must be non-nil                → ErrValueInvalid
  └── dereference src pointer once       → srcVal (never a pointer)
        │
        ▼
ctxPool.Get()  ←──────────────────────────────────────────────┐
  └── ctx.prepare()                                            │
        ├── ctx.flags  (bitmask: CopyBetweenPtrAndValue,       │
        │               IgnoreNonCopyableTypes, SkipZeroFields,│
        │               PreserveSharing)                       │
        └── ctx.cache  (globalCache or per-call simpleCache)    │
              │                                                 │
              ▼                                                 │
        resolvePlan(ctx, dstType, srcType)  ◄── cache hit?     │
              │                                                 │
              ▼                                                 │
        plan.Copy(dstVal, srcVal, ctx)                         │
              │                                                 │
              ▼                                                 │
        ctx.reset() → ctxPool.Put(ctx) ────────────────────────┘
```

---

## Plan Resolution Tree

`resolvePlan` is called recursively during **plan-build time** only (not at copy time).
Each node type is resolved once and cached under `(dstType, srcType, flags)`.

```
resolvePlan(dstType, srcType)
│
├── Registered copier?  ──────────────────► registered function (zero reflection)
│
├── Cache hit?  ───────────────────────────► cached plan  (O(1) sharded RW lock)
│
├── src is scalar / func
│   ├── dstType == srcType  ───────────────► assignPlan
│   └── ConvertibleTo       ───────────────► convertPlan
│
├── src is Chan  ──────────────────────────► chanPlan  (shared reference)
│
├── dst is Interface  ─────────────────────► ifaceDstPlan
│   └── at copy time: clone concrete value into interface
│
├── src is Interface  ─────────────────────► ifaceSrcPlan
│   └── at copy time: unwrap, dispatch to concrete plan
│
├── src/dst is Pointer
│   ├── *T → *T   ────────────────────────► ptrPlan  (fresh dst pointee, cycle check)
│   ├── *T → V    ─── CopyBetweenPtr? ───► derefPlan
│   └── V  → *T   ─── CopyBetweenPtr? ───► addrPlan (alloc *T, copy V in)
│
├── src is Slice / Array
│   ├── same flat elem type  ─────────────► slicePlan{bulkCopy: true}
│   │   └── reflect.Copy (single memcpy)
│   └── complex elem type   ─────────────► slicePlan{bulkCopy: false}
│       └── per-element resolvePlan(elem)
│
├── src is Struct
│   ├── dst is Struct
│   │   ├── same type + flat + no options ► assignPlan  (single Set = deep copy)
│   │   └── otherwise  ──────────────────► structPlan
│   │       └── per-field fieldPlan list
│   └── dst is Map   ────────────────────► structToMapPlan
│       └── per-field field2MapPlan list
│
└── src is Map
    ├── dst is Map    ───────────────────► mapPlan
    └── dst is Struct ───────────────────► mapToStructPlan
        └── per-key val2FieldPlan list
```

---

## Struct Copy: Field Matching

When `structPlan.init` runs, it builds a field list once per `(dstType, srcType)` pair:

```
parseStructFields(srcType)          parseStructFields(dstType)
       │                                      │
       ▼                                      ▼
 src structFields                 dst structFields
 (list and map[key]*fieldMeta)    (list and map[key]*fieldMeta)
       │                                      │
       └──────────────── match by key ────────┘
                               │
               ┌───────────────┼───────────────────┐
               │               │                   │
          same flat type   scalar convert    recurse resolvePlan
               │               │                   │
          fieldPlan         fieldPlan           fieldPlan
         (elem=nil,        (elem=convert)    (elem=inner plan)
          single Set)
```

**Key resolution order:**
1. Struct tag `fastcopier:"name"` overrides field name
2. `fastcopier:"-"` skips the field entirely
3. Embedded struct fields are promoted level by level: the shallowest wins, two at one depth are ambiguous
4. An embedded struct that matches as a whole is copied before its promoted fields

---

## Plan Types Reference

| Plan | Source → Dest | Allocates? | Notes |
|------|--------------|:----------:|-------|
| `assignPlan` | T → T | No | Single `Set` call |
| `convertPlan` | T → U | No | `src.Convert(dstType)` |
| `chanPlan` | chan → chan | No | Shared reference |
| `skipPlan` | any → any | No | No-op |
| `ptrPlan` | \*T → \*T | Every call (Merge: only if nil; sharing: once per src pointee) | Circular-ref guard, or memo with `WithPreserveSharing` |
| `derefPlan` | \*T → V | No | Dereferences src |
| `addrPlan` | V → \*T | Every call (Merge: only if nil) | Allocates \*T |
| `deferredPlan` | T → T | No | Breaks build-time cycles |
| `ifaceSrcPlan` | iface → T | No | Runtime dispatch |
| `ifaceDstPlan` | T → iface | Clone alloc | Clones concrete value |
| `slicePlan` (bulk) | []T → []T | Only if cap insufficient | `reflect.Copy` |
| `slicePlan` (elem) | []S → []D | Only if cap insufficient | Per-element |
| `structPlan` | S → D | No | Per-field list |
| `mapPlan` | map → map | Yes | New map every time |
| `structToMapPlan` | S → map | Yes | New map every time |
| `mapToStructPlan` | map → S | No | Per-key dispatch |

---

## Caching Architecture

```
┌─────────────────────────────────────────────────────┐
│              globalCache (shardedCache)              │
│                                                      │
│  64 shards, each:  sync.RWMutex + map[planKey]plan  │
│                                                      │
│  planKey = (dstType, srcType, flags uint8)           │
│                                                      │
│  hash = typeHash(dst) * A                            │
│       ^ typeHash(src) * B                            │
│       ^ uint64(flags) * C        → shard index       │
│                                                      │
│  typeHash: Fibonacci hash of reflect.Type data ptr   │
│  → allocation-free, collision-free for distinct types │
└─────────────────────────────────────────────────────┘

  WithTagName / WithFields?          ctx.UseGlobalCache = false
       │                                      │
       └──────────────────────────────────────┘
                          │
                          ▼
              simpleCache (plain map, per-call)
```

---

## Context Lifecycle & sync.Pool

```
ctxPool (sync.Pool)        mergeCtxPool (sync.Pool)
      │                            │
      │  Copy() / Clone()          │  Merge() fast path
      ▼                            ▼
  ctx = pool.Get()            ctx = pool.Get()
  ctx.prepare()               ctx.SkipZeroFields = true
      │                       ctx.prepare()
      │                            │
      ├── plan build / execute ────┤
      │                            │
  ctx.reset()  ◄──────────────────┘
  pool.Put(ctx)
      │
      ▼
  zero allocations on repeated calls (structs & slices)
```

`ctx.reset()` is the single source of truth for defaults — it clears **all** fields so no stale state leaks between callers sharing the pool.

---

## Circular Reference Detection

```
ptrPlan.Copy(dst, src)
      │
      ▼
checkCircularRef(src, ctx)
      │
      ├── src.IsNil? → skip
      │
      ├── ptr = src.Pointer()
      │
      ├── ctx.visited[ptr]?  ← nil-map read is safe (returns false)
      │       │
      │   ┌───┴──────────────────────────────────┐
      │   │ cycle detected                       │
      │   ├── CircularRefSkip → dst = zero, nil  │
      │   └── CircularRefError → ErrCircularReference
      │
      ├── ctx.visited == nil? → lazy alloc map[uintptr]bool
      │
      ├── ctx.visited[ptr] = true
      │
      └── defer delete(ctx.visited, ptr)  ← unwind on return
```

`visited` is **lazily allocated** — the map is only created when the first pointer is encountered, not on every `Copy` call.

### Sharing preservation (`WithPreserveSharing`)

With the option on, `prepare` sets `flagBitPreserveSharing`, so these plans are cached apart from plain ones
and `resolvePlan` skips registered copiers. `ptrPlan` then skips `visited` and uses `ctx.memo`, keyed by
`(src address, src type, dst type)`: a hit reuses the dst pointer; a miss allocates the dst pointee and records
it *before* recursing, so a cycle closes on the in-progress copy. `Copy` seeds the memo with `&src → &dst`
when `src` is passed by pointer. `reset` clears the memo (or drops it above `maxPooledMemo` entries).
Merge (`SkipZeroFields`) never sets the flag.

---

## Flat-Type Fast Paths

FastCopier detects structs/slices that contain no heap-allocated fields at plan-build time:

```
isFlatType(T)?   (cached in flatCache sync.Map)
      │
      ├── scalar / func kind  →  true
      ├── array               →  isFlatType(elem)
      ├── struct              →  all fields flat?
      └── slice/map/ptr/iface →  false

Fast paths enabled when isFlatType:
  ┌──────────────────────────────────────────────────┐
  │  struct copy: single reflect.Value.Set()         │
  │  (same type + flat + no SkipZeroFields/fieldMask)│
  └──────────────────────────────────────────────────┘
  ┌──────────────────────────────────────────────────┐
  │  slice copy: single reflect.Copy()               │
  │  (same elem type + flat → one memcpy)            │
  └──────────────────────────────────────────────────┘
```

---

## Key Optimisations Summary

| Optimisation | Where | Effect |
|---|---|---|
| Plan cache (64 shards) | `engine.go` | Build plan once, reuse forever |
| `sync.Pool` for `Context` | `fastcopier.go` | Zero per-call heap allocation |
| Dedicated `mergeCtxPool` | `fastcopier.go` | `Merge` avoids `[]Option` alloc |
| Flat-struct `Set` fast path | `engine.go` | N field ops → 1 `Set` |
| Flat-slice `reflect.Copy` | `plan_slice.go` | N elem ops → 1 memcpy |
| In-place slice resize | `plan_slice.go` | Reuse backing array if cap sufficient |
| Lazy `visited` map | `plans.go` | No alloc unless cycle encountered |
| Upfront src deref | `fastcopier.go` | Eliminates `ptr2ValueCopier` wrapper |
| Fibonacci hash sharding | `engine.go` | Low-contention concurrent cache reads |
| `RegisterCopier` / codegen | `registry.go` | Bypasses reflection entirely |
