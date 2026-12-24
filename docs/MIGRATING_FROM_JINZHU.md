# Migrating from jinzhu/copier

For code that runs [`jinzhu/copier`](https://github.com/jinzhu/copier) in production and is considering [`fastcopier`](https://github.com/expego/fastcopier). The calls look alike, but the behaviour is not identical: read [Behaviour differences](#behaviour-differences) before swapping them.

The comparisons are against jinzhu/copier v0.4.0. Test names refer to `TestJinzhuMigration` in [`benchmarks/migration_jinzhu_test.go`](../benchmarks/migration_jinzhu_test.go); run it with `cd benchmarks && go test -run TestJinzhuMigration .`

## Why switch, and when not to

Reasons to switch:

- **Deep copies by default.** jinzhu is shallow by default, a design choice that avoids copying what you only read; `DeepCopy: true` opts in. fastcopier never shares exported slices, maps or pointers with the source.
- **Cycles return an error** (or are cut or rebuilt).
- **Mismatches are reported.** Incompatible field types return an error, and `Inspect` shows what a mapping copies.
- **Speed and allocations.** See the [benchmarks in the README](../README.md#performance).

Stay with jinzhu/copier if you rely on any of these, which fastcopier does not have:

- copying from methods, or into setter methods;
- `Converters` chosen per call, or `FieldNameMapping` for types you cannot tag;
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
| `Option{Converters: ...}` | `fastcopier.RegisterCopier` (global, per type pair) |
| `Option{FieldNameMapping: ...}` | struct tags |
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

A registered copier applies to that pair everywhere in the process. `Merge`, `WithFields` and `WithPreserveSharing` bypass it ([Copy semantics](../README.md#copy-semantics)).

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
- **`Merge` and nested structs of different types.** When the two types have the same fields, jinzhu converts the struct whole, so zero fields overwrite `dst` even with `IgnoreEmpty`; `Merge` keeps them. (`zero_skipped_nested_other_type`)
- **`Merge` and nested structs of one type.** Both libraries assign a non-zero nested struct of plain fields as a whole, so its zero fields overwrite `dst`. No difference, but easy to assume otherwise. (`zero_skipped_nested_same_type`)

Top-level zero fields are skipped by both. (`zero_skipped`)

### Matching fields

- **Case.** jinzhu matches `UserID` to `UserId` unless `CaseSensitive` is set; fastcopier does not. Add a tag. (`case_folded`, `case_sensitive`)
- **Methods.** jinzhu fills a `dst` field from a `src` method of that name; fastcopier copies fields only. (`src_method`)
- **Setters.** jinzhu passes a `src` field to a `dst` method of that name; fastcopier does not. (`dst_setter`)
- **`FieldNameMapping`** has no option in fastcopier. (`field_name_mapping`)
- **Converters** become `RegisterCopier`. (`converter`)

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

### Cycles

On a self-referencing value, jinzhu's default copy returns a `dst` that points back into `src`; fastcopier returns `ErrCircularReference`. (`cycle`) To keep the shape instead, use `WithPreserveSharing(true)`, or `WithCircularReferencePolicy(CircularRefSkip)` to cut the back-reference.

With `DeepCopy: true`, jinzhu overflows the stack on a cycle, which cannot be recovered. `TestCycleProbe` in [`benchmarks/cycle_probe_test.go`](../benchmarks/cycle_probe_test.go) records this in a child process.

## Checklist

- [ ] Go 1.27 or later.
- [ ] `SetDefaultTagName("copier")` runs before the first copy, or tags are renamed to `fastcopier`.
- [ ] No `must` or `nopanic` left in tags that fastcopier reads.
- [ ] No reliance on method or setter copying, case folding, or `FieldNameMapping`.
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
