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

Optional code generator (a separate module):

```bash
go get -tool github.com/expego/fastcopier/cmd/fastcopier-gen@latest
```

This pins the generator in your `go.mod` (run it with `go tool fastcopier-gen`); keep the generator and the library at the same version, as generated files do not compile with an older library.

## Why teams pick FastCopier

- Deep copy of exported fields (no accidental slice/map aliasing); the unexported-field rules are listed under [Copy semantics](#copy-semantics)
- Zero allocations for repeated copies of structs and slices without pointers, maps or interfaces
- Cycle-safe pointer traversal with configurable policy
- `Inspect` + `MustRegister` to check mappings at startup
- Optional hand-written or generated copiers (`RegisterCopier`, `fastcopier-gen`) for hot paths

## Performance

<!-- BENCHMARK_RESULTS_START -->

Libraries are grouped by what the call does: *copy into an existing dst* and *clone / new value* are compared within their own group, and shallow libraries are listed apart because they share slices and maps with `src`.  
Benchmarks run on INTEL(R) XEON(R) PLATINUM 8573C, go1.27.5, `-benchtime=3s`.

### Simple, Nested and Complex structs

Simple: 5 primitive fields. Nested: struct + slices. Complex: nested struct + slice of structs + map. Each cell is ns/op · B/op · allocs/op.

#### Copy into an existing dst (deep copy)

| Library | Simple | Nested | Complex |
|---------|------:|------:|------:|
| Manual (baseline) | 0.327 ns · 0 B · 0 allocs | 46.2 ns · 96 B · 2 allocs | 297 ns · 568 B · 5 allocs |
| **FastCopier.Copy (with gen)** | 22.4 ns · 0 B · 0 allocs | 72.8 ns · 0 B · 0 allocs | 213 ns · 336 B · 2 allocs |
| FastCopier.Copy (pure reflect) | 22.7 ns · 0 B · 0 allocs | 324 ns · 0 B · 0 allocs | 721 ns · 336 B · 2 allocs |
| tiendc/go-deepcopy | 167 ns · 32 B · 1 allocs | 501 ns · 176 B · 5 allocs | 1,353 ns · 432 B · 13 allocs |
| encoding/json round trip | 1,361 ns · 160 B · 2 allocs | 2,802 ns · 400 B · 3 allocs | 7,757 ns · 1,033 B · 19 allocs |

#### Clone / new value (deep copy)

| Library | Simple | Nested | Complex |
|---------|------:|------:|------:|
| **FastCopier.Clone** | 9.18 ns · 0 B · 0 allocs | 122 ns · 320 B · 3 allocs | 335 ns · 920 B · 6 allocs |
| huandu/go-clone | 131 ns · 128 B · 2 allocs | 411 ns · 480 B · 7 allocs | 1,679 ns · 1,568 B · 21 allocs |

#### Shallow libraries (slices and maps shared with src; not comparable)

| Library | Simple | Nested | Complex |
|---------|------:|------:|------:|
| jinzhu/copier (shallow) | 2,579 ns · 496 B · 18 allocs | 2,146 ns · 600 B · 16 allocs | 2,648 ns · 720 B · 18 allocs |
| go-viper/mapstructure (shallow) | 132 ns · 176 B · 3 allocs | 181 ns · 288 B · 4 allocs | 200 ns · 352 B · 4 allocs |
| ulule/deepcopier (shallow) | 4,799 ns · 5,712 B · 62 allocs | 3,416 ns · 3,744 B · 41 allocs | 4,811 ns · 5,712 B · 62 allocs |

> `jinzhu/copier`, `ulule/deepcopier` and `go-viper/mapstructure` return a `dst` whose slices and maps share memory with `src`, so on Nested and Complex they skip work the deep copiers do. Their numbers say nothing about deep-copy speed.

> **FastCopier with generated code beats manual copy on Complex** (213 vs 297 ns/op).

### Deep Struct (Organisation: 10 employees, circular references)

| Library | ns/op | Handles cycles? |
|---------|------:|:---------------:|
| Manual (baseline) | 7,304 | ✅ (explicit) |
| **FastCopier.Copy (with gen)** | 30,915 | **✅ detects (error / skip)** |
| FastCopier.Copy (preserve sharing) | 13,264 | ✅ preserves cycles |
| **FastCopier.Clone** | 28,461 | ✅ detects (error / skip) |
| huandu/go-clone | ❌ stack overflow | ❌ |
| tiendc/go-deepcopy | ❌ stack overflow | ❌ |
| jinzhu/copier (shallow) | 3,706 | ⚠️ shallow ptrs |
| go-viper/mapstructure (shallow) | ❌ stack overflow | ❌ |
| ulule/deepcopier (shallow) | 8,296 | ⚠️ shallow ptrs |
| encoding/json round trip | ❌ infinite loop | ❌ |

> FastCopier **detects** pointer cycles: by default `Copy` returns `ErrCircularReference`; with `CircularRefSkip` it completes the copy and sets back-references to nil.  
> The `FastCopier.Copy` and `Clone` Deep rows use `CircularRefSkip` and copy every reference separately, so shared pointers become independent copies.  
> `FastCopier.Copy (preserve sharing)` uses `WithPreserveSharing(true)`: shared pointers stay shared and cycles are rebuilt, so `dst` has the same shape as `src`.  
> That row is the one comparable to `Manual`, which also copies the shared manager once (but each `Department` reference separately).  
> `⚠️ shallow ptrs` = pointer fields are copied as-is (same address), not recursively cloned.

### Upstream go-deepcopy suite (small struct with a slice and a nested struct)

| Library | Mode | Copy depth | Same type | Different types |
|---------|------|:----------:|----------:|----------------:|
| Manual (baseline) | into dst | deep | 44.1 ns · 80 B · 1 allocs | 52.1 ns · 80 B · 1 allocs |
| **FastCopier.Copy** | into dst | deep | 228 ns · 192 B · 2 allocs | 792 ns · 288 B · 2 allocs |
| tiendc/go-deepcopy | into dst | deep | 584 ns · 248 B · 4 allocs | 924 ns · 344 B · 4 allocs |
| mohae/deepcopy | clone | deep | 1,396 ns · 640 B · 26 allocs | 2,393 ns · 1,216 B · 43 allocs |
| barkimedes/go-deepcopy | clone | deep | 1,486 ns · 888 B · 13 allocs | 2,463 ns · 1,464 B · 15 allocs |
| mitchellh/copystructure | clone | deep | 7,580 ns · 4,552 B · 116 allocs | 13,666 ns · 7,784 B · 196 allocs |
| jinzhu/copier | into dst | **shallow** | 8,337 ns · 824 B · 39 allocs | 16,646 ns · 1,456 B · 73 allocs |
| ulule/deepcopier | into dst | **shallow** | 32,349 ns · 44,720 B · 484 allocs | 36,047 ns · 50,704 B · 548 allocs |

> The `clone` libraries take no `dst`, so on *Different types* they clone the source type without converting it; FastCopier and go-deepcopy convert into a fresh destination struct.

**Allocation notes:**
- **Structs and slices:** zero allocations on repeated calls into a reused `dst` when they hold no pointers or maps; pointer fields get a fresh pointee on every call
- **Maps:** unavoidable allocation per call (new map required every time)
- **First call:** builds the copy plan; later calls reuse it from the plan cache

See [docs/BENCHMARKS.md](docs/BENCHMARKS.md) for the full comparison including the code-generation tier and safety matrix.

<!-- BENCHMARK_RESULTS_END -->

## Features

- ✅ **Zero allocations** on repeated calls into a reused `dst` for structs and slices without pointers, maps or interfaces, when their slices [can be reused](#copy-semantics)
- ✅ **Native slice/map support** — `Copy(&dstSlice, &srcSlice)` works directly, no loops needed
- ✅ **`Map[Src, Dst]`** — generic helper for `[]Src → []Dst` conversion without pre-declaring destination
- ✅ **`Merge`** — PATCH semantics: only non-zero source fields overwrite destination
- ✅ **`Inspect`** — human-readable plan of which fields are copied and how
- ✅ **`MustRegister`** — panics at startup if field types do not fit or a `required` field has no match
- ✅ **Structured errors** — `*CopyError` with field-level context; `errors.Is` / `errors.As` compatible
- ✅ **Flat struct fast path** — same-type, tag-free structs without pointers, slices, maps or interfaces are assigned whole; `Clone` of such a type just returns the value
- ✅ **Flat-struct-slice bulk copy** — `[]FlatStruct`, `[]string`, `[]int`, etc. copied in one bulk copy, not element by element
- ✅ **`RegisterCopier`** — register a hand-written or generated copy function for any type pair
- ✅ **`fastcopier-gen`** — optional CLI that generates copiers from your Go types; they follow the caller's options and cycle policy
- ✅ **No code generation required** — pure reflection engine works out of the box with any struct
- ✅ **Plan cache** — copy plans built once per type pair and looked up without locks
- ✅ **Circular reference detection** — pointer cycles and maps/slices that contain themselves (e.g. via `any`)
- ✅ **`WithPreserveSharing`** — opt-in graph-preserving copy: shared pointers stay shared, pointer cycles are rebuilt
- ✅ **Struct tag support** — `fastcopier:"field_name"` or `fastcopier:"-"` to skip
- ✅ **Embedded struct support** with field promotion
- ✅ **Type conversion** between compatible types, and between values and pointers (`int` to `*int`)
- ✅ **Deep copy** for nested structs, slices, and maps
- ✅ **Concurrent-safe** global plan cache

### Copy semantics

**What is copied**

- Exported fields are copied deeply. Channels and funcs are copied by reference.
- Maps and pointers already in `dst` are replaced, never written through. Use `Merge` to keep existing `dst` data.
- Fields behind an unexported embedded pointer (`struct{ *inner }`) are not promoted and hide nothing.

**Unexported fields** never panic.

- `Copy` between two values of one struct type carries them over, but unexported pointers, slices and maps stay **shared** with `src`.
- `Merge`, `WithFields`, copies between different types, and structs with a `fastcopier:"-"` tag (also in a nested struct) leave them untouched in `dst`.
- A struct with only unexported fields (`time.Time`, `netip.Addr`) is copied as one value. `Merge` keeps `dst` when `src` is zero.

**Shared pointers and cycles**

- By default, two fields pointing at one `*T` become two independent copies.
- A cycle of pointers, maps or slices returns `ErrCircularReference`. `WithCircularReferencePolicy(CircularRefSkip)` leaves the back-reference zero in `dst` instead.
- `WithPreserveSharing(true)` copies each pointee once, like Python's `copy.deepcopy`: shared pointers stay shared and pointer cycles are rebuilt, whatever the policy. The copied pointers never point into `src`.

**Slices in `dst` are reused**

- A `dst` slice with enough capacity is overwritten in place, so other references to its array see the new contents.
- It gets a new array if it shares memory with a slice or array field of the `src` struct (`dst.F = src.Arr[:0]`) or with another one of the `dst` struct, nested structs included. Some sharing is not detected (see Details).
- Recursive types (`type Node struct{ Kids []Node }`) always get new arrays, also for slices inside the elements. `Merge` copies the old elements over first.

**Registered and generated copiers**

- The engine calls a copier wherever it meets its type pair: root, exported fields, elements, map keys and values, pointees and interface contents, also for scalars such as `type Cents int`. Generated code does not: it assigns flat fields, slices and maps of one type directly.
- `Merge`, `WithFields` and `WithPreserveSharing` bypass copiers. A generated copier also runs only under the tag key it was generated with.
- Generated copiers follow the caller's `CircularRefPolicy`. Hand-written ones handle their own cycles.

**Overlapping copies are not atomic.** When `dst` and `src` are different parts of one graph (`Copy(a.Next, a)`), the result can mix old and new values; a chain can come out shorter and a ring can end in nil. Copying a parent from an element of its own slice (`Copy(&q, &q.Kids[0])` or `Copy(&q, q.Kids[0])`) works, with the exceptions under Details.

**`unsafe`** is imported only by `plan_table.go`, to read the address of a `reflect.Type` for the plan cache. `register.go` and `genrt/register.go` cast `reflect.Value.UnsafePointer` results to call copiers without boxing.

**Details**

- *Unexported fields:* exported fields promoted from an unexported embedded struct count as exported. Exported fields hidden by another field with the same key are still copied deeply between values of one type.
- *`WithPreserveSharing`:*
  - It covers pointers only, also those in interfaces, map values and slice elements. Maps and slices are copied once per reference, and cycles made only of maps, slices and interfaces follow the policy.
  - A pointer to the root `src` becomes a pointer to `dst`. A pointer to a field or element of another value gets its own copy.
  - `Merge` and `WithSkipZeroFields` ignore it.
- *New arrays in `dst`:*
  - Copies between values of one struct type (without `-` tags) never reuse arrays if the struct has unexported fields or holds slices only in array fields.
  - If more than 8 `dst` slices of one struct share memory, all its `dst` slices get new arrays.
  - A struct with slices in array fields and more than 64 slices in total is not searched: each `dst` slice first gets its own copy, so repeated copies allocate. With more than 16 slices in a struct, the search itself allocates.
- *Sharing that is not detected:* through pointers, maps or interfaces; across different elements; between a slice or array field and a slice inside an element of another slice; between rows of a `[][]T`. A recursive `dst` whose slices lead back to themselves, or are shared by its elements, can come out with wrong values.
- *Generated copiers* follow the same slice rules, but past 64 comparisons they stop reusing `dst` arrays. The generator leaves such a pair to the engine, with a warning, if it has slices in array fields or slice elements with fields the copy skips. It also leaves same-type pairs that are flat and tag-free, have unexported fields, or have two fields with one key.
- *Copiers for nested structs:* the engine first gives each shared `dst` slice in the struct its own copy of the elements. It cannot replace unexported slices, so a copier that reuses one can still write into shared memory. Fields that a whole-struct copy covers can be zeroed in `dst` before the copier sees them.
- *Parent from its own slice element:* values can still mix if the element reaches the slice through an interface or a dereferenced struct pointer, or in a `Merge` of elements that hold pointers or maps, as it writes through those.
- *Map to struct:* a value that does not fit its field, or lacks a `required` field of its own, is skipped unless the field is tagged `fastcopier:",required"`. All other errors are returned: cycles, and any error of a registered copier at any depth, except one that matches `ErrTypeNonCopyable` or `ErrFieldRequireCopying`, which counts as a value that does not fit.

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

See which fields a copy will match before it runs. Useful for finding fields that are silently left out:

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

A type pair with a registered or generated copier lists no fields.

### MustRegister — Fail Fast at Startup

Build copy plans at program startup. `MustRegister` panics if field types do not fit or a `required` field has no match. Other fields without a match are not an error; `Inspect` lists the `src` ones:

```go
func init() {
    fastcopier.MustRegister(&UserDTO{}, &UserEntity{})
    fastcopier.MustRegister(&OrderDTO{}, &OrderEntity{})
}
```

### Code Generation from Real Code (DTO mapping use case)

Use this when one mapping pair is copied on a hot path (API response mapping, event projection, ETL transform).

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

//go:generate go tool fastcopier-gen -src=UserEntity -dst=UserDTO -out=mapper_gen.go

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

Add the generator once with `go get -tool github.com/expego/fastcopier/cmd/fastcopier-gen@latest`, then generate the copier from real types:

```bash
go generate ./internal/user
```

The generated file registers the copier in `init()`. The calls stay the same:

```go
var dto UserDTO
if err := fastcopier.Copy(&dto, &entity); err != nil {
    return err
}
```

`fastcopier.Copy` now calls the generated function for this pair, which assigns the fields without reflection.

Generated files that register a copier import `github.com/expego/fastcopier/genrt` and pin `genrt.V1`, so they stop compiling until regenerated when a release bumps that pin. Package `genrt` is for generated code only and is not covered by the stability promise of package `fastcopier`: regenerate after upgrading.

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

Keys follow Go's selector rules: the shallowest field with a key wins, and when two embedded structs at the
same depth promote the same key, none of them is copied. As in `encoding/json`, the key is the tag name if there is
one, and at the same depth a renamed field beats a plain one. A field tagged `fastcopier:"-"` hides nothing.

An embedded struct is also a key itself. If both sides have that key, it is copied whole first. Promoted fields are
then copied only where that did not already fill them, so `struct{ Base }` fills both fields of
`struct{ Base Base; ID int }`. Maps have no key for an embedded struct, only for its fields.

### Options

```go
// Disable copying between pointers and values, such as int to *int (on by default)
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

`WithIgnoreNonCopyableTypes` can zero a value instead of leaving `dst` alone: a map with non-string keys copied to or
from a struct can leave an empty map or a zero struct, and a non-copyable value in an `any` becomes a nil of its type.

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

## Compared with other libraries

- `tiendc/go-deepcopy` and `clone.Clone` from `huandu/go-clone` overflow the stack on a pointer cycle. FastCopier returns an error, cuts the cycle or rebuilds it.
- `jinzhu/copier` (with its default options) and `ulule/deepcopier` return slices and maps that share memory with `src`. FastCopier copies them.
- On repeated copies into one `dst`, FastCopier allocates nothing for the Simple and Nested structs in the [tables above](#performance); go-deepcopy allocates for both.
- Code generation is optional, and calls to `fastcopier.Copy` stay the same with it.

## Architecture

See [ARCHITECTURE.md](ARCHITECTURE.md) for how the engine works: one copy call, the plan table, plan kinds, cycle tracking, slice reuse, generated copiers and the invariants a change must keep.

See [docs/BENCHMARKS.md](docs/BENCHMARKS.md) for the benchmark method, the code-generation numbers and the safety matrix.

## License

MIT
