package fastcopier

import (
	"reflect"
	"testing"
)

// The documented result of plain copies; the sweeps check the same paths for shared memory.
func TestCopy_Basics(t *testing.T) {
	type Base struct {
		ID   int
		Name string
	}
	type Emb struct {
		Base
		Tags []string
	}
	type Flat struct {
		ID   int
		Name string
		Tags []string
	}
	type Deep struct {
		In   Flat
		List []Base
		M    map[string]*int
		PP   **int
		PS   *[]int
		Any  any
		Ch   chan int
		Fn   func()
	}
	type Loc struct {
		Name  string `fastcopier:"Title"` // wins over the field named Title
		Title string
		Email string `fastcopier:""`
		Num   int32  `fastcopier:"ID"`
		Lost  string `fastcopier:"Nope"`
		Skip  string `fastcopier:"-"`
	}
	type Plain struct {
		Name, Title, Email, Lost, Skip string
		ID                             int64
	}
	type Person struct {
		Loc Loc `fastcopier:"Home"`
	}
	type User struct{ Home Plain }
	type PtrEmb struct{ *Base }
	type Ptrs struct{ A, B *Base }
	type First struct {
		B Base
		P *Base
	}

	one := 1
	p, first := &one, &First{B: Base{ID: 7}}
	first.P = &first.B
	deep := Deep{
		Flat{1, "n", []string{"a"}}, []Base{{1, "x"}, {2, "y"}}, map[string]*int{"a": p, "nil": nil},
		&p, &[]int{1, 2}, Base{3, "any"}, make(chan int), nil,
	}
	for _, tt := range []struct {
		name           string
		dst, src, want any
		opts           []Option
	}{
		{"every kind of field", &Deep{}, &deep, &deep, nil},
		{"zero src clears dst", &Deep{In: deep.In, M: deep.M, Any: 1, Ch: deep.Ch, Fn: func() {}}, &Deep{}, &Deep{}, nil},
		{"embedded to embedded", &Emb{}, &Emb{Base{1, "n"}, []string{"a"}}, &Emb{Base{1, "n"}, []string{"a"}}, nil},
		{"embedded to direct", &Flat{}, &Emb{Base{1, "n"}, []string{"a"}}, &Flat{1, "n", []string{"a"}}, nil},
		{"extra src field is ignored", &Base{}, &Flat{1, "n", []string{"a"}}, &Base{1, "n"}, nil},
		{"numbers convert", &struct{ A, B int64 }{}, &struct {
			A int32
			B float32
		}{30, 2.5}, &struct{ A, B int64 }{30, 2}, nil},
		{"tags", &User{Plain{Name: "old", Skip: "old"}}, &Person{Loc{"n", "t", "e", 5, "l", "s"}},
			&User{Plain{Name: "old", Title: "n", Email: "e", Skip: "old", ID: 5}}, nil},
		{"pointer to a first field is no cycle", &struct{ A *First }{}, &struct{ A *First }{first}, &struct{ A *First }{first}, nil},
		{"tag names a map key", &map[string]string{}, &struct {
			N string `fastcopier:"name"`
		}{"n"}, &map[string]string{"name": "n"}, nil},
		{"map with a named key type", &Base{}, map[s2mKey]any{"ID": 1}, &Base{ID: 1}, nil},
		{"promoted field keeps its siblings", &PtrEmb{&Base{1, "a"}}, &struct{ ID int }{5}, &PtrEmb{&Base{5, "a"}}, nil},
		{"slice passed by value", &[]Flat{}, []Base{{1, "x"}, {2, "y"}}, &[]Flat{{ID: 1, Name: "x"}, {ID: 2, Name: "y"}}, nil},
		{"nil slice", &[]Base{{1, "x"}}, new([]Base), new([]Base), nil},
		{"nil map", &map[string]int{"a": 1}, (map[string]int)(nil), new(map[string]int), nil},
		{"merge keeps dst where src is zero", &Flat{1, "n", []string{"a"}}, &Base{Name: "new"}, &Flat{1, "new", []string{"a"}},
			[]Option{WithSkipZeroFields(true)}},
		{"merge writes into pointees", &Ptrs{&Base{1, "a"}, &Base{2, "b"}}, &struct{ A Base }{Base{ID: 5}}, &Ptrs{&Base{5, "a"}, &Base{2, "b"}},
			[]Option{WithSkipZeroFields(true)}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			mustCopy(t, tt.dst, tt.src, tt.opts...)
			if !reflect.DeepEqual(tt.dst, tt.want) {
				t.Errorf("got %+v, want %+v", tt.dst, tt.want)
			}
		})
	}

	fn := struct{ F func() int }{func() int { return 7 }}
	if got, err := Clone(fn); err != nil || got.F() != 7 {
		t.Errorf("a func is copied by reference: %v", err)
	}
}
