package fastcopier

import (
	"reflect"
	"testing"
)

type revTG struct {
	A int
	B int `fastcopier:"-"`
}

type revHasArr struct{ Arr [2]revTG }

type revUbase struct {
	S []int
	n int
}

type revEUP struct {
	*revUbase
	X int
}

func TestReviewTagsInsideArrays(t *testing.T) {
	t.Run("struct with array field", func(t *testing.T) {
		src := revHasArr{Arr: [2]revTG{{1, 2}, {3, 4}}}
		var dst revHasArr
		if err := Copy(&dst, &src); err != nil {
			t.Fatal(err)
		}
		if want := (revHasArr{Arr: [2]revTG{{1, 0}, {3, 0}}}); dst != want {
			t.Fatalf("dst = %+v, want %+v", dst, want)
		}
	})
	t.Run("slice of arrays", func(t *testing.T) {
		src := [][2]revTG{{{1, 2}, {3, 4}}}
		var dst [][2]revTG
		if err := Copy(&dst, &src); err != nil {
			t.Fatal(err)
		}
		if want := [2]revTG{{1, 0}, {3, 0}}; len(dst) != 1 || dst[0] != want {
			t.Fatalf("dst = %+v, want %+v", dst, want)
		}
	})
	t.Run("array of arrays top level", func(t *testing.T) {
		src := [][1][2]revTG{{[2]revTG{{1, 2}, {3, 4}}}}
		var dst [][1][2]revTG
		if err := Copy(&dst, &src); err != nil {
			t.Fatal(err)
		}
		if dst[0][0][1].B != 0 || dst[0][0][1].A != 3 {
			t.Fatalf("dst = %+v", dst)
		}
	})
}

func TestReviewUnexportedEmbeddedPointer(t *testing.T) {
	mk := func() revEUP { return revEUP{&revUbase{[]int{1}, 2}, 3} }
	t.Run("struct", func(t *testing.T) {
		var dst revEUP
		src := mk()
		if err := Copy(&dst, &src); err != nil {
			t.Fatal(err)
		}
		if dst.X != 3 || dst.revUbase != src.revUbase {
			t.Fatalf("dst = %+v, want X 3 and the unexported pointer shared", dst)
		}
	})
	t.Run("slice", func(t *testing.T) {
		var dst []revEUP
		src := []revEUP{mk()}
		if err := Copy(&dst, &src); err != nil {
			t.Fatal(err)
		}
		if len(dst) != 1 || dst[0].X != 3 || dst[0].revUbase != src[0].revUbase {
			t.Fatalf("dst = %+v, want X 3 and the unexported pointer shared", dst)
		}
	})
	t.Run("map to struct", func(t *testing.T) {
		var dst revEUP
		src := map[string]any{"X": 3, "S": []int{1}}
		if err := Copy(&dst, &src); err != nil {
			t.Fatal(err)
		}
		if dst.X != 3 || dst.revUbase != nil {
			t.Fatalf("dst = %+v", dst)
		}
	})
	t.Run("struct to map", func(t *testing.T) {
		dst := map[string]any{}
		src := mk()
		if err := Copy(&dst, &src); err != nil {
			t.Fatal(err)
		}
		if _, ok := dst["S"]; ok || dst["X"] != 3 {
			t.Fatalf("dst = %v", dst)
		}
	})
}

type revReuseWhole struct {
	M map[string]int
	S []int
	P *int
}

// The tagged field forces the field-by-field path.
type revReuseTagged struct {
	M map[string]int
	S []int
	P *int
	T int `fastcopier:"-"`
}

func TestReviewDstReuse(t *testing.T) {
	cases := []struct {
		name       string
		run        func(m map[string]int, s []int, p *int, srcP *int) (map[string]int, []int, *int, error)
		wantMap    map[string]int
		wantOldPtr int  // value of the old dst pointee afterwards
		wantNewPtr bool // dst.P still points at the old pointee
	}{
		{
			name: "assignWhole",
			run: func(m map[string]int, s []int, p, srcP *int) (map[string]int, []int, *int, error) {
				dst := revReuseWhole{M: m, S: s, P: p}
				src := revReuseWhole{M: map[string]int{"new": 1}, S: []int{1}, P: srcP}
				err := Copy(&dst, &src)
				return dst.M, dst.S, dst.P, err
			},
			wantMap:    map[string]int{"new": 1},
			wantOldPtr: 2,
			wantNewPtr: false,
		},
		{
			name: "field-by-field",
			run: func(m map[string]int, s []int, p, srcP *int) (map[string]int, []int, *int, error) {
				dst := revReuseTagged{M: m, S: s, P: p}
				src := revReuseTagged{M: map[string]int{"new": 1}, S: []int{1}, P: srcP}
				err := Copy(&dst, &src)
				return dst.M, dst.S, dst.P, err
			},
			wantMap:    map[string]int{"new": 1},
			wantOldPtr: 2,
			wantNewPtr: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			one, old := 1, 2
			m, s, p, err := tc.run(map[string]int{"old": 9}, []int{7, 7, 7}, &old, &one)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(m, tc.wantMap) {
				t.Errorf("map = %v, want %v", m, tc.wantMap)
			}
			if !reflect.DeepEqual(s, []int{1}) {
				t.Errorf("slice = %v, want [1]", s)
			}
			if p == &one {
				t.Error("dst pointer aliases src pointee")
			}
			if (p == &old) != tc.wantNewPtr || old != tc.wantOldPtr || *p != 1 {
				t.Errorf("pointer reuse = %v (want %v), old pointee = %d (want %d), *dst = %d",
					p == &old, tc.wantNewPtr, old, tc.wantOldPtr, *p)
			}
		})
	}
}

type revReuseDeep struct {
	PS []*int
	MP map[string]*int
	T  int `fastcopier:"-"`
}

func TestCopyReplacesNestedDstPointers(t *testing.T) {
	oldA, oldB, one := 5, 6, 1
	dst := revReuseDeep{PS: []*int{&oldA}, MP: map[string]*int{"old": &oldB}}
	src := revReuseDeep{PS: []*int{&one}, MP: map[string]*int{"new": &one}}
	if err := Copy(&dst, &src); err != nil {
		t.Fatal(err)
	}
	if oldA != 5 || oldB != 6 {
		t.Errorf("old pointees mutated: %d, %d", oldA, oldB)
	}
	if len(dst.PS) != 1 || dst.PS[0] == &oldA || dst.PS[0] == &one || *dst.PS[0] != 1 {
		t.Errorf("slice elem = %v", dst.PS)
	}
	if _, ok := dst.MP["old"]; ok || len(dst.MP) != 1 || dst.MP["new"] == &one || *dst.MP["new"] != 1 {
		t.Errorf("map = %v", dst.MP)
	}
}

func TestCopyTopLevelReplacesDst(t *testing.T) {
	t.Run("map", func(t *testing.T) {
		dst := map[string]int{"old": 9}
		if err := Copy(&dst, &map[string]int{"new": 1}); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(dst, map[string]int{"new": 1}) {
			t.Errorf("dst = %v", dst)
		}
	})
	t.Run("pointer", func(t *testing.T) {
		old, one := 2, 1
		dst := &old
		src := &one
		if err := Copy(&dst, &src); err != nil {
			t.Fatal(err)
		}
		if old != 2 || dst == &old || dst == &one || *dst != 1 {
			t.Errorf("old = %d, dst aliases = %v/%v, *dst = %d", old, dst == &old, dst == &one, *dst)
		}
	})
	t.Run("value into pointer field", func(t *testing.T) {
		type In struct{ V int }
		type S struct {
			I In
			T int `fastcopier:"-"`
		}
		type D struct {
			I *In
			T int `fastcopier:"-"`
		}
		old := &In{V: 2}
		dst := D{I: old}
		if err := Copy(&dst, &S{I: In{V: 1}}); err != nil {
			t.Fatal(err)
		}
		if old.V != 2 || dst.I == old || dst.I.V != 1 {
			t.Errorf("old = %d, dst.I = %v", old.V, dst.I)
		}
	})
}

func TestMergeKeepsDstMapAndPointee(t *testing.T) {
	old := 2
	dst := revReuseTagged{M: map[string]int{"old": 9}, P: &old}
	one := 1
	src := revReuseTagged{M: map[string]int{"new": 1}, P: &one}
	if err := Merge(&dst, &src); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(dst.M, map[string]int{"old": 9, "new": 1}) {
		t.Errorf("map = %v, want merged", dst.M)
	}
	if dst.P != &old || old != 1 {
		t.Errorf("merge should write through dst pointer: same=%v old=%d", dst.P == &old, old)
	}
}
