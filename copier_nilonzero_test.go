package fastcopier

import (
	"reflect"
	"testing"
	"time"
)

// nzTagged and nzPlain are twins: the tag on one must equal the option on the other, pointers to structs aside.
type nzTagged[T any] struct {
	F T `fastcopier:",nilonzero"`
	N int
}

type nzPlain[T any] struct {
	F T
	N int
}

type nzWrap[S any] struct {
	In S
	K  []int
}

// nzPaths copies src along every route the engine has and returns the resulting structs.
func nzPaths[S, T any](t *testing.T, src S, f T, opts ...Option) map[string]S {
	t.Helper()
	res := map[string]S{}
	copyTo := func(name string, from any, extra ...Option) {
		var d S
		mustCopy(t, &d, from, append(extra, opts...)...)
		res[name] = d
	}
	copyTo("copy", &src)
	copyTo("other src type", &struct {
		F    T
		N, X int
	}{F: f, N: 1})
	copyTo("sharing", &src, WithPreserveSharing(true))
	copyTo("fields", &src, WithFields("F", "N"))
	copyTo("merge", &src, WithSkipZeroFields(true))

	reused := src
	mustCopy(t, &reused, &src, opts...)
	res["onto same values"] = reused

	clone, err1 := Clone(src, opts...)
	ptr, err2 := Clone(&src, opts...)
	list, err3 := Map[S, S]([]S{src}, opts...)
	wrap, err4 := Clone(nzWrap[S]{In: src}, opts...)
	iface, err5 := Clone(struct{ V any }{src}, opts...)
	byKey, err6 := Clone(map[int]S{0: src}, opts...)
	for _, err := range []error{err1, err2, err3, err4, err5, err6} {
		if err != nil {
			t.Fatal(err)
		}
	}
	res["clone"], res["pointer"], res["slice element"] = clone, *ptr, list[0]
	res["by-value field"], res["interface"], res["map value"] = wrap.In, iface.V.(S), byKey[0]
	return res
}

func nzParity[T any](zero, full T) func(*testing.T) {
	return func(t *testing.T) {
		for name, f := range map[string]T{"zero": zero, "full": full} {
			want := nzPaths(t, nzTagged[T]{F: f, N: 1}, f)
			got := nzPaths(t, nzPlain[T]{F: f, N: 1}, f, WithNilOnZero(true))
			for path, w := range want {
				if !reflect.DeepEqual(got[path], nzPlain[T](w)) {
					t.Errorf("%s, %s: option %#v, tag %#v", name, path, got[path], w)
				}
			}
			copied := got["copy"].F
			if reflect.ValueOf(&copied).Elem().IsNil() != (name == "zero") {
				t.Errorf("%s: F = %#v", name, copied)
			}
		}
	}
}

func TestWithNilOnZero_MatchesTag(t *testing.T) {
	zero, one := 0, 1
	t.Run("pointer", nzParity(&zero, &one))
	t.Run("interface", nzParity[any](0, 1))
	t.Run("slice", nzParity([]int{}, []int{1}))
	t.Run("slice of pointers", nzParity([]*int{}, []*int{&zero}))
	t.Run("map", nzParity(map[string]int{}, map[string]int{"a": 1}))
}

type nzCopied struct{ V int }

type nzKinds struct {
	P *int
	S []int
	M map[int]int
	A any
}

func TestWithNilOnZero(t *testing.T) {
	RegisterCopier(func(dst **nzCopied, _ **nzCopied) error { *dst = &nzCopied{}; return nil })
	on, zero := WithNilOnZero(true), 0
	empty := nzKinds{P: &zero, S: []int{}, M: map[int]int{}, A: ""}
	type scalars struct {
		I  int
		A  [1]int
		St struct{ S string }
		C  chan int
		Fn func()
	}
	type in struct{ P *int }
	type outer struct{ O *in }
	type holder struct {
		Deep  []*nzKinds
		Items [1]nzKinds
		u     int
	}
	full := func() nzKinds { return nzKinds{P: &zero, S: []int{1}} }
	runRegCases(t, []regCase{
		{"non-nillable fields untouched", func() (any, error) {
			got, err := copyOnto(scalars{I: 1}, scalars{}, on)
			return got, err
		}, scalars{}, nil},
		{"fields at depth, elements left alone", func() (any, error) {
			got, err := Clone(holder{Deep: []*nzKinds{&empty, nil}, Items: [1]nzKinds{empty}, u: 2}, on)
			return got, err
		}, holder{Deep: []*nzKinds{{}, nil}, u: 2}, nil},
		{"nil fields leave a zero struct, which keeps its pointer", func() (any, error) {
			return copyOnto(outer{}, outer{&in{&zero}}, on)
		}, outer{&in{}}, nil},
		{"onto a dst with arrays to reuse", func() (any, error) {
			return copyOnto(full(), empty, on)
		}, nzKinds{}, nil},
		{"Merge keeps dst for a zero src", func() (any, error) {
			return mergeInto(full(), nzKinds{S: []int{}}, on)
		}, nzKinds{P: &zero}, nil},
		{"after a registered copier", func() (any, error) {
			return copyOnto(struct{ P *nzCopied }{}, struct{ P *nzCopied }{&nzCopied{1}}, on)
		}, struct{ P *nzCopied }{&nzCopied{}}, nil},
		{"map to struct", func() (any, error) {
			return copyOnto(full(), map[string]any{"P": &zero, "S": []int{}, "A": 0}, on)
		}, nzKinds{}, nil},
		{"false is a no-op", func() (any, error) {
			return copyOnto(nzKinds{}, empty, WithNilOnZero(false))
		}, empty, nil},
		{"option-free call is not affected", func() (any, error) {
			if _, err := copyOnto(nzKinds{}, empty, on); err != nil {
				return nil, err
			}
			return copyOnto(nzKinds{}, empty)
		}, empty, nil},
		{"plans are cached", func() (any, error) {
			_, err := copyOnto(nzKinds{}, empty, on)
			n := plans.Load().n
			if err == nil {
				_, err = copyOnto(nzKinds{}, empty, on)
			}
			return n > 0 && plans.Load().n == n, err
		}, true, nil},
	})
}

type nzBox struct {
	P *int
	N int
}

type nzStructs struct {
	P, NilP   *nzBox
	PP, NilPP **nzBox
	A, V, AN  any
	Deep      *struct{ In *nzBox }
	T         *time.Time
	Arr       *[1]int
	Empty     *struct{}
	Keep      *nzBox `fastcopier:",keepzero"`
	Tag       *nzBox `fastcopier:",nilonzero"`
}

func TestWithNilOnZero_KeepsStructs(t *testing.T) {
	on, zero := WithNilOnZero(true), 0
	box := func() *nzBox { return &nzBox{P: &zero} }
	pbox, nilBox, empty := box(), (*nzBox)(nil), &nzBox{}
	src := nzStructs{
		P: box(), PP: &pbox, NilPP: &nilBox, A: box(), V: *box(), AN: nilBox,
		Deep: &struct{ In *nzBox }{box()},
		T:    &time.Time{}, Arr: &[1]int{}, Empty: &struct{}{}, Keep: box(), Tag: box(),
	}
	want := nzStructs{
		P: &nzBox{}, PP: &empty, A: &nzBox{}, V: nzBox{},
		Deep: &struct{ In *nzBox }{&nzBox{}}, Keep: &nzBox{},
	}
	asMap := map[string]any{}
	for i, v := 0, reflect.ValueOf(src); i < v.NumField(); i++ {
		asMap[v.Type().Field(i).Name] = v.Field(i).Interface()
	}
	type out struct{ P *nzBox }
	type in struct {
		P *nzBox
		X int
	}
	tagged := WithFieldTags(TagsFor[out, in](map[string]string{"P": ",nilonzero"}))
	type num *int
	RegisterCopier(func(dst *num, _ *num) error { *dst = new(int); return nil })
	runRegCases(t, []regCase{
		{"copy", func() (any, error) { return copyOnto(nzStructs{}, src, on) }, want, nil},
		{"clone", func() (any, error) { return Clone(src, on) }, want, nil},
		{"merge", func() (any, error) { return mergeInto(nzStructs{}, src, on) }, want, nil},
		{"map to struct", func() (any, error) { return copyOnto(nzStructs{}, asMap, on) }, want, nil},
		{"WithFieldTags", func() (any, error) { return copyOnto(out{}, in{P: box()}, on, tagged) }, out{}, nil},
		{"copier result", func() (any, error) {
			return copyOnto(struct{ N num }{}, struct{ N num }{&zero}, on)
		}, struct{ N num }{}, nil},
	})
}

type nzLoop *nzLoop

func TestNilOnZeroValue_EndsOnPointerLoop(t *testing.T) {
	var p nzLoop
	p = &p
	var x any
	x = &x
	type tagged struct {
		P nzLoop `fastcopier:",nilonzero"`
		X any    `fastcopier:",nilonzero"`
	}
	type plain struct {
		P nzLoop
		X any
	}
	a, err := Clone(tagged{p, x}, WithPreserveSharing(true))
	if err != nil || a.P == nil || a.X == nil {
		t.Errorf("tag: %v, %v", a, err)
	}
	b, err := Clone(plain{p, x}, WithPreserveSharing(true), WithNilOnZero(true))
	if err != nil || b.P == nil || b.X == nil {
		t.Errorf("option: %v, %v", b, err)
	}
}

func TestKeepZero(t *testing.T) {
	type in struct{ P *int }
	type colors struct {
		R    *int `fastcopier:",keepzero"`
		G    *int `fastcopier:"Green,required,keepzero"`
		Both *int `fastcopier:",keepzero,nilonzero"`
		In   *in  `fastcopier:",keepzero"`
		B    *int
	}
	type plain struct {
		R, G, Both *int
		In         *in
		B          *int
	}
	type src struct {
		R, Green, Both *int
		In             *in
		B              *int
	}
	z := new(int)
	full := src{z, z, z, &in{z}, z}
	on := WithNilOnZero(true)
	want := colors{R: z, G: z, In: &in{}}
	asMap := map[string]any{"R": z, "Green": z, "Both": z, "In": &in{z}, "B": z}
	virtual := WithFieldTags(TagsFor[plain, src](map[string]string{
		"R": ",keepzero", "G": "Green,keepzero", "Both": ",keepzero,nilonzero", "In": ",keepzero",
	}))
	runRegCases(t, []regCase{
		{"tag", func() (any, error) { return copyOnto(colors{}, full, on) }, want, nil},
		{"map to struct", func() (any, error) { return copyOnto(colors{}, asMap, on) }, want, nil},
		{"TagsFor", func() (any, error) { return copyOnto(plain{}, full, on, virtual) }, plain(want), nil},
		{"no option, no effect", func() (any, error) {
			return copyOnto(colors{}, full)
		}, colors{R: z, G: z, In: &in{z}, B: z}, nil},
	})
}
