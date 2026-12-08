# AGENTS.md — FastCopier Machine-Readable API Contract

This file is intended for AI coding agents, code generators, and automated tooling.
It describes every public symbol, its semantics, error conditions, and performance
characteristics in a structured, copy-pasteable format.

---

## Language
All repo artifacts are in English: code, comments, commit messages, PR titles/bodies, docs, plans, briefs, and this file.
Exception: user-facing Vietnamese content (UI strings, i18n files, quiz/game data) stays Vietnamese.

## Module

```
import "github.com/expego/fastcopier"
```

Go 1.21+. No external dependencies.

---

## Core Functions

### `Copy`

```go
func Copy(dst, src any, options ...Option) error
```

Deep-copies `src` into `dst`.

| Parameter | Constraint |
|-----------|-----------|
| `dst` | Non-nil pointer to struct, slice, or map |
| `src` | Value or non-nil pointer to struct, slice, or map |
| `options` | Zero or more `Option` values (see Options section) |

**Returns:** `nil` on success, `*CopyError` (or a wrapped sentinel) on failure.

**Performance:** Zero allocations for structs and slices on repeated calls (plan cached after first call, `Context` reused via `sync.Pool`). Maps always allocate due to `reflect.MapIter`.

**Caching:** The copy plan is built once per `(dstType, srcType)` pair and stored in a sharded global cache. Subsequent calls for the same type pair pay only the cost of executing the plan.

**Passing options disables the pool path** — a fresh `Context` is allocated. Avoid options in hot loops unless necessary.

---

### `Clone`

```go
func Clone[T any](src T, options ...Option) (T, error)
```

Returns a deep copy of `src` without requiring a pre-declared destination variable.

```go
cloned, err := fastcopier.Clone(original)
```

---

### `Map`

```go
func Map[Src, Dst any](src []Src, options ...Option) ([]Dst, error)
```

Converts `[]Src` to `[]Dst` by copying each element. Equivalent to:

```go
var dst []Dst
fastcopier.Copy(&dst, &src)
```

Use this when `Src` and `Dst` are different types. For same-type slices, use `Clone`.

---

### `Merge`

```go
func Merge(dst, src any, options ...Option) error
```

Copies only non-zero fields of `src` into `dst`. Existing `dst` values are preserved where the corresponding `src` field is zero.

Equivalent to `Copy(dst, src, WithSkipZeroFields(true), options...)`.

**Use case:** REST PATCH endpoints — apply a partial update without overwriting unset fields.

---

### `Inspect`

```go
func Inspect(dst, src any, options ...Option) (*InspectPlan, error)
```

Builds and returns the copy plan for `(dst, src)` without executing any copy. Uses the global cache — repeated calls for the same type pair are cheap.

**Use at startup** to audit field mappings and catch silent mismatches before production.

```go
plan, err := fastcopier.Inspect(&UserDTO{}, &UserEntity{})
fmt.Print(plan) // human-readable summary
```

**`InspectPlan` fields:**

| Field | Type | Description |
|-------|------|-------------|
| `SrcType` | `string` | Fully-qualified source type name |
| `DstType` | `string` | Fully-qualified destination type name |
| `Fields` | `[]FieldMapping` | Fields that will be actively copied |
| `Skipped` | `[]string` | Source field keys with no matching destination |

**`FieldMapping` fields:**

| Field | Type | Description |
|-------|------|-------------|
| `SrcField` | `string` | Source field name (tag-resolved key) |
| `DstField` | `string` | Destination field name (tag-resolved key) |
| `SrcType` | `string` | Go type of source field |
| `DstType` | `string` | Go type of destination field |
| `Action` | `string` | One of: `"assign"`, `"convert"`, `"deep-copy"`, `"skip"` |

---

### `MustRegister`

```go
func MustRegister(dst, src any, options ...Option)
```

Pre-builds the copy plan for `(dst, src)`, **panicking** if it cannot be constructed. Call in `init()` or `main()` to catch field mapping errors at startup.

```go
func init() {
    fastcopier.MustRegister(&UserDTO{}, &UserEntity{})
    fastcopier.MustRegister(&OrderDTO{}, &OrderEntity{})
}
```

No-op if the plan is already cached.

---

### `SetDefaultTagName`

```go
func SetDefaultTagName(tag string)
```

Changes the global struct tag key. Default: `"fastcopier"`.

Safe to call at any time, including concurrently with `Copy`; plans built under the previous tag are
not reused. Intended for startup configuration — each call clears the global plan cache.

**Migration from `jinzhu/copier`:** Call `fastcopier.SetDefaultTagName("copier")` to reuse existing `copier:"..."` tags.

---

### `ClearCache`

```go
func ClearCache()
```

Discards all cached copy plans. Useful in tests. Not needed in production.

---

### `RegisterCopier` / `RegisterTaggedCopier`

```go
func RegisterCopier[Dst, Src any](fn func(dst *Dst, src *Src) error)
func RegisterTaggedCopier[Dst, Src any](fn func(dst *Dst, src *Src) error, tag string)
```

`Copy` routes the type pair to `fn`. A tagged copier (what `fastcopier-gen` emits) is skipped when the
call's tag key differs from `tag`. `Merge` and `WithFields` always bypass registered copiers.

---

## Options

Options are passed as variadic arguments to `Copy`, `Clone`, `Map`, `Merge`, and `Inspect`.

| Option | Default | Description |
|--------|---------|-------------|
| `WithCopyBetweenPtrAndValue(bool)` | `true` | Allow copying between `*T` and `T` |
| `WithIgnoreNonCopyableTypes(bool)` | `false` | Silently skip channels/funcs instead of erroring |
| `WithGlobalCache(bool)` | `true` | Use the global plan cache |
| `WithCircularReferencePolicy(p)` | `CircularRefError` | What to do on pointer, map or slice cycles |
| `WithTagName(string)` | `""` (use global) | Override tag key for this call; **disables cache** |
| `WithFields(...string)` | `nil` (all fields) | Restrict to named fields; **disables cache** ⚠️ |
| `WithSkipZeroFields(bool)` | `false` | Skip zero-value source fields (PATCH semantics) |

### ⚠️ `WithFields` cache bypass

`WithFields` disables the global plan cache on every call. **Do not use in hot loops.**
For repeated use with the same field set, pre-register the full plan with `MustRegister`
and rely on the cached plan instead.

---

## Struct Tags

```go
type Source struct {
    UserName string `fastcopier:"Name"`  // map to dst field "Name"
    Age      int    `fastcopier:"Age"`
    Internal string `fastcopier:"-"`     // skip this field entirely
}
```

The tag key defaults to `"fastcopier"`. Change with `SetDefaultTagName`.

---

## Error Handling

### Sentinel errors (use with `errors.Is`)

| Sentinel | When |
|----------|------|
| `ErrTypeInvalid` | dst is not a pointer, or types are fundamentally incompatible |
| `ErrValueInvalid` | dst or src is nil |
| `ErrTypeNonCopyable` | Field type is a channel or function (not copyable by value) |
| `ErrCircularReference` | Pointer cycle detected (when policy is `CircularRefError`) |

### `*CopyError` (use with `errors.As`)

```go
type CopyError struct {
    SrcType  string // source type name
    DstType  string // destination type name
    SrcField string // source field name (empty for top-level errors)
    DstField string // destination field name
    Err      error  // underlying sentinel error
}
```

`CopyError.Unwrap()` returns `Err`, so `errors.Is(ce, ErrTypeNonCopyable)` works.

```go
err := fastcopier.Copy(&dst, &src)

var ce *fastcopier.CopyError
if errors.As(err, &ce) {
    fmt.Printf("field %q → %q: %v\n", ce.SrcField, ce.DstField, ce.Err)
}
if errors.Is(err, fastcopier.ErrTypeNonCopyable) {
    // handle non-copyable type
}
```

---

## Circular Reference Policy

```go
const (
    CircularRefError CircularRefPolicy = iota // default: return ErrCircularReference
    CircularRefSkip                           // leave the back-reference (pointer/map/slice) zero, continue
)

fastcopier.Copy(&dst, &src, fastcopier.WithCircularReferencePolicy(fastcopier.CircularRefSkip))
```

**Unexported fields:** never read via reflection (no panic, no aliasing). Same-type structs whose
unexported fields are all scalars are copied whole; if any unexported field is a pointer, slice,
map or interface, the struct is copied field by field and all unexported fields stay zero.
Shared pointers are not preserved (each reference gets its own copy).
Fields behind an unexported embedded pointer are not promoted.

**Pre-populated dst:** `Copy` makes dst equal to src — existing maps and pointers in dst are
replaced, never merged into or written through. `Merge` is the API that keeps existing dst data.

---

## Performance Characteristics

| Scenario | Allocations | Notes |
|----------|-------------|-------|
| Struct copy (repeated) | 0 | No pointer/map fields; plan cached (64-shard cache); Context pooled |
| Pointer field | 1 per pointee | `Copy` always allocates a fresh pointee |
| Slice copy (repeated) | 0 | Backing array reused if capacity sufficient |
| Map copy | 1+ | New map per call; entries read via pooled buffers |
| First call (any type) | Plan alloc | Amortised over all subsequent calls |
| `WithFields` / `WithTagName` | Plan alloc per call | Cache bypassed — avoid in hot loops |
| `Merge` (no extra options) | 0 | Fast path avoids option-slice allocation |

---

## Common Patterns

### DTO mapping (startup registration)

```go
func init() {
    fastcopier.MustRegister(&UserDTO{}, &UserEntity{})
}

func toDTO(e *UserEntity) (*UserDTO, error) {
    return fastcopier.Clone(*e) // or Copy
}
```

### Bulk slice conversion

```go
dtos, err := fastcopier.Map[UserEntity, UserDTO](entities)
```

### REST PATCH

```go
func patchUser(existing *User, patch *UserPatchRequest) error {
    return fastcopier.Merge(existing, patch)
}
```

### Audit mappings at startup

```go
func init() {
    plan, err := fastcopier.Inspect(&UserDTO{}, &UserEntity{})
    if err != nil {
        log.Fatalf("bad mapping: %v", err)
    }
    if len(plan.Skipped) > 0 {
        log.Printf("WARNING: unmapped fields: %v", plan.Skipped)
    }
}
```

### Error introspection

```go
err := fastcopier.Copy(&dst, &src)
var ce *fastcopier.CopyError
if errors.As(err, &ce) {
    slog.Error("copy failed", "src_field", ce.SrcField, "dst_field", ce.DstField, "err", ce.Err)
}
```
