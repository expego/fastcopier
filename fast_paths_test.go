package fastcopier

import (
	"errors"
	"reflect"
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
}

func TestCloneFlatSkipTagStaysZero(t *testing.T) {
	src := fpFlatSkip{A: 1, Skip: 9, B: "b"}
	for i := 0; i < 3; i++ { // later rounds run on cached plans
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

func TestCloneFlatSkipTagFollowsDefaultTagName(t *testing.T) {
	defer SetDefaultTagName(DefaultTagName)
	src := fpFlatAltSkip{A: 1, Skip: 9}
	if got, _ := Clone(src); got.Skip != 9 {
		t.Fatalf("default tag: Skip = %d, want 9", got.Skip)
	}
	SetDefaultTagName("copier")
	if got, _ := Clone(src); got.Skip != 0 {
		t.Fatalf("copier tag: Skip = %d, want 0", got.Skip)
	}
	SetDefaultTagName(DefaultTagName)
	if got, _ := Clone(src); got.Skip != 9 {
		t.Fatalf("back to default: Skip = %d, want 9", got.Skip)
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

func TestCloneDeepAndNil(t *testing.T) {
	src := fpDeep{N: 1, Tags: []string{"a", "b"}, M: map[string]int{"k": 1}}
	got, err := Clone(src)
	if err != nil || !reflect.DeepEqual(got, src) {
		t.Fatalf("Clone = %+v, %v", got, err)
	}
	got.Tags[0] = "z"
	got.M["k"] = 2
	if src.Tags[0] != "a" || src.M["k"] != 1 {
		t.Error("clone aliases the source")
	}
	if p, err := Clone[*fpDeep](nil); err != nil || p != nil {
		t.Errorf("Clone(nil ptr) = %v, %v", p, err)
	}
}

type cloneRegT struct {
	V int
	S []int
}

func TestCloneUsesRegisteredCopier(t *testing.T) {
	key := customKey{dstType: reflectTypeOf[cloneRegT](), srcType: reflectTypeOf[cloneRegT]()}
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
	if _, err := Clone(src); !errors.Is(err, sentinel) {
		t.Errorf("copier error lost: %v", err)
	}
	var sawCtx bool
	RegisterTaggedContextCopier(func(dst *cloneRegT, s *cloneRegT, c *Context) error {
		sawCtx = c != nil
		dst.V = 77
		return nil
	}, DefaultTagName)
	if got, err := Clone(src); err != nil || got.V != 77 || !sawCtx {
		t.Errorf("context copier: %+v, %v, ctx=%v", got, err, sawCtx)
	}
	RegisterTaggedCopier(func(dst *cloneRegT, s *cloneRegT) error { dst.V = 5; return nil }, "other")
	if got, _ := Clone(src); got.V != 1 {
		t.Errorf("tag-bound copier must be skipped under the default tag, V = %d", got.V)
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

func TestCopyRegisteredNoCtx(t *testing.T) {
	defer customRegistry.Delete(ptRegKey())
	RegisterCopier(func(dst *ptRegDst, src *ptRegSrc) error { dst.V = src.V * 2; return nil })
	for i := 0; i < 3; i++ {
		var d ptRegDst
		if err := Copy(&d, &ptRegSrc{V: 4}); err != nil || d.V != 8 {
			t.Fatalf("registered copy: %+v, %v", d, err)
		}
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
	cases := []struct {
		name string
		max  float64
		fn   func()
	}{
		{"Copy flat", 0, func() { _ = Copy(&dst, &flat) }},
		{"Clone flat", 0, func() { _, _ = Clone(flat) }},
		// dst+src share one box; the slice and map are the only other allocations.
		{"Clone deep", 4, func() { _, _ = Clone(deep) }},
	}
	for _, c := range cases {
		if got := testing.AllocsPerRun(50, c.fn); got > c.max {
			t.Errorf("%s: %v allocs/op, want <= %v", c.name, got, c.max)
		}
	}
}
