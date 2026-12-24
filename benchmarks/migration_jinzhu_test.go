package benchmarks

import (
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"testing"

	fastcopier "github.com/expego/fastcopier"
	"github.com/jinzhu/copier"
)

var errMigPanic = errors.New("panic")

// migCase is one input given to both libraries; a nil want skips the dst check.
type migCase struct {
	name       string
	dst        func() any // fresh pointer per library
	src        any
	jz         copier.Option
	fc         []fastcopier.Option
	wantJ      any
	wantF      any
	errJ, errF error
}

func zero[T any]() func() any      { return func() any { return new(T) } }
func filled[T any](v T) func() any { return func() any { c := v; return &c } }
func jinzhuCopy(d, s any, o copier.Option) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%w: %v", errMigPanic, r)
		}
	}()
	return copier.CopyWithOption(d, s, o)
}

func checkOutcome(t *testing.T, lib string, dst any, err, wantErr error, want any) {
	t.Helper()
	if !errors.Is(err, wantErr) {
		t.Errorf("%s: error %v, want %v", lib, err, wantErr)
	}
	if got := reflect.ValueOf(dst).Elem().Interface(); want != nil && !reflect.DeepEqual(got, want) {
		t.Errorf("%s: got %#v, want %#v", lib, got, want)
	}
}

type (
	migAB      struct{ A, B int }
	migABCopy  struct{ A, B int }
	migNest    struct{ N migAB }
	migNestDTO struct{ N migABCopy }
	migPtr     struct{ P *int }
	migVal     struct{ P int }
	migMap     struct{ M map[string]int }
	migSlice   struct{ S []int }
	migName    struct{ Name string }
	migRenamed struct {
		Full string `copier:"Name"`
	}
	migSecretSrc struct {
		Secret string `copier:"-"`
	}
	migSecret struct{ Secret string }
	migMust   struct {
		A int `copier:"must"`
	}
	migMustSoft struct {
		A int `copier:"must,nopanic"`
	}
	migReq struct {
		A int `copier:",required"`
	}
	migReqOld struct {
		A int `copier:"A,required"`
	}
	migOverride struct {
		A int `copier:"override"`
	}
	migUser     struct{ First, Last string }
	migUserDTO  struct{ Full string }
	migSetter   struct{ got string }
	migUserID   struct{ UserID int }
	migUserId   struct{ UserId int }
	migCents    int
	migPrice    struct{ Price migCents }
	migPriceDTO struct{ Price string }
)

func (u migUser) Full() string     { return u.First + " " + u.Last }
func (s *migSetter) Name(v string) { s.got = "set:" + v }

func migTagCases() []migCase {
	return []migCase{
		{name: "by_name", dst: zero[migABCopy](), src: migAB{1, 2}, wantJ: migABCopy{1, 2}, wantF: migABCopy{1, 2}},
		{name: "rename", dst: zero[migName](), src: migRenamed{"x"}, wantJ: migName{"x"}, wantF: migName{"x"}},
		{name: "skip_on_dst", dst: zero[migSecretSrc](), src: migSecret{"s"}, wantJ: migSecretSrc{}, wantF: migSecretSrc{}},
		{name: "skip_on_src", dst: zero[migSecret](), src: migSecretSrc{"s"}, wantJ: migSecret{"s"}, wantF: migSecret{}},
		{name: "must_renames_field", dst: zero[migMust](), src: migAB{A: 1}, wantJ: migMust{1}, wantF: migMust{}},
		{name: "must_missing", dst: zero[migMust](), src: migName{}, errJ: errMigPanic, wantF: migMust{}},
		// v0.4.0 drops the must,nopanic error: it lands in a shadowed variable.
		{name: "must_nopanic_silent", dst: zero[migMustSoft](), src: migName{}, wantJ: migMustSoft{}, wantF: migMustSoft{}},
		{name: "required_missing", dst: zero[migReq](), src: migName{}, errJ: errMigPanic, errF: fastcopier.ErrFieldRequireCopying},
		{name: "required_zero_value", dst: zero[migReq](), src: migAB{}, errJ: errMigPanic, wantF: migReq{}},
		{name: "required_named", dst: zero[migReqOld](), src: migAB{A: 1}, errJ: copier.ErrFieldNameTagStartNotUpperCase, wantF: migReqOld{1}},
		{name: "override", dst: zero[migOverride](), src: migAB{A: 1}, errJ: copier.ErrFieldNameTagStartNotUpperCase, wantF: migOverride{}},
	}
}

func migValueCases() []migCase {
	n, ig := 3, copier.Option{IgnoreEmpty: true}
	deep, merge := copier.Option{DeepCopy: true}, []fastcopier.Option{fastcopier.WithSkipZeroFields(true)}
	old := func() map[string]int { return map[string]int{"old": 1} }
	both := map[string]int{"old": 1, "new": 2}
	return []migCase{
		{name: "value_to_pointer", dst: zero[migPtr](), src: migVal{3}, wantJ: migPtr{&n}, wantF: migPtr{&n}},
		{name: "pointer_to_value", dst: zero[migVal](), src: migPtr{&n}, wantJ: migVal{3}, wantF: migVal{3}},
		{name: "nil_pointer_to_value", dst: filled(migVal{7}), src: migPtr{}, wantJ: migVal{7}, wantF: migVal{}},
		{name: "zero_skipped", dst: filled(migAB{5, 5}), src: migAB{A: 1}, jz: ig, fc: merge, wantJ: migAB{1, 5}, wantF: migAB{1, 5}},
		{name: "zero_skipped_nested_same_type", dst: filled(migNest{migAB{5, 5}}), src: migNest{migAB{A: 1}}, jz: ig, fc: merge,
			wantJ: migNest{migAB{A: 1}}, wantF: migNest{migAB{A: 1}}},
		{name: "zero_skipped_nested_other_type", dst: filled(migNestDTO{migABCopy{5, 5}}), src: migNest{migAB{A: 1}}, jz: ig, fc: merge,
			wantJ: migNestDTO{migABCopy{A: 1}}, wantF: migNestDTO{migABCopy{1, 5}}},
		{name: "merge_map", dst: filled(migMap{old()}), src: migMap{map[string]int{"new": 2}}, jz: ig, fc: merge,
			wantJ: migMap{map[string]int{"new": 2}}, wantF: migMap{both}},
		{name: "reused_map", dst: filled(migMap{old()}), src: migMap{map[string]int{"new": 2}}, jz: deep,
			wantJ: migMap{both}, wantF: migMap{map[string]int{"new": 2}}},
		{name: "reused_longer_slice", dst: filled(migSlice{[]int{9, 9}}), src: migSlice{[]int{1}}, jz: deep,
			wantJ: migSlice{[]int{1, 9}}, wantF: migSlice{[]int{1}}},
		{name: "reused_top_level_slice", dst: filled([]int{9, 9}), src: []int{1}, wantJ: []int{1, 9}, wantF: []int{1}},
		{name: "incompatible_skipped", dst: zero[migAB](), src: struct {
			A string
			B int
		}{"a", 1}, wantJ: migAB{B: 1}, errF: fastcopier.ErrTypeNonCopyable},
		{name: "incompatible_ignored", dst: zero[migAB](), src: struct {
			A string
			B int
		}{"a", 1}, fc: []fastcopier.Option{fastcopier.WithIgnoreNonCopyableTypes(true)}, wantJ: migAB{B: 1}, wantF: migAB{B: 1}},
		{name: "int_to_string", dst: zero[migName](), src: struct{ Name int }{65},
			wantJ: migName{"A"}, errF: fastcopier.ErrTypeNonCopyable},
		{name: "sql_valuer", dst: zero[migName](), src: struct{ Name sql.NullString }{sql.NullString{String: "v", Valid: true}},
			wantJ: migName{"v"}, errF: fastcopier.ErrTypeNonCopyable},
	}
}

func migFeatureCases() []migCase {
	upper := copier.Option{FieldNameMapping: []copier.FieldNameMapping{
		{SrcType: migName{}, DstType: migUserDTO{}, Mapping: map[string]string{"Name": "Full"}},
	}}
	convert := copier.Option{Converters: []copier.TypeConverter{{SrcType: migCents(0), DstType: copier.String,
		Fn: func(v any) (any, error) { return strconv.Itoa(int(v.(migCents))), nil }}}}
	return []migCase{
		{name: "src_method", dst: zero[migUserDTO](), src: migUser{"A", "B"}, wantJ: migUserDTO{"A B"}, wantF: migUserDTO{}},
		{name: "dst_setter", dst: zero[migSetter](), src: migName{"x"}, wantJ: migSetter{"set:x"}, wantF: migSetter{}},
		{name: "case_folded", dst: zero[migUserId](), src: migUserID{1}, wantJ: migUserId{1}, wantF: migUserId{}},
		{name: "case_sensitive", dst: zero[migUserId](), src: migUserID{1}, jz: copier.Option{CaseSensitive: true},
			wantJ: migUserId{}, wantF: migUserId{}},
		{name: "field_name_mapping", dst: zero[migUserDTO](), src: migName{"x"}, jz: upper, wantJ: migUserDTO{"x"}, wantF: migUserDTO{}},
		// RegisterCopier below is what gives fastcopier the Converters result.
		{name: "converter", dst: zero[migPriceDTO](), src: migPrice{5}, jz: convert, wantJ: migPriceDTO{"5"}, wantF: migPriceDTO{"5"}},
		{name: "struct_to_map", dst: zero[map[string]any](), src: migAB{1, 2},
			wantJ: map[string]any(nil), wantF: map[string]any{"A": 1, "B": 2}},
		{name: "map_to_struct", dst: zero[migAB](), src: map[string]any{"A": 1}, wantJ: migAB{}, wantF: migAB{A: 1}},
		{name: "struct_into_slice", dst: zero[[]migAB](), src: migAB{1, 2}, wantJ: []migAB{{1, 2}}, errF: fastcopier.ErrTypeNonCopyable},
		{name: "map_key_mismatch", dst: zero[map[int]int](), src: map[string]int{"a": 1},
			errJ: copier.ErrMapKeyNotMatch, errF: fastcopier.ErrTypeNonCopyable},
		{name: "nil_dst", dst: func() any { return (*migAB)(nil) }, src: migAB{},
			errJ: copier.ErrInvalidCopyDestination, errF: fastcopier.ErrValueInvalid},
		{name: "nil_src", dst: zero[migAB](), src: (*migAB)(nil), errJ: copier.ErrInvalidCopyFrom, errF: fastcopier.ErrValueInvalid},
	}
}

// Backs docs/MIGRATING_FROM_JINZHU.md: each case pins what both libraries do.
func TestJinzhuMigration(t *testing.T) {
	fastcopier.SetDefaultTagName("copier")
	t.Cleanup(func() { fastcopier.SetDefaultTagName(fastcopier.DefaultTagName) })
	fastcopier.RegisterCopier(func(dst *string, src *migCents) error {
		*dst = strconv.Itoa(int(*src))
		return nil
	})
	for _, c := range slices.Concat(migTagCases(), migValueCases(), migFeatureCases()) {
		t.Run(c.name, func(t *testing.T) {
			dj, df := c.dst(), c.dst()
			errJ, errF := jinzhuCopy(dj, c.src, c.jz), fastcopier.Copy(df, c.src, c.fc...)
			if reflect.ValueOf(dj).IsNil() {
				dj, df = new(any), new(any)
			}
			checkOutcome(t, "jinzhu", dj, errJ, c.errJ, c.wantJ)
			checkOutcome(t, "fastcopier", df, errF, c.errF, c.wantF)
		})
	}
	t.Run("sharing", testMigrationSharing)
	t.Run("reused_array", testMigrationReusedArray)
	t.Run("reused_pointer", testMigrationReusedPointer)
	t.Run("cycle", testMigrationCycle)
}

func testMigrationSharing(t *testing.T) {
	src := sharedComplexSrc()
	var shallow, deep, fast BenchComplex
	if err := errors.Join(copier.Copy(&shallow, &src),
		copier.CopyWithOption(&deep, &src, copier.Option{DeepCopy: true}),
		fastcopier.Copy(&fast, &src)); err != nil {
		t.Fatal(err)
	}
	want := []string{"Items", "Metadata", "Nested.Scores", "Nested.Tags"}
	if got := sharedRefs(&src, &shallow); !slices.Equal(got, want) {
		t.Errorf("jinzhu default shares %v, want %v", got, want)
	}
	if got := append(sharedRefs(&src, &deep), sharedRefs(&src, &fast)...); len(got) > 0 {
		t.Errorf("deep copies share %v", got)
	}
}

func testMigrationReusedArray(t *testing.T) {
	for lib, want := range map[string]int{"jinzhu": 9, "fastcopier": 1} {
		old := []int{9}
		dst, src := migSlice{old}, migSlice{[]int{1}}
		err := copier.Copy(&dst, &src)
		if lib == "fastcopier" {
			dst = migSlice{old}
			old[0] = 9
			err = fastcopier.Copy(&dst, &src)
		}
		if err != nil || old[0] != want {
			t.Errorf("%s: old array holds %d, want %d (err %v)", lib, old[0], want, err)
		}
	}
}

func testMigrationReusedPointer(t *testing.T) {
	for lib, want := range map[string]int{"jinzhu": 1, "fastcopier": 0} {
		old := new(migAB)
		dst, src := struct{ P *migAB }{old}, struct{ P *migAB }{&migAB{A: 1}}
		copyFn := copier.Copy
		if lib == "fastcopier" {
			copyFn = func(d, s any) error { return fastcopier.Copy(d, s) }
		}
		if err := copyFn(&dst, &src); err != nil || old.A != want || dst.P.A != 1 {
			t.Errorf("%s: old pointee %+v, dst %+v, err %v", lib, *old, *dst.P, err)
		}
	}
}

// jinzhu DeepCopy overflows the stack here, so TestCycleProbe runs it in a child process.
func testMigrationCycle(t *testing.T) {
	type node struct{ Next *node }
	src, shallow, fast := &node{}, node{}, node{}
	src.Next = src
	if err := copier.Copy(&shallow, src); err != nil || shallow.Next.Next != src {
		t.Errorf("jinzhu default: want a dst that leads back into src, err %v", err)
	}
	if err := fastcopier.Copy(&fast, src); !errors.Is(err, fastcopier.ErrCircularReference) {
		t.Errorf("fastcopier: error %v, want ErrCircularReference", err)
	}
}
