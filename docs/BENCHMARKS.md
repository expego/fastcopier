# Benchmark Results

> Dated snapshot (2026-12-11). The tables in the [README](../README.md#performance) are regenerated
> by CI and are the current numbers; use this file for method, caveats and the safety matrix.

## Test Environment

- **CPU**: Apple M4, darwin/arm64, go1.27
- **Run**: `go test -run='^$' -bench=. -benchmem -benchtime=300ms -count=3` in `benchmarks/`, median of 3.
  The machine was shared with other jobs, so treat differences under ~15% as noise.
- **Method**: every library copies the same fully-populated source struct; the *Mode* column says
  whether it writes into an existing `dst` or returns a new value.

## Libraries Under Test

Versions are pinned in [`benchmarks/go.mod`](../benchmarks/go.mod); CI bumps them to latest weekly.

| Library | Mode | Copy depth |
|---------|------|------------|
| FastCopier `Copy` | into dst | deep |
| FastCopier `Clone` | new value | deep |
| tiendc/go-deepcopy | into dst | deep |
| huandu/go-clone, mohae/deepcopy, barkimedes/go-deepcopy, mitchellh/copystructure | new value | deep |
| encoding/json round trip | into dst | deep (via serialization) |
| jinzhu/copier, ulule/deepcopier, go-viper/mapstructure | into dst | **shallow**: slices and maps are shared with `src` |

Shallow libraries skip the allocation work a deep copy must do, so their rows are not comparable
with the deep ones.

FastCopier `Copy` is measured in two modes: default (generated copiers registered, where the
generator emits one) and `-tags fastcopier_no_gen` (pure reflection).

## Results (ns/op, B/op, allocs/op)

### Copy into an existing dst (deep)

| Library | Simple | Nested | Complex |
|---------|-------:|-------:|--------:|
| Manual (baseline) | 0.253 / 0 / 0 | 18.4 / 96 / 2 | 159 / 568 / 5 |
| **FastCopier.Copy (with gen)** | 20.4 / 0 / 0 | 34.2 / 0 / 0 | 169 / 336 / 2 |
| FastCopier.Copy (pure reflect) | 19.4 / 0 / 0 | 156 / 0 / 0 | 384 / 336 / 2 |
| tiendc/go-deepcopy | 98.7 / 32 / 1 | 291 / 176 / 5 | 669 / 432 / 13 |
| encoding/json round trip | 553 / 160 / 2 | 1,231 / 400 / 3 | 3,441 / 1,034 / 19 |

### Clone / new value (deep)

| Library | Simple | Nested | Complex |
|---------|-------:|-------:|--------:|
| **FastCopier.Clone** | 8.03 / 0 / 0 | 65.2 / 320 / 3 | 244 / 920 / 6 |
| FastCopier.Clone (pure reflect) | 7.96 / 0 / 0 | 154 / 320 / 3 | 391 / 920 / 6 |
| huandu/go-clone | 68.7 / 128 / 2 | 182 / 480 / 7 | 768 / 1,568 / 21 |

### Shallow libraries (not comparable)

| Library | Simple | Nested | Complex |
|---------|-------:|-------:|--------:|
| go-viper/mapstructure | 66.9 / 176 / 3 | 91.9 / 288 / 4 | 104 / 352 / 4 |
| jinzhu/copier | 1,174 / 496 / 18 | 994 / 600 / 16 | 1,237 / 720 / 18 |
| ulule/deepcopier | 2,481 / 5,712 / 62 | 1,748 / 3,744 / 41 | 2,517 / 5,712 / 62 |

mapstructure leads on Complex only because it reuses the `map[string]string` instead of copying it.
FastCopier with generated code is within 10 ns of the hand-written copy on Complex (169 vs 159 ns) and
allocates less (2 allocs, the new map). The README tables come from a different CPU (the CI runner), so
they are not comparable with these.

Struct shapes (`benchmarks/bench_types.go`): Simple is 5 scalar fields; Nested adds a `Simple`, a
3-element `[]string` and a 5-element `[]int`; Complex adds a `[]Simple` (3), a `map[string]string`
(3) and a Nested.

### Deep (Organisation: 10 employees, nested pointers, maps, pointer cycles)

| Library | ns/op | B/op | allocs/op | Handles cycles? |
|---------|------:|-----:|----------:|:---------------:|
| Manual (baseline) | 3,121 | 14,552 | 104 | explicit |
| FastCopier.Copy (`CircularRefSkip`, reused dst) | 15,496 | 21,001 | 183 | detects (error / skip) |
| FastCopier.Clone (`CircularRefSkip`) | 14,863 | 25,819 | 226 | detects (error / skip) |
| FastCopier.Copy (`WithPreserveSharing`, reused dst) | 6,772 | 4,450 | 29 | rebuilds cycles |
| FastCopier.Clone (`WithPreserveSharing`) | 5,669 | 9,268 | 72 | rebuilds cycles |
| jinzhu/copier (shallow) | 1,714 | 704 | 22 | shallow pointers |
| ulule/deepcopier (shallow) | 4,175 | 10,496 | 114 | shallow pointers |
| tiendc/go-deepcopy, huandu/go-clone, go-viper/mapstructure | stack overflow | | | no guard |
| encoding/json | infinite loop | | | no guard |

The default copy expands every reference separately, so shared pointers become independent copies;
`Manual` copies the shared manager once but each `Department` reference separately. The
`WithPreserveSharing` rows reproduce the source graph exactly and are the ones to compare with
`Manual`. Shallow libraries "succeed" only because they never recurse into the pointed-to structs.
go-deepcopy and go-clone were re-checked against their pinned versions and still overflow the stack.

### Upstream go-deepcopy suite (small struct with a slice and a nested struct)

| Library | Mode | Depth | Same type | Different types |
|---------|------|:-----:|----------:|----------------:|
| Manual (baseline) | into dst | deep | 19.5 / 80 / 1 | 23.3 / 80 / 1 |
| **FastCopier.Copy** | into dst | deep | 119 / 192 / 2 | 457 / 288 / 2 |
| tiendc/go-deepcopy | into dst | deep | 309 / 248 / 4 | 487 / 344 / 4 |
| mohae/deepcopy | new value | deep | 721 / 640 / 26 | 1,299 / 1,216 / 43 |
| barkimedes/go-deepcopy | new value | deep | 900 / 888 / 13 | 1,520 / 1,464 / 15 |
| mitchellh/copystructure | new value | deep | 3,574 / 4,552 / 116 | 6,467 / 7,784 / 196 |
| jinzhu/copier | into dst | shallow | 4,128 / 824 / 39 | 8,173 / 1,456 / 73 |
| ulule/deepcopier | into dst | shallow | 15,785 / 44,720 / 484 | 17,441 / 50,704 / 548 |

Each iteration copies into a fresh zero `dst`, so FastCopier allocates its slice here; the
"new value" libraries clone the source type without converting it, even on *Different types*.

---

## Code-Generation Tier (FastCopier-specific)

| Benchmark | ns/op | B/op | allocs/op |
|-----------|------:|-----:|----------:|
| GeneratedDirect_Simple | 0.252 | 0 | 0 |
| Generated_Via_Copy_Simple | 19.8 | 0 | 0 |
| GeneratedDirect_Nested | 5.09 | 0 | 0 |
| Generated_Via_Copy_Nested | 34.3 | 0 | 0 |
| GeneratedDirect_Complex | 114 | 336 | 2 |
| Generated_Via_Copy_Complex | 157 | 336 | 2 |

The gap between `Direct` and `Via_Copy` is plan lookup and dispatch inside `Copy`. Calling the
generated `CopyXToY` function (or the helpers in package `genrt`) directly skips it.
`fastcopier-gen` registers no copier for same-type flat, tag-free structs, because the engine's
whole-value assignment is already faster.

---

## Key Optimizations

- **Flat types**: structs and slices of scalars (and flat structs) are detected once at plan-build
  time; a same-type, tag-free flat struct is assigned whole, and `Clone` of one returns the value.
  Slices of flat elements are bulk-copied.
- **Lock-free plan table**: the plan cache is a copy-on-write table, so lookups take no lock.
- **Context-free fast paths**: option-free `Copy` / `Clone` skip the pooled `Context` when the plan
  never reads it.
- **Slice reuse**: a `dst` slice with enough capacity is overwritten in place, guarded by a single-pass
  overlap check against `src` and sibling `dst` slices.
- **Fresh-dst assignment**: a destination that owns no reusable arrays gets one whole-struct assignment
  plus a deep copy of its reference fields.
- **Cycle tracking**: in-progress pointers live in a small fixed path stack and spill to a map only
  for deeper graphs.
- **Generated copiers**: `fastcopier-gen` emits plain field assignments registered at `init()`;
  `Copy` dispatches to them when the tag key matches.

---

## Safety Comparison

| Feature | FastCopier | go-deepcopy | go-clone | mapstructure | jinzhu/copier | ulule |
|---------|:----------:|:-----------:|:--------:|:------------:|:-------------:|:-----:|
| Circular reference detection | detects (error / skip) | crash | crash | crash | shallow | shallow |
| True deep copy of pointers | yes | yes | yes | no | no | no |
| Zero allocations (no maps) | yes | no | no | no | no | no |
| Flat struct fast path | yes | no | no | no | no | no |
| Embedded struct promotion | yes | yes | yes | yes | yes | yes |
| Struct tag support | yes | yes | — | yes | yes | yes |
| Optional code generation | yes | no | no | no | no | no |
