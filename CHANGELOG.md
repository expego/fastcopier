# Changelog

All notable changes to FastCopier are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/).

## [Unreleased]

## [0.4.0] - 2026-12-30

### Added

- `CopyError.SrcFieldType` and `DstFieldType`: the types of the values at the end of `SrcField` and `DstField`.
- `ActionAssign`, `ActionConvert`, `ActionDeepCopy` and `ActionSkip`: the values of `FieldMapping.Action`.

### Removed

- `WithGlobalCache` and `Context.UseGlobalCache`: drop them, as plans are cached by default; `WithTagName` still keeps its plans out of the cache.
- `MustRegisterWithFields`: use `MustPrepare(dst, src, WithFields(...))`, which checks and caches the same.

### Changed

- **`Context` is no longer exported,** so only this package builds options: replace a custom option that sets its `CopyBetweenPtrAndValue`, `IgnoreNonCopyableTypes`, `SkipZeroFields`, `PreserveSharing`, `CircularRef` or `TagName` with `WithCopyBetweenPtrAndValue`, `WithIgnoreNonCopyableTypes`, `WithSkipZeroFields`, `WithPreserveSharing`, `WithCircularReferencePolicy` or `WithTagName`.
- **`WithNilOnZero(true)` keeps structs:** a `dst` field that leads, through pointers or an interface, to a struct with settable fields is no longer set to nil when that struct is zero, so the option is no longer the exact equal of `,nilonzero` on every field. Empty scalars, slices and maps still become nil, as does a pointer to a zero `time.Time` or array, and the result of a registered copier is judged by the same rule. Tag a field `,nilonzero` to keep the old behaviour there.
- **`MustRegister` is now `MustPrepare`:** it registers nothing, it builds and checks the plan. The panic message starts with `fastcopier.MustPrepare:`.
- **`Map` takes its type parameters as `[Dst, Src]`,** like `TagsFor` and `RegisterCopier`: replace `Map[User, UserDTO](users)` with `Map[UserDTO](users)`.
- **`Inspect` covers nested structs:** `Fields` and `Skipped` hold dotted paths such as `Items.Leaf.Note`, so a check on `Skipped` can now find fields that were silently dropped before. `Skipped` lists every exported `src` field with no effect on `dst`, including those a `WithFields` mask leaves out or a pair of one type loses to a tag, and no longer lists an embedded struct whose promoted fields are copied; ambiguous ones are named `Left.Ref`. `FieldMapping.SrcField` and `DstField` are Go field names, not tag names, and `String()` says `skipped (not copied)`.
- **`WithFields` fails when it finds no struct:** if the types lead to no struct to select fields from (from or to an `any` or `[]any`, map to map, scalars), `Copy`, `Clone`, `Map`, `Merge` and `Inspect` return `ErrValueInvalid` and `MustPrepare` panics. Before, the option was ignored and all fields were copied, also those the caller wanted to leave out. A pair that `WithIgnoreNonCopyableTypes` skips is not an error.
- **`WithFields` fails on an unknown name:** every name must be the key of an exported field of the outermost `src` or `dst` struct (only of the struct, when the other side is a map), or the call returns `ErrValueInvalid`, listing the unknown names, before `dst` is written. Before, such a name was ignored, so a typo copied less than asked, or nothing.
- `CopyError.SrcField` and `DstField` name the whole dotted path to the field that cannot be copied (`Items.Leaf.Note`), not only the outermost field; struct↔map errors now name the field too, also for a `map[any]V`. An error for a value in an interface now has such a path too, so its `SrcType` and `DstType` are the root types and no longer those of the value. The message names both pairs: `main.Top -> main.TopV (field "Items.Note": int -> string)`.

### Performance

Results do not change. Measured on an Apple M4:

- Scalars copied to pointers, or from pointer to pointer, take about 45% and 30% less time. A struct of 60 fields, half of them pointers in `dst`, takes 0.9 instead of 1.8 µs.
- With `WithNilOnZero` or `,nilonzero`, a zero scalar or an empty slice or map is no longer copied before the field becomes nil. The same struct with 3 of 4 fields empty takes 0.8 instead of 2.1 µs, and 16 instead of 31 allocations.
- Plain scalar fields between different struct types take about 35% less time (5 fields: 110 to 73 ns), and `Merge` of them 25% less.
- Scalars and other values without references in an `any` are shared by `src` and `dst` and no longer boxed again: cloning a nested `map[string]any` takes about 18% less time and 23 instead of 41 allocations.
- Slower: a map copied into a struct that already holds slices takes about 20% more time (406 to 491 ns for 5 fields and a nested map), as its slices are now checked for shared arrays. `Merge` of large slices takes 1-4% more.

### Fixed

- `Merge` no longer runs without end, until the stack or memory is used up, when `src` reaches `dst` and so grows while it is read: it returns `ErrCircularReference`, whatever the circular reference policy.
- `Merge` between overlapping graphs could leave zero elements in a slice behind an existing `dst` pointer, because `src` read the slice before it was filled.
- A recursive `dst` (`type Node struct{ Kids []Node }`) whose slices share an array, or hold themselves, no longer ends up with wrong values when `src` has another type or under `Merge`. Its slices now always get new arrays when `src` has another type too.
- `WithFields` now applies when one side of the outermost pair is a map; before, every field was copied. A mask that leaves out a `,required` field of a `dst` struct fails, as for struct to struct.
- A copy or `Merge` from a map to a struct whose `dst` slices share an array, with each other or with an array field, no longer writes wrong values: like for struct to struct, each such slice gets a new array.
- With `WithPreserveSharing`, a map to struct copy that skips a value no longer leaves other fields pointing at its half-built copy through a cycle.
- A nested struct that is skipped because its map lacks a `required` key is no longer left partly written. A root struct with a missing `required` key is left unwritten too.
- A nil map now fails a `,required` field like an empty map does.
- With `WithIgnoreNonCopyableTypes`, a `,required` field whose pointer pair is skipped (`*chan int` to `*int`) returns `ErrFieldRequireCopying`, as other skipped pairs do.
- A field dropped by `WithIgnoreNonCopyableTypes` no longer writes a zero map entry, also when the value is behind a pointer.
- The same holds from map to map: a value or key that `WithIgnoreNonCopyableTypes` drops writes no entry. Before, `Merge` replaced the entry in `dst` with zero, and a dropped key became the entry for `0` or `""`.
- With `WithIgnoreNonCopyableTypes`, a pointer to a non-copyable type (`*chan int` to `*int` or `int`) leaves a `dst` field alone; before, it became a pointer to zero, or zero if `src` was nil. `Inspect` lists it as `skip`. A pointer to an `any` (`*any` to `*int`) that holds such a value leaves `dst` alone too.
- Copying `map[*K]V` to `map[K]V` no longer panics when an interface in the key holds an empty array of an unhashable type: it returns `ErrTypeNonCopyable`, or skips the entry with `WithIgnoreNonCopyableTypes`. An unhashable key made by a registered copier is treated the same.

## [0.3.0] - 2026-12-28

This is the first supported release.
v0.1.0 to v0.2.1 are retracted; the changes below are relative to v0.2.1.

### Removed

- **Code generation is gone:** the `fastcopier-gen` module, package `genrt`, `RegisterTaggedCopier` and the `fastcopier_no_gen` build tag (now a no-op). Files generated by `fastcopier-gen` no longer compile: delete them and their `//go:generate` lines, and `fastcopier.Copy` calls keep working through reflection, more slowly than the generated code on nested structs. Hand-written copiers still use `RegisterCopier`.

### Added

- `WithNilOnZero`: treats every nillable `dst` struct field as tagged `,nilonzero`.
- `TagsFor` and `WithFieldTags`: tag the fields of types you cannot tag, from code.
- The `,keepzero` tag option: excludes a field from `WithNilOnZero`.

### Changed

- **`WithFields` masks the outermost struct only** (each element, for a slice or array). Nested values are copied whole; before, the names applied at every depth.
- Values reached through a map or interface are not masked.
- With `WithFields`, registered copiers run below the outermost struct.
- `Merge` with `WithFields` skips zero fields in nested structs, also in flat ones.
- `MustRegisterWithFields` validates nested fields in full, so it can panic on a nested field that cannot be copied.
- A shared array is no longer detected between `dst` slices, or a `dst` and a `src` slice, whose element types cannot share memory without `unsafe` (a `[]byte` made over a `[]uint32` with `unsafe.Slice`).

### Performance

- Fewer slice-overlap checks for structs with several slices.
- `WithFields` rebuilds only the plans down to the outermost struct on each call; deeper plans are cached.

### Fixed

- A root `[]T` or `[N]T` of flat structs no longer ignores `WithFields`.
- `,nilonzero` no longer loops forever on a pointer chain that leads back to itself.
- `Inspect` now reports fields copied as one value, such as `time.Time`, as "assign", matching the top level.
