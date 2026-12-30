package fastcopier

import (
	"errors"
	"reflect"
	"testing"
)

type s2mSrc struct {
	A int
	B string
	C int `fastcopier:"-"`
}

type s2mOuter struct {
	M map[string]any
	N int
}

type s2mOuterSrc struct {
	M s2mSrc
	N int
}

func TestStructToPrepopulatedMap(t *testing.T) {
	src := s2mSrc{A: 1, B: "x", C: 9}
	cases := []struct {
		name  string
		dst   func() map[string]any
		merge bool
		want  map[string]any
	}{
		{"copy replaces", func() map[string]any { return map[string]any{"stale": 1} }, false, map[string]any{"A": 1, "B": "x"}},
		{"merge keeps", func() map[string]any { return map[string]any{"stale": 1} }, true, map[string]any{"stale": 1, "A": 1, "B": "x"}},
		{"nil dst", func() map[string]any { return nil }, false, map[string]any{"A": 1, "B": "x"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			old := tc.dst()
			got := old
			var err error
			if tc.merge {
				err = Merge(&got, &src)
			} else {
				err = Copy(&got, &src)
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
			if old != nil && !tc.merge {
				old["probe"] = 1
				if _, aliased := got["probe"]; aliased {
					t.Error("dst aliases the old map")
				}
			}
		})
	}
}

func TestStructToMapNestedInStruct(t *testing.T) {
	src := s2mOuterSrc{M: s2mSrc{A: 1}, N: 2}
	dst := s2mOuter{M: map[string]any{"stale": 1}}
	if err := Copy(&dst, &src); err != nil {
		t.Fatal(err)
	}
	if _, ok := dst.M["stale"]; ok || dst.M["A"] != 1 || dst.N != 2 {
		t.Errorf("Copy: dst = %+v", dst)
	}
	dst = s2mOuter{M: map[string]any{"stale": 1}}
	if err := Merge(&dst, &src); err != nil {
		t.Fatal(err)
	}
	if dst.M["stale"] != 1 || dst.M["A"] != 1 {
		t.Errorf("Merge: dst = %+v", dst)
	}
}

type m2sDst struct {
	P *int
	M map[string]int
	S []int
}

func TestMapToStructReplacesDstFields(t *testing.T) {
	one := 1
	src := map[string]any{"P": &one, "M": map[string]int{"n": 1}, "S": []int{1}}
	cases := []struct {
		name    string
		merge   bool
		wantMap map[string]int
		wantOld int
	}{
		{"copy replaces", false, map[string]int{"n": 1}, 5},
		{"merge writes through", true, map[string]int{"n": 1, "o": 1}, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			old, oldMap := 5, map[string]int{"o": 1}
			dst := m2sDst{P: &old, M: oldMap, S: []int{9, 9}}
			var err error
			if tc.merge {
				err = Merge(&dst, &src)
			} else {
				err = Copy(&dst, &src)
			}
			if err != nil {
				t.Fatal(err)
			}
			if old != tc.wantOld || !reflect.DeepEqual(dst.M, tc.wantMap) || !reflect.DeepEqual(dst.S, []int{1}) || dst.P == &one {
				t.Errorf("old=%d dst=%+v", old, dst)
			}
		})
	}
}

type m2sNode struct {
	Name string
	Next *m2sNode
	Kids []m2sNode
}

func TestMapToStructCycles(t *testing.T) {
	self, inKids, via := map[string]any{"Name": "n"}, map[string]any{"Name": "n"}, map[string]any{"Name": "n"}
	self["Next"], inKids["Kids"], via["Next"] = self, []any{inKids}, map[string]any{"Name": "i", "Next": via}
	ring, twice := &shNode{Name: "r"}, map[string]any{"Name": "x"}
	ring.Next = ring
	for name, tt := range map[string]struct {
		src  map[string]any
		err  error
		want m2sNode // under CircularRefSkip
	}{
		"map in itself":   {self, ErrCircularReference, m2sNode{Name: "n"}},
		"through a slice": {inKids, ErrCircularReference, m2sNode{Name: "n", Kids: []m2sNode{{}}}},
		"through a map":   {via, ErrCircularReference, m2sNode{Name: "n", Next: &m2sNode{Name: "i"}}},
		"pointer ring":    {map[string]any{"Next": ring}, ErrCircularReference, m2sNode{Next: &m2sNode{Name: "r"}}},
		"one map twice":   {map[string]any{"Next": twice, "Kids": []any{twice}}, nil, m2sNode{Next: &m2sNode{Name: "x"}, Kids: []m2sNode{{Name: "x"}}}},
	} {
		if err := Copy(&m2sNode{}, tt.src); !errors.Is(err, tt.err) {
			t.Errorf("%s: err = %v, want %v", name, err, tt.err)
		}
		var dst m2sNode
		mustCopy(t, &dst, tt.src, WithCircularReferencePolicy(CircularRefSkip))
		if !reflect.DeepEqual(dst, tt.want) {
			t.Errorf("%s: skip: got %+v, want %+v", name, dst, tt.want)
		}
	}
}

type (
	m2sVal struct{ V int }
	m2sErr struct{ err error }
)

func (e *m2sErr) Error() string { return "copier: " + e.err.Error() }
func (e *m2sErr) Unwrap() error { return e.err }

func TestMapToStruct_FailedEntry(t *testing.T) {
	type dst struct {
		V  m2sVal
		P  *m2sVal
		S  []m2sVal
		In struct {
			V   m2sVal
			Req int `fastcopier:",required"`
		}
		Last int
	}
	var fail error
	RegisterCopier(func(_, _ *m2sVal) error { return &m2sErr{fail} })
	defer customRegistry.Delete(customKey{dstType: reflect.TypeFor[m2sVal](), srcType: reflect.TypeFor[m2sVal]()})
	errDB, v := errors.New("db down"), m2sVal{1}
	for name, tt := range map[string]struct {
		key       string
		val       any
		fail, err error
	}{
		"copier":                         {"V", v, errDB, errDB},
		"copier behind a pointer":        {"P", &v, errDB, errDB},
		"copier in a slice":              {"S", []m2sVal{v}, errDB, errDB},
		"copier in a slice of any":       {"S", []any{v}, errDB, errDB},
		"copier in a nested map":         {"In", map[string]any{"V": v, "Req": 1}, errDB, errDB},
		"copier, required key missing":   {"In", map[string]any{"V": v}, errDB, errDB},
		"copier reports a type mismatch": {"V", v, ErrTypeNonCopyable, nil},
		"copier reports a missing field": {"V", v, ErrFieldRequireCopying, nil},
		"type mismatch":                  {"V", "text", errDB, nil},
		"nested required key missing":    {"In", map[string]any{}, errDB, nil},
	} {
		t.Run(name, func(t *testing.T) {
			fail = tt.fail
			var d dst
			err := Copy(&d, map[string]any{tt.key: tt.val, "Last": 7})
			if _, ok := errors.AsType[*m2sErr](err); !errors.Is(err, tt.err) || ok != (tt.err != nil) {
				t.Fatalf("err = %v, want %v", err, tt.err)
			}
			if err == nil && d.Last != 7 {
				t.Error("the field after the skipped one was not copied")
			}
		})
	}
}

func TestCopyMapPointerKey(t *testing.T) {
	a, b := 1, 2
	src := map[*int]string{&a: "a", &b: "b"}
	var dst map[*int]string
	if err := Copy(&dst, &src); err != nil {
		t.Fatalf("Copy failed: %v", err)
	}
	got := map[int]string{}
	for k, v := range dst {
		if k == &a || k == &b {
			t.Fatal("pointer key shared with src")
		}
		got[*k] = v
	}
	if len(got) != 2 || got[1] != "a" || got[2] != "b" {
		t.Errorf("dst entries = %v, want {1:a 2:b}", got)
	}
}

// Nesting deeper than maxScratchBufs must fall back to unretained buffers.
func TestCopyMapNestedBeyondScratchLimit(t *testing.T) {
	type node struct{ M map[string]node }
	src := node{M: map[string]node{"leaf": {}}}
	for range maxScratchBufs {
		src = node{M: map[string]node{"child": src, "y": {}}}
	}
	var dst node
	if err := Copy(&dst, &src); err != nil {
		t.Fatalf("Copy failed: %v", err)
	}
	s, d := src, dst
	for i := range maxScratchBufs {
		if len(d.M) != len(s.M) {
			t.Fatalf("level %d length = %d, want %d", i, len(d.M), len(s.M))
		}
		s, d = s.M["child"], d.M["child"]
	}
	if _, ok := d.M["leaf"]; !ok {
		t.Error("innermost level not copied")
	}
	ctx := ctxPool.Get().(*copyCtx)
	defer ctxPool.Put(ctx)
	if len(ctx.bufs) > maxScratchBufs {
		t.Errorf("pooled copyCtx retains %d buffers, want <= %d", len(ctx.bufs), maxScratchBufs)
	}
}

type (
	ruleUser struct{ Name, Secret string }
	ruleBase struct{ ID, Age int }
	ruleEmb  struct {
		ruleBase
		Nick string `fastcopier:"nick"`
		In   ruleUser
	}
	ruleReq struct {
		V   int
		Req int `fastcopier:",required"`
	}
	ruleTwo struct {
		V      int
		A, Req int `fastcopier:",required"`
	}
	ruleOuter struct {
		In  ruleReq
		Opt *ruleReq
		Two ruleTwo
	}
)

func TestStructMapRules(t *testing.T) {
	type m = map[string]any
	u, full := ruleUser{"n", "s"}, m{"Name": "n", "Secret": "s"}
	name, merge, ignore := WithFields("Name"), WithSkipZeroFields(true), WithIgnoreNonCopyableTypes(true)
	emb := ruleEmb{ruleBase{1, 2}, "k", u}
	old := ruleOuter{In: ruleReq{1, 2}, Opt: &ruleReq{1, 2}, Two: ruleTwo{1, 2, 3}}
	kept := func() *ruleOuter { d := old; d.Opt = &ruleReq{1, 2}; return &d }
	for _, tc := range []struct {
		name           string
		dst, src, want any
		err            error
		opts           []Option
	}{
		{"mask map to struct", &ruleUser{}, full, &ruleUser{Name: "n"}, nil, []Option{name}},
		{"mask struct to map", &m{}, &u, &m{"Name": "n"}, nil, []Option{name}},
		{"mask merge to map", &m{"Secret": 1}, &u, &m{"Name": "n", "Secret": 1}, nil, []Option{name, merge}},
		{"mask slice to structs", &[]ruleUser{}, []m{full}, &[]ruleUser{{Name: "n"}}, nil, []Option{name}},
		{"mask slice to maps", &[]m{}, []ruleUser{u}, &[]m{{"Name": "n"}}, nil, []Option{name}},
		{"mask pointer", new(*ruleUser), full, ptrTo(&ruleUser{Name: "n"}), nil, []Option{name}},
		{"mask renamed and embedded", &m{}, &emb, &m{"ID": 1, "nick": "k"}, nil, []Option{WithFields("ID", "nick")}},
		{"mask keeps nested whole", &ruleEmb{}, m{"ID": 1, "In": full}, &ruleEmb{In: u}, nil, []Option{WithFields("In")}},
		{"mask keeps nested whole to map", &m{}, &emb, &m{"In": u}, nil, []Option{WithFields("In")}},
		{"mask with an embedded key on maps", &m{}, &emb, nil, ErrValueInvalid, []Option{WithFields("ruleBase")}},
		{"mask with a name the struct lacks", &ruleUser{}, m{"Nmae": "n"}, nil, ErrValueInvalid, []Option{WithFields("Nmae")}},
		{"mask finds no struct", &map[string]m{}, map[string]ruleUser{"k": u}, nil, ErrValueInvalid, []Option{name}},
		{"mask without required", &ruleReq{}, m{"V": 1, "Req": 2}, &ruleReq{}, ErrFieldRequireCopying, []Option{WithFields("V")}},
		{"mask on a skipped pair to struct", &ruleUser{"a", "b"}, map[int]string{1: "x"}, &ruleUser{"a", "b"}, nil, []Option{name, ignore}},
		{"mask on skipped pairs in a slice", &[]map[int]any{}, []ruleUser{u}, &[]map[int]any{{}}, nil, []Option{name, ignore}},
		{"mask on a skipped scalar", ptrTo("a"), 1, ptrTo("a"), nil, []Option{name, ignore}},
		{"mask on a map of skipped pairs", &map[string]string{}, map[string]ruleUser{"k": u}, &map[string]string{}, ErrValueInvalid, []Option{name, ignore}},
		{"missing key skips", kept(), m{"In": m{"V": 5}, "Opt": m{"V": 5}, "Two": m{"V": 5, "A": 5}}, kept(), nil, nil},
		{"missing key skips merge", kept(), m{"In": m{"V": 5}, "Opt": m{"V": 5}}, kept(), nil, []Option{merge}},
		{"required misfit skips", kept(), m{"In": m{"V": 5, "Req": "x"}}, kept(), nil, nil},
		{"nil map root", &ruleReq{}, m(nil), &ruleReq{}, ErrFieldRequireCopying, nil},
		{"nil map elem", &[]ruleReq{}, []m{nil}, &[]ruleReq{}, ErrFieldRequireCopying, nil},
		{"nil map nested", kept(), m{"In": m(nil), "Opt": m(nil)}, kept(), nil, nil},
		{"nil map without required", &ruleUser{"a", "b"}, m(nil), &ruleUser{"a", "b"}, nil, nil},
		{"dropped writes no entry", &map[string]int{"Name": 7}, &u, &map[string]int{}, nil, []Option{ignore}},
		{"dropped keeps under merge", &map[string]int{"Name": 7}, &u, &map[string]int{"Name": 7}, nil, []Option{ignore, merge}},
		{"dropped behind pointer and any", &map[string]int{}, struct {
			P    *string
			A, B any
		}{new(string), "x", 1}, &map[string]int{"B": 1}, nil, []Option{ignore}},
		{"dropped pointer pointees", &map[string]*int{}, struct {
			C *chan int
			A *any
		}{new(chan int), ptrTo[any]("x")}, &map[string]*int{}, nil, []Option{ignore}},
		{"dropped map value", &map[string]int{"a": 5}, m{"a": make(chan int), "b": 1}, &map[string]int{"b": 1}, nil, []Option{ignore}},
		{"dropped map value under merge", &map[string]int{"a": 5}, m{"a": make(chan int), "b": 1}, &map[string]int{"a": 5, "b": 1}, nil, []Option{ignore, merge}},
		{"dropped map value by type", &map[string]int{"a": 5}, map[string]chan int{"a": nil}, &map[string]int{"a": 5}, nil, []Option{ignore, merge}},
		{"dropped map value behind pointers", &map[string]*int{}, map[string]*any{"a": ptrTo[any](ptrTo("x")), "b": nil}, &map[string]*int{"b": nil}, nil, []Option{ignore}},
		{"dropped map key", &map[int]int{0: 5}, map[any]int{"x": 1, 2: 2}, &map[int]int{0: 5, 2: 2}, nil, []Option{ignore, merge}},
		{"dropped map key by type", &map[int]string{}, map[string]string{"x": "y"}, &map[int]string{}, nil, []Option{ignore}},
		{"merge writes present entries", &ruleEmb{ruleBase{1, 2}, "k", u}, m{"ID": 0, "Age": nil, "nick": ""}, &ruleEmb{ruleBase{0, 2}, "", u}, nil, []Option{merge}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := Copy(tc.dst, tc.src, tc.opts...)
			if !errors.Is(err, tc.err) || err == nil && !reflect.DeepEqual(tc.dst, tc.want) {
				t.Errorf("err = %v, want %v; dst = %+v, want %+v", err, tc.err, tc.dst, tc.want)
			}
		})
	}
}

func ptrTo[T any](v T) *T { return &v }

func TestStructMapMaskPrepare(t *testing.T) {
	ip, err := Inspect(&[]map[string]any{}, []ruleUser{}, WithFields("Name"))
	if err != nil || !reflect.DeepEqual(ip.Skipped, []string{"Secret"}) {
		t.Errorf("Inspect: err = %v, plan = %v", err, ip)
	}
	MustPrepare(&map[string]int{}, &ruleEmb{}, WithFields("ID"))
	defer func() {
		if recover() == nil {
			t.Error("MustPrepare accepted a mask without a required field")
		}
	}()
	MustPrepare(&ruleReq{}, map[string]any{}, WithFields("V"))
}

func TestStructToMap_DroppedFieldInLoop(t *testing.T) {
	var loop any
	loop = &loop
	src, m := struct{ V any }{loop}, map[string]int{}
	if err := Copy(&m, &src, WithIgnoreNonCopyableTypes(true)); !errors.Is(err, ErrCircularReference) {
		t.Errorf("got %v, want ErrCircularReference", err)
	}
}
