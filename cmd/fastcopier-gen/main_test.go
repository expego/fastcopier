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

// ── typeName ──────────────────────────────────────────────────────────────────

func TestTypeName(t *testing.T) {
	// Named type.
	pkg := types.NewPackage("example.com/foo", "foo")
	obj := types.NewTypeName(0, pkg, "MyStruct", nil)
	named := types.NewNamed(obj, types.NewStruct(nil, nil), nil)
	if got := typeName(named); got != "MyStruct" {
		t.Errorf("typeName(Named) = %q, want %q", got, "MyStruct")
	}

	// Pointer to named.
	ptr := types.NewPointer(named)
	if got := typeName(ptr); got != "MyStruct" {
		t.Errorf("typeName(*Named) = %q, want %q", got, "MyStruct")
	}

	// Unnamed type (e.g. []int) — TypeString without package qualifier.
	sl := types.NewSlice(types.Typ[types.Int])
	if got := typeName(sl); got != "[]int" {
		t.Errorf("typeName([]int) = %q, want %q", got, "[]int")
	}
}

// ── loadPackage + lookupStruct + matchFields integration ─────────────────────

// makeTmpPkg writes src as "types.go" in a temp dir and returns the dir path.
func makeTmpPkg(t *testing.T, src string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "types.go"), []byte(src), 0o644); err != nil {
		t.Fatalf("writing temp file: %v", err)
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

func TestLookupStruct_Found(t *testing.T) {
	dir := makeTmpPkg(t, `package mypkg

type Foo struct{ X int }
type Bar struct{ Y string }
`)
	pkg, err := loadPackage(dir)
	if err != nil {
		t.Fatalf("loadPackage: %v", err)
	}
	named := lookupStruct(pkg.scope, "Foo")
	if named == nil {
		t.Fatal("lookupStruct(Foo) returned nil")
	}
	if named.Obj().Name() != "Foo" {
		t.Errorf("name = %q, want Foo", named.Obj().Name())
	}
}

func TestLookupStruct_NotFound(t *testing.T) {
	dir := makeTmpPkg(t, `package mypkg

type Foo struct{ X int }
`)
	pkg, err := loadPackage(dir)
	if err != nil {
		t.Fatalf("loadPackage: %v", err)
	}
	if got := lookupStruct(pkg.scope, "NoSuchType"); got != nil {
		t.Errorf("lookupStruct(NoSuchType) = %v, want nil", got)
	}
}

func TestLookupStruct_NotAStruct(t *testing.T) {
	dir := makeTmpPkg(t, `package mypkg

type MyInt int
`)
	pkg, err := loadPackage(dir)
	if err != nil {
		t.Fatalf("loadPackage: %v", err)
	}
	// MyInt is a Named type but not a struct — should return nil.
	if got := lookupStruct(pkg.scope, "MyInt"); got != nil {
		t.Errorf("lookupStruct(MyInt) = %v, want nil", got)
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

// testGenerate is a helper that generates code for the given Go source and
// returns the output as a string.
func testGenerate(t *testing.T, src string, typeNames ...string) string {
	t.Helper()
	dir := makeTmpPkg(t, src)
	pkg, err := loadPackage(dir)
	if err != nil {
		t.Fatalf("loadPackage: %v", err)
	}
	return testGenerateFromPkg(t, pkg, typeNames...)
}

// testGenerateFromPkg generates code from a pre-loaded package.
func testGenerateFromPkg(t *testing.T, pkg *pkgInfo, typeNames ...string) string {
	t.Helper()
	var pairs []typePair
	for _, name := range typeNames {
		tp := lookupStruct(pkg.scope, name)
		if tp == nil {
			t.Fatalf("type %q not found", name)
		}
		pairs = append(pairs, typePair{Dst: tp, Src: tp, SameType: true})
	}

	out, err := generate(pkg, pairs)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	return string(out)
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

func TestGenerate_SliceFlatField(t *testing.T) {
	out := testGenerate(t, `package mypkg

type WithSlice struct {
	Items []int
}
`, "WithSlice")

	// Flat slice uses builtin copy.
	if !strings.Contains(out, "copy(dst.Items, src.Items)") {
		t.Errorf("expected copy() call for flat slice, got:\n%s", out)
	}
}

func TestGenerate_MapFlatField(t *testing.T) {
	out := testGenerate(t, `package mypkg

type WithMap struct {
	Tags map[string]int
}
`, "WithMap")

	// Flat map uses direct value assignment in range.
	if !strings.Contains(out, "to[k] = v") {
		t.Errorf("expected direct map value assignment, got:\n%s", out)
	}
}

func TestGenerate_MapComplexField(t *testing.T) {
	out := testGenerate(t, `package mypkg

type WithComplexMap struct {
	Data map[string][]int
}
`, "WithComplexMap")

	// A non-flat map value goes through the engine.
	if !strings.Contains(out, "genrt.CopyInto(c, &dstVal, &v)") {
		t.Errorf("missing genrt.CopyInto(c, &dstVal, &v), got:\n%s", out)
	}
}

func TestGenerate_PointerFlatField(t *testing.T) {
	out := testGenerate(t, `package mypkg

type WithPtr struct {
	Count *int
}
`, "WithPtr")

	// Flat pointer: dereference copy.
	if !strings.Contains(out, "v := *src.Count") {
		t.Errorf("expected dereference copy for flat pointer, got:\n%s", out)
	}
}

func TestGenerate_FallbackField(t *testing.T) {
	out := testGenerate(t, `package mypkg

type WithChan struct {
	Ch chan int
}
`, "WithChan")

	// A channel (kindFallback) goes through the engine.
	if !strings.Contains(out, "genrt.CopyInto(c, &dst.Ch, &src.Ch)") {
		t.Errorf("missing genrt.CopyInto(c, &dst.Ch, &src.Ch), got:\n%s", out)
	}
}

func TestGenerate_SliceStructKnownType(t *testing.T) {
	out := testGenerate(t, `package mypkg

type Item struct {
	V int
}
type WithItems struct {
	Items []Item
}
`, "Item", "WithItems")

	// A flat element type is bulk-copied even when it has a generated copier.
	if !strings.Contains(out, "copy(to, src.Items)") {
		t.Errorf("missing copy(to, src.Items), got:\n%s", out)
	}
}

func TestGenerate_PointerKnownType(t *testing.T) {
	out := testGenerate(t, `package mypkg

type Child struct {
	V int
}
type Parent struct {
	Child *Child
}
`, "Child", "Parent")

	// Pointer to known struct type uses generated copy function.
	if !strings.Contains(out, "CopyChildToChild(to, src.Child)") {
		t.Errorf("missing CopyChildToChild(to, src.Child), got:\n%s", out)
	}
}

func TestGenerate_StructKnownType(t *testing.T) {
	out := testGenerate(t, `package mypkg

type Inner struct {
	V []int
}
type Outer struct {
	Inner Inner
}
`, "Inner", "Outer")

	// Known non-flat struct field uses generated copy function.
	if !strings.Contains(out, "CopyInnerToInner(&dst.Inner, &src.Inner)") {
		t.Errorf("missing CopyInnerToInner(&dst.Inner, &src.Inner), got:\n%s", out)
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

func TestGenerate_StructUnknownType(t *testing.T) {
	// Non-flat struct field where only the outer type is generated (not the inner).
	// The field should go through the engine.
	out := testGenerate(t, `package mypkg

type Inner struct {
	Nested []int
}
type Outer struct {
	Inner Inner
}
`, "Outer") // Inner is NOT in the pairs, so it's unknown.

	if !strings.Contains(out, "genrt.CopyInto(c, &dst.Inner, &src.Inner)") {
		t.Errorf("missing genrt.CopyInto(c, &dst.Inner, &src.Inner), got:\n%s", out)
	}
}

func TestGenerate_SliceStructUnknownType(t *testing.T) {
	out := testGenerate(t, `package mypkg

type Item struct {
	Tags []string
}
type WithItems struct {
	Items []Item
}
`, "WithItems") // Item is NOT in pairs → fallback copy in loop.

	if !strings.Contains(out, "genrt.CopyInto(c, &to[i], &from[i])") {
		t.Errorf("missing genrt.CopyInto(c, &to[i], &from[i]), got:\n%s", out)
	}
}

func TestGenerate_PointerUnknownStructType(t *testing.T) {
	out := testGenerate(t, `package mypkg

type Child struct {
	Tags []string
}
type Parent struct {
	Child *Child
}
`, "Parent") // Child is NOT in pairs → fall back for unknown non-flat pointer.

	if !strings.Contains(out, "genrt.CopyInto(c, to, src.Child)") {
		t.Errorf("missing genrt.CopyInto(c, to, src.Child), got:\n%s", out)
	}
}

// TestGenerate_SliceStructNonFlatKnownType exercises sliceStructLines with a
// non-flat struct element type that IS in the known-types set.  This covers the
// "g.knownTypes[elemName] == true" branch of sliceStructLines.
func TestGenerate_SliceStructNonFlatKnownType(t *testing.T) {
	// Item has a slice field → non-flat → []Item uses kindSliceStruct.
	// Both Item and Container are in the generated set → known type path.
	out := testGenerate(t, `package mypkg

type Item struct {
	Tags []string
}
type Container struct {
	Items []Item
}
`, "Item", "Container")

	// Loop should use the generated CopyItemToItem helper, not fastcopier.
	if !strings.Contains(out, "CopyItemToItem(&to[i], &from[i])") {
		t.Errorf("missing CopyItemToItem(&to[i], &from[i]), got:\n%s", out)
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

func TestGenerate_SameTypeShadowedKeyLeftToEngine(t *testing.T) {
	var warn bytes.Buffer
	old := warnOut
	warnOut = &warn
	defer func() { warnOut = old }()

	dir := makeTmpPkg(t, "package mypkg\n\ntype S struct {\n\tA int\n\tB int `fastcopier:\"A\"`\n}\n")
	pkg, err := loadPackage(dir)
	if err != nil {
		t.Fatal(err)
	}
	st := lookupStruct(pkg.scope, "S")
	out, err := generate(pkg, []typePair{{Dst: st, Src: st, SameType: true}})
	if err != nil || out != nil {
		t.Fatalf("generate = %q, %v; want nil output", out, err)
	}
	if !strings.Contains(warn.String(), "share one key") {
		t.Errorf("warning = %q", warn.String())
	}
}

// TestLookupStruct_FunctionName covers the !ok branch in lookupStruct when the
// looked-up name resolves to a non-Named type (e.g. a function).
func TestLookupStruct_FunctionName(t *testing.T) {
	dir := makeTmpPkg(t, `package mypkg

func Helper() {}
`)
	pkg, err := loadPackage(dir)
	if err != nil {
		t.Fatalf("loadPackage: %v", err)
	}
	// "Helper" is a function, not a Named struct type → should return nil.
	if got := lookupStruct(pkg.scope, "Helper"); got != nil {
		t.Errorf("lookupStruct(Helper) = %v, want nil", got)
	}
}

// TestTypeStr_ExternalPackage exercises the external-package qualifier branch
// of typeStr (p.Path() != g.pkg.path → return p.Name()).
// []time.Duration is a flat slice whose element type comes from an external
// package; sliceFlatLines calls g.typeStr(t) for the make() expression.
func TestTypeStr_ExternalPackage(t *testing.T) {
	dir := makeTmpPkg(t, `package mypkg

import "time"

type WithDurations struct {
	Items []time.Duration
}
`)
	pkg, err := loadPackage(dir)
	if err != nil {
		t.Fatalf("loadPackage: %v", err)
	}
	out := testGenerateFromPkg(t, pkg, "WithDurations")
	// sliceFlatLines uses g.typeStr([]time.Duration) → "[]time.Duration".
	if !strings.Contains(out, "make([]time.Duration, len(src.Items))") {
		t.Errorf("expected 'time.Duration' in generated code (external pkg qualifier), got:\n%s", out)
	}
}

// TestTypeName_TypeStringWithDot covers the "strip package prefix" branch in
// typeName when types.TypeString returns a qualified name like "pkg.TypeName".
func TestTypeName_TypeStringWithDot(t *testing.T) {
	// Build a fake "time" package and a slice of time.Time.
	// TypeString([]time.Time, nil) returns "[]time.Time" which contains a dot.
	fakePkg := types.NewPackage("time", "time")
	obj := types.NewTypeName(0, fakePkg, "Time", nil)
	namedTime := types.NewNamed(obj, types.NewStruct(nil, nil), nil)

	// Slice of time.Time — unnamed, so the switch falls through to TypeString.
	sl := types.NewSlice(namedTime)
	got := typeName(sl)
	// TypeString = "[]time.Time"; after stripping at last dot → "Time".
	if got != "Time" {
		t.Errorf("typeName([]time.Time) = %q, want %q", got, "Time")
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

	var pairs []typePair
	for _, n := range names {
		tp := lookupStruct(pkg.scope, n)
		if tp == nil {
			t.Fatalf("type %q not found", n)
		}
		pairs = append(pairs, typePair{Dst: tp, Src: tp, SameType: true})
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
	pkg, err := loadPackage(makeTmpPkg(t, `package mypkg
type Src struct{ ID int }
type Dst struct {
	ID   int
	Code string `+"`fastcopier:\",required\"`"+`
}
`))
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	warnOut = &buf
	defer func() { warnOut = os.Stderr }()
	out, err := generate(pkg, []typePair{{Dst: lookupStruct(pkg.scope, "Dst"), Src: lookupStruct(pkg.scope, "Src")}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "CopySrcToDst") || !strings.Contains(buf.String(), "Dst") {
		t.Errorf("Src->Dst must be skipped with a warning; out=%q warn=%q", out, buf.String())
	}
}

func TestMatchFields_UnexportedEmbeddedPointerNotPromoted(t *testing.T) {
	pkg, err := loadPackage(makeTmpPkg(t, `package mypkg
type base struct{ ID int }
type valBase struct{ Name string }
type T struct {
	*base
	valBase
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
	if err := os.WriteFile(path, []byte("package x\n"), 0o644); err != nil {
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
