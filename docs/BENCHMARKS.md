# Benchmark Results

> Dated snapshot (2026-12-11, v0.2.x). CI regenerates the tables in the [README](../README.md#performance), and those are the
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

## Reading the README Tables

- Struct shapes (`benchmarks/bench_types.go`): Simple is 5 scalar fields; Nested adds a `Simple`, a 3-element
  `[]string` and a 5-element `[]int`; Complex adds a `[]Simple` (3), a `map[string]string` (3) and a Nested.
- mapstructure is fast on Complex only because it reuses the `map[string]string` instead of copying it.
- In the upstream go-deepcopy suite, each iteration copies into a fresh zero `dst`, so FastCopier allocates its slice
  there.

## Results That the README Does Not Show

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

How to read these rows: see the notes under the
[README Deep table](../README.md#deep-struct-organisation-10-employees-circular-references).
`TestCycleProbe` measures how each other library handles the cycle; the results are in the README Deep table.

## Safety Comparison

| Feature | FastCopier | go-deepcopy | go-clone | mapstructure | jinzhu/copier | ulule |
|---------|:----------:|:-----------:|:--------:|:------------:|:-------------:|:-----:|
| Circular reference detection | detects (error / skip) | crash | crash | shallow | shallow (crash with `DeepCopy`) | shallow |
| True deep copy of pointers | yes | yes | yes | no | only with `DeepCopy` | no |
| Zero allocations into a reused `dst` (no pointers, maps or interfaces) | yes | no | no | no | no | no |
| Flat struct fast path | yes | no | no | no | no | no |
| Embedded struct promotion | yes | yes | yes | yes | yes | yes |
| Struct tag support | yes | yes | skip and shallow copy only | yes | yes | yes |

The ratings are for default options unless noted and, for go-clone, for `Clone`. Not measured here: go-clone's
`Slowly`, which handles cycles.
