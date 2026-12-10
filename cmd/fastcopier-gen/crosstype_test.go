package main

import (
	"bytes"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"
)

// stubImporter serves a fake fastcopier package so generated code can be type-checked offline.
type stubImporter struct{}

func (stubImporter) Import(path string) (*types.Package, error) {
	if path != "github.com/expego/fastcopier" {
		return importer.Default().Import(path)
	}
	pkg := types.NewPackage(path, "fastcopier")
	anyT := types.Universe.Lookup("any").Type()
	errT := types.Universe.Lookup("error").Type()
	str := types.Typ[types.String]
	param := func(ts ...types.Type) *types.Tuple {
		vs := make([]*types.Var, len(ts))
		for i, t := range ts {
			vs[i] = types.NewVar(token.NoPos, pkg, "", t)
		}
		return types.NewTuple(vs...)
	}
	pkg.Scope().Insert(types.NewFunc(token.NoPos, pkg, "Copy",
		types.NewSignatureType(nil, nil, nil, param(anyT, anyT), param(errT), false)))
	pkg.Scope().Insert(types.NewFunc(token.NoPos, pkg, "RegisterTaggedCopier",
		types.NewSignatureType(nil, nil, nil, param(anyT, str), nil, false)))
	pkg.Scope().Insert(slicesOverlapStub(pkg))
	pkg.MarkComplete()
	return pkg, nil
}

// slicesOverlapStub declares func SlicesOverlap[A, B any](a []A, b []B) bool.
func slicesOverlapStub(pkg *types.Package) *types.Func {
	anyT := types.Universe.Lookup("any").Type()
	tp := func(name string) *types.TypeParam {
		return types.NewTypeParam(types.NewTypeName(token.NoPos, pkg, name, nil), anyT)
	}
	a, b := tp("A"), tp("B")
	params := types.NewTuple(
		types.NewVar(token.NoPos, pkg, "a", types.NewSlice(a)),
		types.NewVar(token.NoPos, pkg, "b", types.NewSlice(b)))
	res := types.NewTuple(types.NewVar(token.NoPos, pkg, "", types.Typ[types.Bool]))
	return types.NewFunc(token.NoPos, pkg, "SlicesOverlap",
		types.NewSignatureType(nil, nil, []*types.TypeParam{a, b}, params, res, false))
}

// assertCompiles type-checks src together with the generated code.
func assertCompiles(t *testing.T, src string, code []byte) {
	t.Helper()
	fset := token.NewFileSet()
	var files []*ast.File
	for name, text := range map[string]string{"src.go": src, "gen.go": string(code)} {
		f, err := parser.ParseFile(fset, name, text, 0)
		if err != nil {
			t.Fatalf("parse %s: %v\n%s", name, err, code)
		}
		files = append(files, f)
	}
	conf := types.Config{Importer: stubImporter{}}
	if _, err := conf.Check("mypkg", fset, files, nil); err != nil {
		t.Errorf("generated code does not compile: %v\n%s", err, code)
	}
}

// genCross generates the cross-type pairs (src, dst) given as name pairs and returns code and warnings.
func genCross(t *testing.T, src string, names ...string) (code []byte, warnings string) {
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
	for i := 0; i+1 < len(names); i += 2 {
		s, d := lookupStruct(pkg.scope, names[i]), lookupStruct(pkg.scope, names[i+1])
		if s == nil || d == nil {
			t.Fatalf("types %q/%q not found", names[i], names[i+1])
		}
		pairs = append(pairs, typePair{Dst: d, Src: s})
	}
	out, err := generate(pkg, pairs)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	return out, buf.String()
}

func TestGenerate_CrossTypeMismatchedFields(t *testing.T) {
	tests := []struct {
		name     string
		decls    string
		src, dst string // field type
		tag      string // tag on the src field
		want     string // substring of generated code; empty means skipped
		reason   string // substring of the warning when skipped
	}{
		{name: "int to int64", src: "int", dst: "int64", want: "dst.X = int64(src.X)"},
		{name: "int to float64", src: "int", dst: "float64", want: "dst.X = float64(src.X)"},
		{name: "float to int", src: "float64", dst: "int32", want: "dst.X = int32(src.X)"},
		{name: "named int to int", decls: "type ID int\n", src: "ID", dst: "int", want: "dst.X = int(src.X)"},
		{name: "int to named int", decls: "type ID int\n", src: "int", dst: "ID", want: "dst.X = ID(src.X)"},
		{name: "string to named string", decls: "type Name string\n", src: "string", dst: "Name", want: "dst.X = Name(src.X)"},
		{name: "complex", src: "complex64", dst: "complex128", want: "dst.X = complex128(src.X)"},
		{name: "renamed int to int64", src: "int", dst: "int64", tag: "`fastcopier:\"X\"`", want: "dst.X = int64(src.Y)"},
		{name: "int to string", src: "int", dst: "string", reason: "X"},
		{name: "bool to int", src: "bool", dst: "int", reason: "X"},
		{name: "string to bytes", src: "string", dst: "[]byte", reason: "X"},
		{name: "slice elem differs", src: "[]int", dst: "[]int64", reason: "X"},
		{name: "ptr to value", src: "*int", dst: "int", reason: "X"},
		{name: "value to ptr", src: "int", dst: "*int", reason: "X"},
		{name: "ptr elem differs", src: "*int", dst: "*int64", reason: "X"},
		{name: "map value differs", src: "map[string]int", dst: "map[string]int64", reason: "X"},
		{name: "struct pair not generated", decls: "type A struct{ N int }\ntype B struct{ M int }\n", src: "A", dst: "B", reason: "X"},
		{name: "identical struct underlying", decls: "type A struct{ N int }\ntype B struct{ N int }\n", src: "A", dst: "B", reason: "X"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srcTag := tc.tag
			srcName := "X"
			if srcTag != "" {
				srcName = "Y"
			}
			src := "package mypkg\n" + tc.decls +
				"type S struct{ " + srcName + " " + tc.src + " " + srcTag + " }\n" +
				"type D struct{ X " + tc.dst + " }\n"
			code, warn := genCross(t, src, "S", "D")
			if tc.want == "" {
				if len(code) != 0 {
					t.Errorf("pair must be skipped, got:\n%s", code)
				}
				if !strings.Contains(warn, "skipping S -> D") || !strings.Contains(warn, tc.reason) {
					t.Errorf("warning must name the pair and field; got %q", warn)
				}
				return
			}
			if warn != "" {
				t.Errorf("unexpected warning %q", warn)
			}
			if !strings.Contains(string(code), tc.want) {
				t.Errorf("want %q in:\n%s", tc.want, code)
			}
			assertCompiles(t, src, code)
		})
	}
}

func TestGenerate_CrossTypeNestedPairs(t *testing.T) {
	const decls = `package mypkg
type A struct{ N int }
type B struct{ N int64 }
type Outer struct {
	In   A
	Rows []A
}
type OuterDst struct {
	In   B
	Rows []B
}
`
	t.Run("nested pair generated", func(t *testing.T) {
		code, warn := genCross(t, decls, "A", "B", "Outer", "OuterDst")
		if warn != "" {
			t.Errorf("unexpected warning %q", warn)
		}
		if !strings.Contains(string(code), "CopyAToB(&dst.In, &src.In)") ||
			!strings.Contains(string(code), "CopyAToB(&dst.Rows[i], &src.Rows[i])") {
			t.Errorf("outer must call the generated nested copier:\n%s", code)
		}
		assertCompiles(t, decls, code)
	})
	t.Run("nested pair skipped drags outer along", func(t *testing.T) {
		src := strings.Replace(decls, "N int64", "N int64 `fastcopier:\",required\"`", 1)
		code, warn := genCross(t, src, "A", "B", "Outer", "OuterDst")
		if len(code) != 0 {
			t.Errorf("both pairs must be skipped, got:\n%s", code)
		}
		if !strings.Contains(warn, "skipping Outer -> OuterDst") {
			t.Errorf("outer skip must be reported, got %q", warn)
		}
	})
}
