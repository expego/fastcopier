package genrt_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/expego/fastcopier"
	"github.com/expego/fastcopier/genrt"
)

func TestSliceHelpersReuseOnlyWhenAllowed(t *testing.T) {
	for _, c := range []struct {
		dst, src      []int
		reuse, reused bool
	}{
		{make([]int, 1, 4), []int{1, 2}, true, true},
		{make([]int, 1, 4), []int{1, 2}, false, false},
		{make([]int, 1), []int{1, 2}, true, false},
		{nil, []int{}, true, false},
	} {
		made, flat := genrt.MakeSlice(c.dst, len(c.src), c.reuse), c.dst
		genrt.CopyFlat(&flat, c.src, c.reuse)
		if !reflect.DeepEqual(flat, c.src) || made == nil || len(made) != len(c.src) {
			t.Errorf("%+v: CopyFlat gave %v, MakeSlice %v", c, flat, made)
		}
		if genrt.SlicesOverlap(flat, c.dst) != c.reused || genrt.SlicesOverlap(made, c.dst) != c.reused {
			t.Errorf("%+v: want dst's array reused: %v", c, c.reused)
		}
	}
	s := []int{1}
	if genrt.CopyFlat(&s, nil, true); s != nil || genrt.ClonePtr[int](nil) != nil || genrt.CloneMap[map[int]int](nil) != nil {
		t.Error("a nil src must give nil")
	}
}

func TestCopyMap_NilEmptyAndCycle(t *testing.T) {
	self := map[string]any{}
	self["x"] = self
	c := genrt.AcquireContext()
	dst := map[string]any{"old": 1}
	if err := genrt.CopyMap(c, &dst, self, true); !errors.Is(err, fastcopier.ErrCircularReference) || dst["old"] != 1 {
		t.Errorf("error policy: dst %v, err %v", dst, err)
	}
	genrt.ReleaseContext(c)
	c = genrt.AcquireContext()
	c.CircularRef = fastcopier.CircularRefSkip
	if err := genrt.CopyMap(c, &dst, self, true); err != nil || !reflect.DeepEqual(dst, map[string]any{"x": map[string]any(nil)}) {
		t.Errorf("skip policy: dst %v, err %v", dst, err)
	}
	genrt.ReleaseContext(c)
	for _, src := range []map[string]any{nil, {}} {
		dst := map[string]any{"old": 1}
		if err := genrt.CopyMap(nil, &dst, src, false); err != nil || !reflect.DeepEqual(dst, src) {
			t.Errorf("src %#v: dst %#v, err %v", src, dst, err)
		}
	}
}
