package fastcopier

import (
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
