# FastCopier Architecture

For developers who change the engine.

The engine builds a tree of plans once per type pair, stores it in a table, and runs it on every later call.

## One `Copy` call

1. `Copy` calls `copyRoot`. `validateAndDeref` checks that dst is a non-nil pointer and src is non-nil, then dereferences both once.
2. With no options, `copyRoot` looks up `(dst type, src type, defaultFlags)` in the plan table without a lock.
   A hit has a mode: `modeAssign` is a plain `Set`, `modeNoCtx` runs the plan with a nil copyCtx, `modeCtx` goes on.
3. Otherwise `newCall` takes a `copyCtx` from `ctxPool`, applies the options and calls `prepare`.
   `prepare` computes the plan flags and notes the table generation.
4. With no plan yet, `resolvePlan` finds or builds one (see below).
5. `plan.Copy(dst, src, ctx)` does the work. `Clone` and `Map` call `copyRoot` with `fresh` set, because their dst is new; it runs `copyDetached`.
6. `ctx.release` runs `reset` and returns the copyCtx to the pool; after a panic neither happens. `reset` clears the options and every reference to the call's values.
   It keeps scratch memory (`bufs`, `spans`), what `prepare` sets anew (`private`, `planGen`) and what the call itself puts back (`guard`, `building`).

`Clone` has two more shortcuts: a flat tag-free type returns its argument, and a registered T-to-T copier is called directly.
`Merge` is `Copy` with `WithSkipZeroFields(true)`.

## Files

- `fastcopier.go`: public API, `copyCtx`, options, pool, `copyRoot`.
- `engine.go`: plan flags, `resolvePlan`, `buildPlan`, `newPlan` (picks the plan kind), flat checks.
- `plan_table.go`: the plan table and its publish and reset.
- `plans.go`: leaf, pointer, interface and deferred plans; cycle path and sharing memo.
- `plan_struct.go`: `structPlan`, `fieldPlan`, whole-struct and fresh copies, tag searches.
- `plan_slice.go`: `slicePlan`, slice reuse and resize.
- `merge_watch.go`: ends a `Merge` that adds to its own src.
- `slice_guard.go`: finds dst arrays shared with other slices of the call.
- `plan_typed.go`: native copiers for common flat slice and map types and for pointers to scalars.
- `plan_map.go`, `plan_struct_to_map.go`, `plan_map_to_struct.go`: map plans.
- `fields.go`: field keys, tags, embedded promotion (`parseStructFields`).
- `field_tags.go`: `TagsFor`, `WithFieldTags` and the option's plan table.
- `inspect.go`: `Inspect`, which walks a built plan.
- `register.go`: `RegisterCopier` and its registry.
- `errors.go`: sentinel errors and `CopyError`.
- `internal/fuzzref/`: reference deep copy for fuzzing.
- `benchmarks/`: competitor benchmarks, a separate module.

## Plan table

The table `plans` is an atomic pointer to an open-addressing table of immutable entries.
A key is `planKey`: the address of each type descriptor plus `flags`.
Flags hold `copyBetweenPtrAndValue`, `ignoreNonCopyableTypes`, `skipZeroFields`, `preserveSharing`, `nilOnZero` and whether a field mask applies.
A tag name is not in the key, so `WithTagName` makes the call private: it neither reads nor publishes the table.
`WithFields` selects fields of the outermost struct reached from the root through pointers, slices and arrays, also when the other side is a map. The plans down to it carry the mask bit and are never published.
The bit and the mask are dropped for that struct's fields, for map → map values, and after the root plan is resolved (interfaces), so everything deeper uses the shared plans.
A build that applied the mask nowhere (`maskUsed`) is an error in `resolveRoot`, as the copy would take every field. A pair that is skipped as non-copyable counts as applied (`skipsPair`).

```
resolvePlan(key)
  table hit (same generation)?  -> return it
  in ctx.built?                 -> return its deferredPlan stand-in
  else buildPlan -> newPlan -> nested resolvePlan calls
       outermost build ends -> finish() every structPlan -> publishPlans
```

How a build publishes:

- A build keeps its plans in `ctx.built`, not in the table. Nothing is visible to other calls until the outermost build ends.
- A type that refers back to itself finds its own key in `ctx.built`. It gets a `deferredPlan`, which is pointed at the real plan when that build ends.
  This is how recursive types work.
- If a build fails, its plan and all later ones of the same build are dropped.
- `finish` fills in the fields that need the whole build (`pure`, `dynFresh`, `nested`). Then `publishPlans` adds every plan under `plansMu`.
  A table at half load is replaced by a table twice as big.
- `publishPlans` refuses if the table generation changed since `prepare`. The plans are then used once and dropped.

What invalidates plans: `resetPlans` starts a new, empty table with the next generation. Outer plans hold their nested plans, so no plan is kept.
It runs on every registered copier (`customRegistry.Store`) and on `ClearCache`; `SetDefaultTagName` does the same and also changes the default tag.
A copy that already runs keeps its old plans.

Each `WithFieldTags` value has its own table, because its tags are not in the key. Calls with it read and publish that table only; masked and private calls behave as above.
The value is shared by goroutines, so `publishPlans` writes it under `plansMu` too. It is stamped with the global generation and default tag, is read only while the global table is still in the call's generation,
and is replaced at the first publish of a newer one. So everything that resets `plans` invalidates it.
Virtual tags reach only the dst fields of a listed struct pair. `TagsFor` requires two different types, and every whole-value shortcut requires identical ones.

## Plan kinds

`newPlan` picks by kind, first match wins: a registered copier, scalar or func, channel, interface, pointer, struct, map, slice or array.

- Leaf: `skipPlan` (non-copyable with `WithIgnoreNonCopyableTypes`), `assignPlan`, `opaquePlan` (struct with no settable field, such as `time.Time`), `convertPlan`.
  Maps ask `drops` before a copy if a value ends in a `skipPlan`, so that it gets no entry, and `ptrPlan` does so for the value of an interface, so that dst keeps its pointer; `mayDrop` rules that out at plan build.
- Pointer: `ptrPlan` (pointer to pointer), `derefPlan`, `addrPlan`. `deferredPlan` stands in for a plan under construction.
- Interface: `ifaceSrcPlan` picks the plan for the concrete type at run time. `ifaceDstPlan` clones the concrete value first, unless one `Set` copies it: a value in an interface never changes, so both sides then share it.
- Composite: `structPlan` with a `fieldPlan` per field, `slicePlan`, `mapPlan`, `structToMapPlan`, `mapToStructPlan`.
- Registered: `registeredFuncPlan`.

A plan is shared by all goroutines and must not hold per-call state. Per-call state lives in `copyCtx`.

## Cycles and sharing

- `copyCtx.path` is a stack of `pathKey`s (pointer, map or slice in progress): 16 in an array, the rest in `deepPath`. Plans call `enter` and `leave` around the copy.
- A pointer key holds the address and its type, because a struct and its first field share an address. A map or slice key holds the address, element size and length.
- Only plans that can close a cycle track: `ptrPlan` and `derefPlan` when the pointee is not flat, slices and maps when `needsAggTrack` says an element reaches a map, slice or interface without a pointer.
- On a cycle, `cut` returns `ErrCircularReference`, or zeroes dst under `CircularRefSkip`.
- `WithPreserveSharing` sets a flag bit, so these plans are cached apart. `ptrPlan.share` then uses `ctx.memo` (src address, src type, dst type) and not the path.
  It stores the new pointee before filling it, so a cycle closes on the copy in progress. `copyRoot` seeds the memo with the root.
  When a map to struct copy skips a value, `forget` drops every copy made for it: the tail of `ctx.memoKeys`, which lists the memo in insertion order.
  Merge wins over sharing, and registered copiers are skipped. Maps and slices are not memoised.

## A Merge that adds to its own src

`Merge` writes through dst pointers. If src reaches such a pointee, each new value makes the src graph bigger, and the path never sees one address twice. Even a few acyclic nodes can unfold without end.
`ctx.watch` counts the values entered (`runaway`, called by `enter`) and keeps a sample of the pointees the call made (`note`), except zero-size ones, which all share one address.
After `watchSteps` values, then at each fourfold count, `look` searches src breadth-first for one of them; the search visits 1/128 of the values entered so far, so large merges pay little.
At `watchDepth` nested values it searches all of src, and also stops a path longer than src has values. A hit returns `ErrCircularReference` under every policy, as cutting would go on.
A pointer that src and dst only share is not a hit, because the call did not make it. The search reads all exported fields of src, also skipped ones.

## Slice reuse and the guard

A dst slice with enough capacity is resized in place, unless `reusable` says no: its array overlaps src's array, or `ctx.blocked` finds it shared.
A struct with dst slices runs `guardSlices` once, at the outermost struct. It blocks every dst array that overlaps another dst slice, any src slice, or the dst or src struct itself (slices of an array field).
A map to struct copy runs it too, but does not compare dst's arrays with the map's values. Structs in those values add their own guard.
It compares only pairs whose element types can share an array without `unsafe` (`canShare`): convertible slice types, or one type holding by value an array of the other (`[]int` into `Items[0].Arr`).
Sharing built with `unsafe` across other element types (a `[]byte` over a `[]uint32`) is therefore not detected.
`reusable` skips its own overlap check when both headers lie in the guarded dst and src structs, which must not overlap: the guard already compared them, and a header only keeps its array or gets a new one.
A registered copier can repoint headers, so after one runs (`copierRan`) every check is made again.
Blocked slices get their own array. Past 8 blocked arrays, all are blocked. A struct with slices in array fields and more than 64 slices in total gets copies of all its dst slices.
If dst elements can hold src's or dst's list (`Kids []Node`, flag `nested`), dst always gets a new array, filled before it is linked.
Where the copy can leave parts of an element alone (`keep`), the new array starts as a shallow copy of the old elements. `ctx.borrowed` is then set, and every slice below gets a new array the same way, level by level.
So the old arrays are only read, and it does not matter that dst's slices share them or lead back to themselves.

It protects against sharing between slices and array fields of the structs of one call. What the guard misses is listed in [README, edge-case details](README.md#copy-semantics).
A registered copier cannot see the guard or `borrowed`, so `detachShared` first gives shared or borrowed dst slices their own copy.

## Fresh and whole-struct copies

When src and dst are the same type and nothing is skipped by tags, `Merge` or `WithFields`, `structPlan` copies whole (`assignWhole`) if the struct has unexported fields or no slices to reuse:
`Set` carries the unexported fields over, then every reference field of dst is cleared and deep-copied.
Under `Merge`, and above the outermost struct of a `WithFields` call, values that hold a struct are not assigned or bulk-copied either (`zeroCheckNeeded`).
`freshOK` and `dynFresh` mark a struct that may also be copied whole when dst owns no arrays to reuse. Then `wholeFixup` sets dst to src and deep-copies only the reference fields, with no guard.
`ctx.detached` says dst is new memory that src cannot reach, so slices and maps skip the link-after-fill step.

## Native scalar copiers

A pointer to a common scalar is made with `new` instead of `reflect.New` (`typedPtrs`), if src has the same kind and the inner plan is not a registered copier. `Merge` has none, as it writes through old pointers.
For a field that a zero makes nil, the native copier checks src before it allocates. Other fields do so (`early`) only where an empty src can neither fail nor reach a copier or the sharing memo.
`structPlan.copy` makes the simplest copies itself (`fieldOp`): a plain scalar with `setPlain`, which sets by kind, and a scalar to pointer. Every other field, a promoted one and all fields under `Merge` go through `fieldPlan.Copy`.

## Registered copiers

- `RegisterCopier` stores a `registeredFuncPlan` for a type pair. `newPlan` tries it first, at every depth.
  It is skipped for `Merge`, `WithPreserveSharing` and, down to the outermost struct, `WithFields`.
- A pair listed in `WithFieldTags` skips its copier.
- A registered pair of a flat type makes `plainFlat` look inside types that hold it, so the whole-`Set` shortcut is not taken over a copier.

## Invariants

- No allocation on the hot paths: flat struct and slice copies, `Merge`, `Clone` of flat types, plan lookup.
- Every flat shortcut respects tags: `typeHasTag` for `Set` and `reflect.Copy`, `typeHasSkipTag` for `assignWhole`, and registered copiers through `plainFlat`.
- While `ctx.borrowed` is set, no dst array is written: `reusable` says no.
- Dst is linked only after it is filled, because src may reach dst. See `ptrPlan`, `mapPlan`, `copyThenLink`. An old pointee is never detached memory, even if a new element points to it (`mergeInto`).
- Every plan of a build is complete before the first is published, and a stale generation publishes nothing.
- A new option that changes a plan gets a flag bit in `copyCtx.flags`, its own plan table (`WithFieldTags`) or makes the call private. A new copyCtx field is cleared in `reset`, unless `prepare` sets it or the code that sets it always puts it back.
- Plans are immutable once published and hold no per-call state.
- The root module has no dependencies.

## Checking a change

Run the commands in [CONTRIBUTING.md](CONTRIBUTING.md#setup-and-commands).

- Fuzz targets compare copies with a reference:
  - `FuzzDifferentialReflect`, `FuzzDifferentialFreshRoot`: plain copies into an old or a new dst, against `internal/fuzzref`.
  - `FuzzDifferentialOptions`: tags and options, against twin types with struct tags.
  - `FuzzDifferentialGraphs`: recursive types and cycles.
  - `FuzzDifferentialStructMap`: struct to map and back.
- `TestInspectMatchesCopy` compares `Inspect` with what `Copy` does, for the types of these targets.
- Run one target with `go test -run '^$' -fuzz FuzzDifferentialReflect -fuzztime 30s .`.
- A change on a hot path needs benchmarks: see [CONTRIBUTING.md](CONTRIBUTING.md#performance).
