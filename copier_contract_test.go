package fastcopier

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unsafe"
)

// Public-contract tests: invalid input, option semantics and plan paths that
// no sweep or fixture elsewhere pins.

var errAny = errors.New("any error")

func TestCopy_ErrorContract(t *testing.T) {
	type PtrSrc struct{ V *int }
	type ValDst struct{ V int }
	type PtrDst struct{ V *ValDst }
	type PtrList struct{ L []*PtrList }
	type ValList struct{ L []ValList }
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
	listCycle := &PtrList{L: make([]*PtrList, 1)}
	listCycle.L[0] = listCycle
	one := 1
	unhashable := [0]struct{ F []int }{} // reflect.Value.Comparable says true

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
			return Copy(&PtrDst{}, &struct{ V ValDst }{}, WithCopyBetweenPtrAndValue(false))
		}, ErrTypeNonCopyable},
		{"scalar to ptr, ptr/value copy off", func() error { return Copy(new(*int), 1, WithCopyBetweenPtrAndValue(false)) }, ErrTypeNonCopyable},
		{"scalar to ptr to itself", func() error { type P *P; return Copy(new(P), 1) }, ErrTypeNonCopyable},
		{"chan to other chan", func() error { type A chan int; type B chan int; return Copy(new(B), make(A)) }, ErrTypeNonCopyable},
		{"struct to ptr to itself", func() error { type P *P; return Copy(&struct{ V P }{}, &struct{ V ValDst }{}) }, ErrTypeNonCopyable},
		{"ptr to itself to struct, shared dst slices", func() error {
			type P *P
			x, p := []int{1}, P(nil)
			p = &p
			return Copy(&struct {
				A, B []int
				V    ValDst
			}{A: x, B: x}, &struct{ V P }{p})
		}, ErrCircularReference},
		{"map to ptr cycle", func() error { type P **P; return Copy(new(P), map[string]int{}) }, ErrTypeNonCopyable},
		{"unhashable key behind ptr", func() error { return Copy(&map[IfaceSrc]int{}, map[*IfaceSrc]int{{V: []int{1}}: 1}) }, ErrTypeNonCopyable},
		{"empty array of an unhashable type in a key", func() error { return Copy(&map[IfaceSrc]int{}, map[*IfaceSrc]int{{V: unhashable}: 1}) }, ErrTypeNonCopyable},
		{"the same below an array, skipped", func() error {
			return Copy(&map[[1]IfaceSrc]int{}, map[*[1]IfaceSrc]int{{{V: [1]any{unhashable}}}: 1}, WithIgnoreNonCopyableTypes(true))
		}, nil},
		{"unhashable key from a copier", func() error {
			type key struct{ V any }
			RegisterCopier(func(dst, _ *key) error { dst.V = []int{1}; return nil })
			return Copy(&map[key]int{}, map[key]int{{}: 1})
		}, ErrTypeNonCopyable},
		{"required dst missing", func() error { return Copy(&ReqDst{}, &struct{ Name string }{"x"}) }, ErrFieldRequireCopying},
		{"required dst skipped as non-copyable", func() error {
			return Copy(&ReqChanDst{}, &FnSrc{}, WithIgnoreNonCopyableTypes(true))
		}, ErrFieldRequireCopying},
		{"required src skipped as non-copyable", func() error {
			return Copy(&ChanDst{}, &ReqSrc{}, WithIgnoreNonCopyableTypes(true))
		}, ErrFieldRequireCopying},
		{"required src without a dst field", func() error { return Copy(&struct{}{}, &ReqSrc{}) }, ErrFieldRequireCopying},
		{"Merge honours options", func() error { return Merge(&ChanDst{}, &FnSrc{func() {}}, WithIgnoreNonCopyableTypes(true)) }, nil},
		{"MustPrepare checks only the WithFields fields", func() error {
			MustPrepare(&struct {
				X chan int
				Y int
			}{}, &struct {
				X func()
				Y int
			}{}, WithFields("Y"))
			return nil
		}, nil},
		{"cycle through interface", func() error {
			return Copy(&struct{ V any }{}, &struct{ V any }{cycle})
		}, ErrCircularReference},
		{"cycle from pointers to values", func() error { return Copy(&ValList{}, listCycle) }, ErrCircularReference},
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

func TestCopy_MismatchedFieldTypes(t *testing.T) {
	type IntCode struct{ Code int }
	type StrCode struct{ Code string }
	type Ints struct{ Vals []int }
	type Int64s struct{ Vals []int64 }
	type Raw struct{ P unsafe.Pointer }

	s := StrCode{Code: "old"}
	if err := Copy(&s, &IntCode{Code: 65}); !errors.Is(err, ErrTypeNonCopyable) || s.Code != "old" {
		t.Errorf("int to string must be non-copyable: %+v, %v", s, err)
	}
	v := Int64s{Vals: []int64{9, 9, 9}}
	if err := Copy(&v, &Ints{Vals: []int{1, 2}}); err != nil || !reflect.DeepEqual(v.Vals, []int64{1, 2}) {
		t.Errorf("slice elements: %+v, %v", v, err)
	}
	x := 1
	if err := Copy(&Raw{}, &Raw{unsafe.Pointer(&x)}); !errors.Is(err, ErrTypeNonCopyable) {
		t.Errorf("unsafe.Pointer field: got %v, want ErrTypeNonCopyable", err)
	}
	if err := Copy(&Raw{}, &Raw{unsafe.Pointer(&x)}, WithIgnoreNonCopyableTypes(true)); err != nil {
		t.Errorf("unsafe.Pointer field ignored: %v", err)
	}
}

func TestCopyError_Message(t *testing.T) {
	type Src struct{ V chan int }
	type Dst struct {
		W func() `fastcopier:"V"`
	}
	type Req struct {
		V int `fastcopier:",required"`
	}
	ring, loop := selfRing(2), map[string]any{}
	loop["self"] = loop
	for _, tt := range []struct {
		err  error
		want string
		is   error
	}{
		{Copy(new(int), "x"), "type is not copyable: string -> int", ErrTypeNonCopyable},
		{Copy(&Dst{}, &Src{}), `type is not copyable: fastcopier.Src -> fastcopier.Dst (field "V": chan int -> func())`, ErrTypeNonCopyable},
		{Copy(&struct{ In Dst }{}, &struct{ In Src }{}),
			`type is not copyable: struct { In fastcopier.Src } -> struct { In fastcopier.Dst } (field "In.V": chan int -> func())`, ErrTypeNonCopyable},
		{Copy(&struct{ V []*string }{}, &struct{ V []any }{[]any{1}}),
			`type is not copyable: struct { V []interface {} } -> struct { V []*string } (field "V": int -> string)`, ErrTypeNonCopyable},
		{Copy(&Dst{}, &Src{}, WithFields("Z", "V", "Nmae")),
			`invalid value: WithFields: fastcopier.Src and fastcopier.Dst have no field "Nmae", "Z"`, ErrValueInvalid},
		{Copy(&Req{}, &Req{}, WithFields("v")), `invalid value: WithFields: fastcopier.Req has no field "v"`, ErrValueInvalid},
		{&CopyError{Err: ErrTypeNonCopyable, SrcType: "A", DstType: "B", DstField: "F"}, `type is not copyable: A -> B (field "F")`, ErrTypeNonCopyable},
		{Copy(&Req{}, &struct{}{}), "field requires copying: struct field 'fastcopier.Req[V]' requires copying", ErrFieldRequireCopying},
		{Copy(&SelfNode{}, ring), "circular reference detected: pointer cycle", ErrCircularReference},
		{Copy(&map[string]any{}, loop), "circular reference detected: map or slice cycle", ErrCircularReference},
	} {
		if tt.err == nil || tt.err.Error() != tt.want || !errors.Is(tt.err, tt.is) {
			t.Errorf("got %v, want %s", tt.err, tt.want)
		}
	}
	err := Copy(&Dst{}, &Src{})
	if ce, ok := errors.AsType[*CopyError](err); !ok || ce.SrcType != "fastcopier.Src" || ce.DstType != "fastcopier.Dst" ||
		ce.SrcField != "V" || ce.DstField != "W" || ce.SrcFieldType != "chan int" || ce.DstFieldType != "func()" ||
		ce.Err != ErrTypeNonCopyable { //nolint:errorlint // the sentinel itself
		t.Errorf("got %+v, want a CopyError with both types and fields", ce)
	}
	if ce, ok := errors.AsType[*CopyError](Copy(new(int), "x")); !ok || ce.SrcFieldType != "string" || ce.DstFieldType != "int" {
		t.Errorf("got %+v, want the field types of a CopyError without a path", ce)
	}
	if dst, err := Map[Dst]([]Src{{}}); dst != nil || !errors.Is(err, ErrTypeNonCopyable) {
		t.Errorf("Map: got %v, %v", dst, err)
	}
}

type pathLeaf struct{ Note struct{ Str string } }
type pathLeafV struct{ Note *string }

func TestCopyError_Path(t *testing.T) {
	type mid struct{ Leaf pathLeaf }
	type midV struct{ Leaf *pathLeafV }
	type top struct{ Items []mid }
	type topV struct{ Items []*midV }
	type anyElem struct{ V any }
	type strElem struct{ V *string }
	type boxed struct{ Items []anyElem }
	type boxedV struct{ Items []strElem }
	type ch struct{ C chan int }
	type ren struct {
		A pathLeaf `fastcopier:"x"`
	}
	type renV struct {
		B struct {
			Memo *string `fastcopier:"Note"`
		} `fastcopier:"x"`
	}
	type ring struct {
		Next *ring
		V    any
	}
	type ringV struct {
		Next *ringV
		V    *string
	}
	type req struct {
		X string `fastcopier:",required"`
	}
	type memo struct{ Memo *string }
	tags := WithFieldTags(TagsFor[memo, pathLeaf](map[string]string{"Memo": "Note"}))
	nested := top{[]mid{{}}}
	for name, tt := range map[string]struct {
		dst, src           any
		opts               []Option
		srcField, dstField string
	}{
		"nested":            {&struct{ In pathLeafV }{}, &struct{ In pathLeaf }{}, nil, "In.Note", "In.Note"},
		"slice, pointer":    {&topV{}, &nested, nil, "Items.Leaf.Note", "Items.Leaf.Note"},
		"map value":         {&struct{ M map[string]pathLeafV }{}, &struct{ M map[string]pathLeaf }{}, nil, "M.Note", "M.Note"},
		"embedded":          {&struct{ In struct{ pathLeafV } }{}, &struct{ In struct{ pathLeaf } }{}, nil, "In.Note", "In.Note"},
		"renamed":           {&renV{}, &ren{}, nil, "A.Note", "B.Memo"},
		"field tags":        {&struct{ In memo }{}, &struct{ In pathLeaf }{}, []Option{tags}, "In.Note", "In.Memo"},
		"interface src":     {&boxedV{}, &boxed{[]anyElem{{1.5}}}, nil, "Items.V", "Items.V"},
		"interface dst":     {&struct{ In struct{ V error } }{}, &struct{ In anyElem }{anyElem{1}}, nil, "In.V", "In.V"},
		"recursive":         {&ringV{}, &ring{Next: &ring{Next: &ring{V: 1.5}}}, nil, "Next.Next.V", "Next.Next.V"},
		"struct to map":     {&struct{ In map[string]string }{}, &struct{ In ch }{}, nil, "In.C", "In.C"},
		"struct to map run": {&struct{ In map[string]*string }{}, &struct{ In anyElem }{anyElem{1.5}}, nil, "In.V", "In.V"},
		"int map key":       {&struct{ In map[int]string }{}, &struct{ In ch }{}, nil, "In", "In"},
		"required below":    {&struct{ In req }{}, &struct{ In struct{} }{}, nil, "In", "In"},
		"any map key":       {&struct{ In map[any]int }{}, &struct{ In anyElem }{anyElem{[]int{1}}}, nil, "In.V", "In.V"},
		"map to struct":     {&struct{ In req }{}, &struct{ In map[string]chan int }{map[string]chan int{"X": nil}}, nil, "In.X", "In.X"},
		"map to struct run": {&struct{ In req }{}, &struct{ In map[string]any }{map[string]any{"X": 1.5}}, nil, "In.X", "In.X"},
	} {
		t.Run(name, func(t *testing.T) {
			for range 2 {
				err := Copy(tt.dst, tt.src, tt.opts...)
				ce, ok := errors.AsType[*CopyError](err)
				if !ok || ce.SrcField != tt.srcField || ce.DstField != tt.dstField {
					t.Fatalf("got %v (%+v), want fields %s, %s", err, ce, tt.srcField, tt.dstField)
				}
				wantSrc, wantDst := reflect.TypeOf(tt.src).Elem().String(), reflect.TypeOf(tt.dst).Elem().String()
				if ce.SrcFieldType == "" || ce.DstFieldType == "" {
					t.Fatalf("got no field types in %+v", ce)
				}
				if ce.SrcType != wantSrc || ce.DstType != wantDst {
					t.Fatalf("got types %s -> %s, want %s -> %s", ce.SrcType, ce.DstType, wantSrc, wantDst)
				}
				if end := fmt.Sprintf(": %s -> %s)", ce.SrcFieldType, ce.DstFieldType); !strings.HasSuffix(err.Error(), end) {
					t.Fatalf("got %v, want field types %s", err, end)
				}
			}
		})
	}
}

type pathTop struct{ Items []struct{ Leaf pathLeaf } }

func TestCopyError_PathFromPlanBuild(t *testing.T) {
	type dst struct{ Items []struct{ Leaf pathLeafV } }
	_, err := Inspect(&dst{}, &pathTop{})
	want := `type is not copyable: fastcopier.pathTop -> fastcopier.dst (field "Items.Leaf.Note": struct { Str string } -> string)`
	if err == nil || err.Error() != want {
		t.Errorf("Inspect: got %v, want %s", err, want)
	}
	defer func() {
		if r := recover(); r != "fastcopier.MustPrepare: "+want {
			t.Errorf("MustPrepare: got %v", r)
		}
	}()
	MustPrepare(&dst{}, &pathTop{})
}

func TestCopyError_FromCopierIsUnchanged(t *testing.T) {
	type src struct{ N int }
	type dst struct{ N int }
	var own error
	RegisterCopier(func(*dst, *src) error {
		own = Copy(&pathLeafV{}, &pathLeaf{})
		return own
	})
	for name, err := range map[string]error{
		"field":     Copy(&struct{ In dst }{}, &struct{ In src }{}),
		"interface": Copy(&struct{ In []dst }{}, &struct{ In any }{[]src{{}}}),
	} {
		if ce, ok := err.(*CopyError); !ok || ce.SrcField != "Note" {
			t.Errorf("%s: got %v, want the copier's own error", name, err)
		}
	}
}

type ptrErr struct{ X int }

func (*ptrErr) Error() string { return "ptrErr" }

func TestCopy_InterfaceDstFit(t *testing.T) {
	type one[T any] struct{ V T }
	keep := errors.New("keep")
	for name, tt := range map[string]struct {
		dst, src any
		fits     bool
	}{
		"struct":             {&one[error]{keep}, &one[ptrErr]{}, false},
		"root":               {new(keep), &ptrErr{1}, false},
		"pointer":            {&one[error]{keep}, &one[*ptrErr]{&ptrErr{1}}, true},
		"pointer, no method": {&one[error]{keep}, &one[*int]{}, false},
		"map":                {&one[error]{keep}, &one[map[string]int]{}, false},
		"func":               {&one[error]{keep}, &one[func()]{}, false},
		"dynamic":            {&one[error]{keep}, &one[any]{[]int{1}}, false},
		"dynamic pointer":    {&one[error]{keep}, &one[any]{&ptrErr{1}}, true},
		"slice elements":     {&[]error{}, &[]ptrErr{{1}}, false},
		"map values":         {&map[string]error{}, &map[string]any{"V": 1}, false},
		"struct to map":      {&map[string]error{}, &one[ptrErr]{}, false},
	} {
		t.Run(name, func(t *testing.T) {
			if err := Copy(tt.dst, tt.src); tt.fits != (err == nil) || !tt.fits && !errors.Is(err, ErrTypeNonCopyable) {
				t.Fatalf("fits %v, got %v", tt.fits, err)
			}
			err := Copy(tt.dst, tt.src, WithIgnoreNonCopyableTypes(true))
			if d, ok := tt.dst.(*one[error]); err != nil || ok && !tt.fits && d.V != keep {
				t.Fatalf("ignored: got %v, %v", tt.dst, err)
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
		{"custom tag name", []Option{WithTagName(" mytag ")}, Dst{Name: "old", Alias: "n", Age: 3, City: "c"}},
		{"empty tag name falls back", []Option{WithTagName("")}, all},
		{"fields subset", []Option{WithFields("Age")}, Dst{Name: "old", Age: 3, City: "old"}},
		{"fields none copies all", []Option{WithFields()}, all},
		{"private plans", []Option{WithTagName(DefaultTagName)}, all},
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
	n, ch := 7, make(chan int)
	type ptr struct{ P *chan int }
	toPtr, toVal := struct{ P *int }{&n}, struct{ P int }{7}
	for _, src := range []ptr{{&ch}, {}} {
		mustCopy(t, &toPtr, src, WithIgnoreNonCopyableTypes(true))
		mustCopy(t, &toVal, src, WithIgnoreNonCopyableTypes(true))
		if toPtr.P != &n || toVal.P != 7 {
			t.Errorf("a dropped pointer changed dst: %v, %v", toPtr, toVal)
		}
	}
	inAny := struct{ P *any }{ptrTo[any](ch)}
	for _, opt := range []Option{WithPreserveSharing(false), WithPreserveSharing(true), WithSkipZeroFields(true)} {
		mustCopy(t, &toPtr, inAny, WithIgnoreNonCopyableTypes(true), opt)
		mustCopy(t, &toPtr, map[string]any{"P": inAny.P}, WithIgnoreNonCopyableTypes(true), opt)
		if toPtr.P != &n || n != 7 {
			t.Errorf("a pointer to a dropped value changed dst: %v, %d", toPtr, n)
		}
	}
	if ip, err := Inspect(&toPtr, ptr{}, WithIgnoreNonCopyableTypes(true)); err != nil || ip.Fields[0].Action != "skip" {
		t.Errorf("Inspect: %v, %v", ip, err)
	}
	if err := Copy(&dst, &Src{}); !errors.Is(err, ErrTypeNonCopyable) {
		t.Fatalf("option leaked into the next default call: %v", err)
	}
}

func TestCopy_ScalarToPointer(t *testing.T) {
	type MyStr string
	one, zero, i64, yes, str, old, kept := 1, 0, int64(1), true, MyStr("s"), 5, 5
	pOne := &one
	for _, tt := range []struct{ dst, src, want any }{
		{new(*int), 1, &one}, {new(*int), 0, &zero}, {new(**int), 1, &pOne}, {new(*int64), 1, &i64}, {new(*MyStr), "s", &str}, {new(*bool), true, &yes},
		{&struct{ V *int }{&old}, struct{ V int }{1}, struct{ V *int }{&one}}, {new([]*int), []int{1, 0}, []*int{&one, &zero}},
		{&struct{ V *int64 }{}, map[string]int{"V": 1}, struct{ V *int64 }{&i64}}, {&struct{ V *MyStr }{}, map[string]any{"V": "s"}, struct{ V *MyStr }{&str}},
		{&struct{ V *s2mInner }{&s2mInner{1}}, struct{ V int }{2}, struct{ V *s2mInner }{&s2mInner{1}}}, // ignored, not replaced
	} {
		mustCopy(t, tt.dst, tt.src, WithIgnoreNonCopyableTypes(true))
		if got := reflect.ValueOf(tt.dst).Elem().Interface(); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%T to %T: got %+v, want %+v", tt.src, tt.want, got, tt.want)
		}
	}
	d := struct{ A, B *int }{&kept, &kept}
	if err := Merge(&d, struct{ A, B int }{7, 0}); err != nil || d.A != &kept || d.B != &kept || kept != 7 || old != 5 {
		t.Errorf("Merge must write 7 through A and skip the zero B: %v, kept = %d, old = %d", err, kept, old)
	}
}

type (
	s2mKey   string
	S2mEmbed struct{ Deep int }
	s2mInner struct{ N int }
)

func TestCopy_StructMapConversionTable(t *testing.T) {
	type Dst struct {
		I64    int64
		S      string
		In     s2mInner
		NZ     *s2mInner `fastcopier:",nilonzero"`
		Req    string    `fastcopier:",required"`
		Unused chan int
		*S2mEmbed
	}
	type Src struct {
		A    int
		B    string
		In   s2mInner
		Ch   chan int
		Nest *S2mEmbed
		*S2mEmbed
	}
	type ReqChan struct {
		Ch chan int `fastcopier:",required"`
	}

	tests := []struct {
		name  string
		run   func() (any, error)
		want  any
		wantE error
	}{
		{"map->struct scalar, convert, nested, unknown key", func() (any, error) {
			d := Dst{}
			err := Copy(&d, map[string]any{"I64": 7, "S": "s", "In": s2mInner{3}, "Nope": 1, "Req": "r"})
			return [3]any{d.I64, d.S, d.In}, err
		}, [3]any{int64(7), "s", s2mInner{3}}, nil},
		{"map->struct nested from map value", func() (any, error) {
			d := Dst{}
			err := Copy(&d, map[string]any{"In": map[string]any{"N": 4}, "Req": "r"})
			return d.In, err
		}, s2mInner{4}, nil},
		{"map->struct incompatible optional is skipped", func() (any, error) {
			d := Dst{S: "keep"}
			err := Copy(&d, map[string]any{"S": make(chan int), "Req": "r"})
			return d.S, err
		}, "keep", nil},
		{"map->struct incompatible required errors", func() (any, error) {
			return nil, Copy(&Dst{}, map[string]any{"Req": make(chan int)})
		}, nil, ErrTypeNonCopyable},
		{"map->struct required, non-copyable, ignored still errors", func() (any, error) {
			return nil, Copy(&ReqChan{}, map[string]int{"Ch": 5}, WithIgnoreNonCopyableTypes(true))
		}, nil, ErrFieldRequireCopying},
		{"map->struct non-string key ignored when allowed", func() (any, error) {
			d := Dst{S: "keep"}
			err := Copy(&d, map[int]string{1: "x"}, WithIgnoreNonCopyableTypes(true))
			return d.S, err
		}, "keep", nil},
		{"map->struct nil map lacks the required field", func() (any, error) {
			return nil, Copy(&Dst{}, map[string]any(nil))
		}, nil, ErrFieldRequireCopying},
		{"map->struct promoted embedded field allocates", func() (any, error) {
			d := Dst{}
			err := Copy(&d, map[string]any{"Deep": 9, "Req": "r"})
			return d.S2mEmbed != nil && d.Deep == 9, err
		}, true, nil},
		{"map->struct Merge skips zero values", func() (any, error) {
			d := Dst{S: "keep"}
			err := Merge(&d, map[string]string{"S": "", "Req": "r"})
			return d.S, err
		}, "keep", nil},
		{"map->struct nilonzero", func() (any, error) {
			d := Dst{NZ: &s2mInner{1}}
			err := Copy(&d, map[string]any{"NZ": s2mInner{}, "Req": "r"})
			return d.NZ == nil, err
		}, true, nil},

		{"struct->map named key type and conversion", func() (any, error) {
			m := map[s2mKey]any{}
			err := Copy(&m, &Src{A: 2, B: "b"})
			return [2]any{m["A"], m["B"]}, err
		}, [2]any{2, "b"}, nil},
		{"struct->map convertible value type", func() (any, error) {
			m := map[string]float64{}
			err := Copy(&m, &struct{ A int }{3})
			return m["A"], err
		}, 3.0, nil},
		{"struct->map nested struct value is deep copied", func() (any, error) {
			m := map[string]any{}
			err := Copy(&m, &Src{In: s2mInner{8}})
			return m["In"], err
		}, s2mInner{8}, nil},
		{"struct->map nil embedded pointer is skipped", func() (any, error) {
			m := map[string]any{}
			err := Copy(&m, &Src{})
			_, has := m["Deep"]
			return has, err
		}, false, nil},
		{"struct->map Merge keeps existing entries and skips zero", func() (any, error) {
			m := map[string]any{"B": "keep", "X": 1}
			err := Merge(&m, &Src{A: 5})
			return [3]any{m["A"], m["B"], m["X"]}, err
		}, [3]any{5, "keep", 1}, nil},
		{"struct->map incompatible field errors", func() (any, error) {
			return nil, Copy(&map[string]string{}, &struct{ Ch chan int }{})
		}, nil, ErrTypeNonCopyable},
		{"struct->map required non-copyable, ignored still errors", func() (any, error) {
			return nil, Copy(&map[string]string{}, &ReqChan{}, WithIgnoreNonCopyableTypes(true))
		}, nil, ErrFieldRequireCopying},
		{"struct->map non-string key ignored when allowed", func() (any, error) {
			m := map[int]any{}
			err := Copy(&m, &Src{A: 1}, WithIgnoreNonCopyableTypes(true))
			return len(m), err
		}, 0, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ClearCache()
			got, err := tt.run()
			if tt.wantE != nil {
				if !errors.Is(err, tt.wantE) {
					t.Fatalf("got err %v, want %v", err, tt.wantE)
				}
				return
			}
			if err != nil || !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %#v, %v; want %#v", got, err, tt.want)
			}
		})
	}
}
