package fastcopier

import (
	"reflect"
	"testing"
)

type keepElem struct {
	A    int
	Data any
	Skip int `fastcopier:"-"`
}

type keepNode struct {
	A    int
	Skip int `fastcopier:"-"`
	Kids []keepNode
}

type keepHolder struct {
	E keepElem
	N keepNode
}

// Fields a copy does not write keep dst's value, including inside reused slice and array elements.
func TestCopyKeepsUnwrittenFields(t *testing.T) {
	e := func(a int, data any, skip int) keepElem { return keepElem{a, data, skip} }
	kids := []keepNode{{A: 7}}
	type forest struct { // no tags, so only the differing types make a new array start with dst's elements
		Note int
		Kids []SelfNode
	}
	type flatIn struct {
		E fpFlatSkip
		L []int
	}
	trees := []SelfNode{{V: []int{1}}}
	cases := []struct {
		name           string
		dst, src, want any
	}{
		{"slice of any elements", &[]keepElem{e(1, "x", 71), e(2, 2, 72)}, &[]keepElem{e(10, "y", 999), e(20, 20, 998)},
			&[]keepElem{e(10, "y", 71), e(20, 20, 72)}},
		{"array of any elements", &[2]keepElem{e(1, "x", 71), e(2, 2, 72)}, &[2]keepElem{e(10, "y", 999), e(20, 20, 998)},
			&[2]keepElem{e(10, "y", 71), e(20, 20, 72)}},
		{"slice of self-referential elements", &[]keepNode{{A: 1, Skip: 61}, {A: 2, Skip: 62}},
			&[]keepNode{{A: 10, Skip: 901, Kids: kids}, {A: 20, Skip: 902}}, &[]keepNode{{A: 10, Skip: 61, Kids: kids}, {A: 20, Skip: 62}}},
		{"array of self-referential elements", &[2]keepNode{{A: 1, Skip: 61}, {A: 2, Skip: 62}},
			&[2]keepNode{{A: 10, Skip: 901, Kids: kids}, {A: 20, Skip: 902}}, &[2]keepNode{{A: 10, Skip: 61, Kids: kids}, {A: 20, Skip: 62}}},
		{"slice of elements that can hold src", &[]forest{{Note: 61}}, &[]SelfNode{{Kids: trees}}, &[]forest{{61, trees}}},
		{"nested struct values", &keepHolder{e(1, "x", 71), keepNode{A: 2, Skip: 62}},
			&keepHolder{e(10, "y", 999), keepNode{A: 20, Skip: 998, Kids: kids}}, &keepHolder{e(10, "y", 71), keepNode{A: 20, Skip: 62, Kids: kids}}},
		{"flat struct", &fpFlatSkip{Skip: 71}, &fpFlatSkip{1, 999, "b"}, &fpFlatSkip{1, 71, "b"}},
		{"flat struct next to a slice", &flatIn{E: fpFlatSkip{Skip: 71}}, &flatIn{fpFlatSkip{1, 999, "b"}, []int{1}}, &flatIn{fpFlatSkip{1, 71, "b"}, []int{1}}},
		{"top-level struct with any", &keepElem{A: 1, Data: "x", Skip: 71}, &keepElem{A: 10, Data: "y", Skip: 999}, &keepElem{A: 10, Data: "y", Skip: 71}},
		{"top-level self-referential struct", &keepNode{A: 1, Skip: 61}, &keepNode{A: 10, Skip: 901, Kids: kids}, &keepNode{A: 10, Skip: 61, Kids: kids}},
	}
	for _, tc := range cases {
		if err := Copy(tc.dst, tc.src); err != nil || !reflect.DeepEqual(tc.dst, tc.want) {
			t.Errorf("%s: got %+v, %v; want %+v", tc.name, tc.dst, err, tc.want)
		}
	}
}
