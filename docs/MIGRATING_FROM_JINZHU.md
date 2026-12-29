# Migrating from jinzhu/copier

For code that runs [`jinzhu/copier`](https://github.com/jinzhu/copier) in production and is considering [`fastcopier`](https://github.com/expego/fastcopier). The calls look alike, but the behaviour is not identical: read [Behaviour differences](#behaviour-differences) before swapping them.

The comparisons are against jinzhu/copier v0.4.0. Test names refer to `TestJinzhuMigration` in [`benchmarks/migration_jinzhu_test.go`](../benchmarks/migration_jinzhu_test.go); run it with `cd benchmarks && go test -run TestJinzhuMigration .`

## Why switch, and when not to

Reasons to switch:

- **Deep copies by default.** jinzhu is shallow unless you set `DeepCopy: true`; fastcopier never shares exported slices, maps or pointers with the source.
- **Cycles return an error** (or are cut or rebuilt).
- **Mismatches are reported.** Incompatible field types return an error, and `Inspect` shows what a mapping copies.
- **Speed and allocations.** See the [benchmarks in the README](../README.md#performance).

Stay with jinzhu/copier if you rely on any of these, which fastcopier does not have:

- copying from methods, or into setter methods;
- `Converters` chosen per call;
- case-insensitive field matching;
- `sql.Scanner` / `driver.Valuer` conversion, such as `sql.NullString` to `string`;
- appending a single struct to a slice;
- shallow copies, where `dst` shares slices and maps with `src` on purpose.

fastcopier also needs Go 1.27 or later, and is pre-1.0.

## Quick migration

**1.** Add the module:

```bash
go get github.com/expego/fastcopier
```

**2.** Keep your `copier` tags by setting the tag key once, at startup:

```go
func init() {
	fastcopier.SetDefaultTagName("copier")
}
```

This is global to the process. Then look for tags that do not carry over:

```bash
grep -rnE 'copier:"[^"]*(must|nopanic)' --include='*.go' .
```

fastcopier reads the first part of a tag as the field name, so `copier:"must"` **renames the field to `must`** and it silently stops being copied ([details](#tags)).

**3.** Replace the calls:

```go
// Before
err := copier.CopyWithOption(&dst, &src, copier.Option{DeepCopy: true})

// After
err := fastcopier.Copy(&dst, &src)
```

## Mapping table

| jinzhu/copier | fastcopier |
|---------------|------------|
| `copier.Copy(&dst, &src)` | `fastcopier.Copy(&dst, &src)` (deep) |
| `CopyWithOption(..., Option{DeepCopy: true})` | `fastcopier.Copy(&dst, &src)` |
| `Option{IgnoreEmpty: true}` | `fastcopier.Merge(&dst, &src)` or `WithSkipZeroFields(true)` |
| `Option{CaseSensitive: true}` | always case-sensitive |
| `Option{Converters: ...}` | `fastcopier.RegisterCopier` (global, per type pair) (`converter`) |
| `Option{FieldNameMapping: ...}` | struct tags, or [`WithFieldTags`](#types-you-cannot-tag) (`field_name_mapping`) |
| `copier:"Name"` | `fastcopier:"Name"`, or `copier:"Name"` with the tag key set |
| `copier:"-"` | `fastcopier:"-"` (works on `src` too) |
| `copier:"must"` | `fastcopier:",required"` (checks the mapping, not the value) |
| `copier:"must,nopanic"` | `fastcopier:",required"` |
| `ErrInvalidCopyDestination`, `ErrInvalidCopyFrom` | `ErrValueInvalid`, `ErrTypeInvalid` |
| `ErrMapKeyNotMatch` | `ErrTypeNonCopyable` |

The error rows are the closest equivalents, not one-to-one (`nil_dst`, `nil_src`, `map_key_mismatch`); check your `errors.Is` calls.

Converters become registered copy functions:

```go
type Cents int

func init() {
	fastcopier.RegisterCopier(func(dst *string, src *Cents) error {
		*dst = strconv.Itoa(int(*src))
		return nil
	})
}
```

A registered copier applies to that pair everywhere in the process. `Merge` and `WithPreserveSharing` bypass it, and `WithFields` does down to the outermost struct ([Copy semantics](../README.md#copy-semantics)).

## Behaviour differences

### Sharing and reuse of `dst`

- **Slices and maps.** jinzhu's default shares them with `src`; fastcopier and `DeepCopy: true` do not. (`sharing`)
- **Slice capacity.** fastcopier overwrites a `dst` slice's array in place when it is large enough, so other references to it see the new values. jinzhu's default replaces the slice header. (`reused_array`)
- **Pointers already in `dst`.** jinzhu writes through them; fastcopier points `dst` at a new value and leaves the old one alone. (`reused_pointer`)
- **Maps already in `dst`.** With `DeepCopy: true`, jinzhu adds to the map and keeps old keys; fastcopier's `Copy` replaces it. (`reused_map`)
- **Longer slices in `dst`.** jinzhu keeps the extra elements, for a top-level slice and for a field under `DeepCopy: true`; fastcopier sets the length to that of `src`. (`reused_longer_slice`, `reused_top_level_slice`)

### Zero values and merging

- **Nil pointer into a value.** jinzhu keeps the `dst` value; fastcopier's `Copy` zeroes it. (`nil_pointer_to_value`)
- **`Merge` and maps.** `Merge` adds `src` keys to the `dst` map; `IgnoreEmpty` with a shallow copy replaces the map. (`merge_map`)
- **`Merge` and nested structs.** With `IgnoreEmpty`, jinzhu assigns a non-zero nested struct whole (same type with plain fields, or two types with the same fields), so its zero fields overwrite `dst`; `Merge` keeps them. (`zero_skipped_nested_same_type`, `zero_skipped_nested_other_type`)

Top-level zero fields are skipped by both. (`zero_skipped`)

A nil element of a `[]*T` stays nil in `dst`. To drop nil elements, do it after the copy:

```go
dst.Items = slices.DeleteFunc(dst.Items, func(p *Item) bool { return p == nil })
```

### Matching fields

- **Case.** jinzhu matches `UserID` to `UserId` unless `CaseSensitive` is set; fastcopier does not. Add a tag. (`case_folded`, `case_sensitive`)
- **Methods.** jinzhu fills a `dst` field from a `src` method of that name; fastcopier copies fields only. (`src_method`)
- **Setters.** jinzhu passes a `src` field to a `dst` method of that name; fastcopier does not. (`dst_setter`)

### Types

- **Incompatible fields.** jinzhu skips them without an error; fastcopier returns `ErrTypeNonCopyable`, possibly with `dst` partly written. (`incompatible_skipped`) `WithIgnoreNonCopyableTypes(true)` skips them. (`incompatible_ignored`)
- **Integer to `string`.** jinzhu converts the number to the character with that code (65 becomes `"A"`); fastcopier returns `ErrTypeNonCopyable`. Register a copier. (`int_to_string`)
- **`sql.NullString` to `string`** (and other `driver.Valuer` types) is an error in fastcopier. Register a copier. (`sql_valuer`)
- **Struct to map, map to struct.** jinzhu does nothing and returns nil; fastcopier copies between structs and `map[string]V`, keyed by field name. Code that relied on the no-op will now get data. (`struct_to_map`, `map_to_struct`)
- **Struct into a slice.** jinzhu appends it; fastcopier returns an error. Use `append` with `fastcopier.Clone`. (`struct_into_slice`)

Values and pointers convert both ways in both libraries. (`value_to_pointer`, `pointer_to_value`)

### Tags

- **Renames** work the same. (`rename`)
- **`-` on a `dst` field** works the same. (`skip_on_dst`)
- **`-` on a `src` field** is ignored by jinzhu, which copies it anyway; fastcopier skips it. (`skip_on_src`)
- **`must`** is read by fastcopier as a field name. (`must_renames_field`) jinzhu panics when the field is not copied; fastcopier does not. (`must_missing`)
- **`must,nopanic`** returns no error in jinzhu v0.4.0 when the field is missing, so that check has not been running. (`must_nopanic_silent`) Expect new errors if you turn it into `,required`.
- **`,required`** fails when `dst` has no matching `src` field, for every value. A zero value satisfies it. (`required_missing`, `required_zero_value`)
- **Do not add `,required` to a `copier` tag that jinzhu still reads.** `copier:",required"` panics there, and `copier:"Name,required"` returns an error. (`required_missing`, `required_named`)
- jinzhu v0.4.0 has no `override` tag; it returns an error for it. (`override`)

### Types you cannot tag

Generated models and other types you do not own take their tags from code:

```go
// Build once and reuse: a new value rebuilds its plans.
var userTags = fastcopier.WithFieldTags(
	fastcopier.TagsFor[gql.User, domain.User](map[string]string{
		"ID":  "UserID",    // gql.User.ID is filled from domain.User.UserID
		"Age": ",keepzero", // keep a pointer to 0
	}),
)

err := fastcopier.Copy(&out, &user, userTags, fastcopier.WithNilOnZero(true))
```

- The keys are Go field names declared directly in the `dst` type, and the tags apply only to copies from that `src` type.
- `WithNilOnZero(true)` sets `dst` pointer, interface, slice and map fields to nil when the copied value is zero or empty, also a pointer to `0`, `false` or `""`. It keeps a pointer to a struct with settable fields, even a zero one, which the `,nilonzero` tag would nil.
- The result of a registered copier is judged by the same rule.
- `,keepzero` excludes one field from `WithNilOnZero`.

The limits are in [Struct tags](../README.md#struct-tags).

### Cycles

On a self-referencing value, jinzhu's default copy returns a `dst` that points back into `src`; fastcopier returns `ErrCircularReference`. (`cycle`) To keep the shape instead, use `WithPreserveSharing(true)`, or `WithCircularReferencePolicy(CircularRefSkip)` to cut the back-reference.

With `DeepCopy: true`, jinzhu overflows the stack on a cycle, which cannot be recovered ([measured](../benchmarks/cycle_probe_test.go)).

## Checklist

- [ ] Go 1.27 or later.
- [ ] `SetDefaultTagName("copier")` runs before the first copy, or tags are renamed to `fastcopier`.
- [ ] No `must` or `nopanic` left in tags that fastcopier reads.
- [ ] No reliance on method or setter copying, or case folding.
- [ ] Each `FieldNameMapping` is replaced by struct tags or `WithFieldTags`.
- [ ] Converters and `Valuer`/`Scanner` pairs have a `RegisterCopier`.
- [ ] No caller depends on `dst` sharing data with `src`, on old map keys or slice elements surviving, or on writes through an existing pointer.
- [ ] Each mapping is checked at startup, and its skipped fields reviewed:

```go
plan, err := fastcopier.Inspect(&UserDTO{}, &User{})
if err != nil {
	log.Fatal(err)
}
fmt.Print(plan)
```

- [ ] Your own tests cover embedded structs and unexported fields, if you use them: this guide does not compare those.
