package fastcopier

import (
	"errors"
	"reflect"
	"testing"
)

// Delete undoes a registration so tests do not affect each other.
func (r *registry) Delete(k customKey) {
	r.m.Delete(k)
	resetPlans()
}

type regSrc struct{ X, Y int }
type regDst struct{ X, Y int }

func TestRegisterCopier(t *testing.T) {
	defer customRegistry.Delete(customKey{dstType: reflectTypeOf[regDst](), srcType: reflectTypeOf[regSrc]()})
	refused, src, dst := errors.New("copy refused"), regSrc{X: 3, Y: 7}, regDst{}
	RegisterCopier(func(*regDst, *regSrc) error { return refused })
	for _, v := range []any{&src, &src, src} { // the first call builds the plan, the others find it cached
		if err := Copy(&dst, v); !errors.Is(err, refused) {
			t.Errorf("%T: copier error lost: %v", v, err)
		}
	}

	RegisterCopier(func(dst *regDst, src *regSrc) error { *dst = regDst{src.X * 10, src.Y * 10}; return nil })
	for _, v := range []any{&src, src} {
		dst = regDst{}
		if mustCopy(t, &dst, v); dst != (regDst{30, 70}) {
			t.Errorf("%T: got %+v, want the last registered copier", v, dst)
		}
	}
	dst = regDst{}
	if mustCopy(t, &dst, &src, WithFields("X")); dst != (regDst{X: 3}) {
		t.Errorf("WithFields must bypass the copier: got %+v", dst)
	}
}

type regTagSrc struct{ A int }
type regTagDst struct{ A int }

func TestRegisterTaggedCopier_SkippedWhenTagDiffers(t *testing.T) {
	calls := 0
	RegisterTaggedCopier(func(dst *regTagDst, src *regTagSrc) error {
		calls++
		dst.A = -1
		return nil
	}, "gentag")

	var d regTagDst
	if err := Copy(&d, &regTagSrc{A: 7}); err != nil {
		t.Fatal(err)
	}
	if calls != 0 || d.A != 7 {
		t.Errorf("default tag: calls=%d dst=%+v, want reflection (0 calls, A=7)", calls, d)
	}

	if err := Copy(&d, &regTagSrc{A: 7}, WithTagName("gentag")); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || d.A != -1 {
		t.Errorf("matching WithTagName: calls=%d dst=%+v, want registered copier", calls, d)
	}

	SetDefaultTagName("gentag")
	defer SetDefaultTagName("fastcopier")
	if err := Copy(&d, &regTagSrc{A: 7}); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Errorf("matching default tag: calls=%d, want 2", calls)
	}
}

func TestRegisterCopier_UntaggedIgnoresTag(t *testing.T) {
	type s struct{ A int }
	type d struct{ A int }
	calls := 0
	RegisterCopier(func(dst *d, src *s) error { calls++; return nil })
	if err := Copy(&d{}, &s{}, WithTagName("whatever")); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Errorf("hand-written copier skipped under custom tag: calls=%d", calls)
	}
}

// BenchmarkRegisteredCopier measures the overhead of the registered-function path.
func BenchmarkRegisteredCopier(b *testing.B) {
	type bSrc struct{ A, B, C int }
	type bDst struct{ A, B, C int }
	RegisterCopier(func(dst *bDst, src *bSrc) error {
		dst.A = src.A
		dst.B = src.B
		dst.C = src.C
		return nil
	})
	defer customRegistry.Delete(customKey{
		dstType: reflectTypeOf[bDst](),
		srcType: reflectTypeOf[bSrc](),
	})

	src := bSrc{A: 1, B: 2, C: 3}
	var dst bDst
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = Copy(&dst, &src)
	}
}

// reflectTypeOf is a small helper to get reflect.Type without an instance.
func reflectTypeOf[T any]() reflect.Type {
	var zero T
	return reflect.TypeOf(zero)
}
