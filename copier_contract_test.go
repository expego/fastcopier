package fastcopier

import (
	"errors"
	"reflect"
	"testing"
)

// Public-contract tests: invalid input, option semantics and plan paths that
// no sweep or fixture elsewhere pins.

var errAny = errors.New("any error")

func TestCopy_ErrorContract(t *testing.T) {
	type PtrSrc struct{ V *int }
	type ValDst struct{ V int }
	type PtrDst struct{ V *int }
	type ReqDst struct {
		Name  string
		Email string `fastcopier:",required"`
	}
	type ReqSrc struct {
		X func() `fastcopier:",required"`
	}
	type ChanDst struct{ X chan int }
	type ReqChanDst struct {
		X chan int `fastcopier:",required"`
	}
	type FnSrc struct{ X func() }
	type IfaceSrc struct{ V any }
	type Node struct {
		V    int
		Next *Node
	}
	cycle := &Node{V: 5}
	cycle.Next = cycle
	one := 1

	tests := []struct {
		name string
		run  func() error
		want error // nil means success, errAny means any error
	}{
		{"nil dst", func() error { return Copy(nil, &ValDst{}) }, ErrValueInvalid},
		{"nil src", func() error { return Copy(&ValDst{}, nil) }, ErrValueInvalid},
		{"nil src pointer", func() error { return Copy(&ValDst{}, (*ValDst)(nil)) }, ErrValueInvalid},
		{"nil dst pointer", func() error { return Copy((*ValDst)(nil), &ValDst{}) }, ErrValueInvalid},
		{"dst not pointer", func() error { return Copy(ValDst{}, &ValDst{}) }, ErrTypeInvalid},
		{"chan to string", func() error {
			return Copy(&struct{ Ch string }{}, &struct{ Ch chan int }{make(chan int)})
		}, ErrTypeNonCopyable},
		{"chan in interface to int", func() error {
			return Copy(&ValDst{}, &IfaceSrc{V: make(chan int)})
		}, errAny},
		{"ptr to value, ptr/value copy off", func() error {
			return Copy(&ValDst{}, &PtrSrc{&one}, WithCopyBetweenPtrAndValue(false))
		}, errAny},
		{"value to ptr, ptr/value copy off", func() error {
			return Copy(&PtrDst{}, &ValDst{7}, WithCopyBetweenPtrAndValue(false))
		}, errAny},
		{"required dst missing", func() error { return Copy(&ReqDst{}, &struct{ Name string }{"x"}) }, ErrFieldRequireCopying},
		{"required dst skipped as non-copyable", func() error {
			return Copy(&ReqChanDst{}, &FnSrc{}, WithIgnoreNonCopyableTypes(true))
		}, ErrFieldRequireCopying},
		{"required src skipped as non-copyable", func() error {
			return Copy(&ChanDst{}, &ReqSrc{}, WithIgnoreNonCopyableTypes(true))
		}, ErrFieldRequireCopying},
		{"cycle through interface", func() error {
			return Copy(&struct{ V any }{}, &struct{ V any }{cycle})
		}, ErrCircularReference},
		{"cycle via Clone", func() error { _, err := Clone(cycle); return err }, ErrCircularReference},
		{"map to struct required missing", func() error {
			return Copy(&ReqDst{}, map[string]any{"Name": "x"})
		}, ErrFieldRequireCopying},
		{"map to struct required present", func() error {
			return Copy(&ReqDst{}, map[string]any{"Email": "e"})
		}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ClearCache()
			err := tt.run()
			switch {
			case tt.want == nil && err != nil:
				t.Fatalf("unexpected error: %v", err)
			case tt.want == errAny && err == nil:
				t.Fatal("expected an error")
			case tt.want != nil && tt.want != errAny && !errors.Is(err, tt.want):
				t.Fatalf("got %v, want errors.Is %v", err, tt.want)
			}
		})
	}
}

func TestCopy_OptionSemantics(t *testing.T) {
	type Src struct {
		Name string `mytag:"Alias" fastcopier:"Other"`
		Age  int
		City string
	}
	type Dst struct {
		Name, Other, Alias string
		Age                int
		City               string
	}
	src := Src{Name: "n", Age: 3, City: "c"}
	base := Dst{Name: "old", Age: 99, City: "old"}
	all := Dst{Name: "old", Other: "n", Age: 3, City: "c"}

	tests := []struct {
		name string
		opts []Option
		want Dst
	}{
		{"default tag", nil, all},
		{"custom tag name", []Option{WithTagName("mytag")}, Dst{Name: "old", Alias: "n", Age: 3, City: "c"}},
		{"empty tag name falls back", []Option{WithTagName("")}, all},
		{"fields subset", []Option{WithFields("Age")}, Dst{Name: "old", Age: 3, City: "old"}},
		{"fields none copies all", []Option{WithFields()}, all},
		{"no global cache", []Option{WithGlobalCache(false)}, all},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ClearCache()
			dst := base
			if err := Copy(&dst, &src, tt.opts...); err != nil {
				t.Fatal(err)
			}
			if dst != tt.want {
				t.Fatalf("got %+v, want %+v", dst, tt.want)
			}
		})
	}

	// A per-call tag name must not leak into the shared plan cache.
	ClearCache()
	_ = Copy(&Dst{}, &src, WithTagName("mytag"))
	var d Dst
	if err := Copy(&d, &src); err != nil || d.Other != "n" || d.Alias != "" {
		t.Fatalf("default call polluted by WithTagName: %+v, %v", d, err)
	}
}

func TestSetDefaultTagName_Contract(t *testing.T) {
	type Src struct {
		UserName string `mytag:"Name"`
	}
	type Dst struct{ Name string }
	defer SetDefaultTagName("fastcopier")
	ClearCache()

	SetDefaultTagName("")
	var d Dst
	if err := Copy(&d, &Src{"x"}); err != nil || d.Name != "" {
		t.Fatalf("empty name must be ignored: %+v, %v", d, err)
	}
	SetDefaultTagName("mytag")
	if err := Copy(&d, &Src{"x"}); err != nil || d.Name != "x" {
		t.Fatalf("custom default tag not honoured: %+v, %v", d, err)
	}
}

func TestCopy_PointerAndZeroingSemantics(t *testing.T) {
	type Inner struct{ X int }
	type PtrSrc struct{ V *int }
	type ValDst struct{ V int }
	type NilZero struct {
		P *Inner `fastcopier:",nilonzero"`
		S []int  `fastcopier:",nilonzero"`
	}
	type Plain struct {
		P Inner
		S []int
	}

	d := ValDst{V: 99}
	if err := Copy(&d, &PtrSrc{}); err != nil || d.V != 0 {
		t.Fatalf("nil ptr -> value: %+v, %v", d, err)
	}
	v := 55
	if err := Copy(&d, &PtrSrc{&v}); err != nil || d.V != 55 {
		t.Fatalf("ptr -> value: %+v, %v", d, err)
	}

	nz := NilZero{P: &Inner{9}, S: []int{1}}
	if err := Copy(&nz, &Plain{S: []int{}}); err != nil || nz.P != nil || nz.S != nil {
		t.Fatalf("nilonzero with zero src: %+v, %v", nz, err)
	}
	nz = NilZero{}
	if err := Copy(&nz, &Plain{P: Inner{4}, S: []int{2}}); err != nil || nz.P == nil || nz.P.X != 4 || len(nz.S) != 1 {
		t.Fatalf("nilonzero with non-zero src: %+v, %v", nz, err)
	}

	id := struct{ V int }{V: 99}
	if err := Copy(&id, &struct{ V any }{}); err != nil || id.V != 0 {
		t.Fatalf("nil interface src must zero dst: %+v, %v", id, err)
	}
}

func TestCopy_CircularRefSkipPolicy(t *testing.T) {
	type Node struct {
		Value int
		Next  *Node
	}
	n := &Node{Value: 1}
	n.Next = n
	var dst Node
	if err := Copy(&dst, n, WithCircularReferencePolicy(CircularRefSkip)); err != nil {
		t.Fatal(err)
	}
	if dst.Value != 1 || dst.Next == nil || dst.Next.Next != nil {
		t.Fatalf("cycle must be cut after the first level: %+v", dst)
	}

	// *T -> T goes through a deref plan, which must honour the policy too.
	type PS struct{ P *PS }
	type VS struct{ P PS }
	ps := &PS{}
	ps.P = ps
	var vs VS
	if err := Copy(&vs, &struct{ P *PS }{ps}, WithCircularReferencePolicy(CircularRefSkip)); err != nil {
		t.Fatal(err)
	}
}

func TestCopy_SliceToArray(t *testing.T) {
	type Src struct{ Items []int }
	tests := []struct {
		name string
		src  []int
		dst  [4]int
		want [4]int
	}{
		{"longer src truncated", []int{1, 2, 3, 4, 5}, [4]int{}, [4]int{1, 2, 3, 4}},
		{"shorter src zeroes tail", []int{1, 2}, [4]int{9, 9, 9, 9}, [4]int{1, 2, 0, 0}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dst := struct{ Items [4]int }{tt.dst}
			if err := Copy(&dst, &Src{tt.src}); err != nil || dst.Items != tt.want {
				t.Fatalf("got %v, %v", dst.Items, err)
			}
		})
	}
}

func TestCopy_EmbeddedPathInit(t *testing.T) {
	type L2 struct{ X int }
	type L1 struct{ *L2 }
	type Top struct{ L1 }
	type Flat struct{ X int }

	var dst Top
	if err := Copy(&dst, &Flat{77}); err != nil || dst.L2 == nil || dst.X != 77 {
		t.Fatalf("nil embedded pointer must be allocated: %+v, %v", dst, err)
	}

	out := Flat{8}
	if err := Copy(&out, &Top{}); err != nil || out.X != 0 {
		t.Fatalf("nil embedded src should zero dst: %+v, %v", out, err)
	}
	out = Flat{8}
	if err := Merge(&out, &Top{}); err != nil || out.X != 8 {
		t.Fatalf("Merge must keep dst for nil embedded src: %+v, %v", out, err)
	}
}

func TestCopy_MapConversionAndErrors(t *testing.T) {
	type Dst struct {
		A int64
		B string
	}
	var d Dst
	if err := Copy(&d, map[string]any{"A": 1, "B": "b"}); err != nil || d.A != 1 || d.B != "b" {
		t.Fatalf("map->struct: %+v, %v", d, err)
	}
	m := map[string]any{}
	if err := Copy(&m, &Dst{A: 2, B: "x"}); err != nil || m["A"] != int64(2) || m["B"] != "x" {
		t.Fatalf("struct->map: %v, %v", m, err)
	}
	if err := Copy(&d, map[int]string{1: "x"}); !errors.Is(err, ErrTypeNonCopyable) {
		t.Fatalf("non-string key map->struct: %v", err)
	}
	if err := Copy(&map[int]any{}, &Dst{}); !errors.Is(err, ErrTypeNonCopyable) {
		t.Fatalf("non-string key struct->map: %v", err)
	}

	im := map[int32]float64{}
	if err := Copy(&im, map[int]int{1: 2}); err != nil || !reflect.DeepEqual(im, map[int32]float64{1: 2}) {
		t.Fatalf("map->map convert: %v, %v", im, err)
	}
	if err := Copy(&map[string]int{}, map[string]chan int{"a": nil}); !errors.Is(err, ErrTypeNonCopyable) {
		t.Fatalf("incompatible map values: %v", err)
	}
	if err := Copy(&map[chan int]int{}, map[string]int{"a": 1}); !errors.Is(err, ErrTypeNonCopyable) {
		t.Fatalf("incompatible map keys: %v", err)
	}
}

func TestCopy_TypedMapFastPaths(t *testing.T) {
	cases := []any{
		map[string]string{"a": "b"}, map[string]int{"a": 1}, map[string]int64{"a": 1},
		map[string]float64{"a": 1}, map[string]bool{"a": true}, map[int]string{1: "a"},
		map[string]any{"a": 1}, map[int]int{1: 1}, map[int64]int64{1: 1},
	}
	for _, c := range cases {
		dst := reflect.New(reflect.TypeOf(c))
		if err := Copy(dst.Interface(), c); err != nil || !reflect.DeepEqual(dst.Elem().Interface(), c) {
			t.Errorf("%T: got %v, %v", c, dst.Elem().Interface(), err)
		}
	}
}

func TestCopy_IgnoreNonCopyableSkipsField(t *testing.T) {
	type Src struct {
		Ch chan int
		N  int
	}
	type Dst struct {
		Ch string
		N  int
	}
	dst := Dst{Ch: "keep"}
	if err := Copy(&dst, &Src{make(chan int), 4}, WithIgnoreNonCopyableTypes(true)); err != nil || dst.Ch != "keep" || dst.N != 4 {
		t.Fatalf("got %+v, %v", dst, err)
	}
}
