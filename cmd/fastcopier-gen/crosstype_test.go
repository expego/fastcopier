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

// stubFastcopier and stubGenrt mirror the public and generated-code packages so output can be type-checked offline.
const stubFastcopier = `package fastcopier

type Context struct{}

func Copy(dst, src any) error                    { return nil }
func RegisterTaggedCopier(fn any, tag string)    {}
`

const stubGenrt = `package genrt

import "github.com/expego/fastcopier"

const V1 = true

func CopyInto(c *fastcopier.Context, dst, src any) error  { return nil }
func EnterPtr(c *fastcopier.Context, p any) (bool, error) { return false, nil }
func LeavePtr(c *fastcopier.Context, p any)               {}
func AcquireContext() *fastcopier.Context                 { return nil }
func AcquireTaggedContext(tag string) *fastcopier.Context { return nil }
func ReleaseContext(c *fastcopier.Context)                {}
func RegisterTaggedContextCopier(fn any, tag string)      {}
func EnterSlice[S ~[]E, E any](c *fastcopier.Context, s S) (bool, error) { return false, nil }
func LeaveSlice[S ~[]E, E any](c *fastcopier.Context, s S)               {}
func EnterMap[M ~map[K]V, K comparable, V any](c *fastcopier.Context, m M) (bool, error) { return false, nil }
func LeaveMap[M ~map[K]V, K comparable, V any](c *fastcopier.Context, m M)               {}
func SlicesOverlap[E any](a, b []E) bool { return false }
func PointsInto[E, D, S any](s []E, dst *D, src *S) bool { return false }
func MixedSlicesOverlap[A, B any](a []A, b []B) bool { return false }
`

// stubHid has types whose parts other packages cannot name.
const (
	stubHid = `package hid

import "m/hid/internal/deep"

type Named map[string]hidden
type Deep map[string]deep.D
type Outer struct{ inner }
type inner struct{ ID int }
type hidden struct{ V []int }
`
	stubDeep = "package deep\n\ntype D struct{ V []int }\n"
)

var stubSources = map[string]string{
	"m/hid":                              stubHid,
	"m/hid/internal/deep":                stubDeep,
	"github.com/expego/fastcopier":       stubFastcopier,
	"github.com/expego/fastcopier/genrt": stubGenrt,
}

// stubImporter serves the stub packages and caches them so genrt sees the same Context type.
type stubImporter struct{ pkgs map[string]*types.Package }

func (si stubImporter) Import(path string) (*types.Package, error) {
	text, ok := stubSources[path]
	if !ok {
		return importer.ForCompiler(token.NewFileSet(), "source", nil).Import(path)
	}
	if p := si.pkgs[path]; p != nil {
		return p, nil
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "stub.go", text, 0)
	if err != nil {
		return nil, err
	}
	p, err := (&types.Config{Importer: si}).Check(path, fset, []*ast.File{f}, nil)
	si.pkgs[path] = p
	return p, err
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
	conf := types.Config{Importer: stubImporter{pkgs: map[string]*types.Package{}}}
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
		{name: "float to int", src: "float64", dst: "int32", want: "dst.X = int32(int64(src.X))"},
		{name: "float to int64", src: "float32", dst: "int64", want: "dst.X = int64(src.X)"},
		{name: "float to named uint", decls: "type U uint8\n", src: "float64", dst: "U", want: "dst.X = U(uint64(src.X))"},
		{name: "int64 to float32", src: "int64", dst: "float32", want: "dst.X = float32(float64(src.X))"},
		{name: "int32 to float32", src: "int32", dst: "float32", want: "dst.X = float32(src.X)"},
		{name: "named int to int", decls: "type ID int\n", src: "ID", dst: "int", want: "dst.X = int(src.X)"},
		{name: "int to named int", decls: "type ID int\n", src: "int", dst: "ID", want: "dst.X = ID(src.X)"},
		{name: "string to named string", decls: "type Name string\n", src: "string", dst: "Name", want: "dst.X = Name(src.X)"},
		{name: "complex", src: "complex64", dst: "complex128", want: "dst.X = complex128(src.X)"},
		{name: "renamed int to int64", src: "int", dst: "int64", tag: "`fastcopier:\"X\"`", want: "dst.X = int64(src.Y)"},
		{name: "int to string", src: "int", dst: "string", reason: "X"},
		{name: "bool to int", src: "bool", dst: "int", reason: "X"},
		{name: "string to bytes", src: "string", dst: "[]byte", reason: "X"},
		{name: "string to array", src: "string", dst: "[16]byte", reason: "X"},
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

func TestGenerate_NamesCompile(t *testing.T) {
	const imports = "package mypkg\nimport (\n\t\"m/hid\"\n\tu \"net/url\"\n\tgs \"go/scanner\"\n\tts \"text/scanner\"\n)\n" +
		"var _ hid.Named; var _ u.URL; var _ gs.Error; var _ ts.Position\n"
	tests := []struct {
		name, decls string
		want        string // in the code, or in the warning when the pair is skipped
		skipped     bool
	}{
		{name: "packages with one name", decls: "type S struct{ A []ts.Position; B []gs.Error }", want: `scanner_2 "go/scanner"`},
		{name: "package named like a func", decls: "type S struct{ U *u.URL }\nfunc url() {}", want: `url_2 "net/url"`},
		{name: "type listed twice", decls: "type S struct{ F []int }", want: "func CopySToS("},
		{name: "unexported type", decls: "type S struct{ F hid.Named }", want: "cannot name hid.hidden", skipped: true},
		{name: "internal package", decls: "type S struct{ F hid.Deep }", want: "cannot name m/hid/internal/deep.D", skipped: true},
		{name: "unexported embedded struct", decls: "type S struct{ hid.Outer; N []int }\ntype D struct{ ID int; N []int }", want: "ID", skipped: true},
		{name: "unexported embedded struct copied whole", decls: "type S struct{ hid.Outer; N []int }", want: "dst.Outer = src.Outer"},
		{name: "type named like a local", decls: "type from struct{ V []int }\ntype S struct{ F []from }", want: "cannot name []from", skipped: true},
		{name: "instantiated generic", decls: "type Box[E any] struct{ V []E }\ntype S struct{ F []Box[string] }", want: "make([]Box[string]"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			src := imports + tc.decls
			var code []byte
			var warn string
			if strings.Contains(src, "type D ") {
				code, warn = genCross(t, src, "S", "D")
			} else {
				text, w := genWithWarnings(t, src, "S", "S")
				code, warn = []byte(text), w
			}
			if got := string(code) + warn; !strings.Contains(got, tc.want) || (len(code) == 0) != tc.skipped {
				t.Errorf("want %q, skipped %v; got:\n%s", tc.want, tc.skipped, got)
			}
			if !tc.skipped {
				assertCompiles(t, src, code)
			}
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
			!strings.Contains(string(code), "CopyAToB(&to[i], &from[i])") {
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

func TestGenerate_CallsOnlyGeneratedCopiers(t *testing.T) {
	const base = `
type A struct{ V []int }
type B struct{ V []int }
type P struct{ N int }
type Q struct{ N int }
`
	tests := []struct {
		name, decls string
		pairs       string // "Src Dst Src Dst ..."
		want        string
	}{
		{"self-referencing pair", "type S struct{ Next *S; Kids []S }\ntype D struct{ Next *S; Kids []S }", "S D", "genrt.CopyInto(c, to, src.Next)"},
		{"dst type in both", "type S struct{ Next *D; Kids []D }\ntype D struct{ Next *D; Kids []D }", "S D", "genrt.CopyInto(c, &to[i], &from[i])"},
		{"pointer to src type", "type T struct{ F *A }", "A B T T", "genrt.CopyInto(c, to, src.F)"},
		{"pointer to dst type", "type T struct{ F *B }", "A B T T", "genrt.CopyInto(c, to, src.F)"},
		{"pointer to flat type", "type T struct{ F *P }", "P Q T T", "v := *src.F"},
		{"slice of src type", "type T struct{ F []A }", "A B T T", "genrt.CopyInto(c, &to[i], &from[i])"},
		{"slice of dst type", "type T struct{ F []B }", "A B T T", "genrt.CopyInto(c, &to[i], &from[i])"},
		{"struct of src type", "type T struct{ F A }", "A B T T", "genrt.CopyInto(c, &dst.F, &src.F)"},
		{"struct of dst type", "type T struct{ F B }", "A B T T", "genrt.CopyInto(c, &dst.F, &src.F)"},
		{"map", "type T struct{ F map[string]A }", "A B T T", "genrt.CopyInto(c, &dstVal, &v)"},
		{"array", "type T struct{ F [2]A }", "A B T T", "genrt.CopyInto(c, &dst.F, &src.F)"},
		{"same-type pair generated too", "type T struct{ F *A }", "A B A A T T", "CopyAToA(to, src.F)"},
		{"slice of another package's namesake", "import \"net/url\"\ntype URL struct{ V []int }\ntype T struct{ F []url.URL }", "URL URL T T", "genrt.CopyInto(c, &to[i], &from[i])"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			src := "package mypkg\n" + tc.decls + base
			code, warn := genCross(t, src, strings.Fields(tc.pairs)...)
			if !strings.Contains(string(code), tc.want) || warn != "" {
				t.Errorf("missing %q (warnings %q) in:\n%s", tc.want, warn, code)
			}
			assertCompiles(t, src, code)
		})
	}
	t.Run("namesake of a pair's src is left to the engine", func(t *testing.T) {
		src := "package mypkg\nimport \"net/url\"\ntype URL struct{ Kids []url.URL }\ntype D struct{ Kids []D }\n"
		if code, warn := genCross(t, src, "URL", "D"); len(code) != 0 || !strings.Contains(warn, "skipping URL -> D") {
			t.Errorf("pair must be skipped, warnings %q, got:\n%s", warn, code)
		}
	})
}
