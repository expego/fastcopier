package fastcopier

import "testing"

func TestSlicesOverlap(t *testing.T) {
	arr := make([]int, 10)
	other := make([]int, 10)
	var nilS []int
	type pair struct{ a, b int32 }
	pairs := make([]pair, 4)

	cases := []struct {
		name string
		got  bool
		want bool
	}{
		{"same slice", SlicesOverlap(arr, arr), true},
		{"disjoint windows by cap", SlicesOverlap(arr[0:2:2], arr[2:4:4]), false},
		{"len-disjoint but cap-overlapping", SlicesOverlap(arr[0:2], arr[2:4]), true},
		{"adjacent", SlicesOverlap(arr[:5:5], arr[5:]), false},
		{"different arrays", SlicesOverlap(arr, other), false},
		{"nil", SlicesOverlap(nilS, arr), false},
		{"empty cap 0", SlicesOverlap(arr[10:], arr), false},
		{"mixed element types", SlicesOverlap(pairs, unsafeFreeInts(pairs)), false},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, c.got, c.want)
		}
	}
}

// unsafeFreeInts returns an unrelated []int so the mixed-type call compiles.
func unsafeFreeInts[T any](_ []T) []int { return make([]int, 4) }

func TestSlicesOverlapNoAlloc(t *testing.T) {
	a, b := make([]int, 8), make([]string, 8)
	if n := testing.AllocsPerRun(100, func() { _ = SlicesOverlap(a, b) }); n != 0 {
		t.Errorf("allocs = %v, want 0", n)
	}
}

func BenchmarkSlicesOverlap(bm *testing.B) {
	a, b := make([]int, 8), make([]string, 8)
	bm.ReportAllocs()
	for bm.Loop() {
		_ = SlicesOverlap(a, b)
	}
}
