package fastcopier

import (
	"errors"
	"reflect"
	"testing"
)

type fwInner struct {
	Vals []int
	Name string
	Skip string `fastcopier:"-"`
}

type fwOuter struct {
	In    fwInner
	P     *fwInner
	Items []fwInner
	M     map[string]fwInner
	Any   any
	Arr   [2]fwInner
}

type fwPlain struct {
	ID   int
	Vals []int
	Tags []string
	Ptr  *fwPlainLeaf
	Map  map[string][]int
	In   fwPlainIn
}

type fwPlainIn struct {
	N    int
	Vals []int
	Ptr  *fwPlainLeaf
}

type fwPlainLeaf struct {
	Data []byte
	N    int
}

type fwHidden struct {
	Vals   []int
	hidden []int
	n      int
}

type fwHiddenHolder struct {
	H    fwHidden
	Rest []string
}

type fwRenamed struct {
	Vals []int `fastcopier:"values"`
	N    int
}

type fwShadow struct {
	A    []int `fastcopier:"k"`
	B    []int `fastcopier:"k"`
	Rest []int
}

type fwNode struct {
	Vals []int
	Next *fwNode
}

type fwShared struct {
	A, B *fwPlainLeaf
	Vals []int
}

type fwSharedHolder struct {
	S    fwShared
	Rest []fwShared
}

type fwEmbedded struct {
	fwPlainLeafE
	Extra []int
}

type fwPlainLeafE struct{ Data []byte }

type fwArrSlices struct {
	Arr [2][]int
	V   []int
}

func fwNewPlain() fwPlain {
	return fwPlain{
		ID: 1, Vals: []int{1, 2, 3}, Tags: []string{"a", "b"},
		Ptr: &fwPlainLeaf{Data: []byte("xy"), N: 7},
		Map: map[string][]int{"k": {4, 5}},
		In:  fwPlainIn{N: 2, Vals: []int{6, 7}, Ptr: &fwPlainLeaf{Data: []byte("z")}},
	}
}

// fwMutatePlain overwrites every reference-held value so aliasing with the source shows up.
func fwMutatePlain(p *fwPlain) {
	p.Vals[0], p.Tags[0] = -1, "mut"
	p.Ptr.Data[0], p.Ptr.N = 'Q', -1
	p.Map["k"][0] = -1
	p.In.Vals[0] = -1
	p.In.Ptr.Data[0] = 'Q'
}

func TestFreshDst_CloneSkipTagStaysZero(t *testing.T) {
	src := fwOuter{
		In:    fwInner{Vals: []int{1}, Name: "in", Skip: "s"},
		P:     &fwInner{Vals: []int{2}, Name: "p", Skip: "s"},
		Items: []fwInner{{Vals: []int{3}, Name: "i", Skip: "s"}},
		M:     map[string]fwInner{"k": {Vals: []int{4}, Skip: "s"}},
		Any:   fwInner{Vals: []int{5}, Skip: "s"},
		Arr:   [2]fwInner{{Vals: []int{6}, Skip: "s"}, {}},
	}
	got, err := Clone(src)
	if err != nil {
		t.Fatal(err)
	}
	want := fwOuter{
		In:    fwInner{Vals: []int{1}, Name: "in"},
		P:     &fwInner{Vals: []int{2}, Name: "p"},
		Items: []fwInner{{Vals: []int{3}, Name: "i"}},
		M:     map[string]fwInner{"k": {Vals: []int{4}}},
		Any:   fwInner{Vals: []int{5}},
		Arr:   [2]fwInner{{Vals: []int{6}}, {}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	got.In.Vals[0], got.P.Vals[0], got.Items[0].Vals[0] = 9, 9, 9
	if src.In.Vals[0] != 1 || src.P.Vals[0] != 2 || src.Items[0].Vals[0] != 3 {
		t.Fatal("clone aliases the source")
	}
}

func TestFreshDst_CopyIntoFreshPointee(t *testing.T) {
	type holder struct{ P *fwInner }
	src := holder{P: &fwInner{Vals: []int{1, 2}, Name: "n", Skip: "s"}}
	var dst holder
	if err := Copy(&dst, &src); err != nil {
		t.Fatal(err)
	}
	if dst.P == src.P || dst.P.Skip != "" || dst.P.Name != "n" || !reflect.DeepEqual(dst.P.Vals, []int{1, 2}) {
		t.Fatalf("unexpected dst %+v", dst.P)
	}
	dst.P.Vals[0] = 9
	if src.P.Vals[0] != 1 {
		t.Fatal("pointee aliases the source")
	}
}

func TestFreshDst_SkipTagStaleDstKept(t *testing.T) {
	src := fwInner{Vals: []int{1}, Name: "n", Skip: "s"}
	dst := fwInner{Vals: make([]int, 0, 4), Skip: "keep"}
	arr := &dst.Vals[:1][0]
	if err := Copy(&dst, &src); err != nil {
		t.Fatal(err)
	}
	if dst.Skip != "keep" || &dst.Vals[0] != arr {
		t.Fatalf("skip field or reused array lost: %+v", dst)
	}
}

func TestFreshDst_NestedSlicesInsideSliceElements(t *testing.T) {
	src := []fwPlain{fwNewPlain(), fwNewPlain()}
	got, err := Clone(src)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, src) {
		t.Fatalf("clone differs: %+v", got)
	}
	fwMutatePlain(&got[1])
	if !reflect.DeepEqual(src[1], fwNewPlain()) {
		t.Fatal("clone element aliases the source")
	}

	// A reused dst array keeps its identity and its elements' slice arrays.
	dst := make([]fwPlain, 2)
	dst[0].Vals = make([]int, 0, 8)
	first := &dst[0]
	keep := dst[0].Vals[:1]
	if err = Copy(&dst, &src); err != nil {
		t.Fatal(err)
	}
	if &dst[0] != first || &dst[0].Vals[0] != &keep[0] {
		t.Fatal("dst slice or element array was not reused")
	}
	if !reflect.DeepEqual(dst, src) {
		t.Fatal("copy into reused dst differs")
	}
}

func TestFreshDst_StaleDstIsFullyReplaced(t *testing.T) {
	src := fwNewPlain()
	oldLeaf := &fwPlainLeaf{Data: []byte("old"), N: 1}
	oldMap := map[string][]int{"stale": {1}}
	dst := fwPlain{Ptr: oldLeaf, Map: oldMap, In: fwPlainIn{Ptr: oldLeaf, N: 99}}
	if err := Copy(&dst, &src); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(dst, src) {
		t.Fatalf("got %+v", dst)
	}
	if oldLeaf.N != 1 || string(oldLeaf.Data) != "old" || len(oldMap) != 1 {
		t.Fatal("copy wrote through a stale dst reference")
	}
	fwMutatePlain(&dst)
	if !reflect.DeepEqual(src, fwNewPlain()) {
		t.Fatal("dst aliases the source")
	}
}

func TestFreshDst_ReusedSlicesKeepArrays(t *testing.T) {
	src := fwNewPlain()
	dst := fwNewPlain()
	vals, tags, inVals := &dst.Vals[0], &dst.Tags[0], &dst.In.Vals[0]
	if err := Copy(&dst, &src); err != nil {
		t.Fatal(err)
	}
	if &dst.Vals[0] != vals || &dst.Tags[0] != tags || &dst.In.Vals[0] != inVals {
		t.Fatal("dst arrays were not reused")
	}
	if !reflect.DeepEqual(dst, src) {
		t.Fatal("copy differs")
	}
}

func TestFreshDst_ZeroCapSlicesAndEmptyNonNil(t *testing.T) {
	src := fwPlain{Vals: []int{}, Tags: nil, In: fwPlainIn{Vals: []int{}}}
	var dst fwPlain
	if err := Copy(&dst, &src); err != nil {
		t.Fatal(err)
	}
	if dst.Vals == nil || dst.Tags != nil || dst.In.Vals == nil {
		t.Fatalf("nil/empty distinction lost: %+v", dst)
	}
	got, err := Clone(src)
	if err != nil || got.Vals == nil || got.Tags != nil || got.In.Vals == nil {
		t.Fatalf("clone nil/empty distinction lost: %+v %v", got, err)
	}
}

func TestFreshDst_SelfCopyKeepsEverything(t *testing.T) {
	x := fwNewPlain()
	vals := &x.Vals[0]
	if err := Copy(&x, &x); err != nil {
		t.Fatal(err)
	}
	if &x.Vals[0] != vals || !reflect.DeepEqual(x, fwNewPlain()) {
		t.Fatalf("self copy changed value: %+v", x)
	}
	z := fwPlain{}
	if err := Copy(&z, &z); err != nil || !reflect.DeepEqual(z, fwPlain{}) {
		t.Fatalf("self copy of zero value: %+v %v", z, err)
	}
}

func TestFreshDst_UnexportedFieldsCarriedShared(t *testing.T) {
	src := fwHiddenHolder{H: fwHidden{Vals: []int{1}, hidden: []int{2}, n: 3}, Rest: []string{"r"}}
	got, err := Clone(src)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, src) {
		t.Fatalf("got %+v", got)
	}
	if &got.H.hidden[0] != &src.H.hidden[0] {
		t.Fatal("unexported slice should be shared, as for any same-type copy")
	}
	got.H.Vals[0], got.Rest[0] = 9, "m"
	if src.H.Vals[0] != 1 || src.Rest[0] != "r" {
		t.Fatal("exported slices alias the source")
	}
	var dst fwHiddenHolder
	if err = Copy(&dst, &src); err != nil || !reflect.DeepEqual(dst, src) || &dst.H.Vals[0] == &src.H.Vals[0] {
		t.Fatalf("copy: %+v %v", dst, err)
	}
}

func TestFreshDst_RenamedAndShadowedTags(t *testing.T) {
	r, err := Clone(fwRenamed{Vals: []int{1, 2}, N: 3})
	if err != nil || !reflect.DeepEqual(r, fwRenamed{Vals: []int{1, 2}, N: 3}) {
		t.Fatalf("renamed: %+v %v", r, err)
	}
	src := fwShadow{A: []int{1}, B: []int{2}, Rest: []int{3}}
	got, err := Clone(src)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.A, []int{1}) || got.B != nil || !reflect.DeepEqual(got.Rest, []int{3}) {
		t.Fatalf("shadowed key behaviour changed: %+v", got)
	}
}

func TestFreshDst_SelfReferentialTypes(t *testing.T) {
	src := &fwNode{Vals: []int{1}, Next: &fwNode{Vals: []int{2}, Next: &fwNode{Vals: []int{3}}}}
	got, err := Clone(src)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, src) || got.Next == src.Next || &got.Next.Vals[0] == &src.Next.Vals[0] {
		t.Fatalf("chain clone wrong: %+v", got)
	}

	cyc := &fwNode{Vals: []int{1}}
	cyc.Next = cyc
	if _, err = Clone(cyc); !errors.Is(err, ErrCircularReference) {
		t.Fatalf("want ErrCircularReference, got %v", err)
	}
	skipped, err := Clone(cyc, WithCircularReferencePolicy(CircularRefSkip))
	if err != nil || skipped.Next != nil || !reflect.DeepEqual(skipped.Vals, []int{1}) {
		t.Fatalf("skip policy: %+v %v", skipped, err)
	}
	shared, err := Clone(cyc, WithPreserveSharing(true))
	if err != nil || shared.Next != shared || shared == cyc || &shared.Vals[0] == &cyc.Vals[0] {
		t.Fatalf("sharing cycle: %+v %v", shared, err)
	}
}

func TestFreshDst_PreserveSharingInsideStructsWithSlices(t *testing.T) {
	leaf := &fwPlainLeaf{Data: []byte("d"), N: 1}
	elem := fwShared{A: leaf, B: leaf, Vals: []int{1}}
	src := fwSharedHolder{S: fwShared{A: leaf, B: leaf, Vals: []int{2}}, Rest: []fwShared{elem, {A: leaf, Vals: []int{3}}}}

	got, err := Clone(src, WithPreserveSharing(true))
	if err != nil {
		t.Fatal(err)
	}
	if got.S.A != got.S.B || got.S.A != got.Rest[0].A || got.Rest[0].B != got.S.A || got.Rest[1].A != got.S.A {
		t.Fatal("shared pointer not preserved")
	}
	if got.S.A == leaf {
		t.Fatal("shared pointee aliases the source")
	}
	got.S.Vals[0], got.Rest[0].Vals[0] = 9, 9
	if src.S.Vals[0] != 2 || src.Rest[0].Vals[0] != 1 {
		t.Fatal("slices alias the source")
	}

	var dst fwSharedHolder
	if err = Copy(&dst, &src, WithPreserveSharing(true)); err != nil {
		t.Fatal(err)
	}
	if dst.S.A != dst.S.B || dst.S.A != dst.Rest[1].A || dst.S.A == leaf {
		t.Fatal("Copy sharing not preserved")
	}

	plain, err := Clone(src)
	if err != nil || plain.S.A == plain.S.B {
		t.Fatalf("without sharing every pointer is its own copy: %v", err)
	}
}

func TestFreshDst_MergeAndWithFieldsUntouched(t *testing.T) {
	dst := fwPlain{ID: 5, Vals: []int{9, 9}, Tags: []string{"keep"}}
	if err := Merge(&dst, &fwPlain{Vals: []int{1}}); err != nil {
		t.Fatal(err)
	}
	if dst.ID != 5 || !reflect.DeepEqual(dst.Vals, []int{1}) || !reflect.DeepEqual(dst.Tags, []string{"keep"}) {
		t.Fatalf("merge: %+v", dst)
	}
	src := fwNewPlain()
	var part fwPlain
	if err := Copy(&part, &src, WithFields("ID", "Vals")); err != nil {
		t.Fatal(err)
	}
	if part.ID != 1 || !reflect.DeepEqual(part.Vals, []int{1, 2, 3}) || part.Tags != nil || part.Ptr != nil {
		t.Fatalf("with fields: %+v", part)
	}
	got, err := Clone(src, WithSkipZeroFields(true))
	if err != nil || !reflect.DeepEqual(got, src) {
		t.Fatalf("skip zero clone: %v", err)
	}
}

func TestFreshDst_EmbeddedAndArrayOfSlices(t *testing.T) {
	src := fwEmbedded{fwPlainLeafE{Data: []byte("e")}, []int{1}}
	got, err := Clone(src)
	if err != nil || !reflect.DeepEqual(got, src) || &got.Data[0] == &src.Data[0] || &got.Extra[0] == &src.Extra[0] {
		t.Fatalf("embedded: %+v %v", got, err)
	}
	a := fwArrSlices{Arr: [2][]int{{1}, {2, 3}}, V: []int{4}}
	ca, err := Clone(a)
	if err != nil || !reflect.DeepEqual(ca, a) || &ca.Arr[1][0] == &a.Arr[1][0] {
		t.Fatalf("array of slices: %+v %v", ca, err)
	}
	// Reusing dst arrays inside an array field must stay as it is today.
	dst := fwArrSlices{Arr: [2][]int{make([]int, 0, 4), make([]int, 0, 4)}, V: make([]int, 0, 2)}
	reused := dst.Arr[1][:1:4]
	if err = Copy(&dst, &a); err != nil || &dst.Arr[1][0] != &reused[0] {
		t.Fatalf("array element slice not reused: %v", err)
	}
}

func TestFreshDst_MapAndInterfaceValues(t *testing.T) {
	src := map[string]fwPlain{"a": fwNewPlain()}
	got, err := Clone(src)
	if err != nil || !reflect.DeepEqual(got, src) {
		t.Fatalf("map: %v", err)
	}
	g := got["a"]
	fwMutatePlain(&g)
	if !reflect.DeepEqual(src["a"], fwNewPlain()) {
		t.Fatal("map value aliases the source")
	}
	var iface any = fwNewPlain()
	ci, err := Clone(iface)
	if err != nil || !reflect.DeepEqual(ci, iface) {
		t.Fatalf("iface: %v", err)
	}
	p := ci.(fwPlain)
	fwMutatePlain(&p)
	if !reflect.DeepEqual(iface, any(fwNewPlain())) {
		t.Fatal("interface value aliases the source")
	}
}

func TestFreshDst_CloneAllocsDoNotRegress(t *testing.T) {
	if raceEnabled {
		t.Skip("allocation counts differ under -race")
	}
	src := fwNewPlain()
	nested := []fwPlain{src, src}
	_, _ = Clone(src)
	_, _ = Clone(nested)
	cases := []struct {
		name string
		max  float64
		fn   func()
	}{
		{"struct", fwAllocsStruct, func() { _, _ = Clone(src) }},
		{"slice", fwAllocsSlice, func() { _, _ = Clone(nested) }},
	}
	for _, c := range cases {
		got := testing.AllocsPerRun(50, c.fn)
		t.Logf("%s allocs %v", c.name, got)
		if got > c.max {
			t.Errorf("%s: %v allocs, want <= %v", c.name, got, c.max)
		}
	}
}

const (
	fwAllocsStruct = 12
	fwAllocsSlice  = 24
)

type fwReg struct {
	A, B int
	Z    []int
}

type fwRegHolder struct {
	R    fwReg
	Vals []int
}

// A hand-written copier may leave dst fields alone, so a stale dst must reach it untouched.
func TestFreshDst_RegisteredNestedCopierSeesStaleDst(t *testing.T) {
	RegisterCopier(func(dst, src *fwReg) error { dst.A = src.A; return nil })
	t.Cleanup(ClearCache)
	src := fwRegHolder{R: fwReg{A: 1, B: 2, Z: []int{3}}, Vals: []int{4}}
	dst := fwRegHolder{R: fwReg{B: 7}}
	if err := Copy(&dst, &src); err != nil {
		t.Fatal(err)
	}
	if dst.R.A != 1 || dst.R.B != 7 || !reflect.DeepEqual(dst.Vals, []int{4}) {
		t.Fatalf("got %+v", dst)
	}
	got, err := Clone(src)
	if err != nil || got.R.A != 1 || got.R.B != 0 || got.R.Z != nil {
		t.Fatalf("clone: %+v %v", got, err)
	}
}
