package fastcopier

import (
	"fmt"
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
	key := customKey{dstType: reflectTypeOf[rvInnerN](), srcType: reflectTypeOf[rvInnerN]()}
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
	defer customRegistry.Delete(customKey{dstType: reflectTypeOf[rnIn](), srcType: reflectTypeOf[rnIn]()})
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
		struct{ F, In any }{f, &in}, struct{ F, In any }{f, in}, struct{ F, Mid any }{f, map[string]rnIn{"In": in}},
	} {
		d := rnOut{In: rnIn{G: f[:0]}}
		d.Mid.In.G = f[:0]
		mustCopy(t, &d, src)
		assertInts(t, "src.F", f, 1, 2, 3)
	}
}
