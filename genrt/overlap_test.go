package genrt

import "testing"

type overlapRec struct{ A [4]int }

func TestSlicesOverlap(t *testing.T) {
	arr := make([]int, 10)
	other := make([]int, 10)
	var nilS []int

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
		{"zero-size elements", SlicesOverlap(make([]struct{}, 3), make([]struct{}, 3)), false},
	}
	recs := make([]overlapRec, 3)
	inner := recs[1].A[:]
	rec := overlapRec{}
	cases = append(cases,
		struct {
			name string
			got  bool
			want bool
		}{"mixed: int slice inside struct array", MixedSlicesOverlap(recs, inner), true},
		struct {
			name string
			got  bool
			want bool
		}{"mixed: unrelated arrays", MixedSlicesOverlap(make([]overlapRec, 3), arr), false},
		struct {
			name string
			got  bool
			want bool
		}{"mixed: nil", MixedSlicesOverlap(recs, nilS), false},
	)
	if !PointsInto(inner[3:], &rec, &recs[1]) || !PointsInto(rec.A[:0], &rec, &recs[1]) || PointsInto(arr, &rec, &recs[1]) {
		t.Error("PointsInto must report slices of an array field of dst or src, and only those")
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, c.got, c.want)
		}
	}
}

func TestSlicesOverlapNoAlloc(t *testing.T) {
	a, b := make([]int, 8), make([]int, 8)
	s := make([]string, 8)
	if n := testing.AllocsPerRun(100, func() { _ = SlicesOverlap(a, b); _ = MixedSlicesOverlap(a, s) }); n != 0 {
		t.Errorf("allocs = %v, want 0", n)
	}
}

func BenchmarkSlicesOverlap(bm *testing.B) {
	a, b := make([]int, 8), make([]int, 8)
	bm.ReportAllocs()
	for bm.Loop() {
		_ = SlicesOverlap(a, b)
	}
}
