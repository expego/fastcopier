# Changelog

All notable changes to FastCopier will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/).

---

## [Unreleased]

### Fixed
- `Inspect` now reports fields copied as one value, such as `time.Time`, as "assign", matching the top level.

## [0.2.1] - 2026-12-24

### Fixed
- **Behaviour change: copying an integer to a `string` now returns `ErrTypeNonCopyable`** (or is skipped with `WithIgnoreNonCopyableTypes`). Before, `30` became the character `"\x1e"`. Map to struct skips such a value, or returns an error if the field is `required`.
- `Merge` and `WithSkipZeroFields` now skip zero fields in nested structs, slices and arrays of the same type as in `dst`. Before, those were assigned whole, so zero fields overwrote `dst`. Unexported fields of such nested structs are no longer copied either, as at the root. Under `WithFields`, flat nested values are still assigned whole, as before. Slice elements keep their `dst` values only when the `dst` array has room for `src`.

## [0.2.0] - 2026-12-18

**Generated files must be regenerated with v0.2.0:** upgrade the library and `fastcopier-gen` together, then run `go generate`. Map to struct now returns copier errors, so a copy that was skipped before can fail.

### Changed
- **Map to struct now returns the error of a registered or generated copier**, at any depth under the map entry; before, the value was skipped unless its field was `required`. A copier that wants its value skipped returns an error matching `ErrTypeNonCopyable` or `ErrFieldRequireCopying`. Values that do not fit their field are still skipped.
- **Files from the new `fastcopier-gen` need this version of the library**, so upgrade both together; files from v0.1.0 to v0.1.2 still work. They are shorter, call new `genrt` helpers (`CopyFlat`, `MakeSlice`, `CloneMap`, `ClonePtr`, `CopyMap`) and leave pointers to and slices of types without a copier to the engine.
- Every generated file that registers a copier now imports `genrt` and pins `genrt.V1`. If you vendor, run `go mod vendor` after regenerating.
- `fastcopier-gen` reports an error outside a Go module instead of writing a file that cannot find the library; GOPATH mode (`GO111MODULE=off`) still works.
- `fastcopier-gen` no longer skips a struct because a field holds a type of another package that your code cannot name.
- Generated copiers are faster for maps without references and for slices of structs without a copier, and reuse `dst` arrays of such slices more often.
- Map to struct goes through the fields in order, so with several missing `required` keys the error names the first.
- A copy already running when a copier is registered finishes with its old plans.

### Fixed
- `Merge` no longer panics with "slice index out of range" when writing through a `dst` pointer shortens the slice being copied; the copy stops at the new length. The same holds for `Copy` between recursive types when the `dst` slice is part of its own elements.
- Map to struct no longer returns a false `ErrCircularReference` after a generated copier fails on a value that does not fit, also more than 16 levels deep; the value is skipped and the same slice, map or pointer can be copied again.
- With `WithPreserveSharing`, a map-to-struct field whose copy failed and was skipped is no longer shared with a later field that points at the same value; that field is copied again, so a `required` one reports the error instead of getting a half-built value.
- `fastcopier-gen` no longer generates a copier for a struct holding an `unsafe.Pointer` promoted from an unexported embedded struct, which the engine rejects.
- Copying recursive types with shared `dst` slices no longer depends on which type was copied first: before, two slices sharing an array could both get the last one's values, or a `-` tagged slice was replaced.
- `Copy` and `Merge` no longer overflow the stack while separating shared `dst` slices that lead back into their own array.

## [0.1.2] - 2026-12-16

**Generated files must be regenerated with v0.1.2:** upgrade the library and `fastcopier-gen` together, then run `go generate`. Files from v0.1.0 and v0.1.1 still compile, but their copiers keep the old behaviour, except where noted below.

### Changed
- **Fields of embedded structs are now found by Go's own rules, so some copies give a different result.** The shallowest field with a key wins; when two embedded structs at the same depth promote the same key, neither is copied (before, the last one won). At the same depth a tag-renamed field still beats a plain one.

  ```go
  type Base struct{ ID int }
  type Mid struct { Base; ID int }
  type Other struct{ ID int }

  Copy(&struct{ ID int }{}, struct{ Mid }{Mid{Base{1}, 2}})             // before: 0, now: 2 (Mid.ID)
  Copy(&struct{ ID int }{}, struct{ Base; Other }{Base{1}, Other{2}})   // before: 2, now: 0 (ambiguous)
  Copy(&struct{ Base Base; ID int }{}, struct{ Base }{Base{1}})         // before: {{1} 0}, now: {{1} 1}
  ```

  An ambiguous field tagged `required` in `dst` is an error. To copy one of two ambiguous fields, tag the other with `fastcopier:"-"` or declare the field in the outer struct.
- An embedded struct that matches as a whole is always copied before its promoted fields, so the result no longer depends on map iteration order or declaration order. Promoted fields it does not fill are copied by their own key.
- Copying between a struct and a map ignores the name of an embedded struct, so it no longer hides a promoted field of the same name.
- **Copying a map to a struct returns `ErrCircularReference` when a value contains a cycle.** Before, `Copy` returned nil and left the field incomplete unless it was tagged `required`, and a map that contains itself (`m["Next"] = m`) overflowed the stack and killed the process. With `CircularRefSkip` such a map becomes a nil pointer (a zero struct where `dst` holds the struct by value). Values of a type that does not fit their field are still skipped without an error.
- **Some type pairs now return `ErrTypeNonCopyable`**, or are skipped with `WithIgnoreNonCopyableTypes(true)`, where a copy used to panic or overflow the stack: a value to an interface it does not implement (`S` to `io.Reader`), to a channel of another type, to a pointer type that leads only to itself (`type P *P`), or to a map key it makes unhashable. Where the static types decide it, this also applies when the value is nil or empty; such copies used to succeed.
- **`fastcopier-gen` now fails in cases it used to accept**, and leaves the output file as it is:
  - `-out` names an existing file that it did not generate. Before, it overwrote the file, or deleted it when nothing could be generated.
  - Left-over arguments (`-types=Foo, Bar`: quote the value), `-types` with no names, an empty `-tag`, and `-types` together with `-src` or `-dst`.
  - A field has a type that does not resolve (for example from a package that does not build yet). Before, it assigned such a field directly, so the copy shared its slices with `src`.
- `Inspect` lists `Skipped` in declaration order, shallowest first (before, the order was random), and no longer lists promoted fields that are copied with their embedded struct.
- Docs: install the generator with `go get -tool` and run it with `go tool fastcopier-gen`; `go run ...@version` fails when the library is already in the module cache.

### Fixed

Library:
- A registered copier is now called wherever the reflection engine copies its type pair. Before, it was ignored below the root for a type without slices, maps or pointers (`type Money struct{ Amt int }`) in a field, slice or array, and for scalars (`type Cents int`, to itself or to `int`) in fields, slices, maps and between structs and maps. Generated copiers still assign such values directly.
- A scalar, string or func now copies to a pointer (`int` to `*int`, `string` to `*MyString`), as `WithCopyBetweenPtrAndValue`, on by default, promises; before, this was `ErrTypeNonCopyable`. The pointer is always new, also for a zero value (`0` gives a pointer to 0, not nil); `Merge` writes through an existing pointer and skips zero fields. Conversions are those of the plain types, so `int` to `*string` gives a one-character string, as `int` to `string` does.
- `Copy` and `Clone` no longer share slices, maps and pointers with `src` in two kinds of struct: one whose only exported fields are promoted from an unexported embedded struct (`type T struct{ base }`), and one copied as a whole in which an exported field is hidden by another with the same key or name. `Merge` and `WithFields` now treat the first kind field by field; before, they replaced the whole value.
- `Copy` and `Clone` between values of one type now copy every field when two fields have the same tag key and the struct holds slices. Before, the second field was left as it was in `dst`.
- A copy no longer writes into `src` or mixes up `dst` when a `dst` slice points into an array field of either struct (`dst.F = src.Arr[:0]`), nested structs included. Regenerated copiers make the same check.
- With `WithIgnoreNonCopyableTypes(true)`, a value that does not fit behind a pointer (a struct to `*int`) now leaves `dst` as it was. Before, `dst` got a pointer to a zero value.
- The first copy of a type no longer hangs when a struct field holds a pointer type that leads back to itself (`type A [2]*A`, `type P *P`) or a struct embeds a pointer to itself, directly or through another struct (`type T struct{ *T; X int }`). It is also no longer exponentially slow when many struct types point at each other.
- A slice that holds a slice of its own first element's array (`a[0].S = a[0].Raw[:]`) is no longer reported as a cycle, or cut with `CircularRefSkip`, when both have the same length. This also reaches existing generated files.

`fastcopier-gen`:
- The fields of a struct embedded through an alias (`type A = Base; type T struct{ A }`) are promoted. Before, they were silently left out.
- Numeric conversions give the engine's result, also for large `int64` to `float32` and for a float that is negative or too large for the integer type.
- A nested struct left to the engine no longer writes into `src` through a `dst` slice in a field hidden by another with the same key.
- A copier generated with `-tag` and called directly now passes that tag key on to the engine for the fields it leaves to it. When the key is not the default one (`SetDefaultTagName`), such a call builds its copy plan each time, like `Copy` with `WithTagName`.
- Generated files compile when they import two packages with the same name or one named like an identifier of your package (the import gets a number), and when `-types` lists a type twice.
- Type pairs whose copier would have to name something it cannot (an unexported type or field, or an `internal` package, of another package, a generic type without type arguments, a type named like a variable of the generated code) are left to the engine with a warning. Before, the generated file did not compile.
- A `string` field matched with an array field no longer crashes the generator; the pair is left to the engine with a warning.
- `-out` with an absolute path now writes there; before, it was joined to the package directory. The output is written through a temporary file.
- `-types` accepts an alias of a struct, and says "not a struct" instead of "not found" for other types.

## [0.1.1] - 2026-12-16

### Fixed
- Copying a value from an element of its own slices, at any depth, by pointer (`Copy(&q, &q.Kids[0])`), by value or from a shallow copy, no longer panics or corrupts the result. A `dst` slice whose elements can hold the `src` slice, as in recursive types, now always gets a new array, also when `dst` and `src` are separate, so repeated copies of such types allocate. Generated copiers follow the same rule once their files are regenerated with this version of `fastcopier-gen`; files from v0.1.0 still compile and work, but return a wrong result without an error for such copies.
- A registered or generated copier that the reflection engine calls for a nested struct value no longer writes into `src` when a `dst` slice in that struct shares its array with a slice outside it (`dst.In.G = src.F[:0]`): the shared `dst` slice gets its own copy of the elements first. Unexported slice fields are not covered.
- The reflection engine no longer writes into `src` or mixes up `dst` when a slice held in an array field (`[2]struct{ G []int }`, `[2][]int`) shares its array with another slice of the struct (`dst.In[1].G = src.F[:0]`). A struct with slices in array fields and more than 64 slices in total gives each `dst` slice its own array on every copy, so repeated copies of such types allocate.
- Generated copiers make the same check for slices in array fields, and for slices that they hand to the engine (`[][]T`, or elements with skipped fields) when these share an array with another slice of the struct. Regenerate with this version of `fastcopier-gen` to get this fix.

### Changed
- `fastcopier-gen` leaves a type pair to the reflection engine, with a warning, when finding shared arrays would take more than 64 comparisons and the pair has slices in array fields (for example `[7]struct{ V []int }`) or slice elements with fields the copy leaves alone. For the latter, generated code dropped those fields even when `dst` and `src` were separate. Code that calls such a generated function by name has to call `fastcopier.Copy` instead.

## [0.1.0] - 2026-12-16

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
- Package `genrt` — the runtime generated code calls (`RegisterTaggedContextCopier`, `AcquireContext` / `ReleaseContext`, `CopyInto`, `EnterPtr` / `LeavePtr`, `EnterSlice` / `EnterMap` and their `Leave` pairs, `SlicesOverlap`, `V1`) to honour the caller's options and cycles. Generated files that import `genrt` pin `const _ = genrt.V1`, so they stop compiling until regenerated when a release bumps that pin; `genrt` is for code generated by `fastcopier-gen` only and is not covered by the stability promise of package `fastcopier` (regenerate after upgrading).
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
- **Breaking:** `Plan` is unexported (`plan`); no exported root API took or returned it.
- **Breaking:** `Copy` into a pre-populated destination replaces maps and pointers instead of merging into them or writing through the old pointee; use `Merge` to keep existing data.
- **Breaking:** fields behind an unexported embedded pointer are no longer promoted (reflection cannot set through it).
- **Breaking:** `Copy` of a struct into a pre-populated map replaces the map (stale keys are dropped); `Merge` still merges.
- **Breaking:** `Merge` and `WithFields` bypass registered copiers and use reflection, so their semantics hold for registered types.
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
- A type pair that cannot be copied is rejected with the same error, before `dst` is written, when goroutines use it for the first time at once or after a failed build of a type it refers to; `Inspect` and `MustRegister` could accept it.
- Recursive container types (`type T map[string]T`, `type L []L`, …) no longer overflow the stack while building the copy plan.
- `Copy(&x, &x)` no longer empties maps, and under `WithPreserveSharing` no longer zeroes pointees or breaks sharing through interfaces.
- Copying a cyclic value onto itself, or a value onto part of its own graph (`Copy(b.Next, b)`), no longer overflows the stack on the reflection path: new pointees, slices and maps are linked into `dst` only once filled, so a pointer cycle follows the circular-reference policy.
- Generated same-type copiers leave `x` unchanged on `Copy(&x, &x)` instead of clearing its slices, maps and pointees.
- Generated copiers no longer lose slices, maps and pointees when `dst` and `src` of different types share memory (`Copy(&x.Base, &x)`), overflow the stack on `Copy(b.Next, b)`, or panic when a parent is overwritten from its own slice element: they too link new memory into `dst` only once it is filled.
- A generated copier no longer lets a nested struct value reuse a `dst` slice that shares an array with a `src` slice outside that struct; it gets its own array, as in the engine.
- An `Option` that sets `Context.TagName` directly, or `WithFields` followed by `WithGlobalCache(true)`, no longer stores plans built under that tag or field mask in the global cache, where later calls without them would reuse them.
- An `Option` returned by `WithTagName` can be shared by goroutines without a data race.
- `Merge` on a type with a registered copier no longer wipes destination fields.
- `RegisterCopier` and `RegisterTaggedCopier` panic at registration on a nil copy function, not on first use.
- A copier registered after plans were cached now applies to nested fields of those plans.
- `Merge` keeps `dst` fields promoted through a nil embedded pointer in `src`.
- A pointer to a struct's first field is no longer mistaken for a cycle.
- `ReleaseContext` is idempotent.
- Generated copiers no longer ignore `fastcopier:"-"` and renaming tags, and no longer panic on nil embedded pointers.
- `fastcopier-gen` resolves shadowed and duplicate field keys like the engine (direct beats promoted, tag-renamed beats plain), removes a stale output file when there is nothing to generate, and its copiers follow the caller's options and circular-reference policy instead of overflowing the stack on pointer cycles.
- `fastcopier-gen` calls a copier only when the same run generates it for exactly those types; other fields go through the engine instead of making the output fail to compile (e.g. `-src=A -dst=B` with a `*A` field, or a field type from another package with the same name).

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

[Unreleased]: https://github.com/expego/fastcopier/compare/v0.2.1...HEAD
[0.2.1]: https://github.com/expego/fastcopier/compare/v0.2.0...v0.2.1
[0.2.0]: https://github.com/expego/fastcopier/compare/v0.1.2...v0.2.0
[0.1.2]: https://github.com/expego/fastcopier/releases/tag/v0.1.2
[0.1.1]: https://github.com/expego/fastcopier/releases/tag/v0.1.1
[0.1.0]: https://github.com/expego/fastcopier/releases/tag/v0.1.0
