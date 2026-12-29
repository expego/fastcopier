package fastcopier

import (
	"fmt"
	"reflect"
	"testing"
)

func intSliceStruct(n int) reflect.Type {
	fields := make([]reflect.StructField, n)
	for i := range fields {
		fields[i] = reflect.StructField{Name: fmt.Sprintf("S%d", i), Type: reflect.TypeFor[[]int]()}
	}
	return reflect.StructOf(fields)
}

func fieldInts(v reflect.Value, i int) []int { return v.Field(i).Interface().([]int) }

// Shared dst arrays get a fresh copy while unshared ones keep being reused, at every guard size.
func TestGuard_SharedBlockedUnsharedReused(t *testing.T) {
	for _, n := range []int{2, 3, maxBlockedSpans, maxBlockedSpans + 1, 16, 17, 20} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			typ := intSliceStruct(n)
			src, dst := reflect.New(typ).Elem(), reflect.New(typ).Elem()
			shared := make([]int, 0, 4)
			own := make([][]int, n)
			for i := range n {
				src.Field(i).Set(reflect.ValueOf([]int{i, i + 100}))
				own[i] = make([]int, 0, 4)
				if i < 2 {
					dst.Field(i).Set(reflect.ValueOf(shared))
				} else {
					dst.Field(i).Set(reflect.ValueOf(own[i]))
				}
			}
			mustCopy(t, dst.Addr().Interface(), src.Addr().Interface())
			for i := range n {
				assertInts(t, fmt.Sprintf("S%d", i), fieldInts(dst, i), i, i+100)
			}
			for i := 2; i < n; i++ {
				if n <= maxBlockedSpans+1 && !sameArray(fieldInts(dst, i), own[i]) {
					t.Errorf("S%d unshared array was not reused", i)
				}
			}
		})
	}
}

// A dst slice that overlaps only part of a src slice, or a later src field, is still protected.
func TestGuard_SrcOverlapVariants(t *testing.T) {
	for _, n := range []int{2, 5, 17} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			typ := intSliceStruct(n)
			src, dst := reflect.New(typ).Elem(), reflect.New(typ).Elem()
			for i := range n {
				src.Field(i).Set(reflect.ValueOf([]int{i, i + 100, i + 200, i + 300}))
			}
			last := fieldInts(src, n-1)
			dst.Field(0).Set(reflect.ValueOf(last[2:2:4])) // tail of the last src field
			dst.Field(1).Set(reflect.ValueOf(make([]int, 0, 4)))
			mustCopy(t, dst.Addr().Interface(), src.Addr().Interface())
			assertInts(t, "src last", fieldInts(src, n-1), n-1, n+99, n+199, n+299)
			assertInts(t, "dst0", fieldInts(dst, 0), 0, 100, 200, 300)
		})
	}
}

type guardArrElem struct{ Arr [4]int }

type guardArrHolder struct {
	Items []guardArrElem
	Ints  []int
}

type guardRows struct {
	Rows   []struct{ X int }
	Tagged []struct {
		X int `json:"x"`
	}
}

type guardPtrSrc struct{ In *reuseInner }

type guardValDst struct{ In reuseInner }

type guardRenamedDst struct {
	Tags  []int `fastcopier:"Labels"`
	Names []int
}

type guardRenamedSrc struct{ Labels, Names []int }

type guardArrSrc struct{ A [4]int }

type guardSliceDst struct{ A []int }

type guardElems struct{ Items []reuseInner }

type guardOuter struct {
	Inner reuseInner
	A     []int
}

func newGuardArrHolder() *guardArrHolder {
	return &guardArrHolder{Items: []guardArrElem{{Arr: [4]int{1, 2, 3, 4}}}, Ints: []int{5, 6}}
}

type guardMapDst struct {
	A, B []int
	Arr  [2]int
	In   reusePair
	L    []reusePair
}

// A map to struct copy guards dst's arrays as struct to struct does, also against slices that are values of the map.
func TestGuard_MapToStruct(t *testing.T) {
	type d = guardMapDst
	type pair = reusePair
	type m = map[string]any
	array := func(v ...int) []int { return v }
	shared := func() []int { return make([]int, 2) }
	onArr := func() *d { v := &d{Arr: [2]int{7, 8}}; v.A = v.Arr[:]; return v }
	s, old, in, el := shared(), array(7, 8), array(7, 8), shared()
	ab, inAB := d{A: array(1, 2), B: array(3, 4)}, pair{A: array(1, 2), B: array(3, 4)}
	for _, tt := range []struct {
		name string
		dst  *d
		src  any
		want d
		opts []Option
	}{
		{"slices", &d{A: s, B: s}, map[string][]int{"A": {1, 2}, "B": {3, 4}}, ab, nil},
		{"any", &d{A: s, B: s}, m{"A": array(1, 2), "B": array(3, 4)}, ab, nil},
		{"merge", &d{A: s, B: s}, m{"A": array(1, 2), "B": array(3, 4)}, ab, []Option{WithSkipZeroFields(true)}},
		{"value is a dst sibling", &d{A: old}, map[string][]int{"A": {1, 2}, "B": old}, d{A: array(1, 2), B: array(7, 8)}, nil},
		{"any is a dst sibling", &d{A: in}, m{"A": array(1, 2), "B": in}, d{A: array(1, 2), B: array(7, 8)}, nil},
		{"slice of an array field", onArr(), m{"A": array(1, 2), "Arr": array(3, 4)}, d{A: array(1, 2), Arr: [2]int{3, 4}}, nil},
		{"nested map", &d{In: pair{A: s, B: s}}, m{"In": m{"A": array(1, 2), "B": array(3, 4)}}, d{In: inAB}, nil},
		{"elements", &d{B: s, A: s, L: []pair{{A: el, B: el}}}, m{"L": []any{inAB}}, d{A: s, B: s, L: []pair{inAB}}, nil},
		{"element maps", &d{L: []pair{{A: el, B: el}}}, m{"L": []any{m{"A": array(1, 2), "B": array(3, 4)}}}, d{L: []pair{inAB}}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			mustCopy(t, tt.dst, tt.src, tt.opts...)
			if !reflect.DeepEqual(*tt.dst, tt.want) {
				t.Errorf("got %v, want %v", *tt.dst, tt.want)
			}
		})
	}
	src, reused := m{"A": array(1, 2), "B": array(3, 4)}, d{A: shared(), B: shared()}
	a := reused.A
	mustCopy(t, &reused, src)
	if !sameArray(a, reused.A) {
		t.Error("an unshared array was not reused")
	}
}

type guardRepoint struct{ P *[]int }

type guardRepointHolder struct {
	X guardRepoint // copied before S
	S []int
}

// Pins which shared arrays the slice guard and reusable catch, across element types, paths and src kinds.
func TestGuard_DetectionMatrix(t *testing.T) {
	tests := []struct {
		name string
		run  func(t *testing.T)
	}{
		{"dst []int views a dst struct-element array", func(t *testing.T) {
			src, dst := newGuardArrHolder(), newGuardArrHolder()
			dst.Ints = dst.Items[0].Arr[:0]
			mustCopy(t, dst, src)
			if !reflect.DeepEqual(dst, newGuardArrHolder()) {
				t.Errorf("dst = %+v", dst)
			}
		}},
		{"dst []int views a src struct-element array", func(t *testing.T) {
			src, dst := newGuardArrHolder(), newGuardArrHolder()
			dst.Ints = src.Items[0].Arr[:0]
			mustCopy(t, dst, src)
			if !reflect.DeepEqual(src, newGuardArrHolder()) || !reflect.DeepEqual(dst, src) {
				t.Errorf("src %+v\ndst %+v", src, dst)
			}
		}},
		{"slices of tag-only-different element types share", func(t *testing.T) {
			for _, fromSrc := range []bool{false, true} {
				src := guardRows{Rows: []struct{ X int }{{1}, {2}}, Tagged: []struct {
					X int `json:"x"`
				}{{3}}}
				dst := guardRows{Rows: make([]struct{ X int }, 0, 2)}
				view := dst.Rows
				if fromSrc {
					view = src.Rows
				}
				dst.Tagged = []struct {
					X int `json:"x"`
				}(view[:0])
				mustCopy(t, &dst, &src)
				if fmt.Sprint(src.Rows, dst.Rows, dst.Tagged) != "[{1} {2}] [{1} {2}] [{3}]" {
					t.Errorf("fromSrc %v: src %+v dst %+v", fromSrc, src, dst)
				}
			}
		}},
		{"dst slice behind a src pointer checks its own src", func(t *testing.T) {
			src := guardPtrSrc{In: &reuseInner{A: append(make([]int, 0, 8), 1, 2, 3)}}
			dst := guardValDst{In: reuseInner{A: src.In.A[1:1]}}
			mustCopy(t, &dst, &src)
			assertInts(t, "src.In.A", src.In.A, 1, 2, 3)
			assertInts(t, "dst.In.A", dst.In.A, 1, 2, 3)
		}},
		{"non-addressable src overlapping its own dst", func(t *testing.T) {
			src := reusePairTagged{A: append(make([]int, 0, 8), 1, 2, 3), B: []int{7}}
			dst := reusePairTagged{A: src.A[1:1]}
			mustCopy(t, &dst, src)
			assertInts(t, "src.A", src.A, 1, 2, 3)
			assertInts(t, "dst.A", dst.A, 1, 2, 3)
		}},
		{"renamed field aliasing a src sibling", func(t *testing.T) {
			src := guardRenamedSrc{Labels: []int{1, 2}, Names: []int{3, 4}}
			dst := guardRenamedDst{Tags: src.Names[:0]}
			mustCopy(t, &dst, &src)
			assertInts(t, "src.Names", src.Names, 3, 4)
			assertInts(t, "dst.Tags", dst.Tags, 1, 2)
		}},
		{"renamed field aliasing a dst sibling", func(t *testing.T) {
			src := guardRenamedSrc{Labels: []int{1, 2}, Names: []int{3, 4}}
			dst := guardRenamedDst{Tags: make([]int, 0, 2)}
			dst.Names = dst.Tags
			mustCopy(t, &dst, &src)
			assertInts(t, "dst.Tags", dst.Tags, 1, 2)
			assertInts(t, "dst.Names", dst.Names, 3, 4)
		}},
		{"dst slice views a src array as large as the src struct", func(t *testing.T) {
			src := guardArrSrc{A: [4]int{1, 2, 3, 4}}
			dst := guardSliceDst{A: src.A[:0]}
			mustCopy(t, &dst, &src)
			assertInts(t, "dst.A", dst.A, 1, 2, 3, 4)
			if sameArray(dst.A, src.A[:]) {
				t.Error("dst.A still shares src.A")
			}
		}},
		{"reused element slice aliasing its own src element", func(t *testing.T) {
			src := guardElems{Items: []reuseInner{{A: append(make([]int, 0, 8), 1, 2)}}}
			dst := guardElems{Items: []reuseInner{{A: src.Items[0].A[1:1]}}}
			mustCopy(t, &dst, &src)
			assertInts(t, "src.Items[0].A", src.Items[0].A, 1, 2)
			assertInts(t, "dst.Items[0].A", dst.Items[0].A, 1, 2)
		}},
		{"dst struct inside the src struct", func(t *testing.T) {
			o := guardOuter{A: []int{1, 2, 3}}
			o.Inner.A = o.A[:0]
			mustCopy(t, &o.Inner, &o)
			assertInts(t, "o.A", o.A, 1, 2, 3)
			assertInts(t, "o.Inner.A", o.Inner.A, 1, 2, 3)
			if sameArray(o.A, o.Inner.A) {
				t.Error("o.Inner.A still shares o.A")
			}
		}},
		{"copier repoints a dst slice into src after the guard", func(t *testing.T) {
			RegisterCopier(func(dst, src *guardRepoint) error { *dst.P = (*src.P)[1:1]; return nil })
			t.Cleanup(func() {
				customRegistry.Delete(customKey{reflect.TypeFor[guardRepoint](), reflect.TypeFor[guardRepoint]()})
			})
			src := guardRepointHolder{S: append(make([]int, 0, 8), 1, 2, 3)}
			src.X.P = &src.S
			dst := guardRepointHolder{}
			dst.X.P = &dst.S
			mustCopy(t, &dst, &src)
			assertInts(t, "src.S", src.S, 1, 2, 3)
			assertInts(t, "dst.S", dst.S, 1, 2, 3)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, tt.run)
	}
}
