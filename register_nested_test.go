package fastcopier

import (
	"fmt"
	"reflect"
	"testing"
)

type rvInnerN struct {
	V int
	S []int
}
type rvOuterN struct {
	I rvInnerN
	M map[string]int
}

func TestRegisterCopier_AfterOuterPlanCachedAffectsNestedField(t *testing.T) {
	var warm rvOuterN
	if err := Copy(&warm, &rvOuterN{I: rvInnerN{V: 1}, M: map[string]int{"a": 1}}); err != nil {
		t.Fatal(err)
	}
	key := customKey{dstType: reflect.TypeFor[rvInnerN](), srcType: reflect.TypeFor[rvInnerN]()}
	RegisterCopier(func(dst *rvInnerN, src *rvInnerN) error { dst.V = src.V + 100; return nil })
	defer customRegistry.Delete(key)

	var d rvOuterN
	if err := Copy(&d, &rvOuterN{I: rvInnerN{V: 1}}); err != nil {
		t.Fatal(err)
	}
	if d.I.V != 101 {
		t.Fatalf("registered copier ignored for cached nested plan: V=%d", d.I.V)
	}

	customRegistry.Delete(key)
	var d2 rvOuterN
	if err := Copy(&d2, &rvOuterN{I: rvInnerN{V: 1}}); err != nil {
		t.Fatal(err)
	}
	if d2.I.V != 1 {
		t.Fatalf("deleted copier still used for nested field: V=%d", d2.I.V)
	}
}

type rnRow struct{ S []int }
type rnIn struct {
	G, Keep []int
	Rows    []rnRow
}
type rnOut struct {
	F    []int
	Rows []rnRow
	Many struct{ A, B, C, D, E, F, G, H, I []int }
	In   rnIn
	Mid  struct{ In rnIn }
}

// copyRnIn reuses dst's arrays without any overlap check and leaves Keep alone.
func copyRnIn(dst, src *rnIn) error {
	dst.G = append(dst.G[:0], src.G...)
	dst.Rows = append(dst.Rows, make([]rnRow, len(src.Rows))...)[:len(src.Rows)]
	for i, r := range src.Rows {
		dst.Rows[i].S = append(dst.Rows[i].S[:0], r.S...)
	}
	return nil
}

func TestRegisterCopier_NestedSharedSlices(t *testing.T) {
	RegisterCopier(copyRnIn)
	defer customRegistry.Delete(customKey{dstType: reflect.TypeFor[rnIn](), srcType: reflect.TypeFor[rnIn]()})
	in := rnIn{G: []int{7, 8}, Rows: []rnRow{{S: []int{9}}}}
	for name, share := range map[string]func(d, s *rnOut){
		"src slice":    func(d, s *rnOut) { d.In.G = s.F[:0] },
		"two deep":     func(d, s *rnOut) { d.Mid.In.G = s.F[:0] },
		"dst slice":    func(d, _ *rnOut) { d.In.Keep = []int{5, 6}; d.Mid.In.G = d.In.Keep },
		"left alone":   func(d, s *rnOut) { d.In.Keep = s.F[1:] },
		"struct elems": func(d, s *rnOut) { d.In.Rows = s.Rows },
		"above the span limit": func(d, s *rnOut) {
			s.Many.A, s.Many.B, s.Many.C, s.Many.D, s.Many.E = []int{1}, []int{2}, []int{3}, []int{4}, []int{5}
			s.Many.F, s.Many.G, s.Many.H, s.Many.I = []int{6}, []int{7}, []int{8}, []int{9}
			d.Many, d.In.G, d.In.Keep = s.Many, s.F[:0], []int{5}
		},
	} {
		t.Run(name, func(t *testing.T) {
			d, s := rnOut{}, rnOut{F: []int{1, 2, 3}, Rows: []rnRow{{S: []int{4}}}, In: in}
			s.Mid.In = in
			share(&d, &s)
			want, keep := fmt.Sprint(s), fmt.Sprint(d.In.Keep)
			mustCopy(t, &d, &s)
			if got := fmt.Sprint(d.In.Keep); got != keep {
				t.Errorf("dst.In.Keep = %s, want %s", got, keep)
			}
			if d.In.Keep = nil; fmt.Sprint(s) != want || fmt.Sprint(d) != want {
				t.Errorf("src = %v\ndst = %v\nwant  %s", s, d, want)
			}
		})
	}
	f := []int{1, 2, 3}
	for _, src := range []any{ // the copier is reached through a pointer, an interface and a map
		struct {
			F  []int
			In *rnIn
		}{f, &in},
		struct{ F, In any }{f, &in}, struct{ F, In any }{f, in}, struct{ F, Mid any }{f, map[string]rnIn{"In": in}},
	} {
		d := rnOut{In: rnIn{G: f[:0]}}
		d.Mid.In.G = f[:0]
		mustCopy(t, &d, src)
		assertInts(t, "src.F", f, 1, 2, 3)
	}

	type hidden struct { // the unexported field makes the engine assign the whole struct first
		In rnIn
		T  []int
		_  int
	}
	for _, d := range []hidden{{}, {T: make([]int, 1)}} {
		mustCopy(t, &d, &hidden{In: in, T: []int{1}})
		d.In.G[0] = 99
		assertInts(t, "src.In.G", in.G, 7, 8)
	}
}

type rnArr struct {
	F   []int
	Raw [2][]int
	Arr [2]rnIn
	Mid struct {
		V    []int
		Arr  [1]rnIn
		Ints [3]int
	}
	Ints [3]int
}
type rnBig struct {
	F   []int
	Arr [2 * arraySlicesMax]rnRow
}

func TestCopy_SharedSlicesInArrayFields(t *testing.T) {
	newSrc := func() rnArr {
		s := rnArr{F: []int{1, 2, 3}, Raw: [2][]int{{4}, {5, 6}}}
		s.Arr = [2]rnIn{{G: []int{7, 8}, Rows: []rnRow{{S: []int{9}}}}, {G: []int{10, 11}}}
		s.Mid.Arr[0].G, s.Mid.Ints, s.Ints = []int{12}, [3]int{13, 14}, [3]int{15, 16}
		return s
	}
	check := func(t *testing.T) {
		for name, share := range map[string]func(d, s *rnArr){
			"src slice":       func(d, s *rnArr) { d.Arr[1].G = s.F[:0] },
			"src in an array": func(d, s *rnArr) { d.F = s.Arr[1].G[:0] },
			"dst slice":       func(d, _ *rnArr) { d.F = make([]int, 0, 4); d.Arr[1].G = d.F },
			"two elements":    func(d, _ *rnArr) { d.Arr[0].G = make([]int, 0, 4); d.Arr[1].G = d.Arr[0].G },
			"plain":           func(d, s *rnArr) { d.Raw[1] = s.F[:0] },
			"plain elements":  func(d, _ *rnArr) { d.Raw[0] = make([]int, 0, 4); d.Raw[1] = d.Raw[0] },
			"nested struct":   func(d, s *rnArr) { d.Mid.Arr[0].G = s.Raw[1][:0] },
			"src array":       func(d, s *rnArr) { d.F = s.Ints[:0] },
			"dst array":       func(d, _ *rnArr) { d.Arr[0].G = d.Ints[:0] },
			"nested array":    func(d, s *rnArr) { d.F, d.Mid.V = d.Mid.Ints[:0], s.Mid.Ints[:0] },
		} {
			d, s := rnArr{}, newSrc()
			share(&d, &s)
			mustCopy(t, &d, &s)
			if want := fmt.Sprint(newSrc()); fmt.Sprint(s) != want || fmt.Sprint(d) != want {
				t.Errorf("%s: src = %v\ndst = %v\nwant  %s", name, s, d, want)
			}
		}
	}
	t.Run("engine", check)
	d, s := newSrc(), newSrc()
	if n := testing.AllocsPerRun(10, func() { _ = Copy(&d, &s) }); n > 0 && !raceEnabled {
		t.Errorf("%v allocs without sharing, want the arrays of dst reused", n)
	}
	big := rnBig{F: []int{1, 2}}
	big.Arr[arraySlicesMax+1].S = []int{3, 4}
	bigDst, want := rnBig{F: big.Arr[arraySlicesMax+1].S[:0]}, fmt.Sprint(big)
	bigDst.Arr[arraySlicesMax+1].S = big.F[:0]
	if mustCopy(t, &bigDst, &big); fmt.Sprint(big) != want || fmt.Sprint(bigDst) != want {
		t.Errorf("large array: src = %v\ndst = %v\nwant  %s", big, bigDst, want)
	}
	RegisterCopier(copyRnIn)
	defer customRegistry.Delete(customKey{dstType: reflect.TypeFor[rnIn](), srcType: reflect.TypeFor[rnIn]()})
	t.Run("registered copier", check)
}

func TestRegisterCopier_FlatTypesBelowRoot(t *testing.T) {
	type Money struct{ Amt int }
	type Cents int
	type Inner struct {
		M Money
		_ int // only a whole Set copies it
	}
	type Wallet struct {
		M, N Money
		In   [1]Inner
		C    Cents
	}
	type in struct{ V Cents }
	check := func(m Money, c Cents, n int, opts ...Option) {
		t.Helper()
		m1, c1 := Money{1}, Cents(1)
		w1, w := Wallet{m1, m1, [1]Inner{{M: m1}}, c1}, Wallet{m, m, [1]Inner{{M: m}}, c}
		if got, err := Clone(w1, opts...); err != nil || got != w {
			t.Errorf("Clone: got %+v, %v, want %+v", got, err, w)
		}
		for _, tt := range [][2]any{ // src, want
			{w1, w}, {[]Wallet{w1}, []Wallet{w}}, {struct{ L []Money }{[]Money{m1}}, struct{ L []Money }{[]Money{m}}},
			{[2]Money{m1, m1}, [2]Money{m, m}}, {[]Money{m1}, [1]Money{m}}, {map[Money]Money{m1: m1}, map[Money]Money{m: m}},
			{[]*Money{&m1}, []*Money{&m}}, {[]*Money{&m1}, []Money{m}}, {m1, &m}, {c1, &c}, {[]any{m1, &m1, c1}, []any{m, &m, c}}, {[]Money{m1}, []any{m}},
			{[]Cents{c1}, []Cents{c}}, {map[Cents]Cents{c1: c1}, map[Cents]Cents{c: c}}, {[]*Cents{&c1}, []Cents{c}},
			{in{c1}, struct{ V int }{n}}, {[]Cents{c1}, []int{n}}, {map[Cents]Cents{c1: c1}, map[int]int{n: n}},
			{map[string]Cents{"V": c1}, struct{ V int }{n}}, {map[string]Cents{"V": c1}, in{c}}, {map[string]Cents{"V": c1}, map[string]any{"V": c}},
			{in{c1}, map[string]int{"V": n}}, {in{c1}, map[string]Cents{"V": c}}, {in{c1}, map[string]any{"V": c}}, {in{c1}, struct{ V any }{c}},
		} {
			got := reflect.New(reflect.TypeOf(tt[1]))
			if mustCopy(t, got.Interface(), tt[0], opts...); !reflect.DeepEqual(got.Elem().Interface(), tt[1]) {
				t.Errorf("%T to %T: got %+v, want %+v", tt[0], tt[1], got.Elem(), tt[1])
			}
		}
	}
	check(Money{1}, 1, 1) // caches plans without the copiers
	RegisterTaggedCopier(func(d, s *Money) error { d.Amt = s.Amt * 100; return nil }, DefaultTagName)
	RegisterTaggedCopier(func(d, s *Cents) error { *d = *s + 6; return nil }, DefaultTagName)
	RegisterTaggedCopier(func(d *int, s *Cents) error { *d = int(*s) + 8; return nil }, DefaultTagName)
	check(Money{100}, 7, 9)
	for _, bypass := range []Option{WithSkipZeroFields(true), WithPreserveSharing(true), WithTagName("other")} {
		check(Money{1}, 1, 1, bypass)
	}
}
