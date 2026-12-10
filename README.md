# FastCopier

[![Go Reference](https://pkg.go.dev/badge/github.com/expego/fastcopier.svg)](https://pkg.go.dev/github.com/expego/fastcopier)
[![Go Report Card](https://goreportcard.com/badge/github.com/expego/fastcopier)](https://goreportcard.com/report/github.com/expego/fastcopier)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

Fast, safe Go deep-copy library for structs, slices, maps — **zero allocations on repeated flat copies, deep by default**.

`fastcopier.Copy` is drop-in simple, benchmark-proven, and built for production DTO mapping, PATCH merging, and hot-path data transforms.

## Install

```bash
go get github.com/expego/fastcopier
```

Requires Go 1.27 or later. The root module has no external dependencies.

## Why teams pick FastCopier

- Deep copy of exported fields (no accidental slice/map aliasing); the unexported-field rules are listed under [Copy semantics](#copy-semantics)
- Zero allocations for repeated struct/slice copies that hold no pointers or maps
- Cycle-safe pointer traversal with configurable policy
- `Inspect` + `MustRegister` for startup-time mapping validation
- Optional `RegisterCopier` / `fastcopier-gen` path for reflection-free hot paths

## Performance

<!-- BENCHMARK_RESULTS_START -->

FastCopier is compared against 7 libraries; read the notes under each table before comparing rows.  
Benchmarks run on AMD EPYC 9V45 96-Core Processor, go1.27.4, `-benchtime=3s`.

### Simple Struct (5 primitive fields)

| Library | ns/op | B/op | allocs/op | vs FastCopier |
|---------|------:|-----:|----------:|:-------------:|
| Manual (baseline) | 0.242 | 0 | 0 | 96.5× faster |
| **FastCopier (with gen)** | 23.4 | 0 | 0 | **—** |
| FastCopier (pure reflect) | 23.8 | 0 | 0 | on-par |
| FastCopier.Clone | 9.74 | 0 | 0 | 2.4× faster |
| huandu/go-clone | 89.7 | 128 | 2 | 3.8× slower |
| tiendc/go-deepcopy | 116 | 32 | 1 | 5.0× slower |
| jinzhu/copier | 1,596 | 496 | 18 | **68.2× slower** |
| go-viper/mapstructure | 86.5 | 176 | 3 | 3.7× slower |
| ulule/deepcopier | 3,336 | 5,712 | 62 | **142.5× slower** |
| encoding/json | 948 | 160 | 2 | **40.5× slower** |

### Nested Struct (struct + slices)

| Library | ns/op | B/op | allocs/op | vs FastCopier |
|---------|------:|-----:|----------:|:-------------:|
| Manual (baseline) | 29.5 | 96 | 2 | 1.5× faster |
| **FastCopier (with gen)** | 44.3 | 0 | 0 | **—** |
| FastCopier (pure reflect) | 198 | 0 | 0 | 4.5× slower |
| FastCopier.Clone | 91.1 | 320 | 3 | 2.1× slower |
| huandu/go-clone | 252 | 480 | 7 | **5.7× slower** |
| tiendc/go-deepcopy | 326 | 176 | 5 | **7.4× slower** |
| jinzhu/copier | 1,403 | 600 | 16 | **31.7× slower** |
| go-viper/mapstructure | 113 | 288 | 4 | 2.6× slower |
| ulule/deepcopier | 2,269 | 3,744 | 41 | **51.2× slower** |
| encoding/json | 1,759 | 400 | 3 | **39.7× slower** |

### Complex Struct (nested + slice of structs + map)

| Library | ns/op | B/op | allocs/op | vs FastCopier |
|---------|------:|-----:|----------:|:-------------:|
| Manual (baseline) | 192 | 568 | 5 | on-par |
| **FastCopier (with gen)** | 179 | 336 | 2 | **—** |
| FastCopier (pure reflect) | 544 | 336 | 2 | 3.0× slower |
| FastCopier.Clone | 279 | 920 | 6 | 1.6× slower |
| huandu/go-clone | 1,041 | 1,568 | 21 | **5.8× slower** |
| tiendc/go-deepcopy | 812 | 432 | 13 | 4.5× slower |
| jinzhu/copier | 1,645 | 720 | 18 | **9.2× slower** |
| go-viper/mapstructure | 122 | 352 | 4 | 1.5× faster |
| ulule/deepcopier | 3,105 | 5,712 | 62 | **17.3× slower** |
| encoding/json | 4,533 | 1,033 | 19 | **25.3× slower** |

> `jinzhu/copier`, `ulule/deepcopier` and `go-viper/mapstructure` return a `dst` whose slices and map share memory with `src` (shallow copy), so on Nested and Complex they skip work FastCopier does; mapstructure's Complex lead comes from reusing the map instead of copying it.

### Deep Struct (Organisation: 10 employees, circular references)

| Library | ns/op | Handles cycles? |
|---------|------:|:---------------:|
| Manual (baseline) | 4,664 | ✅ (explicit) |
| **FastCopier (with gen)** | 23,054 | **✅ detects (error / skip)** |
| FastCopier (preserve sharing) | 9,675 | ✅ preserves cycles |
| FastCopier.Clone | 21,062 | ✅ detects (error / skip) |
| huandu/go-clone | ❌ stack overflow | ❌ |
| tiendc/go-deepcopy | ❌ stack overflow | ❌ |
| jinzhu/copier | 2,401 | ⚠️ shallow ptrs |
| go-viper/mapstructure | ❌ stack overflow | ❌ |
| ulule/deepcopier | 5,522 | ⚠️ shallow ptrs |
| encoding/json | ❌ infinite loop | ❌ |

> **FastCopier with generated code beats manual copy on Complex** (179 vs 192 ns/op).  
> FastCopier **detects** pointer cycles: by default `Copy` returns `ErrCircularReference`; with `CircularRefSkip` it completes the copy and sets back-references to nil.  
> The `FastCopier` Deep row uses `CircularRefSkip` and copies every reference separately (23 heap `Employee`s + 23 `Department`s from 1 + 1 in `src`).  
> `FastCopier (preserve sharing)` uses `WithPreserveSharing(true)`: shared pointers stay shared and cycles are rebuilt, so `dst` has the same shape as `src` (1 + 1).  
> That row is the one comparable to `Manual`, which also copies the shared manager once (but each `Department` reference separately: 1 + 11).  
> `⚠️ shallow ptrs` = pointer fields are copied as-is (same address), not recursively cloned.

**Allocation notes:**
- **Structs and slices:** zero allocations on repeated calls when they hold no pointers or maps (`sync.Pool` + slice capacity reuse); pointer fields get a fresh pointee on every call
- **Maps:** unavoidable allocation per call (new map required every time)
- **First call:** allocates the copy plan; all subsequent calls reuse it from the sharded cache

See [docs/BENCHMARKS.md](docs/BENCHMARKS.md) for the full comparison including the code-generation tier and safety matrix.

<!-- BENCHMARK_RESULTS_END -->

## Features

- ✅ **Zero allocations** for pointer-free, map-free structs and slices on repeated calls into a reused `dst` (slice capacity reuse)
- ✅ **Native slice/map support** — `Copy(&dstSlice, &srcSlice)` works directly, no loops needed
- ✅ **`Map[Src, Dst]`** — generic helper for `[]Src → []Dst` conversion without pre-declaring destination
- ✅ **`Merge`** — PATCH semantics: only non-zero source fields overwrite destination
- ✅ **`Inspect`** — human-readable plan showing exactly what will be copied and how
- ✅ **`MustRegister`** — fail-fast startup validator to catch field mismatches before production
- ✅ **Structured errors** — `*CopyError` with field-level context; `errors.Is` / `errors.As` compatible
- ✅ **Flat struct fast path** — same-type, tag-free structs with only scalar fields are assigned whole; `Clone` of such a type just returns the value
- ✅ **Flat-struct-slice bulk copy** — `[]FlatStruct`, `[]string`, `[]int`, etc. copied with a single `reflect.Copy` call
- ✅ **`RegisterCopier`** — register a hand-written or generated zero-reflection copy function for any type pair
- ✅ **`fastcopier-gen`** — optional CLI that generates copiers from your Go types; they follow the caller's options and cycle policy
- ✅ **No code generation required** — pure reflection engine works out of the box with any struct
- ✅ **Plan cache** — copy plans built once per type pair and looked up without locks
- ✅ **Circular reference detection** — pointer cycles and maps/slices that contain themselves (e.g. via `any`)
- ✅ **`WithPreserveSharing`** — opt-in graph-preserving copy: shared pointers stay shared, pointer cycles are rebuilt
- ✅ **Struct tag support** — `fastcopier:"field_name"` or `fastcopier:"-"` to skip
- ✅ **Embedded struct support** with field promotion
- ✅ **Type conversion** between compatible types
- ✅ **Deep copy** for nested structs, slices, and maps
- ✅ **Concurrent-safe** global plan cache

### Copy semantics

- **Unexported fields** never panic. Reflection cannot set them one by one, so:
  - a struct whose fields are all unexported (`time.Time`, `netip.Addr`, …) is copied as one value;
    `Merge` keeps `dst` when `src` is zero;
  - `Copy` between two values of the same struct type carries unexported fields over with the whole
    struct, and unexported pointers, slices and maps stay **shared** with `src`; exported fields are
    still deep-copied;
  - `Merge`, `WithFields`, copies between different types, and same-type structs that use a
    `fastcopier:"-"` tag leave `dst`'s unexported fields untouched.
  `fastcopier-gen` leaves same-type pairs with unexported fields, shadowed field keys and flat tag-free
  same-type pairs to the engine.
- **Shared pointers are not preserved by default**: two fields pointing at one `*T` become two independent copies.
- **`WithPreserveSharing(true)`** keeps a per-call memo, like Python's `copy.deepcopy`: each `src` pointee is
  copied once, so `p == q` in `src` exactly when `p' == q'` in `dst`, and pointer cycles are rebuilt instead
  of reported or cut, whatever the `CircularRefPolicy`. A pointer back to the root `src` resolves to `dst`.
  `dst` still never points into `src`. Scope (v1): pointers only, including pointers held in interfaces,
  map values and slice elements; maps and slices themselves are copied once per reference, and a pointer
  to a field or element of another value gets its own copy. The option bypasses `RegisterCopier` /
  generated copiers (they cannot see the memo) and is ignored by `Merge` / `WithSkipZeroFields`.
- **Generated copiers** (`fastcopier-gen`) receive the call's options: they track pointer, slice and map
  cycles under the caller's `CircularRefPolicy`, are used only when the call's tag key matches the one they
  were generated with, and are bypassed by `Merge`, `WithFields` and `WithPreserveSharing`. Hand-written
  `RegisterCopier` functions manage their own cycles.
- **Pre-populated dst is replaced, not merged**: existing maps and pointers in `dst` are replaced with
  fresh copies and never written through. Use `Merge` to keep existing `dst` data.
- **Slices in dst are reused**: a `dst` slice with enough capacity has its array overwritten in place, so
  other references to that array see the new contents. On the reflection path, a `dst` slice whose array is
  shared with a `src` slice or another `dst` slice of the same struct (or of the same struct element of a
  slice or array) gets a new array instead; so does every `dst` array once more than 8 distinct shared
  arrays are found in one call. Not detected: sharing reached through pointers, maps or interfaces, across
  different elements, between a slice and one nested inside an element of another slice, or between rows
  of a `[][]T`. Generated copiers reuse `dst` slices without this check.
- **`unsafe`** appears in two places only: `engine.go` reads a `reflect.Type`'s data pointer to hash it for the plan
  cache, and `register.go` casts addressable `reflect.Value`s to typed pointers to call registered copiers without boxing.
- **Fields behind an unexported embedded pointer** (`struct{ *inner }`) are not promoted.
- **Channels and funcs are copied by reference.**
- **Cycles**: `CircularRefError` (default) returns `ErrCircularReference`; `CircularRefSkip` leaves the
  back-reference (pointer, map or slice) zero in `dst`. With `WithPreserveSharing(true)` pointer cycles are
  rebuilt; cycles made only of maps, slices and interfaces still follow the policy.

## Quick Start

```go
import "github.com/expego/fastcopier"

type Source struct {
    Name  string
    Age   int
    Email string
}

type Destination struct {
    Name  string
    Age   int
    Email string
}

func main() {
    src := Source{Name: "John", Age: 30, Email: "john@example.com"}
    var dst Destination

    if err := fastcopier.Copy(&dst, &src); err != nil {
        log.Fatal(err)
    }
}
```

### Slice and Map Copying

`Copy` handles slices and maps natively — no loops required:

```go
// []Src → []Dst (different types)
var dstUsers []UserDTO
fastcopier.Copy(&dstUsers, &srcUsers)

// Generic helper — no pre-declaration needed
dtos, err := fastcopier.Map[UserEntity, UserDTO](entities)

// map copy
var dstMap map[string]string
fastcopier.Copy(&dstMap, &srcMap)
```

### Merge (PATCH semantics)

Only non-zero source fields overwrite the destination — ideal for REST PATCH endpoints:

```go
existing := User{Name: "Alice", Age: 30, Email: "alice@example.com"}
patch := User{Email: "new@example.com"} // only Email is non-zero

fastcopier.Merge(&existing, &patch)
// existing.Name == "Alice", existing.Age == 30, existing.Email == "new@example.com"
```

### Inspect — Audit Your Mappings

See exactly what will be copied before it runs. Useful for debugging silent field mismatches and for AI coding agents:

```go
plan, err := fastcopier.Inspect(&UserDTO{}, &UserEntity{})
if err != nil {
    log.Fatal(err)
}
fmt.Print(plan)
// Copy fastcopier_test.UserEntity → fastcopier_test.UserDTO
//   ID                   → ID                     [int]  assign
//   Name                 → Name                   [string]  assign
//   skipped (no dst match): [Email]
```

### MustRegister — Fail Fast at Startup

Pre-build and validate copy plans at program startup. Panics immediately if a mapping is invalid:

```go
func init() {
    fastcopier.MustRegister(&UserDTO{}, &UserEntity{})
    fastcopier.MustRegister(&OrderDTO{}, &OrderEntity{})
}
```

### Code Generation from Real Code (DTO mapping use case)

Use this when one mapping pair is called on hot path (API response mapping, event projection, ETL transform).

Example project layout:

```text
internal/user/
  entity.go
  dto.go
  mapper_gen.go   # generated
```

`entity.go`:

```go
package user

//go:generate go run github.com/expego/fastcopier/cmd/fastcopier-gen -src=UserEntity -dst=UserDTO -out=mapper_gen.go

type UserEntity struct {
    ID    int64
    Name  string
    Email string
}

type UserDTO struct {
    ID    int64
    Name  string
    Email string
}
```

Generate copier from real types:

```bash
go generate ./internal/user
```

Generated file auto-registers copier in `init()`. Then regular API stays unchanged:

```go
var dto UserDTO
if err := fastcopier.Copy(&dto, &entity); err != nil {
    return err
}
```

`fastcopier.Copy` now routes this pair to generated function (no reflection for this mapping pair).

### Struct Tags

```go
type Source struct {
    UserName string `fastcopier:"Name"`  // map to different field name
    UserAge  int    `fastcopier:"Age"`
    Internal string `fastcopier:"-"`     // skip this field
}

type Destination struct {
    Name string
    Age  int
}
```

> **Migration from `jinzhu/copier`:** The default tag key is `fastcopier` (not `copier`) to avoid
> silent conflicts when both libraries are present. To keep using `copier` tags, call
> `fastcopier.SetDefaultTagName("copier")` once at startup.

### Embedded Structs

Embedded struct fields are automatically promoted:

```go
type Base struct {
    ID   int
    Name string
}

type Source struct {
    Base
    Email string
}

type Destination struct {
    ID    int
    Name  string
    Email string
}
```

### Options

```go
// Disable copying between pointers and values
fastcopier.Copy(&dst, &src, fastcopier.WithCopyBetweenPtrAndValue(false))

// Silently skip non-copyable types instead of returning an error
fastcopier.Copy(&dst, &src, fastcopier.WithIgnoreNonCopyableTypes(true))

// Only copy specific fields
fastcopier.Copy(&dst, &src, fastcopier.WithFields("Name", "Email"))

// Skip zero-value source fields (PATCH semantics)
fastcopier.Copy(&dst, &src, fastcopier.WithSkipZeroFields(true))

// Keep shared pointers shared and rebuild pointer cycles (see Copy semantics)
fastcopier.Copy(&dst, &src, fastcopier.WithPreserveSharing(true))
```

### Structured Errors

Errors carry field-level context for precise diagnostics:

```go
err := fastcopier.Copy(&dst, &src)

var ce *fastcopier.CopyError
if errors.As(err, &ce) {
    fmt.Printf("failed: %s → %s (field %q): %v\n",
        ce.SrcType, ce.DstType, ce.SrcField, ce.Err)
}

// Sentinel errors still work with errors.Is:
if errors.Is(err, fastcopier.ErrTypeNonCopyable) { ... }
```

## How It Beats the Competition

### vs tiendc/go-deepcopy

go-deepcopy is a well-engineered library. FastCopier beats it through:

1. **Flat struct fast path** — structs composed entirely of scalar fields are detected at plan-build time. Their copy reduces to one whole-value assignment instead of N per-field operations.
2. **Flat-struct-slice bulk copy** — `[]FlatStruct`, `[]string`, `[]int`, etc. are copied with a single `reflect.Copy` call rather than element-by-element iteration through the reflect interface.
3. **Context-free fast paths** — option-free `Copy` / `Clone` skip the pooled `Context` entirely when the plan never reads it.
4. **Cheap cycle tracking** — in-progress pointers sit in a small fixed array on the call context and spill to a map only for deeper graphs, so acyclic copies allocate nothing for it.
5. **In-place slice resize** — when the destination slice has sufficient capacity, the backing array is reused by updating the slice header in-place, avoiding `reflect.MakeSlice` (unless the overlap guard finds it shared).
6. **Upfront pointer dereference** — the source pointer is dereferenced once in `Copy()`, eliminating a `ptr2ValueCopier` wrapper in the hot path.
7. **`RegisterCopier` / code generation** — for hot paths, `fastcopier-gen` generates plain field-assignment functions that are registered at `init()`. `fastcopier.Copy` routes to them automatically, bypassing reflection entirely and reaching parity with hand-written code (see the Complex rows in the benchmark tables).

### vs jinzhu/copier and ulule/deepcopier

Both are shallow for slices and maps (the result shares them with `src`). FastCopier caches the entire copy plan (which fields to copy, how to copy them) per type pair on first use, so subsequent calls pay only the cost of executing the plan — no type inspection, no map lookups, no string comparisons.

## Architecture

See [ARCHITECTURE.md](ARCHITECTURE.md) for a full walkthrough of the algorithm — entry-point flow, plan resolution tree, caching design, circular-reference detection, and flat-type fast paths.

See [docs/RESEARCH.md](docs/RESEARCH.md) for design decisions and [docs/BENCHMARKS.md](docs/BENCHMARKS.md) for detailed results.

## License

MIT
