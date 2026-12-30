# FastCopier

[![Go Reference](https://pkg.go.dev/badge/github.com/expego/fastcopier.svg)](https://pkg.go.dev/github.com/expego/fastcopier)
[![CI](https://github.com/expego/fastcopier/actions/workflows/ci.yml/badge.svg?branch=master)](https://github.com/expego/fastcopier/actions/workflows/ci.yml)
[![codecov](https://codecov.io/gh/expego/fastcopier/graph/badge.svg)](https://codecov.io/gh/expego/fastcopier)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

FastCopier is a deep-copy library for Go: copy into an existing value, clone, map one type to another (`[]Entity` to `[]DTO`) or merge PATCH-style. It puts correctness first, is the fastest of the reflection-based deep copiers in the [benchmarks](#performance), and needs no build step.

- **Deep by default:** slices, maps and pointers in exported fields are not shared with the source ([rules and exceptions](#copy-semantics)).
- **Few allocations:** none on repeated copies into a reused `dst` for structs and slices without pointers, maps or interfaces, when the `dst` slices [can be reused](#copy-semantics); pointers and maps are allocated on every call.
- **Cycle-safe:** return an error, cut the cycle, or rebuild it.
- **Checkable mappings:** `Inspect` and `MustPrepare` catch problems at startup.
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
	dtos, err := fastcopier.Map[UserDTO]([]User{user})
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
- Conversion between compatible types, and between values and pointers (`int` to `*int`).
- A plan is built once per type pair, cached, and looked up without locks; safe for concurrent use.
- Flat, tag-free structs are assigned whole (`Clone` just returns the value); slices such as `[]int` or `[]string` are copied in bulk.
- `RegisterCopier` plugs in a hand-written copy function for any type pair.

## Copy semantics

**What is copied**

- Exported fields are copied deeply. Channels and funcs are copied by reference.
- Maps and pointers already in `dst` are replaced, never written through. Use `Merge` to keep existing `dst` data.
- An integer is not copied to a `string` (Go would give the character with that code): `ErrTypeNonCopyable`, or skipped with `WithIgnoreNonCopyableTypes`.
- `Merge` skips zero fields also in nested structs and in slice and array elements; map values are replaced whole.
- An interface field counts as set when it holds any value, also `0`, `""` or a typed nil pointer.
- `Merge` from a map writes every entry that is present, also a `0` or a typed nil inside an `any`, as a PATCH map should. Only a missing key or a plain `nil` is skipped.
- Fields behind an unexported embedded pointer (`struct{ *inner }`) are not promoted and hide nothing.

**Unexported fields** never panic.

- `Copy` between two values of one struct type carries them over, but unexported pointers, slices and maps stay **shared** with `src`.
- `Merge`, `WithFields` (in the outermost struct), copies between different types, and structs with a `fastcopier:"-"` tag (also in a nested struct) leave them untouched in `dst`.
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

**Registered copiers**

- The engine calls a copier wherever it meets its type pair: root, exported fields, elements, map keys and values, pointees and interface contents, also for scalars such as `type Cents int`.
- `Merge` and `WithPreserveSharing` bypass copiers; `WithFields` bypasses them only down to the outermost struct.
- A copier handles its own cycles.

**Known limits**

- **Overlapping copies are not atomic.** When `dst` and `src` are different parts of one graph (`Copy(a.Next, a)`), the result can mix old and new values; a chain can come out shorter and a ring can end in nil. Copying a parent from an element of its own slice (`Copy(&q, &q.Kids[0])` or `Copy(&q, q.Kids[0])`) works, with the exceptions below.
- **`Merge` can add to its own source** when `src` reaches `dst`. It returns `ErrCircularReference`, also with `CircularRefSkip`, once it has entered over 262,144 pointers, maps and slices, or 65,536 inside each other, and finds a value it made in `src`. Smaller merges finish, with mixed values as above. Sharing that adds nothing to `src`, such as one config pointer on both sides, is no error at any size.
- A chain of several 100,000 nested pointers overflows the stack, as in any recursive copy. See [SECURITY.md](SECURITY.md).

**`unsafe`** is imported in one place, to key the plan cache; see [SECURITY.md](SECURITY.md#scope).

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
- *Sharing that is not detected:* through pointers, maps or interfaces, such as a `dst` slice that shares memory with the value for another field in a `src` map; between a `src` slice and an array field of `dst` (`src.S = dst.Arr[:]`), which can be overwritten before it is read; across different elements; between a slice or array field and a slice inside an element of another slice; between rows of a `[][]T`; between slices whose element types cannot share memory without `unsafe` (a `[]byte` made over a `[]uint32` with `unsafe.Slice`). The slices of a recursive type are safe also where they share arrays with each other or hold themselves; only old values that the copy keeps (`Merge`, a field that `src` lacks) can still change, if they share memory with a slice outside these elements or are reached through a pointer or map that `Merge` writes to.
- *Registered copiers for nested structs:* the engine first gives each shared `dst` slice in the struct its own copy of the elements. It cannot replace unexported slices, so a copier that reuses one can still write into shared memory. Fields that a whole-struct copy covers can be zeroed in `dst` before the copier sees them.
- *Parent from its own slice element:* values can still mix if the element reaches the slice through an interface or a dereferenced struct pointer, or in a `Merge` of elements that hold pointers or maps, as it writes through those.
- *Map to struct:* a value that does not fit its field, or lacks a `required` field of its own, is skipped unless the field is tagged `fastcopier:",required"`. A skipped nested struct that lacks a `required` key is left as it was, and a nil map lacks every key. A value that fails for another reason can leave its field partly written: a struct with several `required` fields when a later one does not fit, or a slice or array when a later element fails. All other errors are returned: cycles, and any error of a registered copier at any depth, except one that matches `ErrTypeNonCopyable` or `ErrFieldRequireCopying`, which counts as a value that does not fit.

</details>

## Options and tags

`Copy`, `Clone`, `Map` and `Merge` take these options:

| Option | Effect |
|--------|--------|
| `WithSkipZeroFields(true)` | Skip zero-value source fields (what `Merge` does) |
| `WithPreserveSharing(true)` | Keep shared pointers shared and rebuild pointer cycles |
| `WithNilOnZero(true)` | Set empty scalars, slices and maps in `dst` pointer, interface, slice and map fields to nil, keeping pointers to structs; `,keepzero` exempts a field |
| `WithFieldTags(TagsFor[Dst, Src](tags))` | Tag the fields of `Dst` from code, for types you cannot tag; build it once and reuse it |
| `WithCircularReferencePolicy(CircularRefSkip)` | Zero the back-reference instead of returning an error (except for a `Merge` that grows its own `src`) |
| `WithCopyBetweenPtrAndValue(false)` | Disallow copies between values and pointers (allowed by default) |
| `WithIgnoreNonCopyableTypes(true)` | Skip non-copyable types instead of returning an error |
| `WithFields("Name", "Email")` | Copy only these fields of the outermost struct (of each element, for a slice), each with its whole value, also when the other side is a map; rebuilds its plan on every call |
| `WithTagName("json")` | Use another tag key for this call; rebuilds the plan on every call |

`WithFields` fails with `ErrValueInvalid` if the types of `dst` and `src` lead to no struct to select from, instead of copying every field: from or to an `any` (also `[]any` to `[]User`), from map to map, and for scalars and structs without settable fields such as `time.Time`. Pass the struct itself. It does not fail if `WithIgnoreNonCopyableTypes` skips that pair, as then no field is copied. In fields it selects, values behind an `any` or in a map are copied whole.

`WithFields` also fails with `ErrValueInvalid` on a name that neither struct of the outermost pair has, and writes nothing (`invalid value: WithFields: main.User and main.UserDTO have no field "Nmae"`). Names are keys after tag resolution, promoted and embedded ones included; unexported and `-` fields have none. Between a struct and a map only the struct's keys count, and an embedded struct is not one there. A name that only one side has is allowed. `WithFields()` with no names does nothing, so all fields are copied: check a list you build at run time for being empty.

With `WithFields` and `WithPreserveSharing` together, a pointer reached both as an outermost element and deeper gets one copy, masked or full depending on which comes first.

`WithIgnoreNonCopyableTypes` can zero a value instead of leaving `dst` alone: a map with non-string keys copied to or from a struct can leave an empty map or a zero struct, and a non-copyable value in an `any` becomes a nil of its type. A struct field, map value or map key that it drops writes no map entry: `Merge` keeps the entry `dst` has, and `Copy`, which always makes a new map, leaves the key out.

### Struct tags

```go
type Source struct {
	UserName string `fastcopier:"Name"` // copy to the field with key "Name"
	Internal string `fastcopier:"-"`    // skip
}
```

Add `,required` to fail when a field cannot be copied. A `WithFields` call that leaves out a `,required` field of the outermost `dst` struct fails too. Add `,nilonzero` to a `dst` pointer, interface, slice or map field to set it to nil when the copied value is zero or empty.

`WithNilOnZero(true)` does that for every such field, at every depth, but not for slice, array or map elements themselves, and with one difference from the tag: it never nils a pointer to a struct that has settable fields.

- A field that leads to such a struct, through one or more pointers or as the content of an interface, keeps it, even when all its fields are zero. The option still applies to the fields inside. A nil pointer further down the chain still counts as empty.
- A struct without settable fields, such as `time.Time` or `netip.Addr`, is one value, so a pointer to a zero one becomes nil, as do a pointer to a zero array and a pointer to a meaningful zero (`0`, `false`, `""`); tag such a field `,keepzero` to keep it.
- The result of a registered copier is judged by the same rule as any other value.
- `,nilonzero` written on a field still nils a pointer to a zero struct, with or without the option.

`,keepzero` covers that field only, not fields of a struct below it, does not cancel an explicit `,nilonzero`, and does nothing without the option. With `WithPreserveSharing`, the tag can also nil a back-reference to a struct that is not filled yet.

The default tag key is `fastcopier`, so it does not clash with `jinzhu/copier` tags. To reuse those, call `fastcopier.SetDefaultTagName("copier")` once at startup; see [Migrating from jinzhu/copier](docs/MIGRATING_FROM_JINZHU.md).

**Types you cannot tag**, such as generated models, take their tags from code:

```go
// Build once and reuse: a new value rebuilds its plans.
var userTags = fastcopier.WithFieldTags(
	fastcopier.TagsFor[gql.User, domain.User](map[string]string{
		"ID":       "UserID",    // Go field name of gql.User -> tag value
		"Internal": "-",
		"Age":      ",keepzero",
	}),
)

err := fastcopier.Copy(&out, &user, userTags, fastcopier.WithNilOnZero(true))
```

- The tags apply to copies from that `Src` struct to that `Dst` struct, at every depth, and replace the struct tags of the listed fields.
- Only fields declared directly in `Dst` can be listed, not promoted ones. A pair of embedded structs applies only where the two are copied as one field, not where their fields are promoted. So a rename listed for them cannot take a key that only the outer `Src` has.
- The last `WithFieldTags` of a call wins, so pass all pairs to one. Struct↔map copies ignore it, and a listed pair bypasses the copier registered for that exact struct pair, though not one registered for its pointers or slices.
- `TagsFor` panics on non-struct or identical types, an unknown or unexported field and an unknown tag option; `WithFieldTags` panics on a zero `FieldTags` and on a repeated pair.

### Embedded structs

Embedded fields are promoted, so `struct{ Base; Email string }` fills `ID`, `Name` and `Email` of a flat struct. Keys follow Go's selector rules: the shallowest field with a key wins, and when two embedded structs at the same depth promote the same key, neither is copied. As in `encoding/json`, the key is the tag name if there is one, and at the same depth a renamed field beats a plain one. A field tagged `fastcopier:"-"` hides nothing.

An embedded struct is also a key itself. If both sides have that key, it is copied whole first. Promoted fields are then copied only where that did not already fill them, so `struct{ Base }` fills both fields of `struct{ Base Base; ID int }`. Maps have no key for an embedded struct, only for its fields.

## Check mappings at startup

`MustPrepare` builds the plan and panics if field types do not fit or a `required` field has no match. It takes the options of the later copy, such as `WithFields`. Other unmatched fields are not an error; `Inspect` lists the `src` ones, at any depth.

```go
func init() {
	fastcopier.MustPrepare(&UserDTO{}, &User{})
}

func audit() {
	plan, err := fastcopier.Inspect(&UserDTO{}, &User{})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Print(plan) // copied fields, then "skipped (not copied): [Email]"
}
```

Nested struct pairs are listed too, with dotted paths of Go field names as in `CopyError`:

```go
type Line struct{ SKU, Note string }
type Order struct {
	ID    int
	Lines []Line
}
type LineDTO struct{ SKU string }
type OrderDTO struct {
	ID    int
	Lines []LineDTO
}

plan, err := fastcopier.Inspect(&OrderDTO{}, &Order{})
if err != nil {
	log.Fatal(err)
}
fmt.Println(plan.Skipped) // [Lines.Note]
fmt.Print(plan)
```

```text
Copy main.Order → main.OrderDTO
  ID                   → ID                    [int]  assign
  Lines                → Lines                 []main.Line → []main.LineDTO  [deep-copy]
  Lines.SKU            → Lines.SKU             [string]  assign
  skipped (not copied): [Lines.Note]
```

- `FieldMapping.Action` is `ActionAssign` (`assign`), `ActionConvert` (`convert`), `ActionDeepCopy` (`deep-copy`) or `ActionSkip` (`skip`).
- `Skipped` holds the exported `src` fields that have no effect on `dst`, including those a `WithFields` mask leaves out. A field tagged `fastcopier:"-"` in `src` is not listed. A field that `WithIgnoreNonCopyableTypes` drops is in `Fields` with the action `ActionSkip`; for elements that cannot be copied (`[]S` to `[]int`), only the slice is listed, not the fields of `S`.
- A struct pair is expanded only at its first place, so a later or recursive one is a single entry. The pair that `WithFields` applies to does not count as that place. An embedded pair counts as a pair of its own if its promoted fields are also copied elsewhere.
- Nested pairs of one type are single entries, but `Skipped` lists what they leave out. Struct↔map pairs and registered copiers are single entries too. So are interfaces, whose contents are unknown before the copy: nothing inside them is checked.
- A registered copier for the root pair lists no fields.

## Errors

Errors work with `errors.Is` (`ErrTypeNonCopyable`, `ErrCircularReference`, ...), and `*CopyError` carries the types and field involved. The field is a dotted path from those types, such as `Items.Leaf.Note`; slices, arrays, map values and pointers add no segment. `SrcFieldType` and `DstFieldType` are the types at the end of the path, which inside an `any` are known only at run time, and equal `SrcType` and `DstType` without a path. The message names both pairs (`main.Top -> main.TopV (field "Items.Note": int -> string)`):

```go
if ce, ok := errors.AsType[*fastcopier.CopyError](err); ok {
	fmt.Println(ce.SrcType, ce.DstType, ce.SrcField, ce.SrcFieldType, ce.DstFieldType, ce.Err)
}
```

## Performance

- On a pointer cycle, `tiendc/go-deepcopy`, `huandu/go-clone` and `jinzhu/copier` with `DeepCopy: true` overflow the stack; CI re-checks this on every run (see the Deep table below). FastCopier returns an error, cuts the cycle or rebuilds it.
- `jinzhu/copier` (with its default options) and `ulule/deepcopier` return slices and maps that share memory with `src`. FastCopier copies them.
- On repeated copies into one `dst`, FastCopier allocates nothing for the Simple and Nested structs below; go-deepcopy allocates for both.

The tables are regenerated by CI. Method and the safety matrix: [docs/BENCHMARKS.md](docs/BENCHMARKS.md).

<!-- BENCHMARK_RESULTS_START -->

Libraries are compared only within a group: copy into an existing `dst`, clone, and shallow (shares slices and maps with `src`).  
Benchmarks run on AMD EPYC 7763 64-Core Processor, go1.27.5, `-benchtime=3s`.

### Simple, Nested and Complex structs

Simple: 5 primitive fields. Nested: struct + slices. Complex: nested struct + slice of structs + map. Each cell is ns/op · B/op · allocs/op.

#### Copy into an existing dst (deep copy)

| Library | Simple | Nested | Complex |
|---------|------:|------:|------:|
| Manual (baseline) | 0.312 ns · 0 B · 0 allocs | 52 ns · 96 B · 2 allocs | 328 ns · 568 B · 5 allocs |
| **FastCopier.Copy** | 27.2 ns · 0 B · 0 allocs | 292 ns · 0 B · 0 allocs | 740 ns · 336 B · 2 allocs |
| tiendc/go-deepcopy | 192 ns · 32 B · 1 allocs | 570 ns · 176 B · 5 allocs | 1,493 ns · 432 B · 13 allocs |
| jinzhu/copier (DeepCopy: true) | 3,108 ns · 496 B · 18 allocs | 6,898 ns · 1,336 B · 43 allocs | 21,082 ns · 3,928 B · 119 allocs |
| encoding/json round trip | 1,677 ns · 160 B · 2 allocs | 3,150 ns · 400 B · 3 allocs | 8,683 ns · 1,033 B · 19 allocs |

#### Clone / new value (deep copy)

| Library | Simple | Nested | Complex |
|---------|------:|------:|------:|
| **FastCopier.Clone** | 9.39 ns · 0 B · 0 allocs | 352 ns · 320 B · 3 allocs | 837 ns · 920 B · 6 allocs |
| huandu/go-clone | 158 ns · 128 B · 2 allocs | 543 ns · 480 B · 7 allocs | 2,046 ns · 1,456 B · 20 allocs |

#### Shallow libraries (slices and maps shared with src; not comparable)

| Library | Simple | Nested | Complex |
|---------|------:|------:|------:|
| jinzhu/copier (shallow) | 3,013 ns · 496 B · 18 allocs | 2,659 ns · 600 B · 16 allocs | 3,157 ns · 720 B · 18 allocs |
| go-viper/mapstructure (shallow) | 147 ns · 176 B · 3 allocs | 197 ns · 288 B · 4 allocs | 221 ns · 352 B · 4 allocs |
| ulule/deepcopier (shallow) | 5,440 ns · 5,712 B · 62 allocs | 3,830 ns · 3,744 B · 41 allocs | 5,474 ns · 5,712 B · 62 allocs |

> `jinzhu/copier` (default options), `ulule/deepcopier` and `go-viper/mapstructure` skip the deep-copy work on Nested and Complex, so their numbers are not comparable.

> On Nested and Complex, `FastCopier.Copy` reuses the slices already in `dst`, while `Manual` allocates new ones on each iteration, so those rows do not do the same work.

### Deep Struct (Organisation: 10 employees, circular references)

| Library | ns/op | Handles cycles? |
|---------|------:|:---------------:|
| Manual (baseline) | 7,626 | ✅ (explicit) |
| **FastCopier.Copy** | 37,326 | **✅ detects (error / skip)** |
| FastCopier.Copy (preserve sharing) | 14,953 | ✅ preserves cycles |
| **FastCopier.Clone** | 35,975 | ✅ detects (error / skip) |
| huandu/go-clone | — | ❌ stack overflow |
| tiendc/go-deepcopy | — | ❌ stack overflow |
| jinzhu/copier (DeepCopy: true) | — | ❌ stack overflow |
| jinzhu/copier (shallow) | 4,364 | ⚠️ shares memory with src |
| go-viper/mapstructure (shallow) | — | ⚠️ shares memory with src |
| ulule/deepcopier (shallow) | 9,214 | ⚠️ shares memory with src |
| encoding/json round trip | — | ✅ returns an error |

> FastCopier rows: by default a cycle returns `ErrCircularReference`; `Copy` and `Clone` here use `CircularRefSkip` and copy every reference separately. `preserve sharing` (`WithPreserveSharing(true)`) keeps the shape of `src`, so it is the row to compare with `Manual` (which copies the shared manager once, each `Department` reference separately).  
> Other libraries: cycle behaviour is measured on every run in a child process (`go-clone` with `Clone`, not `Slowly`); `—` = no timing.

### Upstream go-deepcopy suite (small struct with a slice and a nested struct)

| Library | Mode | Copy depth | Same type | Different types |
|---------|------|:----------:|----------:|----------------:|
| Manual (baseline) | into dst | deep | 51.9 ns · 80 B · 1 allocs | 57.8 ns · 80 B · 1 allocs |
| **FastCopier.Copy** | into dst | deep | 295 ns · 192 B · 2 allocs | 1,002 ns · 288 B · 2 allocs |
| tiendc/go-deepcopy | into dst | deep | 704 ns · 248 B · 4 allocs | 1,080 ns · 344 B · 4 allocs |
| mohae/deepcopy | clone | deep | 1,532 ns · 640 B · 26 allocs | 2,688 ns · 1,216 B · 43 allocs |
| barkimedes/go-deepcopy | clone | deep | 1,717 ns · 888 B · 13 allocs | 2,808 ns · 1,464 B · 15 allocs |
| mitchellh/copystructure | clone | deep | 9,082 ns · 4,552 B · 116 allocs | 16,095 ns · 7,784 B · 196 allocs |
| jinzhu/copier (DeepCopy: true) | into dst | deep | 11,351 ns · 1,104 B · 48 allocs | 21,699 ns · 1,736 B · 82 allocs |
| jinzhu/copier | into dst | **shallow** | 10,009 ns · 824 B · 39 allocs | 20,087 ns · 1,456 B · 73 allocs |
| ulule/deepcopier | into dst | **shallow** | 36,044 ns · 44,720 B · 484 allocs | 42,560 ns · 50,704 B · 548 allocs |

> The `clone` libraries take no `dst`, so on *Different types* they clone the source type without converting it; FastCopier and go-deepcopy convert into a fresh destination struct.

Library versions: tiendc/go-deepcopy v1.7.2, huandu/go-clone v1.8.5, jinzhu/copier v0.4.0, go-viper/mapstructure v2.6.0, ulule/deepcopier v0.0.0-20200430083143-45decc6639b6, mohae/deepcopy v0.0.0-20170929034955-c48cc78d4826, barkimedes/go-deepcopy v0.0.0-20220514131651-17c30cfc62df, mitchellh/copystructure v1.2.0.

See [docs/BENCHMARKS.md](docs/BENCHMARKS.md) for the full comparison and safety matrix.

<!-- BENCHMARK_RESULTS_END -->

## Upgrading

### From v0.3

- Write `Map[UserDTO](users)`: the type parameters are now `[Dst, Src]`, not `[Src, Dst]`.
- Rename `MustRegister` to `MustPrepare`, and replace `MustRegisterWithFields(dst, src, "Name")` with `MustPrepare(dst, src, WithFields("Name"))`.
- Drop `WithGlobalCache`.
- `WithNilOnZero(true)` now keeps a pointer to a zero struct, also inside an interface. Tag a field `,nilonzero` where you relied on it becoming nil; `,keepzero` marks that only kept such a struct can go.
- `Inspect` now covers nested structs, so a check such as `len(plan.Skipped) == 0` can start to fail on fields that were silently dropped before. `SrcField` and `DstField` are now Go field names, not tag names.
- Change code that compares `CopyError.SrcField` or `DstField`: they now hold the full dotted path, so what was `Items` is `Items.Leaf.Note`. For a value in an `any`, `SrcType` and `DstType` are now the root types, not `int` and `string`; those are now `SrcFieldType` and `DstFieldType`.
- `Merge` can now return `ErrCircularReference` under `CircularRefSkip` too, when `src` reaches `dst` and grows while it is read; before, such a call ran until the stack or memory was used up.
- `Context` is no longer exported: replace a custom option that sets one of its fields with the matching `With...` function.
- Check `WithFields` calls that copy between a struct and a map: the names now apply there too, so list every field you want, including `,required` ones of a `dst` struct.
- `WithFields` now returns `ErrValueInvalid` where it finds no struct to select from, such as an `any`, `[]any` or a map copied to a map; before, it copied every field, also those you left out. Pass the struct itself, or drop the option to copy everything.
- `WithFields` now returns `ErrValueInvalid` (and `MustPrepare` panics) on a name that no outermost struct has, such as a typo, a Go field name that a tag renames or a removed field; before, it was ignored. Fix or drop the name.
- A nil map no longer passes a `,required` field: it fails like an empty map.
- With `WithIgnoreNonCopyableTypes`, a dropped struct field, map value or map key no longer writes a zero map entry; read a missing key as dropped.

### From v0.2

Apply the list above too.

- Delete the `*_gen.go` files and the `//go:generate fastcopier-gen` lines, then remove the tool: `go get -tool github.com/expego/fastcopier/cmd/fastcopier-gen@none`.
- `Copy` calls need no change. They now use reflection, which is slower than the generated code on nested structs; for a hot type pair, register a hand-written function with `RegisterCopier`.
- Replace `RegisterTaggedCopier` with `RegisterCopier`, which takes no tag argument.
- Check `WithFields` calls: names now select fields of the outermost struct only, and nested values are copied whole.
- Drop `-tags fastcopier_no_gen`; it does nothing.

The [CHANGELOG](CHANGELOG.md) lists every change.

## Stability

FastCopier is pre-1.0 (v0.x): any release can change behaviour, so read the [CHANGELOG](CHANGELOG.md) before upgrading. Security policy: [SECURITY.md](SECURITY.md).

[ARCHITECTURE.md](ARCHITECTURE.md) explains how the engine works; [CONTRIBUTING.md](CONTRIBUTING.md) explains how to help.

## License

[MIT](LICENSE)
