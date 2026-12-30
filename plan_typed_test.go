package fastcopier

import (
	"math"
	"slices"
	"testing"
)

func TestTypedSlice_Semantics(t *testing.T) {
	src := []string{"a", "b", "c"}

	var fresh []string
	if err := Copy(&fresh, &src); err != nil || !slices.Equal(fresh, src) {
		t.Fatalf("fresh copy = %v, %v", fresh, err)
	}
	src[0] = "x"
	if fresh[0] != "a" {
		t.Fatal("dst aliases src")
	}

	reuse := make([]string, 1, 8)
	arr := &reuse[0]
	if err := Copy(&reuse, &src); err != nil || !slices.Equal(reuse, src) || &reuse[0] != arr {
		t.Fatalf("dst array not reused: %v %v", reuse, err)
	}

	both := src[:2:3]
	if err := Copy(&both, &src); err != nil || !slices.Equal(both, src) || &both[0] == &src[0] {
		t.Fatal("overlapping dst array must not be reused")
	}

	empty := []int{}
	var dstEmpty []int
	if err := Copy(&dstEmpty, &empty); err != nil || dstEmpty == nil {
		t.Fatal("empty source must stay non-nil")
	}
	var nilSrc []int
	dstFull := []int{1}
	if err := Copy(&dstFull, &nilSrc); err != nil || dstFull != nil {
		t.Fatal("nil source must zero dst")
	}
}

func TestTypedMap_Semantics(t *testing.T) {
	src := map[string]int{"a": 1, "b": 2}
	var dst map[string]int
	if err := Copy(&dst, &src); err != nil || len(dst) != 2 || dst["b"] != 2 {
		t.Fatalf("copy = %v, %v", dst, err)
	}
	src["a"] = 9
	if dst["a"] != 1 {
		t.Fatal("dst aliases src")
	}

	keep := map[string]int{"z": 5}
	if err := Merge(&keep, &src); err != nil || keep["z"] != 5 || keep["a"] != 9 {
		t.Fatalf("merge must keep existing entries: %v %v", keep, err)
	}
	replaced := map[string]int{"z": 5}
	if err := Copy(&replaced, &src); err != nil || len(replaced) != 2 {
		t.Fatalf("copy must replace: %v %v", replaced, err)
	}
}

func TestFloat32KeepsSignalingNaN(t *testing.T) {
	type named float32
	const bits = 0x7f800001
	src := []float32{math.Float32frombits(bits)}
	var dst []named
	mustCopy(t, &dst, &src)
	var fields struct {
		F float32
		P *float32
	}
	mustCopy(t, &fields, struct{ F, P float32 }{src[0], src[0]})
	for i, f := range []float32{float32(dst[0]), fields.F, *fields.P} {
		if got := math.Float32bits(f); got != bits {
			t.Errorf("copy %d: bits = %#x, want %#x", i, got, bits)
		}
	}
}
