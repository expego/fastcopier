package main

import (
	"bytes"
	"go/types"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ── splitComma ────────────────────────────────────────────────────────────────

func TestSplitComma(t *testing.T) {
	tests := []struct {
		in   string
		want []string
	}{
		{"", nil},
		{"Foo", []string{"Foo"}},
		{"Foo,Bar", []string{"Foo", "Bar"}},
		{"Foo , Bar , Baz", []string{"Foo", "Bar", "Baz"}},
		{",", nil}, // empty segments are dropped
		{"  ,Foo,  ", []string{"Foo"}},
	}
	for _, tc := range tests {
		got := splitComma(tc.in)
		if len(got) != len(tc.want) {
			t.Errorf("splitComma(%q) = %v, want %v", tc.in, got, tc.want)
			continue
		}
		for i, g := range got {
			if g != tc.want[i] {
				t.Errorf("splitComma(%q)[%d] = %q, want %q", tc.in, i, g, tc.want[i])
			}
		}
	}
}

// ── isFlatGoType ──────────────────────────────────────────────────────────────

func TestIsFlatGoType(t *testing.T) {
	intType := types.Typ[types.Int]
	strType := types.Typ[types.String]

	tests := []struct {
		name string
		t    types.Type
		want bool
	}{
		// Basics are flat.
		{"int", intType, true},
		{"string", strType, true},
		{"bool", types.Typ[types.Bool], true},
		{"float64", types.Typ[types.Float64], true},
		// Function signature is flat (treated same as scalars).
		{"func()", types.NewSignatureType(nil, nil, nil, nil, nil, false), true},
		// Array of flat elements is flat.
		{"[3]int", types.NewArray(intType, 3), true},
		// Struct with all flat fields is flat.
		{"struct{X int}", types.NewStruct([]*types.Var{
			types.NewVar(0, nil, "X", intType),
		}, nil), true},
		// Struct with a non-flat field is not flat.
		{"struct{S []int}", types.NewStruct([]*types.Var{
			types.NewVar(0, nil, "S", types.NewSlice(intType)),
		}, nil), false},
		// Slice, Map, Pointer, Interface, Chan are not flat.
		{"[]int", types.NewSlice(intType), false},
		{"map[string]int", types.NewMap(strType, intType), false},
		{"*int", types.NewPointer(intType), false},
		{"interface{}", types.NewInterfaceType(nil, nil), false},
		{"chan int", types.NewChan(types.SendRecv, intType), false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isFlatGoType(tc.t); got != tc.want {
				t.Errorf("isFlatGoType(%s) = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}

// ── classifyType ──────────────────────────────────────────────────────────────

func TestClassifyType(t *testing.T) {
	intType := types.Typ[types.Int]
	strType := types.Typ[types.String]
	flatStruct := types.NewStruct([]*types.Var{
		types.NewVar(0, nil, "X", intType),
	}, nil)
	nonFlatStruct := types.NewStruct([]*types.Var{
		types.NewVar(0, nil, "S", types.NewSlice(intType)),
	}, nil)

	tests := []struct {
		name string
		t    types.Type
		want typeKind
	}{
		// Flat types → kindFlat.
		{"int", intType, kindFlat},
		{"string", strType, kindFlat},
		{"flat struct", flatStruct, kindFlat},
		// Slice of flat → kindSliceFlat.
		{"[]int", types.NewSlice(intType), kindSliceFlat},
		// Slice of non-flat struct → kindSliceStruct.
		{"[]nonFlatStruct", types.NewSlice(nonFlatStruct), kindSliceStruct},
		// Slice of slice (non-flat, non-struct) → kindFallback.
		{"[][]int", types.NewSlice(types.NewSlice(intType)), kindFallback},
		// Map with flat key and value → kindMapFlat.
		{"map[string]int", types.NewMap(strType, intType), kindMapFlat},
		// Map with non-flat value → kindMapComplex.
		{"map[string][]int", types.NewMap(strType, types.NewSlice(intType)), kindMapComplex},
		// Pointer → kindPointer.
		{"*int", types.NewPointer(intType), kindPointer},
		// Non-flat struct → kindStruct.
		{"non-flat struct", nonFlatStruct, kindStruct},
		// Chan → kindFallback.
		{"chan int", types.NewChan(types.SendRecv, intType), kindFallback},
		// Interface → kindFallback.
		{"interface{}", types.NewInterfaceType(nil, nil), kindFallback},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyType(tc.t); got != tc.want {
				t.Errorf("classifyType(%s) = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}

// ── loadPackage + lookupStruct + matchFields integration ─────────────────────

// makeTmpPkg writes src as "types.go" of a temp module "m" that also holds stubHid, and returns the module dir.
func makeTmpPkg(t *testing.T, src string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "hid", "internal", "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"go.mod": "module m\n\ngo 1.27\n", "types.go": src, "hid/hid.go": stubHid, "hid/internal/deep/deep.go": stubDeep,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatalf("writing temp file: %v", err)
		}
	}
	return dir
}

func TestLoadPackage_Basic(t *testing.T) {
	dir := makeTmpPkg(t, `package mypkg

type Foo struct {
	X int
	Y string
}
`)
	pkg, err := loadPackage(dir)
	if err != nil {
		t.Fatalf("loadPackage: %v", err)
	}
	if pkg.name != "mypkg" {
		t.Errorf("pkg.name = %q, want %q", pkg.name, "mypkg")
	}
}

func TestLoadPackage_NoPackage(t *testing.T) {
	// Empty dir → no non-test package.
	dir := t.TempDir()
	_, err := loadPackage(dir)
	if err == nil {
		t.Fatal("expected error for empty dir, got nil")
	}
}

func TestLookupStruct(t *testing.T) {
	pkg, err := loadPackage(makeTmpPkg(t, `package mypkg

type Foo struct{ X int }
type Bar struct{ Y string }
type MyInt int
func Helper() {}
`))
	if err != nil {
		t.Fatalf("loadPackage: %v", err)
	}
	if named := lookupStruct(pkg.scope, "Foo"); named == nil || named.Obj().Name() != "Foo" {
		t.Errorf("lookupStruct(Foo) = %v", named)
	}
	for _, name := range []string{"NoSuchType", "MyInt", "Helper"} {
		if got := lookupStruct(pkg.scope, name); got != nil {
			t.Errorf("lookupStruct(%s) = %v, want nil: not a struct type", name, got)
		}
	}
}

func TestMatchFields_SameType(t *testing.T) {
	dir := makeTmpPkg(t, `package mypkg

type Foo struct {
	Exported   int
	unexported string
}
`)
	pkg, err := loadPackage(dir)
	if err != nil {
		t.Fatalf("loadPackage: %v", err)
	}
	foo := lookupStruct(pkg.scope, "Foo")
	fps := matchFields(foo, foo)
	// Only exported field "Exported" should be matched.
	if len(fps) != 1 {
		t.Fatalf("matchFields same-type: got %d pairs, want 1", len(fps))
	}
	if fps[0].DstField.Name() != "Exported" {
		t.Errorf("pair[0] = %q, want Exported", fps[0].DstField.Name())
	}
}

func TestMatchFields_CrossType_PartialOverlap(t *testing.T) {
	dir := makeTmpPkg(t, `package mypkg

type Src struct {
	Shared  int
	SrcOnly string
}
type Dst struct {
	Shared  int
	DstOnly float64
}
`)
	pkg, err := loadPackage(dir)
	if err != nil {
		t.Fatalf("loadPackage: %v", err)
	}
	src := lookupStruct(pkg.scope, "Src")
	dst := lookupStruct(pkg.scope, "Dst")
	fps := matchFields(dst, src)
	if len(fps) != 1 {
		t.Fatalf("matchFields cross-type: got %d pairs, want 1", len(fps))
	}
	if fps[0].DstField.Name() != "Shared" {
		t.Errorf("pair[0] = %q, want Shared", fps[0].DstField.Name())
	}
}

// ── generate integration tests ────────────────────────────────────────────────

// testGenerate returns the code generated for same-type copiers of typeNames.
func testGenerate(t *testing.T, src string, typeNames ...string) string {
	t.Helper()
	code, _ := genWithWarnings(t, src, typeNames...)
	return code
}

func TestGenerate_FlatFields(t *testing.T) {
	out := testGenerate(t, `package mypkg

type Simple struct {
	X int
	Y string
	Z float64
}
`, "Simple")

	// Flat fields use direct assignment.
	if !strings.Contains(out, "dst.X = src.X") {
		t.Error("expected 'dst.X = src.X' in generated code")
	}
	if !strings.Contains(out, "dst.Y = src.Y") {
		t.Error("expected 'dst.Y = src.Y' in generated code")
	}
	// The engine already assigns a tag-free flat type directly, so no copier is registered.
	if strings.Contains(out, "Register") || strings.Contains(out, "fastcopier\"") || strings.Contains(out, "genrt") {
		t.Errorf("flat same-type copier must not be registered:\n%s", out)
	}
	if !strings.Contains(out, "func CopySimpleToSimple(") {
		t.Error("the copy function must still be emitted")
	}
}

func TestGenerate_FlatTypesNeedingEngineSemanticsStayRegistered(t *testing.T) {
	cases := map[string]string{
		"skip tag":     "type T struct {\n\tA int\n\tB int `fastcopier:\"-\"`\n}",
		"rename tag":   "type T struct {\n\tA int `fastcopier:\"a\"`\n}",
		"nested tag":   "type In struct {\n\tA int `fastcopier:\"-\"`\n}\ntype T struct{ In In }",
		"array of tag": "type In struct {\n\tA int `fastcopier:\"-\"`\n}\ntype T struct{ In [2]In }",
		"non-flat":     "type T struct{ S []int }",
	}
	for name, decl := range cases {
		t.Run(name, func(t *testing.T) {
			code, _ := genWithWarnings(t, "package mypkg\n"+decl, "T")
			if !strings.Contains(code, "Copier(CopyTToT") && !strings.Contains(code, "Copier(ctxCopyTToT") {
				t.Errorf("copier must stay registered:\n%s", code)
			}
		})
	}
}

// One case per statement shape. Strings must name a field or local: the file template prints the copier names itself.
func TestGenerate_FieldStatements(t *testing.T) {
	const (
		flat   = "type In struct{ V int }\n"
		nested = "type In struct{ V []int }\n"
	)
	tests := []struct {
		name, decls, want string
		types             []string // default T
	}{
		{name: "flat slice", decls: "type T struct{ F []int }", want: "copy(dst.F, src.F)"},
		{name: "slice of another package's type", decls: "import \"time\"\ntype T struct{ F []time.Duration }", want: "make([]time.Duration, len(src.F))"},
		{name: "flat map", decls: "type T struct{ F map[string]int }", want: "to[k] = v"},
		{name: "map of non-flat values", decls: "type T struct{ F map[string][]int }", want: "genrt.CopyInto(c, &dstVal, &v)"},
		{name: "pointer to flat", decls: "type T struct{ F *int }", want: "v := *src.F"},
		{name: "chan", decls: "type T struct{ F chan int }", want: "genrt.CopyInto(c, &dst.F, &src.F)"},
		// A flat element type is bulk-copied even when it has its own copier.
		{name: "slice of known flat struct", decls: flat + "type T struct{ F []In }", want: "copy(to, src.F)", types: []string{"In", "T"}},
		{name: "slice of known struct", decls: nested + "type T struct{ F []In }", want: "CopyInToIn(&to[i], &from[i])", types: []string{"In", "T"}},
		{name: "slice of unknown struct", decls: nested + "type T struct{ F []In }", want: "genrt.CopyInto(c, &to[i], &from[i])"},
		{name: "pointer to known flat struct", decls: flat + "type T struct{ F *In }", want: "CopyInToIn(to, src.F)", types: []string{"In", "T"}},
		{name: "pointer to unknown struct", decls: nested + "type T struct{ F *In }", want: "genrt.CopyInto(c, to, src.F)"},
		{name: "known struct", decls: nested + "type T struct{ F In }", want: "CopyInToIn(&dst.F, &src.F)", types: []string{"In", "T"}},
		{name: "unknown struct", decls: nested + "type T struct{ F In }", want: "genrt.CopyInto(c, &dst.F, &src.F)"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			names := tc.types
			if names == nil {
				names = []string{"T"}
			}
			if out := testGenerate(t, "package mypkg\n"+tc.decls, names...); !strings.Contains(out, tc.want) {
				t.Errorf("missing %q in:\n%s", tc.want, out)
			}
		})
	}
}

func TestGenerate_CrossType(t *testing.T) {
	dir := makeTmpPkg(t, `package mypkg

type UserEntity struct {
	Name  string
	Email string
	Age   int
}
type UserDTO struct {
	Name  string
	Email string
}
`)
	pkg, err := loadPackage(dir)
	if err != nil {
		t.Fatalf("loadPackage: %v", err)
	}

	srcTyp := lookupStruct(pkg.scope, "UserEntity")
	dstTyp := lookupStruct(pkg.scope, "UserDTO")
	pairs := []typePair{{Dst: dstTyp, Src: srcTyp, SameType: false}}

	out, err := generate(pkg, pairs)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	code := string(out)

	// Function name should reflect Src→Dst.
	if !strings.Contains(code, "func CopyUserEntityToUserDTO(dst *UserDTO, src *UserEntity) error") {
		t.Errorf("expected CopyUserEntityToUserDTO, got:\n%s", code)
	}
	// Only shared fields (Name, Email) should appear.
	if !strings.Contains(code, "dst.Name = src.Name") {
		t.Error("expected dst.Name = src.Name")
	}
	if !strings.Contains(code, "dst.Email = src.Email") {
		t.Error("expected dst.Email = src.Email")
	}
	// Age is not in UserDTO and should NOT appear.
	if strings.Contains(code, "Age") {
		t.Error("Age should not appear in cross-type output (not in dst)")
	}
}

func TestGenerate_AggTrackingOnlyWhereCyclesCanForm(t *testing.T) {
	out := testGenerate(t, `package mypkg

type Leaf struct{ P *int }
type Kid struct {
	Kids []Kid
}
type Tree struct {
	Sub map[string]Tree
}
type Plain struct {
	Leaves []Leaf
	Ptrs   map[string]*Leaf
}
`, "Leaf", "Kid", "Tree", "Plain")

	for _, want := range []string{"EnterSlice(c, src.Kids)", "LeaveSlice(c, from)", "EnterMap(c, src.Sub)", "LeaveMap(c, from)"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	for _, bad := range []string{"EnterSlice(c, src.Leaves)", "EnterMap(c, src.Ptrs)"} {
		if strings.Contains(out, bad) {
			t.Errorf("unexpected %q: element type cannot reach the aggregate without a pointer", bad)
		}
	}
}

// ── fastcopier tag semantics ──────────────────────────────────────────────────

func TestGenerate_Tags(t *testing.T) {
	dir := makeTmpPkg(t, `package mypkg

type Inner struct {
	Keep int
	Skip int `+"`fastcopier:\"-\"`"+`
}
type Src struct {
	Full   string `+"`fastcopier:\"Name\"`"+`
	Hidden int    `+"`fastcopier:\"-\"`"+`
	Plain  int
	In     Inner
}
type Dst struct {
	Name   string
	Hidden int
	Plain  int
	In     Inner
}
`)
	pkg, err := loadPackage(dir)
	if err != nil {
		t.Fatalf("loadPackage: %v", err)
	}
	out, err := generate(pkg, []typePair{
		{Dst: lookupStruct(pkg.scope, "Inner"), Src: lookupStruct(pkg.scope, "Inner"), SameType: true},
		{Dst: lookupStruct(pkg.scope, "Dst"), Src: lookupStruct(pkg.scope, "Src")},
	})
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	code := string(out)

	for _, want := range []string{
		"dst.Name = src.Full",                // rename on src side
		"dst.Plain = src.Plain",              // untagged field
		"CopyInnerToInner(&dst.In, &src.In)", // tagged struct is not assigned whole
		"dst.Keep = src.Keep",
	} {
		if !strings.Contains(code, want) {
			t.Errorf("missing %q in:\n%s", want, code)
		}
	}
	for _, bad := range []string{"Hidden", "Skip", "dst.In = src.In"} {
		if strings.Contains(code, bad) {
			t.Errorf("unexpected %q in:\n%s", bad, code)
		}
	}
}

func TestMatchFields_IgnoredEmbedded(t *testing.T) {
	dir := makeTmpPkg(t, `package mypkg

type Base struct{ ID int }
type A struct {
	Base `+"`fastcopier:\"-\"`"+`
	X    int
}
`)
	pkg, err := loadPackage(dir)
	if err != nil {
		t.Fatalf("loadPackage: %v", err)
	}
	a := lookupStruct(pkg.scope, "A")
	if fps := matchFields(a, a); len(fps) != 1 || fps[0].DstField.Name() != "X" {
		t.Errorf("matchFields = %v, want only X", fps)
	}
}

// ── reflection-only semantics: skip, warn, and tag recording ─────────────────

// genWithWarnings generates same-type copiers for names and returns the code and stderr warnings.
func genWithWarnings(t *testing.T, src string, names ...string) (code, warnings string) {
	t.Helper()
	pkg, err := loadPackage(makeTmpPkg(t, src))
	if err != nil {
		t.Fatalf("loadPackage: %v", err)
	}
	var buf bytes.Buffer
	prev := warnOut
	warnOut = &buf
	defer func() { warnOut = prev }()

	pairs, err := collectPairs(pkg, strings.Join(names, ","), "", "")
	if err != nil {
		t.Fatal(err)
	}
	out, err := generate(pkg, pairs)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	return string(out), buf.String()
}

func TestGenerate_SkipsUnsupportedSemantics(t *testing.T) {
	tests := []struct {
		name   string
		src    string
		reason string
	}{
		{"required", "type T struct {\n\tA int `fastcopier:\",required\"`\n}", "required"},
		{"unexported field", "type T struct {\n\tA int\n\tb int\n}", "unexported fields"},
		{"required with rename", "type T struct {\n\tA int `fastcopier:\"B,required\"`\n}", "required"},
		{"nilonzero pointer", "type T struct {\n\tA *int `fastcopier:\",nilonzero\"`\n}", "nilonzero"},
		{"nilonzero slice", "type T struct {\n\tA []int `fastcopier:\",nilonzero\"`\n}", "nilonzero"},
		{"required in embedded value", "type B struct {\n\tA int `fastcopier:\",required\"`\n}\ntype T struct {\n\tB\n\tX int\n}", "required"},
		{"exported embedded pointer", "type B struct{ A int }\ntype T struct {\n\t*B\n\tX int\n}", "embedded pointer"},
		{"embedded pointer in embedded value", "type B struct{ A int }\ntype C struct{ *B }\ntype T struct {\n\tC\n\tX int\n}", "embedded pointer"},
		{"generic", "type T[E any] struct{ A []E }", "generic type"},
		{"own genrt", "type T struct{ A []int }\nfunc genrt() {}", "declares genrt"},
		{"own copy", "type T struct{ A []int }\nfunc copy() {}", "cannot name copy"},
		{"two fields with one key", "type T struct {\n\tA int\n\tB int `fastcopier:\"A\"`\n}", "share one key"},
		{"unsafe pointer", "type T struct {\n\tA int\n\tP unsafe.Pointer\n}", "non-copyable"},
		{"unsafe pointer in slice", "type T struct {\n\tP []unsafe.Pointer\n}", "non-copyable"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			code, warn := genWithWarnings(t, "package mypkg\nimport \"unsafe\"\nvar _ unsafe.Pointer\n"+tc.src, "T")
			if strings.Contains(code, "CopyTToT") {
				t.Errorf("T must not be generated:\n%s", code)
			}
			if !strings.Contains(warn, "skipping T -> T") || !strings.Contains(warn, tc.reason) {
				t.Errorf("warning %q must name T and mention %q", warn, tc.reason)
			}
		})
	}
}

// Only a type that does not resolve stops the generator: an outdated generated file must not.
func TestGenerate_UnresolvedTypes(t *testing.T) {
	for field, wantErr := range map[string]bool{
		"later.T": true, "*later.T": true, "map[string][]later.T": true, "[2]In": true, "*Node": false,
	} {
		pkg, err := loadPackage(makeTmpPkg(t, "package mypkg\nimport \"m/later\"\n"+
			"type In struct{ b later.T }\ntype Node struct{ Next *Node }\ntype T struct{ N []int; X "+field+" }\nvar old = CopyGoneToGone\n"))
		if err != nil {
			t.Fatal(err)
		}
		pairs, err := collectPairs(pkg, "T", "", "")
		if err != nil {
			t.Fatal(err)
		}
		out, err := generate(pkg, pairs)
		if (err != nil) != wantErr || (out == nil) != wantErr || wantErr && !strings.Contains(err.Error(), "T: field X") {
			t.Errorf("%s: want error %v, got %v and:\n%s", field, wantErr, err, out)
		}
	}
}

func TestGenerate_IgnoredAndInertOptionsStillGenerated(t *testing.T) {
	code, warn := genWithWarnings(t, "package mypkg\n"+
		"type T struct {\n\tA int `fastcopier:\"-,required\"`\n\tB int `fastcopier:\",nilonzero\"`\n\tC int\n}", "T")
	if !strings.Contains(code, "CopyTToT") || warn != "" {
		t.Errorf("expected T generated without warnings; warn=%q\n%s", warn, code)
	}
}

func TestGenerate_SkippedTypeBecomesReflectionFallbackForReferrers(t *testing.T) {
	code, warn := genWithWarnings(t, `package mypkg
type Req struct {
	A int `+"`fastcopier:\",required\"`"+`
}
type Outer struct {
	In   Req
	Rows []Req
	Ptr  *Req
}
`, "Req", "Outer")
	if !strings.Contains(warn, "Req") {
		t.Errorf("missing warning for Req: %q", warn)
	}
	if strings.Contains(code, "CopyReqToReq") {
		t.Errorf("skipped Req must not be referenced:\n%s", code)
	}
	if n := strings.Count(code, "genrt.CopyInto(c, "); n != 3 {
		t.Errorf("want 3 reflection fallbacks for In, Rows, Ptr; got %d:\n%s", n, code)
	}
}

func TestGenerate_CrossTypeDstOnlyRequiredSkipped(t *testing.T) {
	code, warn := genCross(t, "package mypkg\ntype Src struct{ ID int }\n"+
		"type Dst struct {\n\tID int\n\tCode string `fastcopier:\",required\"`\n}\n", "Src", "Dst")
	if code != nil || !strings.Contains(warn, "Dst") {
		t.Errorf("Src->Dst must be skipped with a warning; out=%q warn=%q", code, warn)
	}
}

func TestMatchFields_UnexportedEmbeddedPointerNotPromoted(t *testing.T) {
	pkg, err := loadPackage(makeTmpPkg(t, `package mypkg
type base struct{ ID int }
type valBase struct{ Name string }
type valAlias = valBase
type T struct {
	*base
	valAlias
	X int
}
`))
	if err != nil {
		t.Fatal(err)
	}
	tt := lookupStruct(pkg.scope, "T")
	var got []string
	for _, fp := range matchFields(tt, tt) {
		got = append(got, fp.DstField.Name())
	}
	if strings.Join(got, ",") != "X,Name" {
		t.Errorf("matched %v, want [X Name]: engine promotes through unexported value embeds only", got)
	}
}

func TestMatchFields_WholeEmbeddedStructFirst(t *testing.T) {
	pkg, err := loadPackage(makeTmpPkg(t, "package mypkg\n"+
		"type Base struct{ ID, N int }\n"+
		"type Other struct{ ID int }\n"+
		"type Src struct {\n\tN int\n\tOther `fastcopier:\"Base\"`\n}\n"+
		"type Dst struct {\n\tBase\n\tID int\n}\n"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, fp := range matchFields(lookupStruct(pkg.scope, "Dst"), lookupStruct(pkg.scope, "Src")) {
		got = append(got, fp.DstPath+"="+fp.SrcPath)
	}
	if want := "Base=Other,Base.N=N,ID=Other.ID"; strings.Join(got, ",") != want {
		t.Errorf("matched %v, want %s", got, want)
	}
}

func TestGenerate_TagFlag(t *testing.T) {
	prev := tagName
	tagName = "copier"
	defer func() { tagName = prev }()

	code, _ := genWithWarnings(t, "package mypkg\n"+
		"type T struct {\n\tFull string `copier:\"Name\"`\n\tSkip int `copier:\"-\"`\n\tKeep int `fastcopier:\"-\"`\n}", "T")
	if !strings.Contains(code, `RegisterTaggedCopier(CopyTToT, "copier")`) {
		t.Errorf("registration must record the tag:\n%s", code)
	}
	for _, bad := range []string{"Skip", "Name"} {
		if strings.Contains(code, "dst."+bad) {
			t.Errorf("copier tag not honoured, found dst.%s:\n%s", bad, code)
		}
	}
	if nested, _ := genWithWarnings(t, "package mypkg\ntype In struct{ A []int }\ntype T struct{ In In }", "T"); !strings.Contains(nested, `AcquireTaggedContext("copier")`) {
		t.Errorf("a direct call must keep the tag:\n%s", nested)
	}
	if !strings.Contains(code, "dst.Keep = src.Keep") || !strings.Contains(code, "dst.Full = src.Full") {
		t.Errorf("only the copier tag may drive matching:\n%s", code)
	}
}

func TestGenerate_DefaultTagRecorded(t *testing.T) {
	code, _ := genWithWarnings(t, "package mypkg\ntype T struct{ A []int }", "T")
	if !strings.Contains(code, `RegisterTaggedCopier(CopyTToT, "fastcopier")`) {
		t.Errorf("default tag must be recorded:\n%s", code)
	}
}

func TestGenerate_ChanAndFuncFieldsStayGenerated(t *testing.T) {
	code, warn := genWithWarnings(t, "package mypkg\ntype T struct {\n\tC chan int\n\tF func() int\n}", "T")
	if warn != "" || !strings.Contains(code, "dst.F = src.F") || !strings.Contains(code, "genrt.CopyInto(c, &dst.C, &src.C)") {
		t.Errorf("chan/func are copied by reference like reflection; warn=%q\n%s", warn, code)
	}
}

func TestWriteOutput_NothingToGenerateRemovesStaleFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stale_gen.go")
	if err := os.WriteFile(path, []byte(generatedHeader+" DO NOT EDIT.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeOutput(path, nil); err != nil {
		t.Fatalf("writeOutput: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("stale output still on disk (stat err = %v)", err)
	}
	if err := writeOutput(path, nil); err != nil {
		t.Errorf("removing an absent file must not fail: %v", err)
	}
}

func TestWriteOutput_KeepsHandWrittenFile(t *testing.T) {
	for _, out := range [][]byte{nil, []byte("package x\n")} {
		path := filepath.Join(t.TempDir(), "mine.go")
		if err := os.WriteFile(path, []byte("package x\n// mine\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		err := writeOutput(path, out)
		if err == nil || !strings.Contains(err.Error(), "not generated by fastcopier-gen") {
			t.Errorf("out=%q: err = %v", out, err)
		}
		if b, _ := os.ReadFile(path); string(b) != "package x\n// mine\n" {
			t.Errorf("out=%q: file changed to %q", out, b)
		}
	}
}

func TestCheckFlags(t *testing.T) {
	tests := []struct {
		name, types, src, dst, tag, want string
		rest                             []string
	}{
		{name: "ok types", types: "A,B", tag: "t"},
		{name: "ok pair", src: "A", dst: "B", tag: "t"},
		{name: "space splits args", types: "A,", tag: "t", rest: []string{"B"}, want: "quote"},
		{name: "no names", types: ",", tag: "t", want: "no type names"},
		{name: "empty tag", types: "A", want: "-tag"},
		{name: "types and src", types: "A", src: "B", tag: "t", want: "cannot be combined"},
		{name: "types and dst", types: "A", dst: "B", tag: "t", want: "cannot be combined"},
		{name: "half pair", src: "A", tag: "t", want: "provide -types"},
	}
	for _, c := range tests {
		t.Run(c.name, func(t *testing.T) {
			err := checkFlags(c.types, c.src, c.dst, c.tag, c.rest)
			if (c.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), c.want)) {
				t.Errorf("err = %v, want containing %q", err, c.want)
			}
		})
	}
}

func TestCollectPairs_Errors(t *testing.T) {
	pkg, err := loadPackage(makeTmpPkg(t, "package mypkg\ntype S struct{ X int }\ntype N int\ntype A = S\n"))
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"N": "not a struct", "Nope": "not found", "A": ""} {
		_, err := collectPairs(pkg, name, "", "")
		if (want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: err = %v, want containing %q", name, err, want)
		}
	}
}

func TestWriteOutput_WritesCode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out_gen.go")
	if err := writeOutput(path, []byte("package x\n")); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "package x\n" {
		t.Errorf("read back %q, %v", b, err)
	}
}

func TestGenerate_ContextOnlyWhereNeeded(t *testing.T) {
	code := testGenerate(t, `package mypkg
type Flat struct{ A int; S []int }
type Node struct{ Next *Node }
type Holder struct{ N Node }
`, "Flat", "Node", "Holder")
	for _, want := range []string{
		"fastcopier.RegisterTaggedCopier(CopyFlatToFlat,",
		"genrt.RegisterTaggedContextCopier(ctxCopyNodeToNode,",
		"genrt.RegisterTaggedContextCopier(ctxCopyHolderToHolder,", // calls a Context copier
		"genrt.EnterPtr(c, src.Next)",
	} {
		if !strings.Contains(code, want) {
			t.Errorf("missing %q in:\n%s", want, code)
		}
	}
	if !strings.Contains(code, `"github.com/expego/fastcopier/genrt"`) {
		t.Errorf("Context copiers must import genrt:\n%s", code)
	}
	if strings.Contains(code, "ctxCopyFlatToFlat") {
		t.Errorf("acyclic flat copier must not take a Context:\n%s", code)
	}
}

func TestGenerate_GenrtVersionPin(t *testing.T) {
	withGenrt := testGenerate(t, `package mypkg
type Node struct{ Next *Node }
`, "Node")
	if !strings.Contains(withGenrt, `"github.com/expego/fastcopier/genrt"`) || !strings.Contains(withGenrt, "const _ = genrt.V1") {
		t.Errorf("generated file importing genrt must pin genrt.V1:\n%s", withGenrt)
	}

	noGenrt := testGenerate(t, `package mypkg
type Tagged struct {
	A int `+"`"+`fastcopier:"A"`+"`"+`
	B string
}
`, "Tagged")
	if !strings.Contains(noGenrt, `"github.com/expego/fastcopier"`) || strings.Contains(noGenrt, "genrt") {
		t.Errorf("registered file without genrt must import fastcopier only, not genrt:\n%s", noGenrt)
	}
}
