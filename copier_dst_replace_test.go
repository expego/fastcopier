package fastcopier

import (
	"reflect"
	"testing"
)

type uBase struct {
	S []int
	n int
}

type eUP struct {
	*uBase
	X int
}

func TestUnexportedEmbeddedPointer(t *testing.T) {
	mk := func() eUP { return eUP{&uBase{[]int{1}, 2}, 3} }
	t.Run("struct", func(t *testing.T) {
		var dst eUP
		src := mk()
		if err := Copy(&dst, &src); err != nil {
			t.Fatal(err)
		}
		if dst.X != 3 || dst.uBase != src.uBase {
			t.Fatalf("dst = %+v, want X 3 and the unexported pointer shared", dst)
		}
	})
	t.Run("nil pointer", func(t *testing.T) {
		var dst eUP
		if err := Copy(&dst, &eUP{X: 3}); err != nil || dst.X != 3 || dst.uBase != nil {
			t.Fatalf("dst = %+v, err = %v", dst, err)
		}
	})
	t.Run("slice", func(t *testing.T) {
		var dst []eUP
		src := []eUP{mk()}
		if err := Copy(&dst, &src); err != nil {
			t.Fatal(err)
		}
		if len(dst) != 1 || dst[0].X != 3 || dst[0].uBase != src[0].uBase {
			t.Fatalf("dst = %+v, want X 3 and the unexported pointer shared", dst)
		}
	})
	t.Run("map to struct", func(t *testing.T) {
		var dst eUP
		src := map[string]any{"X": 3, "S": []int{1}}
		if err := Copy(&dst, &src); err != nil {
			t.Fatal(err)
		}
		if dst.X != 3 || dst.uBase != nil {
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

type dstReuseWhole struct {
	M map[string]int
	S []int
	P *int
}

// The tagged field forces the field-by-field path.
type dstReuseTagged struct {
	M map[string]int
	S []int
	P *int
	T int `fastcopier:"-"`
}

func TestDstReuse(t *testing.T) {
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
				dst := dstReuseWhole{M: m, S: s, P: p}
				src := dstReuseWhole{M: map[string]int{"new": 1}, S: []int{1}, P: srcP}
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
				dst := dstReuseTagged{M: m, S: s, P: p}
				src := dstReuseTagged{M: map[string]int{"new": 1}, S: []int{1}, P: srcP}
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

type dstReuseDeep struct {
	PS []*int
	MP map[string]*int
	T  int `fastcopier:"-"`
}

func TestCopyReplacesNestedDstPointers(t *testing.T) {
	oldA, oldB, one := 5, 6, 1
	dst := dstReuseDeep{PS: []*int{&oldA}, MP: map[string]*int{"old": &oldB}}
	src := dstReuseDeep{PS: []*int{&one}, MP: map[string]*int{"new": &one}}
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
	dst := dstReuseTagged{M: map[string]int{"old": 9}, P: &old}
	one := 1
	src := dstReuseTagged{M: map[string]int{"new": 1}, P: &one}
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
