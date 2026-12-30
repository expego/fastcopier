package fastcopier

import (
	"errors"
	"reflect"
	"strconv"
	"testing"
	"time"
)

type fpFlat struct {
	A int
	B string
	C [2]float64
}

type fpFlatSkip struct {
	A    int
	Skip int `fastcopier:"-"`
	B    string
}

type fpFlatAltSkip struct {
	A    int
	Skip int `copier:"-"`
}

type fpDeep struct {
	N    int
	Tags []string
	M    map[string]int
}

func TestCloneFlat(t *testing.T) {
	src := fpFlat{A: 1, B: "x", C: [2]float64{1, 2}}
	got, err := Clone(src)
	if err != nil || got != src {
		t.Fatalf("Clone = %+v, %v", got, err)
	}
	if n, err := Clone(7); err != nil || n != 7 {
		t.Fatalf("Clone(int) = %d, %v", n, err)
	}
	if tm := time.Unix(5, 0); func() time.Time { c, _ := Clone(tm); return c }() != tm {
		t.Error("opaque struct clone differs")
	}
	if p, err := Clone((*fpFlat)(nil)); err != nil || p != nil {
		t.Errorf("Clone(nil pointer) = %v, %v", p, err)
	}
}

func TestCloneFlatSkipTagStaysZero(t *testing.T) {
	src := fpFlatSkip{A: 1, Skip: 9, B: "b"}
	for i := range 3 { // later rounds run on cached plans
		got, err := Clone(src)
		if err != nil || got.Skip != 0 || got.A != 1 || got.B != "b" {
			t.Fatalf("round %d: Clone = %+v, %v; skipped field must stay zero", i, got, err)
		}
		var d fpFlatSkip
		if err := Copy(&d, &src); err != nil || d.Skip != 0 || d.A != 1 {
			t.Fatalf("round %d: Copy = %+v, %v", i, d, err)
		}
	}
}

func TestCloneOptionsTakeExistingPath(t *testing.T) {
	flat := fpFlatAltSkip{A: 1, Skip: 9}
	if _, err := Clone(flat); err != nil { // warm the tag-free flat plan first
		t.Fatal(err)
	}
	if got, _ := Clone(flat, WithTagName("copier")); got.Skip != 0 {
		t.Errorf("WithTagName: Skip = %d, want 0", got.Skip)
	}
	if got, _ := Clone(fpFlat{A: 2, B: "k"}, WithFields("A")); got.A != 2 || got.B != "" {
		t.Errorf("WithFields: %+v", got)
	}
	if got, _ := Clone(fpFlat{A: 2, B: "k"}, WithSkipZeroFields(true)); got.A != 2 {
		t.Errorf("WithSkipZeroFields: %+v", got)
	}
	if got, _ := Clone(fpFlat{A: 3}, WithPreserveSharing(true)); got.A != 3 {
		t.Errorf("WithPreserveSharing: %+v", got)
	}
	a, b := &ptNode{V: 1}, &ptNode{V: 2}
	a.Next, b.Next = b, a
	if _, err := Clone(a); !errors.Is(err, ErrCircularReference) {
		t.Errorf("cycle without policy: err = %v, want ErrCircularReference", err)
	}
	got, err := Clone(a, WithCircularReferencePolicy(CircularRefSkip))
	if err != nil || got == nil || got.Next == nil || got.Next.Next != nil {
		t.Errorf("CircularRefSkip: %+v, %v", got, err)
	}
	if shared, err := Clone(a, WithPreserveSharing(true)); err != nil || shared.Next.Next != shared {
		t.Errorf("PreserveSharing must rebuild the cycle: %v", err)
	}
}

type cloneRegT struct {
	V int
	S []int
}

func TestCloneUsesRegisteredCopier(t *testing.T) {
	key := typePair{dstType: reflect.TypeFor[cloneRegT](), srcType: reflect.TypeFor[cloneRegT]()}
	defer customRegistry.Delete(key)
	src := cloneRegT{V: 1, S: []int{1}}
	if got, _ := Clone(src); got.V != 1 {
		t.Fatalf("before registration V = %d", got.V)
	}
	calls := 0
	RegisterCopier(func(dst *cloneRegT, s *cloneRegT) error { calls++; dst.V = s.V + 10; return nil })
	if got, err := Clone(src); err != nil || got.V != 11 || calls != 1 {
		t.Fatalf("plain copier: %+v, %v, calls=%d", got, err, calls)
	}
	// Options bypass the copier exactly as before.
	if got, _ := Clone(src, WithSkipZeroFields(true)); got.V != 1 {
		t.Errorf("Merge-style clone must use reflection, V = %d", got.V)
	}
	sentinel := errors.New("boom")
	RegisterCopier(func(dst *cloneRegT, s *cloneRegT) error { return sentinel })
	for range 2 { // the second call finds a cached plan
		if _, err := Clone(src); !errors.Is(err, sentinel) {
			t.Errorf("copier error lost: %v", err)
		}
	}
}

func TestCopyContextFreePlans(t *testing.T) {
	var f fpFlat
	if err := Copy(&f, fpFlat{A: 4, B: "q"}); err != nil || f.A != 4 {
		t.Fatalf("flat: %+v, %v", f, err)
	}
	var i64 int64
	if err := Copy(&i64, int32(9)); err != nil || i64 != 9 {
		t.Fatalf("convert: %d, %v", i64, err)
	}
	var tm time.Time
	now := time.Now()
	if err := Copy(&tm, now); err != nil || !tm.Equal(now) {
		t.Fatalf("opaque: %v, %v", tm, err)
	}
	ch := make(chan int)
	var dc chan int
	if err := Copy(&dc, &ch); err != nil || dc != ch {
		t.Fatalf("chan: %v", err)
	}
	if err := Copy(&f, 5); err == nil {
		t.Error("non-copyable pair must still error")
	}
	// Merge on the same type keeps per-field zero checks even after the plain plan is cached.
	f = fpFlat{A: 1, B: "keep"}
	if err := Merge(&f, &fpFlat{A: 2}); err != nil || f.A != 2 || f.B != "keep" {
		t.Errorf("Merge: %+v, %v", f, err)
	}
}

func TestFastPathAllocs(t *testing.T) {
	if raceEnabled {
		t.Skip("sync.Pool drops items under -race")
	}
	flat := fpFlat{A: 1, B: "x"}
	var dst fpFlat
	deep := fpDeep{N: 1, Tags: []string{"a"}, M: map[string]int{"k": 1}}
	_, _ = Clone(flat)
	_, _ = Clone(deep)
	_ = Copy(&dst, &flat)
	boxed := struct{ A, B any }{1000, time.Unix(1, 0)}
	empty, nils, on := scalarSrc[string]{}, struct{ P, N *string }{}, WithNilOnZero(true)
	cases := []struct {
		name string
		max  float64
		fn   func()
	}{
		{"Copy flat", 0, func() { _ = Copy(&dst, &flat) }},
		{"Clone flat", 0, func() { _, _ = Clone(flat) }},
		// dst+src share one box; the slice and map are the only other allocations.
		{"Clone deep", 4, func() { _, _ = Clone(deep) }},
		{"Clone shares boxed scalars", 1, func() { _, _ = Clone(boxed) }},
		{"zero fields that become nil", 0, func() { _ = Copy(&nils, &empty, on) }},
	}
	for _, c := range cases {
		if got := testing.AllocsPerRun(50, c.fn); got > c.max {
			t.Errorf("%s: %v allocs/op, want <= %v", c.name, got, c.max)
		}
	}
}

type mergeAB struct{ A, B int }

type mergeNest struct{ Inner mergeAB }

func BenchmarkMerge_NestedFlat(b *testing.B) {
	src, dst := mergeNest{mergeAB{A: 1}}, mergeNest{mergeAB{A: 2, B: 5}}
	b.ReportAllocs()
	for b.Loop() {
		if err := Merge(&dst, &src); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCopy_SliceOfFlat(b *testing.B) {
	src, dst := make([]mergeAB, 100), make([]mergeAB, 100)
	b.ReportAllocs()
	for b.Loop() {
		if err := Copy(&dst, &src); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMerge_SliceOfFlat(b *testing.B) {
	src, dst := make([]mergeAB, 100), make([]mergeAB, 100)
	for i := range src {
		src[i], dst[i] = mergeAB{A: i + 1}, mergeAB{A: 1, B: 5}
	}
	b.ReportAllocs()
	for b.Loop() {
		if err := Merge(&dst, &src); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkCopy_WideToPointers copies 60 scalars, two thirds of them zero, to a struct with pointers for every other one.
func BenchmarkCopy_WideToPointers(b *testing.B) {
	types := []reflect.Type{reflect.TypeFor[string](), reflect.TypeFor[int](), reflect.TypeFor[bool]()}
	var from, to []reflect.StructField
	for i := range 60 {
		f := reflect.StructField{Name: "F" + strconv.Itoa(i), Type: types[i%len(types)]}
		from = append(from, f)
		if i%2 == 0 {
			f.Type = reflect.PointerTo(f.Type)
		}
		to = append(to, f)
	}
	src, dst := reflect.New(reflect.StructOf(from)), reflect.New(reflect.StructOf(to))
	for i := 0; i < len(from); i += len(types) {
		src.Elem().Field(i).SetString("x")
	}
	d, s, on := dst.Interface(), src.Interface(), WithNilOnZero(true)
	b.ReportAllocs()
	for b.Loop() {
		if err := Copy(d, s, on); err != nil {
			b.Fatal(err)
		}
	}
}
