# Changelog

All notable changes to FastCopier will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/).

---

## [Unreleased]

### Added
- `Merge` — PATCH semantics: copies only non-zero source fields into destination.
- `Inspect` / `InspectPlan` — builds and returns the copy plan for a type pair without executing it; useful for startup auditing and AI coding agents.
- `MustRegister` — pre-builds and validates the copy plan at startup, panics on failure.
- `MustRegisterWithFields` — same as `MustRegister` but restricted to named fields.
- `Clone[T]` — generic convenience wrapper: deep-copies a value without pre-declaring a destination.
- `Map[Src, Dst]` — generic helper for `[]Src → []Dst` slice conversion.
- `RegisterCopier[Dst, Src]` — registers a zero-reflection copy function for a type pair; `Copy` routes to it automatically.
- `fastcopier-gen` CLI tool (`cmd/fastcopier-gen`) — generates `RegisterTaggedCopier` calls from Go types via AST analysis; output bypasses reflection entirely. Honours `fastcopier` tags; `-tag` selects the tag key. Scalar field conversions (`int`→`int64`, named→underlying) are generated; type pairs it cannot reproduce exactly (`,required`, `,nilonzero`, exported embedded pointers, `unsafe.Pointer`, mismatched container/pointer field types) are skipped with a warning and left to reflection.
- `RegisterTaggedCopier[Dst, Src]` — like `RegisterCopier`, but the copier only applies when the call's tag key matches the one it was generated with.
- `RegisterTaggedContextCopier`, `AcquireContext` / `ReleaseContext` and `Context.CopyInto` / `EnterPtr` / `LeavePtr` — the surface generated copiers use to honour the caller's options and pointer cycles.
- `WithFields(...string)` option — restricts a copy to named fields only.
- `WithSkipZeroFields(bool)` option — skips zero-value source fields (PATCH semantics).
- `WithTagName(string)` option — per-call struct tag key override.
- `WithCircularReferencePolicy` option — choose between error or silent truncation on pointer cycles.
- `WithPreserveSharing(bool)` option (`Context.PreserveSharing`) — graph-preserving deep copy: each source pointee is copied once per call, so shared pointers stay shared and pointer cycles are rebuilt regardless of `CircularRefPolicy`. v1 covers pointers (including those in interfaces, map values and slice elements); maps and slices are still copied per reference. Bypasses registered/generated copiers; ignored by `Merge`.
- `WithCopyBetweenPtrAndValue`, `WithIgnoreNonCopyableTypes`, `WithGlobalCache` options.
- `SetDefaultTagName` — changes the global struct tag key (default: `"fastcopier"`).
- `ClearCache` — discards all cached copy plans (useful in tests).
- Differential fuzz tests compare the engine, generated copiers and `Clone` against a reference deep copy; `go test -tags fastcopier_no_gen ./...` runs the engine-only configuration.
- Struct tag support: `fastcopier:"field_name"` for renaming, `fastcopier:"-"` for skipping, `,required`, `,nilonzero` tag options.
- Embedded struct field promotion (anonymous fields promoted to parent level).
- Flat struct fast path: same-type all-scalar structs copied with a single `reflect.Value.Set`.
- Flat slice bulk copy: `[]scalar`, `[]string`, `[]FlatStruct` etc. copied with a single `reflect.Copy`.
- Slice capacity reuse: a destination slice's backing array is overwritten in place when capacity suffices and no other slice of the call shares it (overlap guard on the reflection path).
- 64-shard plan cache for concurrent-safe, low-contention plan lookup.
- Circular reference detection for pointers and for maps and slices that contain themselves, with a per-call path stack.
- Struct→Map and Map→Struct copy support (requires string map keys).
- Type conversion between compatible numeric and string types.
- Pointer↔value copy (controlled by `WithCopyBetweenPtrAndValue`).
- Interface source and destination handling.
- Array source and destination handling (copies min(src.Len, dst.Len) elements).
- Structured errors: `*CopyError` with field-level context; compatible with `errors.Is` / `errors.As`.

### Changed
- **Breaking:** minimum Go version raised from 1.21 to 1.27 in all modules; Go 1.21-1.26 are no longer supported or tested.
- `Copy` into a pre-populated destination replaces maps and pointers instead of merging into them or writing through the old pointee; use `Merge` to keep existing data.
- Fields behind an unexported embedded pointer are no longer promoted (reflection cannot set through it).
- `Copy` of a struct into a pre-populated map replaces the map (stale keys are dropped); `Merge` still merges.
- `Merge` and `WithFields` bypass registered copiers and use reflection, so their semantics hold for registered types.
- `SetDefaultTagName` takes effect immediately for already-cached type pairs (no `ClearCache` needed) and is safe to call concurrently with `Copy`.
- Code modernised with `go fix` for the 1.27 baseline.
- Circular-reference errors name the cycle kind (`pointer cycle`, `map or slice cycle`); `errors.Is(err, ErrCircularReference)` still holds.

### Fixed
- Maps and slices that contain themselves (e.g. through `any`) no longer overflow the stack; they follow the circular-reference policy.
- Unexported fields (including behind embedded pointers) no longer panic in same-type, struct→map and map→struct copies.
- `time.Time` and other all-unexported structs are copied as values instead of panicking (including under `Merge`).
- Same-type `Copy` carries unexported fields over with the whole struct; unexported pointers, slices and maps stay shared with `src`. `Merge`, `WithFields` and cross-type copies leave them untouched.
- A `dst` slice that shares memory with a `src` slice or another `dst` slice (e.g. after `dst := src`) gets its own array instead of being written through (reflection path).
- `fastcopier:"-"` is honoured for flat structs inside slices, arrays and map values.
- Empty non-nil slices stay empty non-nil (JSON `[]`, not `null`) in both the engine and generated copiers.
- Recursive container types (`type T map[string]T`, `type L []L`, …) no longer overflow the stack while building the copy plan.
- `Copy(&x, &x)` no longer empties maps, and under `WithPreserveSharing` no longer zeroes pointees or breaks sharing through interfaces.
- `Merge` on a type with a registered copier no longer wipes destination fields.
- Generated copiers no longer ignore `fastcopier:"-"` and renaming tags, and no longer panic on nil embedded pointers.
- `fastcopier-gen` resolves shadowed and duplicate field keys like the engine (direct beats promoted, tag-renamed beats plain), removes a stale output file when there is nothing to generate, and its copiers follow the caller's options and circular-reference policy instead of overflowing the stack on pointer cycles.

### Performance
- Zero allocations for repeated copies of structs and slices without pointer or map fields.
- Plan lookup is a lock-free copy-on-write table; option-free `Copy` / `Clone` skip the pooled `Context` when the plan never reads it.
- `Clone` of a flat, tag-free type returns `src` directly; typed plans cover flat slices and maps.
- A destination that owns no reusable arrays (`Clone`, new pointees, fresh slice elements) is filled with one whole-struct assignment plus a deep copy of its reference fields.
- The slice-overlap guard reads each slice span once and exits early when `dst` has nothing to reuse.
- Cycle checks use a linear path stack and spill to a map only for deep graphs; map entries are read into pooled buffers instead of boxing each key/value.
- `WithPreserveSharing(true)` copies the Deep benchmark graph with far fewer allocations than the default expanding copy (see `docs/BENCHMARKS.md`).
- A fresh-`dst` Deep copy drops from 475 to 226 allocs/op; copies into a reused `dst` allocate more than before because `Copy` no longer writes through existing `dst` pointers.
- `fastcopier-gen` no longer registers copiers for same-type flat, tag-free structs: the engine's direct assignment is faster.
- Current timings: see the CI-generated tables in the README.

---

[Unreleased]: https://github.com/expego/fastcopier/compare/master...HEAD
