# Benchmark Results

> Dated snapshot (2026-12-11). CI regenerates the tables in the [README](../README.md#performance), and those are the
> current numbers. This file has the method, the results that the README does not show, and the safety matrix.

## Test Environment

- **CPU**: Apple M4, darwin/arm64, go1.27
- **Run**: `go test -run='^$' -bench=. -benchmem -benchtime=300ms -count=3` in `benchmarks/`, median of 3.
  The machine was shared with other jobs, so treat differences under ~15% as noise.
- **Method**: every library copies the same fully-populated source struct; the *Mode* column says
  whether it writes into an existing `dst` or returns a new value.

## Libraries Under Test

[`benchmarks/go.mod`](../benchmarks/go.mod) pins the versions. The CI benchmark first updates jinzhu/copier,
go-deepcopy, deepcopier, mapstructure and go-clone to their latest versions.

| Library | Mode | Copy depth |
|---------|------|------------|
| FastCopier `Copy` | into dst | deep |
| FastCopier `Clone` | new value | deep |
| tiendc/go-deepcopy | into dst | deep |
| jinzhu/copier with `Option{DeepCopy: true}` | into dst | deep on the Simple, Nested, Complex and upstream fixtures (`TestJinzhuDeepCopySharing`) |
| huandu/go-clone, mohae/deepcopy, barkimedes/go-deepcopy, mitchellh/copystructure | new value | deep |
| encoding/json round trip | into dst | deep (via serialization) |
| jinzhu/copier (default), ulule/deepcopier, go-viper/mapstructure | into dst | **shallow**: slices and maps are shared with `src` |

Shallow libraries skip the allocation work a deep copy must do, so their rows are not comparable
with the deep ones.

FastCopier `Copy` is measured in two modes: default (generated copiers registered, where the
generator emits one) and `-tags fastcopier_no_gen` (pure reflection).

## Reading the README Tables

- Struct shapes (`benchmarks/bench_types.go`): Simple is 5 scalar fields; Nested adds a `Simple`, a 3-element
  `[]string` and a 5-element `[]int`; Complex adds a `[]Simple` (3), a `map[string]string` (3) and a Nested.
- mapstructure is fast on Complex only because it reuses the `map[string]string` instead of copying it.
- In the upstream go-deepcopy suite, each iteration copies into a fresh zero `dst`, so FastCopier allocates its slice
  there. The "new value" libraries clone the source type without converting it, also on *Different types*.

## Results That the README Does Not Show

### Clone with generated copiers and with pure reflection

Each cell is ns/op / B/op / allocs/op.

| Mode | Simple | Nested | Complex |
|------|-------:|-------:|--------:|
| FastCopier.Clone | 8.03 / 0 / 0 | 65.2 / 320 / 3 | 244 / 920 / 6 |
| FastCopier.Clone (pure reflect) | 7.96 / 0 / 0 | 154 / 320 / 3 | 391 / 920 / 6 |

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

The default copy expands every reference separately, so shared pointers become independent copies;
`Manual` copies the shared manager once but each `Department` reference separately. The
`WithPreserveSharing` rows keep the pointer graph of the source and are the ones to compare with
`Manual`. Shallow libraries "succeed" only because they never recurse into the pointed-to structs.
`TestCycleProbe` copies the same struct with each library in a child process. With the pinned versions, and with
go-clone v1.8.0 and mapstructure v2.6.0 (2026-12-24):

| Library | Result on the cyclic struct |
|---------|-----------------------------|
| tiendc/go-deepcopy, huandu/go-clone `Clone`, jinzhu/copier `DeepCopy: true` | stack overflow |
| encoding/json round trip | returns an error |
| jinzhu/copier (default), ulule/deepcopier, go-viper/mapstructure | completes, `dst` shares memory with `src` |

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
generated `CopyXToY` function directly skips it.
`fastcopier-gen` registers no copier for same-type flat, tag-free structs, because the engine's
whole-value assignment is already faster.

## Safety Comparison

| Feature | FastCopier | go-deepcopy | go-clone | mapstructure | jinzhu/copier | ulule |
|---------|:----------:|:-----------:|:--------:|:------------:|:-------------:|:-----:|
| Circular reference detection | detects (error / skip) | crash | crash | shallow | shallow (crash with `DeepCopy`) | shallow |
| True deep copy of pointers | yes | yes | yes | no | only with `DeepCopy` | no |
| Zero allocations into a reused `dst` (no pointers, maps or interfaces) | yes | no | no | no | no | no |
| Flat struct fast path | yes | no | no | no | no | no |
| Embedded struct promotion | yes | yes | yes | yes | yes | yes |
| Struct tag support | yes | yes | skip and shallow copy only | yes | yes | yes |
| Optional code generation | yes | no | no | no | no | no |

The ratings are for default options unless noted and, for go-clone, for `Clone`. Not measured here: go-clone's
`Slowly`, which handles cycles.
