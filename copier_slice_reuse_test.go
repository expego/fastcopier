package fastcopier

import (
	"fmt"
	"reflect"
	"testing"
	"unsafe"
)

type reuseProfile struct {
	Name string
	Age  int
}

type reuseNested struct {
	ID      int
	Profile reuseProfile
	Tags    []string
	Scores  []int
}

type reuseOuter struct {
	Name   string
	Nested reuseNested
	Items  []reuseProfile
}

type reuseTagged struct {
	Tags []string `fastcopier:"tags"`
	N    int
}

func newReuseNested() reuseNested {
	return reuseNested{ID: 1, Profile: reuseProfile{Name: "a", Age: 2},
		Tags: []string{"x", "y", "z"}, Scores: []int{1, 2, 3, 4, 5}}
}

func newReuseOuter() reuseOuter {
	return reuseOuter{Name: "o", Nested: newReuseNested(), Items: []reuseProfile{{Name: "i", Age: 1}, {Name: "j"}}}
}

func sameArray[T any](a, b []T) bool {
	return cap(a) > 0 && cap(b) > 0 && unsafe.SliceData(a) == unsafe.SliceData(b)
}

func TestCopy_RepeatedCopyIntoSameDstDoesNotAllocate(t *testing.T) {
	if raceEnabled {
		t.Skip("sync.Pool drops items under -race")
	}
	nested, outer, tagged := newReuseNested(), newReuseOuter(), reuseTagged{Tags: []string{"a", "b"}, N: 1}
	slice := []string{"a", "b", "c"}
	holder := reuseHolder{Items: []reusePair{{A: []int{1, 2}, B: []int{3}}, {A: []int{4}}}}
	var dHolder reuseHolder
	var dNested reuseNested
	var dOuter reuseOuter
	var dTagged reuseTagged
	var dSlice []string

	tests := []struct {
		name string
		copy func() error
	}{
		{"same-type struct with slices", func() error { return Copy(&dNested, &nested) }},
		{"slices inside a nested struct", func() error { return Copy(&dOuter, &outer) }},
		{"tagged struct (field-by-field path)", func() error { return Copy(&dTagged, &tagged) }},
		{"top-level slice", func() error { return Copy(&dSlice, &slice) }},
		{"slices inside struct elements of a slice field", func() error { return Copy(&dHolder, &holder) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.copy(); err != nil {
				t.Fatal(err)
			}
			allocs := testing.AllocsPerRun(100, func() {
				if err := tt.copy(); err != nil {
					t.Fatal(err)
				}
			})
			if allocs != 0 {
				t.Errorf("allocs per Copy = %v, want 0", allocs)
			}
		})
	}
}

func TestCopy_ReusesDstSliceArrayWhenItDoesNotOverlapSrc(t *testing.T) {
	src := newReuseOuter()
	dst := reuseOuter{Nested: reuseNested{Tags: make([]string, 0, 8), Scores: make([]int, 0, 8)},
		Items: make([]reuseProfile, 0, 8)}
	oldTags, oldScores, oldItems := dst.Nested.Tags, dst.Nested.Scores, dst.Items

	if err := Copy(&dst, &src); err != nil {
		t.Fatal(err)
	}
	if !sameArray(dst.Nested.Tags, oldTags) || !sameArray(dst.Nested.Scores, oldScores) || !sameArray(dst.Items, oldItems) {
		t.Error("dst slices got new arrays; want dst's existing arrays reused")
	}
	if len(dst.Nested.Tags) != 3 || dst.Nested.Tags[2] != "z" || len(dst.Items) != 2 || dst.Items[1].Name != "j" {
		t.Errorf("wrong contents: %+v", dst)
	}
}

func TestCopy_DstSharingSrcArrayGetsItsOwnCopy(t *testing.T) {
	tests := []struct {
		name  string
		check func(t *testing.T)
	}{
		{"top-level slice", func(t *testing.T) {
			src := []int{1, 2, 3}
			dst := src
			mustCopy(t, &dst, &src)
			assertIndependent(t, dst, src)
		}},
		{"dst is a sub-slice of src", func(t *testing.T) {
			src := []int{1, 2, 3, 4}
			dst := src[1:2]
			mustCopy(t, &dst, &src)
			if src[1] != 2 || src[2] != 3 {
				t.Fatalf("src was overwritten: %v", src)
			}
			assertIndependent(t, dst, src)
		}},
		{"dst is src truncated to zero length", func(t *testing.T) {
			src := []int{1, 2}
			dst := src[:0]
			mustCopy(t, &dst, &src)
			assertIndependent(t, dst, src)
		}},
		{"tagged struct (field-by-field path)", func(t *testing.T) {
			src := reuseTagged{Tags: []string{"a", "b"}}
			dst := src
			mustCopy(t, &dst, &src)
			assertIndependent(t, dst.Tags, src.Tags)
		}},
		{"same-type struct (whole-struct path)", func(t *testing.T) {
			src := newReuseNested()
			dst := src
			mustCopy(t, &dst, &src)
			assertIndependent(t, dst.Tags, src.Tags)
			assertIndependent(t, dst.Scores, src.Scores)
		}},
		{"slice inside a nested struct", func(t *testing.T) {
			src := newReuseOuter()
			dst := src
			mustCopy(t, &dst, &src)
			assertIndependent(t, dst.Nested.Tags, src.Nested.Tags)
			assertIndependent(t, dst.Items, src.Items)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, tt.check)
	}
}

func mustCopy(t *testing.T, dst, src any) {
	t.Helper()
	if err := Copy(dst, src); err != nil {
		t.Fatal(err)
	}
}

func assertIndependent[T any](t *testing.T, dst, src []T) {
	t.Helper()
	if len(dst) != len(src) {
		t.Fatalf("len(dst) = %d, want %d", len(dst), len(src))
	}
	if sameArray(dst, src) {
		t.Error("dst shares its array with src")
	}
	if cap(dst) > 0 && cap(src) > 0 {
		dEnd := uintptr(unsafe.Pointer(unsafe.SliceData(dst))) + uintptr(cap(dst))*unsafe.Sizeof(dst[:1][0])
		sStart := uintptr(unsafe.Pointer(unsafe.SliceData(src)))
		sEnd := sStart + uintptr(cap(src))*unsafe.Sizeof(src[:1][0])
		dStart := uintptr(unsafe.Pointer(unsafe.SliceData(dst)))
		if dStart < sEnd && sStart < dEnd {
			t.Error("dst's capacity overlaps src's array")
		}
	}
}

func TestCopy_SliceReuseEdgeCases(t *testing.T) {
	tests := []struct {
		name  string
		check func(t *testing.T)
	}{
		{"dst views a src array", func(t *testing.T) {
			src := [3]int{1, 2, 3}
			dst := src[:]
			mustCopy(t, &dst, &src)
			assertIndependent(t, dst, src[:])
		}},
		{"empty src whose capacity dst shares", func(t *testing.T) {
			src := make([]int, 0, 4)
			dst := src[:0]
			mustCopy(t, &dst, &src)
			if dst == nil {
				t.Fatal("dst became nil; want empty non-nil")
			}
			assertIndependent(t, dst, src)
		}},
		{"IgnoreNonCopyableTypes keeps copying correctly", func(t *testing.T) {
			src := newReuseOuter()
			dst := reuseOuter{Nested: reuseNested{Tags: make([]string, 0, 8)}}
			if err := Copy(&dst, &src, WithIgnoreNonCopyableTypes(true)); err != nil {
				t.Fatal(err)
			}
			if len(dst.Nested.Tags) != 3 || dst.Nested.Tags[2] != "z" {
				t.Errorf("Tags = %v", dst.Nested.Tags)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, tt.check)
	}
}

type reuseArrayField struct {
	A [1]*int
	N int
	M int
}

type reuseArrayLast struct {
	N int
	A [1]*int
}

func TestCopy_ArrayFieldsAreNotTreatedAsSlices(t *testing.T) {
	x := 1
	src := reuseArrayField{A: [1]*int{&x}, N: 5, M: 6}
	dst := reuseArrayField{N: 100, M: 200}
	mustCopy(t, &dst, &src)
	if dst.N != 5 || dst.M != 6 || dst.A[0] == nil || *dst.A[0] != 1 {
		t.Errorf("dst = {A:%v N:%d M:%d}, want {A:[&1] N:5 M:6}", dst.A, dst.N, dst.M)
	}

	srcLast := reuseArrayLast{N: 5, A: [1]*int{&x}}
	dsts := make([]reuseArrayLast, 2)
	mustCopy(t, &dsts[0], &srcLast)
	if dsts[0].N != 5 || dsts[1] != (reuseArrayLast{}) {
		t.Errorf("dsts = %+v, want [{N:5 …} {}] (neighbour untouched)", dsts)
	}
}

type reusePair struct{ A, B []int }

type reusePairTagged struct {
	A []int `fastcopier:"a"`
	B []int
}

type reuseInner struct{ A []int }

type reuseWrapped struct {
	Inner reuseInner
	B     []int
}

func TestCopy_DstSharingAnotherSliceIsNotWrittenThrough(t *testing.T) {
	tests := []struct {
		name  string
		check func(t *testing.T)
	}{
		{"dst.A shares src.B (whole-struct path)", func(t *testing.T) {
			src := reusePair{A: []int{1, 2, 3}, B: []int{7, 8, 9}}
			dst := reusePair{A: src.B[:0:3]}
			mustCopy(t, &dst, &src)
			assertInts(t, "src.B", src.B, 7, 8, 9)
			assertInts(t, "dst.A", dst.A, 1, 2, 3)
			assertInts(t, "dst.B", dst.B, 7, 8, 9)
		}},
		{"dst.A shares src.B (field-by-field path)", func(t *testing.T) {
			src := reusePairTagged{A: []int{1, 2, 3}, B: []int{7, 8, 9}}
			dst := reusePairTagged{A: src.B[:0:3]}
			mustCopy(t, &dst, &src)
			assertInts(t, "src.B", src.B, 7, 8, 9)
			assertInts(t, "dst.A", dst.A, 1, 2, 3)
		}},
		{"dst.A and dst.B share one array (whole-struct path)", func(t *testing.T) {
			src := reusePair{A: []int{1, 2, 3}, B: []int{7, 8, 9}}
			dst := reusePair{A: make([]int, 0, 3)}
			dst.B = dst.A
			mustCopy(t, &dst, &src)
			assertInts(t, "dst.A", dst.A, 1, 2, 3)
			assertInts(t, "dst.B", dst.B, 7, 8, 9)
		}},
		{"dst.A and dst.B share one array (field-by-field path)", func(t *testing.T) {
			src := reusePairTagged{A: []int{1, 2, 3}, B: []int{7, 8, 9}}
			dst := reusePairTagged{A: make([]int, 0, 3)}
			dst.B = dst.A
			mustCopy(t, &dst, &src)
			assertInts(t, "dst.A", dst.A, 1, 2, 3)
			assertInts(t, "dst.B", dst.B, 7, 8, 9)
		}},
		{"nested dst slice shares a top-level src slice", func(t *testing.T) {
			src := reuseWrapped{Inner: reuseInner{A: []int{1, 2, 3}}, B: []int{7, 8, 9}}
			dst := reuseWrapped{Inner: reuseInner{A: src.B[:0:3]}}
			mustCopy(t, &dst, &src)
			assertInts(t, "src.B", src.B, 7, 8, 9)
			assertInts(t, "dst.Inner.A", dst.Inner.A, 1, 2, 3)
		}},
		{"Merge does not write through a shared array", func(t *testing.T) {
			src := reusePair{A: []int{1, 2, 3}, B: []int{7, 8, 9}}
			dst := reusePair{A: src.B[:0:3]}
			if err := Merge(&dst, &src); err != nil {
				t.Fatal(err)
			}
			assertInts(t, "src.B", src.B, 7, 8, 9)
			assertInts(t, "dst.A", dst.A, 1, 2, 3)
		}},
		{"more shared dst arrays than the guard tracks", func(t *testing.T) {
			fields := make([]reflect.StructField, maxBlockedSpans+2)
			for i := range fields {
				fields[i] = reflect.StructField{Name: fmt.Sprintf("S%d", i), Type: reflect.TypeOf([]int(nil))}
			}
			typ := reflect.StructOf(fields)
			src, dst := reflect.New(typ), reflect.New(typ)
			shared := make([]int, 0, 1)
			for i := range fields {
				src.Elem().Field(i).Set(reflect.ValueOf([]int{i}))
				dst.Elem().Field(i).Set(reflect.ValueOf(shared))
			}
			mustCopy(t, dst.Interface(), src.Interface())
			for i := range fields {
				assertInts(t, fields[i].Name, dst.Elem().Field(i).Interface().([]int), i)
			}
		}},
		{"src passed by value", func(t *testing.T) {
			src := reusePair{A: []int{1, 2, 3}, B: []int{7, 8, 9}}
			dst := reusePair{A: src.B[:0:3]}
			if err := Copy(&dst, src); err != nil {
				t.Fatal(err)
			}
			assertInts(t, "src.B", src.B, 7, 8, 9)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, tt.check)
	}
}

func assertInts(t *testing.T, name string, got []int, want ...int) {
	t.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("%s = %v, want %v", name, got, want)
	}
}

type reuseHolder struct {
	Items []reusePair
	Fixed [1]reusePair
}

func TestCopy_StructElementsUnderStructRootAreGuarded(t *testing.T) {
	tests := []struct {
		name  string
		check func(t *testing.T)
	}{
		{"dst element A and B share one array", func(t *testing.T) {
			shared := make([]int, 4)
			dst := reuseHolder{Items: []reusePair{{A: shared[:2], B: shared[:2]}}}
			src := reuseHolder{Items: []reusePair{{A: []int{1, 2}, B: []int{3, 4}}}}
			mustCopy(t, &dst, &src)
			assertInts(t, "dst.Items[0].A", dst.Items[0].A, 1, 2)
			assertInts(t, "dst.Items[0].B", dst.Items[0].B, 3, 4)
		}},
		{"dst element A shares src element B", func(t *testing.T) {
			sA, sB := []int{1, 2}, []int{3, 4}
			dst := reuseHolder{Items: []reusePair{{A: sB[:0]}}}
			src := reuseHolder{Items: []reusePair{{A: sA, B: sB}}}
			mustCopy(t, &dst, &src)
			assertInts(t, "src B", sB, 3, 4)
			assertInts(t, "dst.Items[0].A", dst.Items[0].A, 1, 2)
		}},
		{"array element A shares src element B", func(t *testing.T) {
			sA, sB := []int{1, 2}, []int{3, 4}
			dst := reuseHolder{Fixed: [1]reusePair{{A: sB[:0]}}}
			src := reuseHolder{Fixed: [1]reusePair{{A: sA, B: sB}}}
			mustCopy(t, &dst, &src)
			assertInts(t, "src B", sB, 3, 4)
			assertInts(t, "dst.Fixed[0].A", dst.Fixed[0].A, 1, 2)
		}},
		{"root guard still applies after the elements", func(t *testing.T) {
			type rooted struct {
				Items []reusePair
				A, B  []int
			}
			src := rooted{Items: []reusePair{{A: []int{1}}}, A: []int{5, 6}, B: []int{7, 8}}
			dst := rooted{A: src.B[:0:2]}
			mustCopy(t, &dst, &src)
			assertInts(t, "src.B", src.B, 7, 8)
			assertInts(t, "dst.A", dst.A, 5, 6)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, tt.check)
	}
}

type reuseSecret struct {
	Name   string
	secret int
	Tags   []string
}

func TestCopy_OntoItselfKeepsData(t *testing.T) {
	tests := []struct {
		name  string
		check func(t *testing.T)
	}{
		{"top-level slice", func(t *testing.T) {
			s := []int{1, 2, 3}
			mustCopy(t, &s, &s)
			assertInts(t, "s", s, 1, 2, 3)
		}},
		{"tagged struct (field-by-field path)", func(t *testing.T) {
			x := reuseTagged{Tags: []string{"a", "b"}, N: 1}
			mustCopy(t, &x, &x)
			if fmt.Sprint(x.Tags) != "[a b]" || x.N != 1 {
				t.Errorf("x = %+v", x)
			}
		}},
		{"same-type struct with slices", func(t *testing.T) {
			x := newReuseOuter()
			mustCopy(t, &x, &x)
			if fmt.Sprint(x) != fmt.Sprint(newReuseOuter()) {
				t.Errorf("x = %+v", x)
			}
		}},
		{"slice of structs with slices", func(t *testing.T) {
			s := []reusePair{{A: []int{1}, B: []int{2}}}
			mustCopy(t, &s, &s)
			assertInts(t, "s[0].A", s[0].A, 1)
			assertInts(t, "s[0].B", s[0].B, 2)
		}},
		{"Merge onto itself", func(t *testing.T) {
			x := reusePair{A: []int{1}, B: []int{2}}
			if err := Merge(&x, &x); err != nil {
				t.Fatal(err)
			}
			assertInts(t, "x.A", x.A, 1)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, tt.check)
	}
}

func TestCopy_UnexportedScalarsNextToSlicesStillCopied(t *testing.T) {
	var dst reuseSecret
	mustCopy(t, &dst, &reuseSecret{Name: "n", secret: 7, Tags: []string{"a"}})
	if dst.secret != 7 || dst.Name != "n" || len(dst.Tags) != 1 {
		t.Errorf("dst = %+v, want secret kept as before this change", dst)
	}
}
