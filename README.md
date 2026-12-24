# FastCopier

[![Go Reference](https://pkg.go.dev/badge/github.com/expego/fastcopier.svg)](https://pkg.go.dev/github.com/expego/fastcopier)
[![CI](https://github.com/expego/fastcopier/actions/workflows/ci.yml/badge.svg?branch=master)](https://github.com/expego/fastcopier/actions/workflows/ci.yml)
[![codecov](https://codecov.io/gh/expego/fastcopier/graph/badge.svg)](https://codecov.io/gh/expego/fastcopier)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

FastCopier is a deep-copy library for Go. It copies into an existing value, clones, maps one type to another (`[]Entity` to `[]DTO`) and merges PATCH-style. It detects reference cycles instead of overflowing the stack, works by reflection out of the box, and can use generated code for hot paths.

- **Deep by default:** slices, maps and pointers in exported fields are not shared with the source ([rules and exceptions](#copy-semantics)).
- **Few allocations:** none on repeated copies into a reused `dst` for structs and slices without pointers, maps or interfaces, when the `dst` slices [can be reused](#copy-semantics).
- **Cycle-safe:** return an error, cut the cycle, or rebuild it.
- **Checkable mappings:** `Inspect` and `MustRegister` catch problems at startup.
- **No dependencies:** the root module needs only the standard library.

## Install

```bash
go get github.com/expego/fastcopier
```

Requires Go 1.27 or later.

## Quick start

```go
package main

import (
	"fmt"
	"log"

	"github.com/expego/fastcopier"
)

type User struct {
	Name  string
	Email string
	Tags  []string
}

type UserDTO struct {
	Name string
	Tags []string
}

func main() {
	user := User{Name: "Alice", Email: "alice@example.com", Tags: []string{"admin"}}

	// Copy into an existing value; fields match by name.
	var dto UserDTO
	if err := fastcopier.Copy(&dto, &user); err != nil {
		log.Fatal(err)
	}

	// Clone returns a new deep copy.
	clone, err := fastcopier.Clone(user)
	if err != nil {
		log.Fatal(err)
	}

	// Map converts a slice of one type to another.
	dtos, err := fastcopier.Map[User, UserDTO]([]User{user})
	if err != nil {
		log.Fatal(err)
	}

	// Merge overwrites dst only with the non-zero fields of src.
	patch := User{Email: "new@example.com"}
	if err := fastcopier.Merge(&user, &patch); err != nil {
		log.Fatal(err)
	}

	fmt.Println(dto.Name, clone.Tags, len(dtos), user.Name, user.Email)
	// Alice [admin] 1 Alice new@example.com
}
```

`Copy` also takes slices and maps directly: `fastcopier.Copy(&dstSlice, &srcSlice)`.

## Features

- Struct to struct, slice, array and map copies, and between structs and `map[string]V`.
- Conversion between compatible types (but not integer to `string`), and between values and pointers (`int` to `*int`).
- [Struct tags](#struct-tags) and embedded struct promotion.
- A plan is built once per type pair, cached, and looked up without locks; safe for concurrent use.
- Flat, tag-free structs are assigned whole (`Clone` just returns the value); slices such as `[]int` or `[]string` are copied in bulk.
- `RegisterCopier` plugs in a hand-written copy function for any type pair; [`fastcopier-gen`](#code-generation) writes them for you.

### Check mappings at startup

`MustRegister` builds the plan and panics if field types do not fit or a `required` field has no match. Other unmatched fields are not an error; `Inspect` lists the `src` ones.

```go
func init() {
	fastcopier.MustRegister(&UserDTO{}, &User{})
}

func audit() {
	plan, err := fastcopier.Inspect(&UserDTO{}, &User{})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Print(plan) // copied fields, then "skipped (no dst match): [Email]"
}
```

A type pair with a registered or generated copier lists no fields.

### Errors

Errors work with `errors.Is` (`ErrTypeNonCopyable`, `ErrCircularReference`, ...), and `*CopyError` carries the types and field involved:

```go
if ce, ok := errors.AsType[*fastcopier.CopyError](err); ok {
	fmt.Println(ce.SrcType, ce.DstType, ce.SrcField, ce.Err)
}
```

## Copy semantics

**What is copied**

- Exported fields are copied deeply. Channels and funcs are copied by reference.
- Maps and pointers already in `dst` are replaced, never written through. Use `Merge` to keep existing `dst` data.
- An integer is not copied to a `string` (Go would give the character with that code): `ErrTypeNonCopyable`, or skipped with `WithIgnoreNonCopyableTypes`.
- `Merge` skips zero fields also in nested structs and in slice and array elements; map values are replaced whole.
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
- It gets a new array if it shares memory with a slice or array field of the `src` struct (`dst.F = src.Arr[:0]`) or with another one of the `dst` struct, nested structs included. Some sharing is not detected (see details below).
- Recursive types (`type Node struct{ Kids []Node }`) always get new arrays, also for slices inside the elements. `Merge` copies the old elements over first.
- `Merge` keeps the old values of `dst` elements only when the array is reused; in a new array, zero `src` fields stay zero.

**Registered and generated copiers**

- The engine calls a copier wherever it meets its type pair: root, exported fields, elements, map keys and values, pointees and interface contents, also for scalars such as `type Cents int`. Generated code does not: it assigns flat fields, slices and maps of one type directly.
- `Merge`, `WithFields` and `WithPreserveSharing` bypass copiers. A generated copier also runs only under the tag key it was generated with.
- Generated copiers follow the caller's `CircularRefPolicy`. Hand-written ones handle their own cycles.

**Known limits**

- **Overlapping copies are not atomic.** When `dst` and `src` are different parts of one graph (`Copy(a.Next, a)`), the result can mix old and new values; a chain can come out shorter and a ring can end in nil. Copying a parent from an element of its own slice (`Copy(&q, &q.Kids[0])` or `Copy(&q, q.Kids[0])`) works, with the exceptions below.
- `WithFields` matches names at every depth: a named struct field that holds slices, maps or pointers gets only the inner fields that are named too.
- `Merge` between overlapping cyclic graphs can overflow the stack; a `map[*K]V` to `map[K]V` copy can panic for one unusual key shape. See [SECURITY.md](SECURITY.md).

**`unsafe`** is imported only by `plan_table.go`, to read the address of a `reflect.Type` for the plan cache. `register.go` and `genrt/register.go` cast `reflect.Value.UnsafePointer` results to typed pointers to call copiers without boxing; copiers write to `dst` through them.

<details>
<summary><b>Edge-case details</b></summary>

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

</details>

## Options and tags

`Copy`, `Clone`, `Map` and `Merge` take these options:

| Option | Effect |
|--------|--------|
| `WithSkipZeroFields(true)` | Skip zero-value source fields (what `Merge` does) |
| `WithPreserveSharing(true)` | Keep shared pointers shared and rebuild pointer cycles |
| `WithCircularReferencePolicy(CircularRefSkip)` | Zero the back-reference instead of returning an error |
| `WithCopyBetweenPtrAndValue(false)` | Disallow copies between values and pointers (allowed by default) |
| `WithIgnoreNonCopyableTypes(true)` | Skip non-copyable types instead of returning an error |
| `WithFields("Name", "Email")` | Copy only these fields; rebuilds the plan on every call |
| `WithTagName("json")` | Use another tag key for this call; rebuilds the plan on every call |
| `WithGlobalCache(false)` | Do not use the plan cache |

`WithIgnoreNonCopyableTypes` can zero a value instead of leaving `dst` alone: a map with non-string keys copied to or from a struct can leave an empty map or a zero struct, and a non-copyable value in an `any` becomes a nil of its type.

### Struct tags

```go
type Source struct {
	UserName string `fastcopier:"Name"` // copy to the field with key "Name"
	Internal string `fastcopier:"-"`    // skip
}
```

Add `,required` to fail when a field cannot be copied. Add `,nilonzero` to a `dst` pointer, interface, slice or map field to set it to nil when the copied value is zero or empty.

The default tag key is `fastcopier`, not `copier`, to avoid silent conflicts when `jinzhu/copier` is also present. To keep using `copier` tags, call `fastcopier.SetDefaultTagName("copier")` once at startup. Moving from `jinzhu/copier`? See [docs/MIGRATING_FROM_JINZHU.md](docs/MIGRATING_FROM_JINZHU.md) for the option and tag mapping and the behaviour differences.

### Embedded structs

Embedded fields are promoted, so `struct{ Base; Email string }` fills `ID`, `Name` and `Email` of a flat struct. Keys follow Go's selector rules: the shallowest field with a key wins, and when two embedded structs at the same depth promote the same key, neither is copied. As in `encoding/json`, the key is the tag name if there is one, and at the same depth a renamed field beats a plain one. A field tagged `fastcopier:"-"` hides nothing.

An embedded struct is also a key itself. If both sides have that key, it is copied whole first. Promoted fields are then copied only where that did not already fill them, so `struct{ Base }` fills both fields of `struct{ Base Base; ID int }`. Maps have no key for an embedded struct, only for its fields.

## Code generation

Optional, for type pairs copied on a hot path. `fastcopier-gen` is a separate module; add it as a tool, at the same version as the library (generated files do not compile with an older library):

```bash
go get -tool github.com/expego/fastcopier/cmd/fastcopier-gen@latest
```

Add a directive next to your types, then run `go generate ./...`:

```go
//go:generate go tool fastcopier-gen -src=UserEntity -dst=UserDTO -out=mapper_gen.go
```

Use `-types=Foo,Bar` for same-type copies; `-tag` selects the struct tag key. The generated file registers its copier in `init()`, so your `fastcopier.Copy` calls do not change. Pairs the generator cannot reproduce are left to reflection with a warning. Build with `-tags fastcopier_no_gen` to leave generated files out.

Generated files that register a copier import `github.com/expego/fastcopier/genrt` and pin `genrt.V1`, so they stop compiling until regenerated when a release bumps that pin. Package `genrt` is for generated code only and is not covered by the stability promise of package `fastcopier`: regenerate after upgrading.

## Performance

Compared with other libraries:

- On a pointer cycle, `tiendc/go-deepcopy`, `huandu/go-clone` and `jinzhu/copier` with `DeepCopy: true` overflow the stack; CI re-checks this on every run (Deep table below, with versions). FastCopier returns an error, cuts the cycle or rebuilds it.
- `jinzhu/copier` (with its default options) and `ulule/deepcopier` return slices and maps that share memory with `src`. FastCopier copies them.
- On repeated copies into one `dst`, FastCopier allocates nothing for the Simple and Nested structs below; go-deepcopy allocates for both.

The tables are regenerated by CI. Method, code-generation numbers and the safety matrix: [docs/BENCHMARKS.md](docs/BENCHMARKS.md).

<!-- BENCHMARK_RESULTS_START -->

Libraries are grouped by what the call does: *copy into an existing dst* and *clone / new value* are compared within their own group, and shallow libraries are listed apart because they share slices and maps with `src`.  
Benchmarks run on AMD EPYC 7763 64-Core Processor, go1.27.5, `-benchtime=3s`.

### Simple, Nested and Complex structs

Simple: 5 primitive fields. Nested: struct + slices. Complex: nested struct + slice of structs + map. Each cell is ns/op · B/op · allocs/op.

#### Copy into an existing dst (deep copy)

| Library | Simple | Nested | Complex |
|---------|------:|------:|------:|
| Manual (baseline) | 0.312 ns · 0 B · 0 allocs | 50.3 ns · 96 B · 2 allocs | 320 ns · 568 B · 5 allocs |
| **FastCopier.Copy (with gen)** | 27.5 ns · 0 B · 0 allocs | 79.1 ns · 0 B · 0 allocs | 224 ns · 336 B · 2 allocs |
| FastCopier.Copy (pure reflect) | 27.4 ns · 0 B · 0 allocs | 353 ns · 0 B · 0 allocs | 804 ns · 336 B · 2 allocs |
| tiendc/go-deepcopy | 190 ns · 32 B · 1 allocs | 572 ns · 176 B · 5 allocs | 1,471 ns · 432 B · 13 allocs |
| jinzhu/copier (DeepCopy: true) | 3,100 ns · 496 B · 18 allocs | 6,821 ns · 1,336 B · 43 allocs | 20,929 ns · 3,928 B · 119 allocs |
| encoding/json round trip | 1,640 ns · 160 B · 2 allocs | 3,065 ns · 400 B · 3 allocs | 8,252 ns · 1,033 B · 19 allocs |

#### Clone / new value (deep copy)

| Library | Simple | Nested | Complex |
|---------|------:|------:|------:|
| **FastCopier.Clone** | 9.37 ns · 0 B · 0 allocs | 135 ns · 320 B · 3 allocs | 345 ns · 920 B · 6 allocs |
| huandu/go-clone | 158 ns · 128 B · 2 allocs | 528 ns · 480 B · 7 allocs | 2,012 ns · 1,568 B · 21 allocs |

#### Shallow libraries (slices and maps shared with src; not comparable)

| Library | Simple | Nested | Complex |
|---------|------:|------:|------:|
| jinzhu/copier (shallow) | 2,987 ns · 496 B · 18 allocs | 2,526 ns · 600 B · 16 allocs | 3,106 ns · 720 B · 18 allocs |
| go-viper/mapstructure (shallow) | 145 ns · 176 B · 3 allocs | 189 ns · 288 B · 4 allocs | 209 ns · 352 B · 4 allocs |
| ulule/deepcopier (shallow) | 5,419 ns · 5,712 B · 62 allocs | 3,807 ns · 3,744 B · 41 allocs | 5,803 ns · 5,712 B · 62 allocs |

> `jinzhu/copier` (default options), `ulule/deepcopier` and `go-viper/mapstructure` return a `dst` whose slices and maps share memory with `src`, so on Nested and Complex they skip work the deep copiers do. Their numbers say nothing about deep-copy speed.

> On Nested and Complex, FastCopier with generated code reuses the slices already in `dst`, while `Manual` allocates new ones on each iteration, so those two rows do not do the same work.

### Deep Struct (Organisation: 10 employees, circular references)

| Library | ns/op | Handles cycles? |
|---------|------:|:---------------:|
| Manual (baseline) | 7,426 | ✅ (explicit) |
| **FastCopier.Copy (with gen)** | 36,867 | **✅ detects (error / skip)** |
| FastCopier.Copy (preserve sharing) | 15,605 | ✅ preserves cycles |
| **FastCopier.Clone** | 33,975 | ✅ detects (error / skip) |
| huandu/go-clone | — | ❌ stack overflow |
| tiendc/go-deepcopy | — | ❌ stack overflow |
| jinzhu/copier (DeepCopy: true) | — | ❌ stack overflow |
| jinzhu/copier (shallow) | 4,289 | ⚠️ shares memory with src |
| go-viper/mapstructure (shallow) | — | ⚠️ shares memory with src |
| ulule/deepcopier (shallow) | 9,195 | ⚠️ shares memory with src |
| encoding/json round trip | — | ✅ returns an error |

> FastCopier **detects** pointer cycles: by default `Copy` returns `ErrCircularReference`; with `CircularRefSkip` it completes the copy and sets back-references to nil.  
> The `FastCopier.Copy` and `Clone` Deep rows use `CircularRefSkip` and copy every reference separately, so shared pointers become independent copies.  
> `FastCopier.Copy (preserve sharing)` uses `WithPreserveSharing(true)`: shared pointers stay shared and cycles are rebuilt, so `dst` has the same shape as `src`.  
> That row is the one comparable to `Manual`, which also copies the shared manager once (but each `Department` reference separately).  
> For the other libraries the last column is measured on every run by copying the same cyclic struct in a child process (`huandu/go-clone` with `Clone`, not `Slowly`). A `—` means there is no timing for that library.  
> `⚠️ shares memory with src` = the copy completes, but `dst` still points into `src`.

### Upstream go-deepcopy suite (small struct with a slice and a nested struct)

| Library | Mode | Copy depth | Same type | Different types |
|---------|------|:----------:|----------:|----------------:|
| Manual (baseline) | into dst | deep | 49.4 ns · 80 B · 1 allocs | 56.4 ns · 80 B · 1 allocs |
| **FastCopier.Copy** | into dst | deep | 276 ns · 192 B · 2 allocs | 1,038 ns · 288 B · 2 allocs |
| tiendc/go-deepcopy | into dst | deep | 687 ns · 248 B · 4 allocs | 1,080 ns · 344 B · 4 allocs |
| mohae/deepcopy | clone | deep | 1,523 ns · 640 B · 26 allocs | 2,675 ns · 1,216 B · 43 allocs |
| barkimedes/go-deepcopy | clone | deep | 1,727 ns · 888 B · 13 allocs | 2,835 ns · 1,464 B · 15 allocs |
| mitchellh/copystructure | clone | deep | 8,653 ns · 4,552 B · 116 allocs | 15,640 ns · 7,784 B · 196 allocs |
| jinzhu/copier (DeepCopy: true) | into dst | deep | 11,306 ns · 1,104 B · 48 allocs | 21,528 ns · 1,736 B · 82 allocs |
| jinzhu/copier | into dst | **shallow** | 10,048 ns · 824 B · 39 allocs | 20,007 ns · 1,456 B · 73 allocs |
| ulule/deepcopier | into dst | **shallow** | 35,387 ns · 44,720 B · 484 allocs | 39,705 ns · 50,704 B · 548 allocs |

> The `clone` libraries take no `dst`, so on *Different types* they clone the source type without converting it; FastCopier and go-deepcopy convert into a fresh destination struct.

Library versions: tiendc/go-deepcopy v1.7.2, huandu/go-clone v1.8.0, jinzhu/copier v0.4.0, go-viper/mapstructure v2.6.0, ulule/deepcopier v0.0.0-20200430083143-45decc6639b6, mohae/deepcopy v0.0.0-20170929034955-c48cc78d4826, barkimedes/go-deepcopy v0.0.0-20220514131651-17c30cfc62df, mitchellh/copystructure v1.2.0.

**Allocation notes:**
- **Structs and slices:** zero allocations on repeated calls into a reused `dst` when they hold no pointers, maps or interfaces; pointer fields get a fresh pointee on every call
- **Maps:** unavoidable allocation per call (new map required every time)
- **First call:** builds the copy plan; later calls reuse it from the plan cache

See [docs/BENCHMARKS.md](docs/BENCHMARKS.md) for the full comparison including the code-generation tier and safety matrix.

<!-- BENCHMARK_RESULTS_END -->

## Stability

FastCopier is pre-1.0 (v0.x): any release can change behaviour, so read the [CHANGELOG](CHANGELOG.md) before upgrading. Security fixes go into the latest release and `master`; see [SECURITY.md](SECURITY.md).

[ARCHITECTURE.md](ARCHITECTURE.md) explains how the engine works; [CONTRIBUTING.md](CONTRIBUTING.md) explains how to help.

## License

[MIT](LICENSE)
