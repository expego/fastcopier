package fastcopier

import (
	"errors"
	"reflect"
	"testing"
)

// ── Cycles through maps, slices, arrays and structs ──────────────────────────

type regCycHolder struct{ M map[string]any }

func copyOf[T any](src T, opts ...Option) (T, error) {
	var dst T
	err := Copy(&dst, &src, opts...)
	return dst, err
}

var regSkip = WithCircularReferencePolicy(CircularRefSkip)

func TestRegressionCycles(t *testing.T) {
	cases := []struct {
		name string
		// run copies a freshly built cyclic value and, in skip mode, asserts the outcome.
		run func(t *testing.T, opts ...Option) error
	}{
		{"map[string]any self", func(t *testing.T, opts ...Option) error {
			m := map[string]any{"k": 1}
			m["self"] = m
			d, err := copyOf(m, opts...)
			if err == nil && (d["k"] != 1 || !reflect.DeepEqual(d["self"], map[string]any(nil))) {
				t.Errorf("skip result = %#v", d)
			}
			return err
		}},
		{"map[any]any self", func(t *testing.T, opts ...Option) error {
			m := map[any]any{"k": 1}
			m["self"] = m
			d, err := copyOf(m, opts...)
			if err == nil && (d["k"] != 1 || !reflect.DeepEqual(d["self"], map[any]any(nil))) {
				t.Errorf("skip result = %#v", d)
			}
			return err
		}},
		{"[]any self", func(t *testing.T, opts ...Option) error {
			s := make([]any, 2)
			s[0] = 7
			s[1] = s
			d, err := copyOf(s, opts...)
			if err == nil && (len(d) != 2 || d[0] != 7 || !reflect.DeepEqual(d[1], []any(nil))) {
				t.Errorf("skip result = %#v", d)
			}
			return err
		}},
		{"[]any through array", func(t *testing.T, opts ...Option) error {
			s := make([]any, 1)
			s[0] = [1]any{s}
			d, err := copyOf(s, opts...)
			if err == nil && !reflect.DeepEqual(d, []any{[1]any{[]any(nil)}}) {
				t.Errorf("skip result = %#v", d)
			}
			return err
		}},
		{"map through array", func(t *testing.T, opts ...Option) error {
			m := map[string]any{}
			m["a"] = [1]any{m}
			d, err := copyOf(m, opts...)
			if err == nil && !reflect.DeepEqual(d, map[string]any{"a": [1]any{map[string]any(nil)}}) {
				t.Errorf("skip result = %#v", d)
			}
			return err
		}},
		{"map through struct value", func(t *testing.T, opts ...Option) error {
			inner := map[string]any{}
			m := map[string]regCycHolder{"x": {M: inner}}
			inner["y"] = m
			d, err := copyOf(m, opts...)
			want := map[string]regCycHolder{"x": {M: map[string]any{"y": map[string]regCycHolder(nil)}}}
			if err == nil && !reflect.DeepEqual(d, want) {
				t.Errorf("skip result = %#v", d)
			}
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name+"/error", func(t *testing.T) {
			if err := tc.run(t); !errors.Is(err, ErrCircularReference) {
				t.Fatalf("want ErrCircularReference, got %v", err)
			}
		})
		t.Run(tc.name+"/skip", func(t *testing.T) {
			if err := tc.run(t, regSkip); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestRegressionCycleErrorSaysWhatCycled(t *testing.T) {
	m := map[string]any{}
	m["self"] = m
	_, err := copyOf(m)
	want := "circular reference detected: map or slice cycle"
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
}

func TestRegressionSharedAcyclicRefsAreNotCycles(t *testing.T) {
	shared := map[string]any{"x": 1}
	sharedSlice := []any{1, 2}
	src := map[string]any{"a": shared, "b": shared, "c": sharedSlice, "d": sharedSlice}
	dst, err := copyOf(src)
	if err != nil {
		t.Fatalf("shared acyclic refs must copy: %v", err)
	}
	want := map[string]any{"a": shared, "b": shared, "c": sharedSlice, "d": sharedSlice}
	if !reflect.DeepEqual(dst, want) {
		t.Fatalf("dst = %v", dst)
	}
}

// ── Unexported fields never panic ────────────────────────────────────────────

type regUnexpSlice struct {
	A int
	s []int
}

type regUnexpScalar struct {
	A int
	b int
}

type regUnexpNonScalar struct {
	A int
	s []int
}

type regUnexpMapDst struct {
	A int
	b int
}

func TestRegressionUnexportedFieldsDoNotPanic(t *testing.T) {
	t.Run("same-type struct with unexported slice", func(t *testing.T) {
		src := regUnexpSlice{A: 1, s: []int{1, 2}}
		var dst regUnexpSlice
		if err := Copy(&dst, &src); err != nil {
			t.Fatal(err)
		}
		if dst.A != 1 {
			t.Fatalf("A = %d", dst.A)
		}
	})
	t.Run("struct to map with unexported scalar", func(t *testing.T) {
		src := regUnexpScalar{A: 1, b: 2}
		dst := map[string]any{}
		if err := Copy(&dst, &src); err != nil {
			t.Fatal(err)
		}
		if _, ok := dst["b"]; ok || dst["A"] != 1 {
			t.Fatalf("unexpected map: %v", dst)
		}
	})
	t.Run("struct to map with unexported non-scalar", func(t *testing.T) {
		src := regUnexpNonScalar{A: 1, s: []int{1}}
		dst := map[string]any{}
		if err := Copy(&dst, &src); err != nil {
			t.Fatal(err)
		}
		if _, ok := dst["s"]; ok || dst["A"] != 1 {
			t.Fatalf("unexpected map: %v", dst)
		}
	})
	t.Run("map to struct with unexported dst field", func(t *testing.T) {
		src := map[string]any{"A": 1, "b": 2}
		var dst regUnexpMapDst
		if err := Copy(&dst, &src); err != nil {
			t.Fatal(err)
		}
		if dst.A != 1 || dst.b != 0 {
			t.Fatalf("dst = %+v", dst)
		}
	})
}

// ── Flat structs honour fastcopier:"-" in every container ────────────────────

type regFlatTagged struct {
	A int
	B int `fastcopier:"-"`
}

func TestRegressionContainersOfFlatStructHonourIgnoreTag(t *testing.T) {
	a := func(x, y int) regFlatTagged { return regFlatTagged{x, y} }
	cases := []struct {
		name string
		got  func() (any, error)
		want any
	}{
		{"slice", func() (any, error) { return copyOf([]regFlatTagged{a(1, 2), a(3, 4)}) },
			[]regFlatTagged{a(1, 0), a(3, 0)}},
		{"map value", func() (any, error) { return copyOf(map[string]regFlatTagged{"k": a(1, 2)}) },
			map[string]regFlatTagged{"k": a(1, 0)}},
		{"array field", func() (any, error) {
			return copyOf(struct{ Arr [2]regFlatTagged }{[2]regFlatTagged{a(1, 2), a(3, 4)}})
		}, struct{ Arr [2]regFlatTagged }{[2]regFlatTagged{a(1, 0), a(3, 0)}}},
		{"slice of arrays", func() (any, error) { return copyOf([][2]regFlatTagged{{a(1, 2), a(3, 4)}}) },
			[][2]regFlatTagged{{a(1, 0), a(3, 0)}}},
		{"map of arrays", func() (any, error) {
			return copyOf(map[string][1]regFlatTagged{"k": {a(1, 2)}})
		}, map[string][1]regFlatTagged{"k": {a(1, 0)}}},
		{"pointer field", func() (any, error) {
			return copyOf(struct{ P *regFlatTagged }{&regFlatTagged{1, 2}})
		}, struct{ P *regFlatTagged }{&regFlatTagged{1, 0}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.got()
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

// ── Same-type copies carry unexported references over (shared, by design) ────

type regAliasInner struct {
	n int
}

type regAlias struct {
	A int
	p *regAliasInner
	s []int
	m map[string]int
}

type regAliasNested struct {
	In regAlias
}

func TestRegressionUnexportedReferencesAreShared(t *testing.T) {
	check := func(t *testing.T, dst, src *regAlias) {
		t.Helper()
		if dst.A != src.A {
			t.Fatalf("A = %d", dst.A)
		}
		if dst.p != src.p || len(dst.s) == 0 || &dst.s[0] != &src.s[0] || dst.m == nil {
			t.Fatalf("unexported references not carried over: %+v", dst)
		}
		dst.m["probe"] = 1
		if _, ok := src.m["probe"]; !ok {
			t.Fatal("unexported map should be shared with src")
		}
	}
	mk := func() regAlias {
		return regAlias{A: 1, p: &regAliasInner{n: 1}, s: []int{1, 2}, m: map[string]int{"a": 1}}
	}
	t.Run("top level", func(t *testing.T) {
		src := mk()
		var dst regAlias
		if err := Copy(&dst, &src); err != nil {
			t.Fatal(err)
		}
		check(t, &dst, &src)
	})
	t.Run("nested field", func(t *testing.T) {
		src := regAliasNested{In: mk()}
		var dst regAliasNested
		if err := Copy(&dst, &src); err != nil {
			t.Fatal(err)
		}
		check(t, &dst.In, &src.In)
	})
	t.Run("slice element", func(t *testing.T) {
		src := []regAlias{mk()}
		var dst []regAlias
		if err := Copy(&dst, &src); err != nil {
			t.Fatal(err)
		}
		check(t, &dst[0], &src[0])
	})
}

// ── Self-copy (Copy(&x, &x)) must leave x intact ─────────────────────────────

type regSelfLeaf struct{ N int }

type regSelfMapHolder struct {
	M map[string]int
	S []int // makes the struct non-flat so it is copied field by field
}

type regSelfPtrHolder struct {
	P *regSelfLeaf
	S []int
}

func TestSelfCopyKeepsMapEntries(t *testing.T) {
	x := regSelfMapHolder{M: map[string]int{"a": 1}}
	if err := Copy(&x, &x); err != nil {
		t.Fatal(err)
	}
	if len(x.M) != 1 || x.M["a"] != 1 {
		t.Fatalf("self-copy lost map entries: %v", x.M)
	}
}

func TestSelfCopyKeepsRootMapEntries(t *testing.T) {
	m := map[string]int{"a": 1, "b": 2}
	if err := Copy(&m, &m); err != nil {
		t.Fatal(err)
	}
	if len(m) != 2 || m["a"] != 1 || m["b"] != 2 {
		t.Fatalf("self-copy lost map entries: %v", m)
	}
}

func TestSelfCopyPreserveSharingKeepsPointee(t *testing.T) {
	x := regSelfPtrHolder{P: &regSelfLeaf{N: 5}}
	if err := Copy(&x, &x, WithPreserveSharing(true)); err != nil {
		t.Fatal(err)
	}
	if x.P == nil || x.P.N != 5 {
		t.Fatalf("self-copy lost pointee: %+v", x.P)
	}
}

func TestSelfCopyPreserveSharingKeepsRootPointee(t *testing.T) {
	p := &regSelfLeaf{N: 7}
	if err := Copy(&p, &p, WithPreserveSharing(true)); err != nil {
		t.Fatal(err)
	}
	if p == nil || p.N != 7 {
		t.Fatalf("self-copy lost pointee: %+v", p)
	}
}

func TestSelfCopyPreserveSharingKeepsInterfaceSharing(t *testing.T) {
	type holder struct {
		P *regSelfLeaf
		I any
		S []int
	}
	leaf := &regSelfLeaf{N: 3}
	x := holder{P: leaf, I: leaf}
	if err := Copy(&x, &x, WithPreserveSharing(true)); err != nil {
		t.Fatal(err)
	}
	if x.I.(*regSelfLeaf) != x.P || x.P.N != 3 {
		t.Fatalf("self-copy broke sharing: P=%p I=%p", x.P, x.I)
	}
}
