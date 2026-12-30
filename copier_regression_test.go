package fastcopier

import (
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"testing"
	"time"
)

type regCycHolder struct{ M map[string]any }

func copyOf[T any](src T, opts ...Option) (T, error) {
	var dst T
	err := Copy(&dst, &src, opts...)
	return dst, err
}

var regSkip = WithCircularReferencePolicy(CircularRefSkip)

// deepMap puts end below more maps than a copyCtx tracks without its spill map.
func deepMap(end map[string]any) map[string]any {
	for range maxPathDepth + 4 {
		end = map[string]any{"m": end}
	}
	return end
}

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
		{"map below the tracked depth", func(t *testing.T, opts ...Option) error {
			m := map[string]any{}
			m["self"] = m
			d, err := copyOf(deepMap(m), opts...)
			if err == nil && !reflect.DeepEqual(d, deepMap(map[string]any{"self": map[string]any(nil)})) {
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
	if dst, err = copyOf(deepMap(src)); err != nil || !reflect.DeepEqual(dst, deepMap(want)) {
		t.Fatalf("below the tracked depth: %v, %v", dst, err)
	}
	prefix := []any{1, nil}
	prefix[1] = prefix[:1]
	if d, err := Clone(prefix); err != nil || !reflect.DeepEqual(d, prefix) {
		t.Fatalf("a slice holding its own prefix: %v, %v", d, err)
	}
	type raw struct {
		Raw [1]any
		S   []any
	}
	a := []raw{{Raw: [1]any{7}}}
	a[0].S = a[0].Raw[:] // same address and length as a
	if d, err := Clone(a); err != nil || !reflect.DeepEqual(d, a) {
		t.Fatalf("a slice holding a slice of its first element's array: %v, %v", d, err)
	}
}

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
		{"array of arrays", func() (any, error) { return copyOf([][1][2]regFlatTagged{{{a(1, 2), a(3, 4)}}}) },
			[][1][2]regFlatTagged{{{a(1, 0), a(3, 0)}}}},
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

type regSelfLeaf struct{ N int }

type regSelfMapHolder struct {
	M map[string]int
	S []int // makes the struct non-flat so it is copied field by field
}

type regSelfPtrHolder struct {
	P *regSelfLeaf
	S []int
}

func TestSelfCopyKeepsData(t *testing.T) {
	type ifaceHolder struct {
		P *regSelfLeaf
		I any
		S []int
	}
	keep := WithPreserveSharing(true)
	cases := []struct {
		name string
		run  func() (any, error)
		want string
	}{
		{"root slice", func() (any, error) { s := []int{1, 2, 3}; return s, Copy(&s, &s) }, "[1 2 3]"},
		{"tagged struct", func() (any, error) {
			x := reuseTagged{Tags: []string{"a", "b"}, N: 1}
			return x, Copy(&x, &x)
		}, "{[a b] 1}"},
		{"struct with slices", func() (any, error) { x := newReuseOuter(); return x, Copy(&x, &x) }, fmt.Sprint(newReuseOuter())},
		{"slice of structs", func() (any, error) {
			s := []reusePair{{A: []int{1}, B: []int{2}}}
			return s, Copy(&s, &s)
		}, "[{[1] [2]}]"},
		{"nested map, pointer and slices", func() (any, error) {
			x := fwNewPlain()
			err := Copy(&x, &x)
			return reflect.DeepEqual(x, fwNewPlain()), err
		}, "true"},
		{"merge", func() (any, error) { x := reusePair{A: []int{1}, B: []int{2}}; return x, Merge(&x, &x) }, "{[1] [2]}"},
		{"struct map", func() (any, error) {
			x := regSelfMapHolder{M: map[string]int{"a": 1}}
			return x, Copy(&x, &x)
		}, "{map[a:1] []}"},
		{"root map", func() (any, error) { m := map[string]int{"a": 1, "b": 2}; return m, Copy(&m, &m) }, "map[a:1 b:2]"},
		{"preserve struct pointee", func() (any, error) {
			x := regSelfPtrHolder{P: &regSelfLeaf{N: 5}}
			err := Copy(&x, &x, keep)
			return *x.P, err
		}, "{5}"},
		{"preserve root pointee", func() (any, error) { p := &regSelfLeaf{N: 7}; err := Copy(&p, &p, keep); return *p, err }, "{7}"},
		{"preserve interface sharing", func() (any, error) {
			leaf := &regSelfLeaf{N: 3}
			x := ifaceHolder{P: leaf, I: leaf}
			err := Copy(&x, &x, keep)
			return x.I == any(x.P) && x.P.N == 3, err
		}, "true"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.run()
			if err != nil {
				t.Fatal(err)
			}
			if fmt.Sprint(got) != tc.want {
				t.Fatalf("got %v, want %s", got, tc.want)
			}
		})
	}
}

type (
	regID    int
	regName  string
	regStr   struct{ S string }
	regAB    struct{ A, B int }
	regABDTO struct{ A, B int }
	regABReg struct{ A, B int } // has a registered copier, which Merge must bypass
	regNest  struct{ X regAB }
	regMixed struct {
		A, B int
		h    int
	}
	regOpaque struct{ a, b int }
)

// regCase runs a copy and returns what it produced; want is compared with reflect.DeepEqual unless wantE is set.
type regCase struct {
	name  string
	run   func() (any, error)
	want  any
	wantE error
}

func runRegCases(t *testing.T, cases []regCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ClearCache()
			got, err := tc.run()
			if tc.wantE != nil {
				if !errors.Is(err, tc.wantE) {
					t.Fatalf("got %#v, %v; want errors.Is %v", got, err, tc.wantE)
				}
				return
			}
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %#v, %v; want %#v", got, err, tc.want)
			}
		})
	}
}

// copyOnto copies src into a dst that starts as dst and returns the result.
func copyOnto[D, S any](dst D, src S, opts ...Option) (any, error) {
	err := Copy(&dst, &src, opts...)
	return dst, err
}

func mergeInto[D, S any](dst D, src S, opts ...Option) (any, error) {
	err := Merge(&dst, &src, opts...)
	return dst, err
}

// Integer to string would follow reflect.Convert and yield a rune ("\x1e" for 30), so it is not copyable.
func TestRegressionIntegerToStringIsNotCopyable(t *testing.T) {
	ignore := WithIgnoreNonCopyableTypes(true)
	n := 65
	runRegCases(t, []regCase{
		{name: "field int", run: func() (any, error) { return copyOnto(regStr{"old"}, struct{ S int }{30}) }, wantE: ErrTypeNonCopyable},
		{name: "field int ignored keeps dst", run: func() (any, error) { return copyOnto(regStr{"old"}, struct{ S int }{30}, ignore) }, want: regStr{"old"}},
		{name: "named int to named string", run: func() (any, error) {
			return copyOnto(struct{ S regName }{}, struct{ S regID }{65})
		}, wantE: ErrTypeNonCopyable},
		{name: "uint8", run: func() (any, error) { return copyOnto(regStr{}, struct{ S uint8 }{65}) }, wantE: ErrTypeNonCopyable},
		{name: "int32 rune", run: func() (any, error) { return copyOnto(regStr{}, struct{ S rune }{65}) }, wantE: ErrTypeNonCopyable},
		{name: "uintptr", run: func() (any, error) { return copyOnto(regStr{}, struct{ S uintptr }{65}) }, wantE: ErrTypeNonCopyable},
		{name: "root", run: func() (any, error) { return copyOnto("", 65) }, wantE: ErrTypeNonCopyable},
		{name: "pointer to value", run: func() (any, error) { return copyOnto(regStr{}, struct{ S *int }{&n}) }, wantE: ErrTypeNonCopyable},
		{name: "value to pointer", run: func() (any, error) { return copyOnto(struct{ S *string }{}, struct{ S int }{65}) }, wantE: ErrTypeNonCopyable},
		{name: "slice elements", run: func() (any, error) { return copyOnto([]string(nil), []int{65}) }, wantE: ErrTypeNonCopyable},
		{name: "array elements", run: func() (any, error) { return copyOnto([1]string{}, [1]int{65}) }, wantE: ErrTypeNonCopyable},
		{name: "map values", run: func() (any, error) { return copyOnto(map[string]string(nil), map[string]int{"k": 65}) }, wantE: ErrTypeNonCopyable},
		{name: "map keys", run: func() (any, error) { return copyOnto(map[string]int(nil), map[int]int{65: 1}) }, wantE: ErrTypeNonCopyable},
		{name: "struct to map", run: func() (any, error) { return copyOnto(map[string]string(nil), struct{ S int }{65}) }, wantE: ErrTypeNonCopyable},
		{name: "map to struct skips the value", run: func() (any, error) { return copyOnto(regStr{"old"}, map[string]int{"S": 65}) }, want: regStr{"old"}},
		{name: "map to required field", run: func() (any, error) {
			return copyOnto(struct {
				S string `fastcopier:",required"`
			}{}, map[string]int{"S": 65})
		}, wantE: ErrTypeNonCopyable},
		// Conversions that stay.
		{name: "string to named string", run: func() (any, error) { return copyOnto(struct{ S regName }{}, regStr{"x"}) }, want: struct{ S regName }{"x"}},
		{name: "named string to string", run: func() (any, error) { return copyOnto(regStr{}, struct{ S regName }{"x"}) }, want: regStr{"x"}},
		{name: "string to bytes", run: func() (any, error) { return copyOnto(struct{ S []byte }{}, regStr{"hi"}) }, want: struct{ S []byte }{[]byte("hi")}},
		{name: "string to runes", run: func() (any, error) { return copyOnto(struct{ S []rune }{}, regStr{"hé"}) }, want: struct{ S []rune }{[]rune("hé")}},
		{name: "int to named int", run: func() (any, error) { return copyOnto(struct{ S regID }{}, struct{ S int }{7}) }, want: struct{ S regID }{7}},
		{name: "int to float", run: func() (any, error) { return copyOnto(struct{ S float64 }{}, struct{ S int }{7}) }, want: struct{ S float64 }{7}},
		{name: "int to any", run: func() (any, error) { return copyOnto(struct{ S any }{}, struct{ S int }{7}) }, want: struct{ S any }{7}},
	})
}

// Merge overwrites only non-zero src fields at every depth, whether or not the nested types are the same.
func TestRegressionMergeNestedSameType(t *testing.T) {
	RegisterCopier(func(dst, _ *regABReg) error { *dst = regABReg{99, 99}; return nil })
	t.Cleanup(ClearCache)
	runRegCases(t, []regCase{
		{name: "root", run: func() (any, error) { return mergeInto(regAB{5, 5}, regAB{A: 1}) }, want: regAB{1, 5}},
		{name: "nested", run: func() (any, error) { return mergeInto(regNest{regAB{5, 5}}, regNest{regAB{A: 1}}) }, want: regNest{regAB{1, 5}}},
		{name: "nested other type", run: func() (any, error) {
			return mergeInto(struct{ X regABDTO }{regABDTO{5, 5}}, regNest{regAB{A: 1}})
		}, want: struct{ X regABDTO }{regABDTO{1, 5}}},
		{name: "two levels", run: func() (any, error) {
			return mergeInto(struct{ Y regNest }{regNest{regAB{5, 5}}}, struct{ Y regNest }{regNest{regAB{A: 1}}})
		}, want: struct{ Y regNest }{regNest{regAB{1, 5}}}},
		{name: "WithSkipZeroFields", run: func() (any, error) {
			return copyOnto(regNest{regAB{5, 5}}, regNest{regAB{A: 1}}, WithSkipZeroFields(true))
		}, want: regNest{regAB{1, 5}}},
		{name: "pointer", run: func() (any, error) {
			d := struct{ X *regAB }{&regAB{5, 5}}
			err := Merge(&d, &struct{ X *regAB }{&regAB{A: 1}})
			return *d.X, err
		}, want: regAB{1, 5}},
		{name: "slice field", run: func() (any, error) {
			return mergeInto(struct{ X []regAB }{[]regAB{{5, 5}}}, struct{ X []regAB }{[]regAB{{A: 1}}})
		}, want: struct{ X []regAB }{[]regAB{{1, 5}}}},
		{name: "slice field other type", run: func() (any, error) {
			return mergeInto(struct{ X []regABDTO }{[]regABDTO{{5, 5}}}, struct{ X []regAB }{[]regAB{{A: 1}}})
		}, want: struct{ X []regABDTO }{[]regABDTO{{1, 5}}}},
		{name: "root slice", run: func() (any, error) { return mergeInto([]regAB{{5, 5}}, []regAB{{A: 1}}) }, want: []regAB{{1, 5}}},
		{name: "array field", run: func() (any, error) {
			return mergeInto(struct{ X [2]regAB }{[2]regAB{{5, 5}, {6, 6}}}, struct{ X [2]regAB }{[2]regAB{{A: 1}}})
		}, want: struct{ X [2]regAB }{[2]regAB{{1, 5}, {6, 6}}}},
		{name: "array field other type", run: func() (any, error) {
			return mergeInto(struct{ X [2]regABDTO }{[2]regABDTO{{5, 5}, {6, 6}}}, struct{ X [2]regAB }{[2]regAB{{A: 1}}})
		}, want: struct{ X [2]regABDTO }{[2]regABDTO{{1, 5}, {6, 6}}}},
		// Array and map elements are not fields: they are replaced whole, as today.
		{name: "array of ints", run: func() (any, error) {
			return mergeInto(struct{ X [2]int }{[2]int{5, 5}}, struct{ X [2]int }{[2]int{1, 0}})
		}, want: struct{ X [2]int }{[2]int{1, 0}}},
		{name: "map value replaced", run: func() (any, error) {
			return mergeInto(map[string]regAB{"k": {5, 5}}, map[string]regAB{"k": {A: 1}})
		}, want: map[string]regAB{"k": {1, 0}}},
		{name: "map to struct", run: func() (any, error) { return mergeInto(regNest{regAB{5, 5}}, map[string]regAB{"X": {A: 1}}) }, want: regNest{regAB{1, 5}}},
		{name: "registered copier bypassed", run: func() (any, error) {
			return mergeInto(struct{ X regABReg }{regABReg{5, 5}}, struct{ X regABReg }{regABReg{A: 1}})
		}, want: struct{ X regABReg }{regABReg{1, 5}}},
		// Unexported fields are not copied field by field, as at the root.
		{name: "root with unexported field", run: func() (any, error) { return mergeInto(regMixed{5, 5, 5}, regMixed{A: 1, h: 9}) }, want: regMixed{1, 5, 5}},
		{name: "nested with unexported field", run: func() (any, error) {
			return mergeInto(struct{ X regMixed }{regMixed{5, 5, 5}}, struct{ X regMixed }{regMixed{A: 1, h: 9}})
		}, want: struct{ X regMixed }{regMixed{1, 5, 5}}},
		// A struct with only unexported fields is one value: copied whole when non-zero, kept when zero.
		{name: "opaque non-zero", run: func() (any, error) {
			return mergeInto(struct{ X regOpaque }{regOpaque{5, 5}}, struct{ X regOpaque }{regOpaque{a: 1}})
		}, want: struct{ X regOpaque }{regOpaque{a: 1}}},
		{name: "opaque zero", run: func() (any, error) {
			return mergeInto(struct{ X regOpaque }{regOpaque{5, 5}}, struct{ X regOpaque }{})
		}, want: struct{ X regOpaque }{regOpaque{5, 5}}},
	})
}

// WithFields masks only the outermost struct, so Merge zero-checks everything below it.
func TestRegressionMergeWithFieldsNested(t *testing.T) {
	type items struct{ Items []regAB }
	runRegCases(t, []regCase{
		{name: "nested struct", run: func() (any, error) {
			return mergeInto(regNest{regAB{5, 5}}, regNest{regAB{A: 1}}, WithFields("X"))
		}, want: regNest{regAB{1, 5}}},
		{name: "slice of structs", run: func() (any, error) {
			return mergeInto(items{[]regAB{{5, 5}}}, items{[]regAB{{A: 1}}}, WithFields("Items"))
		}, want: items{[]regAB{{1, 5}}}},
		{name: "unmasked field kept", run: func() (any, error) {
			return mergeInto(struct{ X, Y regAB }{regAB{5, 5}, regAB{6, 6}}, struct{ X, Y regAB }{regAB{A: 1}, regAB{A: 2}}, WithFields("X"))
		}, want: struct{ X, Y regAB }{regAB{1, 5}, regAB{6, 6}}},
		{name: "root slice", run: func() (any, error) {
			return mergeInto([]regAB{{5, 5}}, []regAB{{A: 1, B: 2}}, WithFields("A"))
		}, want: []regAB{{1, 5}}},
	})
}

type wfIn struct {
	A    int
	Tags []string
}

type wfOut struct {
	Name string
	In   wfIn
	List []wfIn
}

type wfNode struct {
	Name string
	Kids []wfNode
}

func wfSrc() wfOut { return wfOut{"n", wfIn{1, []string{"t"}}, []wfIn{{A: 2}}} }

// The mask selects fields of the outermost struct reached through pointers, slices and arrays.
func TestRegressionWithFieldsDepth(t *testing.T) {
	RegisterCopier(func(dst, _ *regABReg) error { *dst = regABReg{99, 99}; return nil })
	t.Cleanup(ClearCache)
	name, in := WithFields("Name"), wfIn{1, []string{"t"}}
	runRegCases(t, []regCase{
		{name: "nested struct", run: func() (any, error) { return copyOnto(wfOut{}, wfSrc(), WithFields("In")) }, want: wfOut{In: in}},
		{name: "nested flat struct", run: func() (any, error) {
			return copyOnto(struct{ X, Y regAB }{}, struct{ X, Y regAB }{regAB{1, 2}, regAB{3, 4}}, WithFields("X"))
		}, want: struct{ X, Y regAB }{X: regAB{1, 2}}},
		{name: "nested other type", run: func() (any, error) {
			return copyOnto(struct{ X regABDTO }{}, regNest{regAB{1, 2}}, WithFields("X"))
		}, want: struct{ X regABDTO }{regABDTO{1, 2}}},
		{name: "slice of structs", run: func() (any, error) { return copyOnto(wfOut{}, wfSrc(), WithFields("List")) }, want: wfOut{List: []wfIn{{A: 2}}}},
		{name: "pointer root", run: func() (any, error) { return copyOnto((*wfOut)(nil), new(wfSrc()), name) }, want: &wfOut{Name: "n"}},
		{name: "Map root", run: func() (any, error) { return Map[wfOut, wfOut]([]wfOut{wfSrc(), wfSrc()}, name) }, want: []wfOut{{Name: "n"}, {Name: "n"}}},
		{name: "root slice of flat structs", run: func() (any, error) {
			return copyOnto([]regAB(nil), []regAB{{1, 2}}, WithFields("A"))
		}, want: []regAB{{A: 1}}},
		{name: "root array of arrays", run: func() (any, error) {
			return copyOnto([1][1]regAB{}, [1][1]regAB{{{1, 2}}}, WithFields("A"))
		}, want: [1][1]regAB{{{A: 1}}}},
		{name: "map root", run: func() (any, error) { return copyOnto(map[string]wfIn(nil), map[string]wfIn{"k": in}, WithFields("A")) }, wantE: ErrValueInvalid},
		{name: "map to struct", run: func() (any, error) {
			return copyOnto(wfOut{}, map[string]wfIn{"In": in}, WithFields("In"))
		}, want: wfOut{In: in}},
		{name: "struct to map", run: func() (any, error) {
			return copyOnto(map[string]any(nil), struct{ In wfIn }{in}, WithFields("In"))
		}, want: map[string]any{"In": in}},
		{name: "interface element", run: func() (any, error) { return copyOnto([]any(nil), []any{in}, WithFields("A")) }, wantE: ErrValueInvalid},
		{name: "recursive type", run: func() (any, error) {
			return copyOnto(wfNode{}, wfNode{"root", []wfNode{{Name: "kid", Kids: []wfNode{{Name: "leaf"}}}}}, WithFields("Kids"))
		}, want: wfNode{Kids: []wfNode{{Name: "kid", Kids: []wfNode{{Name: "leaf"}}}}}},
		{name: "unknown name", run: func() (any, error) { return copyOnto(wfOut{}, wfSrc(), WithFields("Name", "Nmae")) }, wantE: ErrValueInvalid},
		{name: "name only dst has", run: func() (any, error) {
			return copyOnto(struct{ A, B int }{}, struct{ A int }{1}, WithFields("B"))
		}, want: struct{ A, B int }{}},
		{name: "nested registered copier", run: func() (any, error) {
			return copyOnto(struct{ X regABReg }{}, struct{ X regABReg }{regABReg{1, 2}}, WithFields("X"))
		}, want: struct{ X regABReg }{regABReg{99, 99}}},
		{name: "masks do not share plans", run: func() (any, error) {
			a, errA := copyOf(wfSrc(), name)
			b, errB := copyOf(wfSrc(), WithFields("In"))
			return []wfOut{a, b}, errors.Join(errA, errB)
		}, want: []wfOut{{Name: "n"}, {In: in}}},
	})
}

// A mask that finds no struct type must not copy every field instead.
func TestWithFields_NoStructFails(t *testing.T) {
	var boxed any = ruleUser{"n", "s"}
	name := WithFields("Name")
	for _, src := range []any{&boxed, boxed, []any{boxed}, map[string]any{"k": boxed}, 1, ruleBase{1, 2}} {
		mustCopy(t, &[]ruleUser{}, []ruleUser(nil), name) // only types count; a masked call before must not matter
		dst := reflect.New(reflect.TypeFor[any]())
		switch src.(type) {
		case *any:
			dst = reflect.New(reflect.TypeFor[ruleUser]())
		case ruleBase: // a struct, but without the name
			dst = reflect.New(reflect.TypeFor[ruleBase]())
		}
		_, errInspect := Inspect(dst.Interface(), src, name)
		_, errMap := Map[any]([]any{src}, name)
		for i, err := range []error{Copy(dst.Interface(), src, name), Merge(dst.Interface(), src, name), errInspect, errMap} {
			if !errors.Is(err, ErrValueInvalid) || !dst.Elem().IsZero() {
				t.Errorf("%T, call %d: err = %v, dst = %v", src, i, err, dst.Elem())
			}
		}
	}
}

func TestRegressionWithFieldsPlanCache(t *testing.T) {
	ClearCache()
	if _, err := copyOf(wfSrc(), WithFields("In")); err != nil {
		t.Fatal(err)
	}
	table := plans.Load()
	for i := range table.slots {
		if e := table.slots[i].Load(); e != nil && e.key.flags != defaultFlags {
			t.Errorf("masked plan published: %+v", e.key)
		}
	}
	in := reflect.TypeFor[wfIn]()
	if table.get(keyFor(in, in, defaultFlags)) == nil {
		t.Error("nested plan not published")
	}
	ip, err := Inspect(&wfOut{}, &wfOut{}, WithFields("In"))
	if err != nil || len(ip.Fields) != 1 || ip.Fields[0].DstField != "In" {
		t.Errorf("Inspect: %v, %v", ip, err)
	}
}

// Merge keeps dst's slice elements only when dst's array is large enough to be reused.
func TestRegressionMergeSliceCapacity(t *testing.T) {
	src := []regAB{{A: 9}, {A: 8}}
	runRegCases(t, []regCase{
		{name: "cap fits", run: func() (any, error) {
			return mergeInto(append(make([]regAB, 0, 2), regAB{1, 2}), src)
		}, want: []regAB{{9, 2}, {8, 0}}},
		{name: "cap too small", run: func() (any, error) {
			return mergeInto([]regAB{{1, 2}}, src)
		}, want: []regAB{{9, 0}, {8, 0}}},
	})
}

func TestRegressionPointerKindsAreDeepCopied(t *testing.T) {
	type kinds struct {
		T *time.Time
		U *url.URL
		M *map[string]*regAB
		S *[]regAB
		A *[2]regAB
		K map[[2]*int]string
	}
	now, x := time.Unix(1700000000, 5), 7
	src := kinds{T: &now, U: &url.URL{Scheme: "https", Host: "x"}, M: &map[string]*regAB{"a": {A: 1}},
		S: &[]regAB{{A: 2}}, A: &[2]regAB{{A: 3}}, K: map[[2]*int]string{{&x, nil}: "a"}}
	dst, err := copyOf(src)
	if err != nil {
		t.Fatal(err)
	}
	if dst.T == src.T || dst.U == src.U || dst.M == src.M || dst.S == src.S || dst.A == src.A || (*dst.M)["a"] == (*src.M)["a"] {
		t.Error("dst shares a pointer with src")
	}
	if !dst.T.Equal(now) || *dst.U != *src.U || !reflect.DeepEqual(dst.M, src.M) || !reflect.DeepEqual(dst.S, src.S) || *dst.A != *src.A {
		t.Errorf("dst = %+v", dst)
	}
	for k, v := range dst.K {
		if k[0] == &x || *k[0] != x || v != "a" {
			t.Errorf("key = %v, value %q; want a copied pointer to 7", k, v)
		}
	}
	if len(dst.K) != 1 {
		t.Errorf("len(K) = %d", len(dst.K))
	}
}

// Skip-tagged fields survive in reused slice elements and stay zero in a clone, with and without sharing.
func TestRegressionSkipTagWithPreserveSharing(t *testing.T) {
	src := []regFlatTagged{{A: 1, B: 2}}
	for name, opts := range map[string][]Option{"default": nil, "sharing": {WithPreserveSharing(true)}} {
		t.Run(name, func(t *testing.T) {
			dst := []regFlatTagged{{A: 9, B: 9}}
			mustCopy(t, &dst, &src, opts...)
			c, err := Clone(src, opts...)
			if err != nil || dst[0] != (regFlatTagged{1, 9}) || c[0] != (regFlatTagged{A: 1}) {
				t.Errorf("dst = %+v, clone = %+v, err = %v", dst, c, err)
			}
		})
	}
}
