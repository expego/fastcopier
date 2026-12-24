# FastCopier Architecture

For developers who change the engine. It describes the code as it is; read the code for the details.

The engine builds a tree of plans once per type pair, stores it in a table, and runs it on every later call.

## One `Copy` call

1. `Copy` calls `copyRoot`. `validateAndDeref` checks that dst is a non-nil pointer and src is non-nil, then dereferences both once.
2. With no options, `copyRoot` looks up `(dst type, src type, defaultFlags)` in the plan table without a lock.
   A hit has a mode: `modeAssign` is a plain `Set`, `modeNoCtx` runs the plan with a nil Context, `modeCtx` goes on.
3. Otherwise `newCall` takes a `Context` from `ctxPool`, applies the options and calls `prepare`.
   `prepare` computes the plan flags and notes the table generation.
4. With no plan yet, `resolvePlan` finds or builds one (see below).
5. `plan.Copy(dst, src, ctx)` does the work. `Clone` and `Map` call `copyRoot` with `fresh` set, because their dst is new; it runs `copyDetached`.
6. `ctx.release` runs `reset`, which clears every field, and returns the Context to the pool.

`Clone` has two more shortcuts: a flat tag-free type returns its argument, and a registered T-to-T copier is called directly.
`Merge` is `Copy` with `WithSkipZeroFields(true)`.

## Files

- `fastcopier.go`: public API, `Context`, options, pool, `copyRoot`.
- `engine.go`: plan flags, `resolvePlan`, `buildPlan`, `newPlan` (picks the plan kind), flat checks.
- `plan_table.go`: the plan table and its publish and reset.
- `plans.go`: leaf, pointer, interface and deferred plans; cycle path and sharing memo.
- `plan_struct.go`: `structPlan`, `fieldPlan`, whole-struct and fresh copies, tag searches.
- `plan_slice.go`: `slicePlan`, slice reuse and resize.
- `slice_guard.go`: finds dst arrays shared with other slices of the call.
- `plan_typed.go`: native copiers for a few common flat slice and map types.
- `plan_map.go`, `plan_struct_to_map.go`, `plan_map_to_struct.go`: map plans.
- `fields.go`: field keys, tags, embedded promotion (`parseStructFields`).
- `inspect.go`: `Inspect`, which walks a built plan.
- `register.go`: `RegisterCopier`, `RegisterTaggedCopier`, the registry.
- `bridge.go`: hooks that give `genrt` the unexported engine.
- `errors.go`: sentinel errors and `CopyError`.
- `genrt/`: runtime for generated code. `internal/genbridge/`: the hook variables.
- `cmd/fastcopier-gen/`: the generator, a separate module.
- `internal/gentest/`: generated fixtures and parity tests. `internal/fuzzref/`: reference deep copy for fuzzing.
- `benchmarks/`: competitor benchmarks, a separate module.

## Plan table

The table `plans` is an atomic pointer to an open-addressing table of immutable entries.
A key is `planKey`: the address of each type descriptor plus `flags`.
Flags hold `CopyBetweenPtrAndValue`, `IgnoreNonCopyableTypes`, `SkipZeroFields` and `PreserveSharing`.
Options that change a plan but are not in the key (`WithTagName`, `WithFields`, `WithGlobalCache(false)`) make the call private: it neither reads nor publishes the table.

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

## Plan kinds

`newPlan` picks by kind, first match wins: a registered copier, scalar or func, channel, interface, pointer, struct, map, slice or array.

- Leaf: `skipPlan` (non-copyable with `IgnoreNonCopyableTypes`), `assignPlan`, `opaquePlan` (struct with no settable field, such as `time.Time`), `convertPlan`, `chanPlan`.
- Pointer: `ptrPlan` (pointer to pointer), `derefPlan`, `addrPlan`. `deferredPlan` stands in for a plan under construction.
- Interface: `ifaceSrcPlan` picks the plan for the concrete type at run time. `ifaceDstPlan` clones the concrete value first.
- Composite: `structPlan` with a `fieldPlan` per field, `slicePlan`, `mapPlan`, `structToMapPlan`, `mapToStructPlan`.
- Registered: `registeredFuncPlan` and `genrt`'s `ctxPlan`.

A plan is shared by all goroutines and must not hold per-call state. Per-call state lives in `Context`.

## Cycles and sharing

- `Context.path` is a stack of `pathKey`s (pointer, map or slice in progress): 16 in an array, the rest in `deepPath`. Plans call `enter` and `leave` around the copy.
- A pointer key holds the address and its type, because a struct and its first field share an address. A map or slice key holds the address, element size and length.
- Only plans that can close a cycle track: `ptrPlan` and `derefPlan` when the pointee is not flat, slices and maps when `needsAggTrack` says an element reaches a map, slice or interface without a pointer.
- On a cycle, `cut` returns `ErrCircularReference`, or zeroes dst under `CircularRefSkip`.
- `WithPreserveSharing` sets a flag bit, so these plans are cached apart. `ptrPlan.share` then uses `ctx.memo` (src address, src type, dst type) and not the path.
  It stores the new pointee before filling it, so a cycle closes on the copy in progress. `copyRoot` seeds the memo with the root.
  Merge wins over sharing, and registered copiers are skipped. Maps and slices are not memoised.

## Slice reuse and the guard

A dst slice with enough capacity is resized in place, unless `reusable` says no: its array overlaps src's array, or `ctx.blocked` finds it shared.
A struct with dst slices runs `guardSlices` once, at the outermost struct. It blocks every dst array that overlaps another dst slice, any src slice, or the dst or src struct itself (slices of an array field).
Blocked slices get their own array. Past 8 blocked arrays, all are blocked. A struct with more than 64 slices in array fields gets copies of all its dst slices.
If dst elements can hold src's list (`Kids []Node`, flag `nested`), dst always gets a new array, filled before it is linked.

It protects against sharing between slices and array fields of the structs of one call. It does not see sharing through pointers, maps or interfaces, between different elements, or between rows of a `[][]T`.
A registered copier cannot see the guard, so `detachShared` first gives shared dst slices their own copy.

## Fresh and whole-struct copies

When src and dst are the same type and nothing is skipped by tags, `Merge` or `WithFields`, `structPlan` copies whole (`assignWhole`):
`Set` carries the unexported fields over, then every reference field of dst is cleared and deep-copied.
Under `Merge`, nested struct fields and slice or array elements that hold a struct are not assigned or bulk-copied either (`zeroCheckNeeded`), except under `WithFields`, whose mask applies at every depth.
`freshOK` and `dynFresh` mark a struct whose dst owns no arrays to reuse. Then `wholeFixup` sets dst to src and deep-copies only the reference fields, with no guard.
`ctx.detached` says dst is new memory that src cannot reach, so slices and maps skip the link-after-fill step.

## Registered and generated copiers

- `RegisterCopier` stores a `registeredFuncPlan` for a type pair. `newPlan` tries it first, at every depth.
  It is skipped for `Merge`, `WithFields`, `WithPreserveSharing`, and when the plan's bound tag differs from the tag in effect.
- A registered pair of a flat type makes `plainFlat` look inside types that hold it, so the whole-`Set` shortcut is not taken over a copier.
- `genrt` is the runtime of generated files. It reaches the engine through `internal/genbridge`: `bridge.go` sets the hooks at init, and `genrt` asserts them to func types.
  `RegisterTaggedContextCopier` wraps a copier that takes the call's `Context`, so options and cycle state flow into it.
- Generated files carry `//go:build !fastcopier_no_gen` and `const _ = genrt.V1`. With the tag, no copier is registered and only the reflection engine runs.
- `genrt` is outside the stability promise: a change in meaning needs `V2`, emitted by the generator, with `V1` removed.

## The generator

`fastcopier-gen` loads the package with `go/packages` and resolves `-types` or `-src` and `-dst` into pairs.
`unsupportedReason` leaves a pair to the engine, with a warning, when generated code cannot match it.
For each pair, `matchFields` (a copy of the engine's key rules in `fields.go`) picks fields, and `fieldLines` emits one statement block per field.
`overlap.go` emits the same overlap checks as the slice guard.
A function that needs the `Context` (cycles, engine fallback through `genrt.CopyInto`) makes its callers need it; `generate` repeats until that set stops growing.
The template output goes through `format.Source`. `writeOutput` writes through a temp file, never overwrites a file without the generated header, and removes a stale file when nothing is left to generate.
The generator mirrors the engine in `isFlatGoType`, `needsAggTrack` and the overlap rules; a change to one needs the other.

## Invariants

- No allocation on the hot paths: flat struct and slice copies, `Merge`, `Clone` of flat types, plan lookup.
- Every flat shortcut respects tags: `typeHasTag` for `Set` and `reflect.Copy`, `typeHasSkipTag` for `assignWhole`, and registered copiers through `plainFlat`.
- Dst is linked only after it is filled, because src may reach dst. See `ptrPlan`, `mapPlan`, `copyThenLink`.
- Every plan of a build is complete before the first is published, and a stale generation publishes nothing.
- A new option that changes a plan gets a flag bit in `Context.flags` or makes the call private. A new Context field is cleared in `reset`.
- Plans are immutable once published and hold no per-call state.
- The root module has no dependencies.

## Checking a change

```
go vet ./...
go test ./...
go test -tags fastcopier_no_gen ./...
go test -race ./...                      # when the change can race
cd cmd/fastcopier-gen && go test ./...   # when the generator changed
```

- Both builds matter: parity tests in `internal/gentest` compare generated copiers with the engine. Regenerate fixtures with `go generate ./internal/gentest`.
- Fuzz targets compare against `internal/fuzzref`. Root: `FuzzDifferentialReflect`, `FuzzDifferentialFreshRoot`. In `internal/gentest`: `FuzzDifferentialGenerated`, `FuzzDifferentialGeneratedTagged`, `FuzzDifferentialGeneratedCycles`.
  Run one with `go test -run '^$' -fuzz FuzzDifferentialReflect -fuzztime 30s .`.
- A change on a hot path needs `cd benchmarks && go test -run='^$' -bench=. -benchmem`, before and after, default and with `-tags fastcopier_no_gen`.
