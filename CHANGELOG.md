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
- `WithFields(...string)` option — restricts a copy to named fields only.
- `WithSkipZeroFields(bool)` option — skips zero-value source fields (PATCH semantics).
- `WithTagName(string)` option — per-call struct tag key override.
- `WithCircularReferencePolicy` option — choose between error or silent truncation on pointer cycles.
- `WithCopyBetweenPtrAndValue`, `WithIgnoreNonCopyableTypes`, `WithGlobalCache` options.
- `SetDefaultTagName` — changes the global struct tag key (default: `"fastcopier"`).

- `ClearCache` — discards all cached copy plans (useful in tests).
- Struct tag support: `fastcopier:"field_name"` for renaming, `fastcopier:"-"` for skipping, `,required`, `,nilonzero` tag options.
- Embedded struct field promotion (anonymous fields promoted to parent level).
- Flat struct fast path: same-type all-scalar structs copied with a single `reflect.Value.Set`.
- Flat slice bulk copy: `[]scalar`, `[]string`, `[]FlatStruct` etc. copied with a single `reflect.Copy`.
- Slice capacity reuse: destination slice backing array reused when capacity is sufficient.
- 64-shard plan cache for concurrent-safe, low-contention plan lookup.
- `sync.Pool` for `Context` objects — eliminates per-call heap allocation on the no-options path.
- Circular reference detection via lazy `visited` map (allocates only when a pointer cycle is encountered).
- Struct→Map and Map→Struct copy support (requires string map keys).
- Type conversion between compatible numeric and string types.
- Pointer↔value copy (controlled by `WithCopyBetweenPtrAndValue`).
- Interface source and destination handling.
- Array source and destination handling (copies min(src.Len, dst.Len) elements).
- Structured errors: `*CopyError` with field-level context; compatible with `errors.Is` / `errors.As`.

### Changed
- `Copy` into a pre-populated destination replaces maps and pointers instead of merging into them or writing through the old pointee; use `Merge` to keep existing data.
- Fields behind an unexported embedded pointer are no longer promoted (reflection cannot set through it).
- `Copy` of a struct into a pre-populated map replaces the map (stale keys are dropped); `Merge` still merges.
- `Merge` and `WithFields` bypass registered copiers and use reflection, so their semantics hold for registered types.
- `SetDefaultTagName` takes effect immediately for already-cached type pairs (no `ClearCache` needed) and is safe to call concurrently with `Copy`.
- Circular-reference errors name the cycle kind (`pointer cycle`, `map or slice cycle`); `errors.Is(err, ErrCircularReference)` still holds.

### Fixed
- Maps and slices that contain themselves (e.g. through `any`) no longer overflow the stack; they follow the circular-reference policy.
- Unexported fields (including behind embedded pointers) no longer panic in same-type, struct→map and map→struct copies; they are skipped.
- Same-type copies no longer alias unexported pointer/slice/map fields.
- `fastcopier:"-"` is honoured for flat structs inside slices, arrays and map values.
- Root module requires Go 1.21 and has no external dependencies.
- Empty non-nil slices stay empty non-nil (JSON `[]`, not `null`) in both the engine and generated copiers.
- Recursive container types (`type T map[string]T`, `type L []L`, …) no longer overflow the stack while building the copy plan.
- `Merge` on a type with a registered copier no longer wipes destination fields.
- Generated copiers no longer ignore `fastcopier:"-"` and renaming tags, and no longer panic on nil embedded pointers.

### Performance
- Zero allocations for repeated copies of structs and slices without pointer or map fields.
- Map entries are read into pooled buffers instead of boxing each key/value; slices grow in place.
- Deep pointer graphs allocate only what the copy itself needs (Deep benchmark: 474 → 225 allocs/op).
- Current timings: see the CI-generated tables in the README.

---

[Unreleased]: https://github.com/expego/fastcopier/compare/master...HEAD
