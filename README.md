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

This pins the generator in your `go.mod` (run it with `go tool fastcopier-gen`); keep the generator and the library at the same version.

## Why teams pick FastCopier

- Deep copy of exported fields (no accidental slice/map aliasing); the unexported-field rules are listed under [Copy semantics](#copy-semantics)
- Zero allocations for repeated struct/slice copies that hold no pointers or maps
- Cycle-safe pointer traversal with configurable policy
- `Inspect` + `MustRegister` for startup-time mapping validation
- Optional `RegisterCopier` / `fastcopier-gen` path for reflection-free hot paths

## Performance

<!-- BENCHMARK_RESULTS_START -->

Libraries are grouped by what the call does: *copy into an existing dst* and *clone / new value* are compared within their own group, and shallow libraries are listed apart because they share slices and maps with `src`.  
Benchmarks run on AMD EPYC 9V74 80-Core Processor, go1.27.4, `-benchtime=3s`.

### Simple, Nested and Complex structs

Simple: 5 primitive fields. Nested: struct + slices. Complex: nested struct + slice of structs + map. Each cell is ns/op · B/op · allocs/op.

#### Copy into an existing dst (deep copy)

| Library | Simple | Nested | Complex |
|---------|------:|------:|------:|
| Manual (baseline) | 0.276 ns · 0 B · 0 allocs | 38.3 ns · 96 B · 2 allocs | 242 ns · 568 B · 5 allocs |
| **FastCopier.Copy (with gen)** | 32.4 ns · 0 B · 0 allocs | 74.1 ns · 0 B · 0 allocs | 257 ns · 336 B · 2 allocs |
| FastCopier.Copy (pure reflect) | 31.9 ns · 0 B · 0 allocs | 248 ns · 0 B · 0 allocs | 658 ns · 336 B · 2 allocs |
| tiendc/go-deepcopy | 143 ns · 32 B · 1 allocs | 408 ns · 176 B · 5 allocs | 1,040 ns · 432 B · 13 allocs |
| encoding/json round trip | 1,183 ns · 160 B · 2 allocs | 2,304 ns · 400 B · 3 allocs | 6,085 ns · 1,033 B · 19 allocs |

#### Clone / new value (deep copy)

| Library | Simple | Nested | Complex |
|---------|------:|------:|------:|
| **FastCopier.Clone** | 13.5 ns · 0 B · 0 allocs | 114 ns · 320 B · 3 allocs | 365 ns · 920 B · 6 allocs |
| huandu/go-clone | 124 ns · 128 B · 2 allocs | 328 ns · 480 B · 7 allocs | 1,394 ns · 1,568 B · 21 allocs |

#### Shallow libraries (slices and maps shared with src; not comparable)

| Library | Simple | Nested | Complex |
|---------|------:|------:|------:|
| jinzhu/copier (shallow) | 2,198 ns · 496 B · 18 allocs | 1,832 ns · 600 B · 16 allocs | 2,300 ns · 720 B · 18 allocs |
| go-viper/mapstructure (shallow) | 108 ns · 176 B · 3 allocs | 143 ns · 288 B · 4 allocs | 160 ns · 352 B · 4 allocs |
| ulule/deepcopier (shallow) | 4,167 ns · 5,712 B · 62 allocs | 2,933 ns · 3,744 B · 41 allocs | 4,194 ns · 5,712 B · 62 allocs |

> `jinzhu/copier`, `ulule/deepcopier` and `go-viper/mapstructure` return a `dst` whose slices and maps share memory with `src`, so on Nested and Complex they skip work the deep copiers do. Their numbers say nothing about deep-copy speed.

> **FastCopier with generated code is within 6% of manual copy on Complex** (257 vs 242 ns/op).

### Deep Struct (Organisation: 10 employees, circular references)

| Library | ns/op | Handles cycles? |
|---------|------:|:---------------:|
| Manual (baseline) | 5,835 | ✅ (explicit) |
| **FastCopier.Copy (with gen)** | 27,545 | **✅ detects (error / skip)** |
| FastCopier.Copy (preserve sharing) | 11,224 | ✅ preserves cycles |
| **FastCopier.Clone** | 27,070 | ✅ detects (error / skip) |
| huandu/go-clone | ❌ stack overflow | ❌ |
| tiendc/go-deepcopy | ❌ stack overflow | ❌ |
| jinzhu/copier (shallow) | 3,143 | ⚠️ shallow ptrs |
| go-viper/mapstructure (shallow) | ❌ stack overflow | ❌ |
| ulule/deepcopier (shallow) | 7,231 | ⚠️ shallow ptrs |
| encoding/json round trip | ❌ infinite loop | ❌ |

> FastCopier **detects** pointer cycles: by default `Copy` returns `ErrCircularReference`; with `CircularRefSkip` it completes the copy and sets back-references to nil.  
> The `FastCopier.Copy` and `Clone` Deep rows use `CircularRefSkip` and copy every reference separately, so shared pointers become independent copies.  
> `FastCopier.Copy (preserve sharing)` uses `WithPreserveSharing(true)`: shared pointers stay shared and cycles are rebuilt, so `dst` has the same shape as `src`.  
> That row is the one comparable to `Manual`, which also copies the shared manager once (but each `Department` reference separately).  
> `⚠️ shallow ptrs` = pointer fields are copied as-is (same address), not recursively cloned.

### Upstream go-deepcopy suite (small struct with a slice and a nested struct)

| Library | Mode | Copy depth | Same type | Different types |
|---------|------|:----------:|----------:|----------------:|
| Manual (baseline) | into dst | deep | 36.6 ns · 80 B · 1 allocs | 45.5 ns · 80 B · 1 allocs |
| **FastCopier.Copy** | into dst | deep | 182 ns · 192 B · 2 allocs | 684 ns · 288 B · 2 allocs |
| tiendc/go-deepcopy | into dst | deep | 483 ns · 248 B · 4 allocs | 766 ns · 344 B · 4 allocs |
| mohae/deepcopy | clone | deep | 1,131 ns · 640 B · 26 allocs | 2,035 ns · 1,216 B · 43 allocs |
| barkimedes/go-deepcopy | clone | deep | 1,259 ns · 888 B · 13 allocs | 2,110 ns · 1,464 B · 15 allocs |
| mitchellh/copystructure | clone | deep | 6,190 ns · 4,552 B · 116 allocs | 11,448 ns · 7,784 B · 196 allocs |
| jinzhu/copier | into dst | **shallow** | 7,191 ns · 824 B · 39 allocs | 14,184 ns · 1,456 B · 73 allocs |
| ulule/deepcopier | into dst | **shallow** | 27,562 ns · 44,720 B · 484 allocs | 31,346 ns · 50,704 B · 548 allocs |

> The `clone` libraries take no `dst`, so on *Different types* they clone the source type without converting it; FastCopier and go-deepcopy convert into a fresh destination struct.

**Allocation notes:**
- **Structs and slices:** zero allocations on repeated calls into a reused `dst` when they hold no pointers or maps; pointer fields get a fresh pointee on every call
- **Maps:** unavoidable allocation per call (new map required every time)
- **First call:** builds the copy plan; later calls reuse it from the plan cache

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
    `Merge` keeps `dst` when `src` is zero. Exported fields promoted from an unexported embedded struct
    count as exported;
  - `Copy` between two values of the same struct type carries unexported fields over with the whole
    struct, and unexported pointers, slices and maps stay **shared** with `src`; exported fields are
    still deep-copied, also those hidden by another field with the same key;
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
- **Registered copiers apply at every level**: the reflection engine calls the copier of a (dst, src) type pair for
  the root, exported fields, slice and array elements, map keys and values, pointees and interface contents, and also
  for named scalars such as `type Cents int`. Generated code assigns flat fields, slices and maps of one type
  directly and does not look for a copier there.
- **Map to struct** skips a value whose copy fails, including an error returned by a registered copier, unless the
  field is `required`; cycle errors are always returned.
- **Pre-populated dst is replaced, not merged**: existing maps and pointers in `dst` are replaced with
  fresh copies and never written through. Use `Merge` to keep existing `dst` data.
- **Slices in dst are reused**: a `dst` slice with enough capacity has its array overwritten in place, so other
  references to that array see the new contents. Recursive types always get new arrays: a `dst` slice whose elements
  can hold the `src` slice (`type Node struct{ Kids []Node }`), and every slice inside it. `Merge` copies the old
  elements into the new array first. A `dst` slice whose array is shared with a `src` slice or another `dst` slice of
  the same struct (or of the same struct element of a slice or root array), array fields included, or with an array
  field (`dst.F = src.Arr[:0]`), gets a new array instead; so does every `dst` array once more than 8 distinct shared
  arrays are found in one call. A struct with slices in array fields and more than 64 slices in total is not searched:
  each of its `dst` slices first gets its own copy of the elements, so repeated copies allocate. Not detected: sharing
  reached through pointers, maps or interfaces, across different elements, between a slice or array field and a slice
  nested inside an element of another slice, or between rows of a `[][]T`. Generated copiers follow the same rules,
  but past 64 comparisons they stop reusing `dst` arrays. If such a type pair has slices in array fields, or slice
  elements with fields the copy leaves alone, `fastcopier-gen` leaves it to the engine with a warning. When the
  reflection path hands a nested struct value to a registered or generated copier, it first gives each shared `dst`
  slice in it its own copy of the elements, so the copier finds the same contents and does not write into the shared
  array. Unexported slice fields are the exception: reflection cannot replace them, so a copier that reuses the array
  of one can still write into memory it shares.
- **`unsafe`** is imported only by `engine.go`, which reads a `reflect.Type`'s data pointer to hash it for the plan
  cache. `register.go` and `genrt/register.go` call `reflect.Value.UnsafePointer` and cast the result to typed pointers to call registered copiers without boxing.
- **Fields behind an unexported embedded pointer** (`struct{ *inner }`) are not promoted and hide nothing.
- **Channels and funcs are copied by reference.**
- **Overlapping copies are not atomic**: when `dst` and `src` are different parts of one graph (not a
  self-copy, e.g. `Copy(a.Next, a)`), `dst` may be read after it was written, so the result can mix old and
  new values. On pointer-only structs a chain can come out shorter and a ring can end in nil. The reflection
  engine does overwrite a parent correctly from its own slice element, passed by pointer or by value
  (`Copy(&q, &q.Kids[0])`, `Copy(&q, q.Kids[0])`). Exceptions, which can mix values: an element that reaches the
  slice being copied through an interface or a dereferenced struct pointer, `Merge` of elements that hold pointers
  or maps (it writes through those), and generated copiers.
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

Generated file auto-registers copier in `init()`. Then regular API stays unchanged:

```go
var dto UserDTO
if err := fastcopier.Copy(&dto, &entity); err != nil {
    return err
}
```

`fastcopier.Copy` now routes this pair to generated function (no reflection for this mapping pair).

Generated files that import `github.com/expego/fastcopier/genrt` pin `genrt.V1`, so they stop compiling until regenerated when a release bumps that pin. Package `genrt` is for generated code only and is not covered by the stability promise of package `fastcopier`: regenerate after upgrading.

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
7. **`RegisterCopier` / code generation** — for hot paths, `fastcopier-gen` generates plain field-assignment functions that are registered at `init()`. `fastcopier.Copy` routes to them automatically, bypassing reflection entirely (compare the Complex rows in the benchmark tables with hand-written code).

### vs jinzhu/copier and ulule/deepcopier

Both are shallow for slices and maps (the result shares them with `src`). FastCopier caches the entire copy plan (which fields to copy, how to copy them) per type pair on first use, so subsequent calls pay only the cost of executing the plan — no type inspection, no map lookups, no string comparisons.

## Architecture

See [ARCHITECTURE.md](ARCHITECTURE.md) for a full walkthrough of the algorithm — entry-point flow, plan resolution tree, caching design, circular-reference detection, and flat-type fast paths.

See [docs/RESEARCH.md](docs/RESEARCH.md) for design decisions and [docs/BENCHMARKS.md](docs/BENCHMARKS.md) for detailed results.

## License

MIT
