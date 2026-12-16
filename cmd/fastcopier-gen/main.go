// fastcopier-gen generates zero-reflection copy functions for Go structs.
//
// Usage (same-type copies):
//
//	//go:generate go run github.com/expego/fastcopier/cmd/fastcopier-gen@v0.1.1 \
//	    -types=Foo,Bar -out=copy_gen.go
//
// Usage (cross-type copy, matching field names):
//
//	//go:generate go run github.com/expego/fastcopier/cmd/fastcopier-gen@v0.1.1 \
//	    -src=UserEntity -dst=UserDTO -out=copy_gen.go
//
// The generated file registers copy functions with fastcopier.RegisterCopier in
// its init() so that fastcopier.Copy automatically routes to them.  Users who
// do not want generated code simply skip go generate; the reflection engine
// handles everything.  To exclude a generated file from a specific build, pass
// -tags fastcopier_no_gen.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"go/format"
	"go/token"
	"go/types"
	"io"
	"log"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"text/template"

	"golang.org/x/tools/go/packages"
)

func main() {
	typesFlag := flag.String("types", "", "Comma-separated type names for same-type copy generation")
	srcFlag := flag.String("src", "", "Source type name (cross-type copy)")
	dstFlag := flag.String("dst", "", "Destination type name (cross-type copy)")
	outFlag := flag.String("out", "fastcopier_gen.go", "Output file name")
	pkgFlag := flag.String("pkg", ".", "Package directory to process")
	tagFlag := flag.String("tag", defaultTag, "Struct tag key the generated copiers honour")
	flag.Parse()
	tagName = *tagFlag

	if *typesFlag == "" && (*srcFlag == "" || *dstFlag == "") {
		log.Fatal("fastcopier-gen: provide -types OR both -src and -dst")
	}

	dir, err := filepath.Abs(*pkgFlag)
	if err != nil {
		log.Fatalf("fastcopier-gen: resolving package dir: %v", err)
	}

	pkg, err := loadPackage(dir)
	if err != nil {
		log.Fatalf("fastcopier-gen: loading package: %v", err)
	}

	pairs, err := collectPairs(pkg, *typesFlag, *srcFlag, *dstFlag)
	if err != nil {
		log.Fatalf("fastcopier-gen: %v", err)
	}

	out, err := generate(pkg, pairs)
	if err != nil {
		log.Fatalf("fastcopier-gen: generating code: %v", err)
	}

	outPath := filepath.Join(dir, *outFlag)
	if err := writeOutput(outPath, out); err != nil {
		log.Fatalf("fastcopier-gen: %v", err)
	}
	if out == nil {
		fmt.Println("fastcopier-gen: nothing to generate; every type pair is left to reflection")
		return
	}
	fmt.Printf("fastcopier-gen: wrote %s\n", outPath)
}

// collectPairs resolves -types into same-type pairs, or -src/-dst into one cross-type pair.
func collectPairs(pkg *pkgInfo, types, src, dst string) ([]typePair, error) {
	if types != "" {
		var pairs []typePair
		for _, name := range splitComma(types) {
			t := lookupStruct(pkg.scope, name)
			if t == nil {
				return nil, fmt.Errorf("type %q not found in package", name)
			}
			if p := (typePair{Dst: t, Src: t, SameType: true}); !slices.Contains(pairs, p) {
				pairs = append(pairs, p)
			}
		}
		return pairs, nil
	}
	srcTyp := lookupStruct(pkg.scope, src)
	if srcTyp == nil {
		return nil, fmt.Errorf("src type %q not found in package", src)
	}
	dstTyp := lookupStruct(pkg.scope, dst)
	if dstTyp == nil {
		return nil, fmt.Errorf("dst type %q not found in package", dst)
	}
	return []typePair{{Dst: dstTyp, Src: srcTyp}}, nil
}

// writeOutput writes out to path; nil out removes a stale file so its copiers stop registering.
func writeOutput(path string, out []byte) error {
	if out == nil {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("removing stale %s: %w", path, err)
		}
		return nil
	}
	if err := os.WriteFile(path, out, 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}

// ── Package loading ───────────────────────────────────────────────────────────

type pkgInfo struct {
	name  string
	path  string // as returned by types.Package.Path()
	scope *types.Scope
}

func loadPackage(dir string) (*pkgInfo, error) {
	// If there is no go.mod in or above dir, fall back to GOPATH mode so that
	// loadPackage works on bare directories (e.g. in tests).
	env := os.Environ()
	if !hasGoMod(dir) {
		env = append(env, "GO111MODULE=off", "GOWORK=off")
	}

	cfg := &packages.Config{
		Mode: packages.NeedName | packages.NeedTypes | packages.NeedTypesInfo | packages.NeedSyntax,
		Dir:  dir,
		Env:  env,
		// Exclude test files and previously generated files via build tags / patterns.
		Tests: false,
	}
	pkgs, err := packages.Load(cfg, ".")
	if err != nil {
		return nil, fmt.Errorf("loading package in %s: %w", dir, err)
	}
	if len(pkgs) == 0 {
		return nil, fmt.Errorf("no packages found in %s", dir)
	}

	// Pick the first non-test package.
	var pkg *packages.Package
	for _, p := range pkgs {
		if !strings.HasSuffix(p.Name, "_test") {
			pkg = p
			break
		}
	}
	if pkg == nil {
		return nil, fmt.Errorf("no non-test package found in %s", dir)
	}

	if pkg.Types == nil || pkg.Types.Name() == "" {
		if len(pkg.Errors) > 0 {
			return nil, fmt.Errorf("loading package in %s: %v", dir, pkg.Errors[0])
		}
		return nil, fmt.Errorf("no packages found in %s", dir)
	}

	if len(pkg.Errors) > 0 && pkg.Types == nil {
		return nil, fmt.Errorf("type-checking %s: %v", dir, pkg.Errors[0])
	}

	return &pkgInfo{name: pkg.Types.Name(), path: pkg.Types.Path(), scope: pkg.Types.Scope()}, nil
}

// hasGoMod reports whether dir or any of its parents contains a go.mod file.
func hasGoMod(dir string) bool {
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

func lookupStruct(scope *types.Scope, name string) *types.Named {
	obj := scope.Lookup(name)
	if obj == nil {
		return nil
	}
	named, ok := obj.Type().(*types.Named)
	if !ok {
		return nil
	}
	if _, ok := named.Underlying().(*types.Struct); !ok {
		return nil
	}
	return named
}

// ── Type model ────────────────────────────────────────────────────────────────

type typePair struct {
	Dst      *types.Named
	Src      *types.Named
	SameType bool
}

const defaultTag = "fastcopier"

// tagName is the struct tag key the copiers are generated for; set once from -tag.
var tagName = defaultTag

// warnOut receives skip warnings.
var warnOut io.Writer = os.Stderr

// fieldKey resolves the matching key of a field; ignored is true for `-` tags.
func fieldKey(f *types.Var, tag string) (key string, ignored bool) {
	key, _, ignored = tagKey(f, tag)
	return key, ignored
}

// embeddedStruct returns the struct behind an embedded (possibly pointer) field, or nil.
func embeddedStruct(f *types.Var) *types.Struct {
	if !f.Anonymous() {
		return nil
	}
	return structBehind(f.Type())
}

// structBehind returns the struct t is or points to, looking through aliases, or nil.
func structBehind(t types.Type) *types.Struct {
	if p, ok := t.Underlying().(*types.Pointer); ok {
		t = p.Elem()
	}
	st, _ := t.Underlying().(*types.Struct)
	return st
}

// ── Type classification ───────────────────────────────────────────────────────

// isFlatGoType mirrors the runtime isFlatType but operates on go/types.Type.
// A type is flat when it contains no heap-allocated fields (no slices, maps,
// pointers, interfaces, channels) — meaning direct assignment is a deep copy.
func isFlatGoType(t types.Type) bool {
	switch u := t.Underlying().(type) {
	case *types.Basic:
		// All basic types (bool, int*, uint*, float*, complex*, string) are flat.
		return true
	case *types.Signature:
		// Function values are reference types but are treated as flat (same as reflect engine).
		return true
	case *types.Array:
		return isFlatGoType(u.Elem())
	case *types.Struct:
		for i := 0; i < u.NumFields(); i++ {
			// Tagged fields need per-field handling, as in the reflection engine.
			if _, tagged := reflect.StructTag(u.Tag(i)).Lookup(tagName); tagged {
				return false
			}
			if !isFlatGoType(u.Field(i).Type()) {
				return false
			}
		}
		return true
	default:
		// Slice, Map, Pointer, Interface, Chan → not flat.
		return false
	}
}

// typeKind classifies a types.Type for code generation.
type typeKind int

const (
	kindFlat        typeKind = iota // scalars, flat structs — direct assignment
	kindSliceFlat                   // []flatType — make + builtin copy
	kindSliceStruct                 // []struct — make + loop
	kindMapFlat                     // map[scalar]scalar — make + range
	kindMapComplex                  // map with non-flat value — make + range + fallback
	kindPointer                     // *T — nil check + new + recurse
	kindStruct                      // non-flat struct — recurse or fallback
	kindFallback                    // anything else — fastcopier.Copy fallback
)

func classifyType(t types.Type) typeKind {
	if isFlatGoType(t) {
		return kindFlat
	}
	switch u := t.Underlying().(type) {
	case *types.Slice:
		elem := u.Elem()
		if isFlatGoType(elem) {
			return kindSliceFlat
		}
		if _, ok := elem.Underlying().(*types.Struct); ok {
			return kindSliceStruct
		}
		return kindFallback
	case *types.Map:
		if isFlatGoType(u.Key()) && isFlatGoType(u.Elem()) {
			return kindMapFlat
		}
		return kindMapComplex
	case *types.Pointer:
		return kindPointer
	case *types.Struct:
		return kindStruct
	default:
		return kindFallback
	}
}

// ── Code generation ───────────────────────────────────────────────────────────

type genData struct {
	PkgName string
	Tag     string
	Funcs   []genFunc
	Imports []string // extra import specs for packages named in generated type expressions
}

type genFunc struct {
	FuncName string
	DstType  string
	SrcType  string
	Lines    []string // body lines (without braces)
	Ctx      bool     // body needs the call's fastcopier.Context (cycle tracking, engine fallbacks)
	Skip     bool     // same-type pair the engine already copies with a plain assign; not registered
}

// enginePlainAssign reports whether the engine copies a t-to-t pair with a single Set, so a registered copier only slows it down.
func enginePlainAssign(t types.Type) bool {
	switch u := t.Underlying().(type) {
	case *types.Basic:
		return u.Kind() != types.UnsafePointer
	case *types.Signature:
		return true
	case *types.Array:
		return enginePlainAssign(u.Elem())
	case *types.Struct:
		for i := 0; i < u.NumFields(); i++ {
			if _, tagged := reflect.StructTag(u.Tag(i)).Lookup(tagName); tagged {
				return false
			}
			if !enginePlainAssign(u.Field(i).Type()) {
				return false
			}
		}
		return true
	}
	return false
}

// NeedsRuntime reports whether the generated file references the fastcopier package.
func (d genData) NeedsRuntime() bool {
	for _, f := range d.Funcs {
		if f.Ctx || !f.Skip {
			return true
		}
	}
	return false
}

// NeedsGenrt reports whether the generated file calls into the generated-code runtime.
func (d genData) NeedsGenrt() bool {
	for _, f := range d.Funcs {
		if f.Ctx || slices.ContainsFunc(f.Lines, func(l string) bool { return strings.Contains(l, "genrt.") }) {
			return true
		}
	}
	return false
}

// generator builds the code for a set of type pairs.
type generator struct {
	pkg      *pkgInfo
	copiers  copierSet
	ctxFuncs map[string]bool   // generated funcs (by public name) that take a Context
	usesCtx  bool              // the func being generated references the Context
	ov       *overlapPlan      // overlap checks of the func being generated
	imports  map[string]string // import path -> package name used by typeStr
	names    *types.Package    // its scope holds every identifier the generated code sees
	unnamed  string            // what the func being generated needs but cannot name
}

// newNames starts the scope of the generated code with its own identifiers, which hide those of pkg.
func newNames(pkg *pkgInfo) *types.Package {
	names := types.NewPackage(pkg.path, pkg.name)
	for _, n := range strings.Fields("fastcopier genrt dst src c err from to skip i k v dstKey dstVal") {
		names.Scope().Insert(types.NewVar(token.NoPos, names, n, types.Typ[types.Invalid]))
	}
	for _, n := range pkg.scope.Names() {
		names.Scope().Insert(pkg.scope.Lookup(n))
	}
	return names
}

// copierSet maps each {src, dst} this run generates to its func name.
// Keys are types, not names: another package may have a type of the same name.
type copierSet map[[2]types.Type]string

func newCopierSet(pairs []typePair) copierSet {
	set := make(copierSet, len(pairs))
	for _, p := range pairs {
		set[[2]types.Type{p.Src, p.Dst}] = "Copy" + p.Src.Obj().Name() + "To" + p.Dst.Obj().Name()
	}
	return set
}

// ctxName is the Context-taking implementation behind a public copier.
func ctxName(fn string) string { return "ctx" + fn }

// callExpr returns a call to generated func fn, threading the Context when fn needs it.
func (g *generator) callExpr(fn, dst, src string) string {
	if g.ctxFuncs[fn] {
		g.usesCtx = true
		return fmt.Sprintf("%s(%s, %s, c)", ctxName(fn), dst, src)
	}
	return fmt.Sprintf("%s(%s, %s)", fn, dst, src)
}

// engineExpr returns an engine fallback that keeps the caller's options and cycle state.
func (g *generator) engineExpr(dst, src string) string {
	g.usesCtx = true
	return fmt.Sprintf("genrt.CopyInto(c, %s, %s)", dst, src)
}

// copyExpr calls the copier this run generates for st -> dt, or the engine when there is none.
func (g *generator) copyExpr(st, dt types.Type, dst, src string) string {
	if fn, ok := g.copiers[[2]types.Type{st, dt}]; ok {
		return g.callExpr(fn, dst, src)
	}
	return g.engineExpr(dst, src)
}

func checked(call string) string { return "if err := " + call + "; err != nil { return err }" }

// typeStr returns the Go source representation of t and sets g.unnamed when that does not mean t in the generated file.
func (g *generator) typeStr(t types.Type) string {
	s := types.TypeString(t, g.qualifier)
	if tv, err := types.Eval(token.NewFileSet(), g.names, token.NoPos, s); err != nil || !types.Identical(tv.Type, t) {
		g.unnamed = s
	}
	return s
}

// qualifier returns the name p is imported under, numbered when its own name is taken.
func (g *generator) qualifier(p *types.Package) string {
	if p.Path() == g.pkg.path {
		return "" // same package — no qualifier needed
	}
	if i := strings.LastIndex("/"+p.Path()+"/", "/internal/"); i >= 0 && !strings.HasPrefix(g.pkg.path+"/", p.Path()[:i]) {
		return p.Path() // not importable here: typeStr cannot evaluate a path
	}
	if name, ok := g.imports[p.Path()]; ok {
		return name
	}
	name := p.Name()
	for n := 2; g.names.Scope().Insert(types.NewPkgName(token.NoPos, g.names, name, p)) != nil; n++ {
		name = fmt.Sprintf("%s_%d", p.Name(), n)
	}
	g.imports[p.Path()] = name
	return name
}

// importSpecs renders import lines sorted by path, aliasing a package whose name differs from its path's last element.
func importSpecs(imports map[string]string) []string {
	paths := make([]string, 0, len(imports))
	for p := range imports {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	specs := make([]string, len(paths))
	for i, p := range paths {
		if path.Base(p) == imports[p] {
			specs[i] = strconv.Quote(p)
		} else {
			specs[i] = imports[p] + " " + strconv.Quote(p)
		}
	}
	return specs
}

// generate returns nil source when every pair was skipped.
func generate(pkg *pkgInfo, pairs []typePair) ([]byte, error) {
	for _, p := range pairs {
		for _, n := range []*types.Named{p.Src, p.Dst} {
			if err := checkResolved(n); err != nil {
				return nil, err
			}
		}
	}
	pairs = supportedPairs(pairs)
	if len(pairs) == 0 {
		return nil, nil
	}
	g := &generator{pkg: pkg, copiers: newCopierSet(pairs), imports: map[string]string{}, names: newNames(pkg)}

	data := genData{PkgName: pkg.name, Tag: tagName}

	// Needing a Context spreads to callers, so regenerate until the set stops growing.
	for {
		g.ctxFuncs = nextCtxFuncs(g.ctxFuncs, data.Funcs)
		funcs, kept := g.genFuncs(pairs)
		if len(kept) < len(pairs) {
			return generate(pkg, kept) // the others must not call the dropped copiers
		}
		data.Funcs = funcs
		data.Imports = importSpecs(g.imports)
		if len(nextCtxFuncs(g.ctxFuncs, funcs)) == len(g.ctxFuncs) {
			break
		}
	}

	var buf bytes.Buffer
	if err := fileTmpl.Execute(&buf, data); err != nil {
		return nil, fmt.Errorf("template: %w", err)
	}

	formatted, err := format.Source(buf.Bytes())
	if err != nil {
		// Return the unformatted source to help debug template issues.
		return buf.Bytes(), fmt.Errorf("formatting generated code: %w\n--- unformatted ---\n%s", err, buf.String())
	}
	return formatted, nil
}

// genFuncs also returns the pairs it generated, leaving out, with a warning, those that need something it cannot name.
func (g *generator) genFuncs(pairs []typePair) (funcs []genFunc, kept []typePair) {
	for _, pair := range pairs {
		g.unnamed = ""
		fn := g.genFunc(pair)
		if g.unnamed != "" {
			warnSkip(pair, "generated code cannot name "+g.unnamed)
			continue
		}
		funcs, kept = append(funcs, fn), append(kept, pair)
	}
	return funcs, kept
}

// nextCtxFuncs adds every func that used the Context to prev.
func nextCtxFuncs(prev map[string]bool, funcs []genFunc) map[string]bool {
	next := make(map[string]bool, len(prev)+len(funcs))
	for k := range prev {
		next[k] = true
	}
	for _, f := range funcs {
		if f.Ctx {
			next[f.FuncName] = true
		}
	}
	return next
}

func (g *generator) genFunc(pair typePair) genFunc {
	g.usesCtx = false
	dstName := pair.Dst.Obj().Name()
	srcName := pair.Src.Obj().Name()

	fn := genFunc{
		FuncName: "Copy" + srcName + "To" + dstName,
		DstType:  dstName,
		SrcType:  srcName,
		Skip:     types.Identical(pair.Dst, pair.Src) && enginePlainAssign(pair.Dst),
	}

	g.ov = newOverlapPlan(pair.Dst, pair.Src)
	fps := matchFields(pair.Dst, pair.Src)
	for _, fp := range fps {
		fn.Lines = append(fn.Lines, g.fieldLines(fp)...)
	}
	fn.Lines = append(g.ov.prelude(), fn.Lines...)
	if types.Identical(pair.Dst, pair.Src) {
		// Copy(&x, &x): every field is already in place; the steps below would clear src first.
		fn.Lines = append([]string{"if dst == src {", "\treturn nil", "}"}, fn.Lines...)
	}
	for _, builtin := range []string{"make", "len", "cap", "copy", "new"} {
		if g.pkg.scope.Lookup(builtin) != nil && strings.Contains(strings.Join(fn.Lines, "\n"), builtin+"(") {
			g.unnamed = builtin
		}
	}
	fn.Ctx = g.usesCtx
	return fn
}

// fieldLines returns the Go statements that copy fp.SrcField into fp.DstField.
// Helpers emit @D@/@S@ placeholders for the dst/src field names, which differ for renamed fields.
func (g *generator) fieldLines(fp fieldPair) []string {
	st, dt := fp.SrcField.Type(), fp.DstField.Type()
	var lines []string
	if types.Identical(st, dt) {
		lines = g.identicalLines(st, dt)
	} else {
		lines = g.mismatchLines(st, dt)
	}
	if slices.ContainsFunc(lines, func(l string) bool { return strings.Contains(l, "&dst.@D@") }) { // another copier writes the field
		lines = append(g.ov.nestedResets(dt, st, fp.DstPath, fp.SrcPath), lines...)
	}
	r := strings.NewReplacer("@D@", fp.DstPath, "@S@", fp.SrcPath)
	for i, l := range lines {
		if strings.Contains(l, "@R@") {
			l = strings.ReplaceAll(l, "@R@", g.ov.expr(fp.DstPath))
		}
		lines[i] = r.Replace(l)
	}
	return lines
}

// mismatchLines copies between different types; supportedPairs admitted only conversions and known pairs.
func (g *generator) mismatchLines(st, dt types.Type) []string {
	if _, isSlice := st.Underlying().(*types.Slice); isSlice {
		return g.sliceStructLines(st, dt)
	}
	if fn, ok := g.copiers[[2]types.Type{st, dt}]; ok {
		return []string{checked(g.callExpr(fn, "&dst.@D@", "&src.@S@"))}
	}
	from := "src.@S@"
	if via := viaKind(st, dt); via != types.Invalid {
		from = fmt.Sprintf("%s(%s)", g.typeStr(types.Typ[via]), from)
	}
	return []string{fmt.Sprintf("dst.@D@ = %s(%s)", g.typeStr(dt), from)}
}

// identicalLines fills new memory through a local and links it into dst last, as src may reach dst.
func (g *generator) identicalLines(st, dt types.Type) []string {
	var lines []string
	switch classifyType(st) {
	case kindFlat:
		lines = []string{"dst.@D@ = src.@S@"}
	case kindSliceFlat:
		lines = g.sliceFlatLines(st)
	case kindSliceStruct:
		lines = g.sliceStructLines(st, dt)
	case kindMapFlat:
		lines = g.mapLines(st, false)
	case kindMapComplex:
		lines = g.mapLines(st, true)
	case kindPointer:
		lines = g.pointerLines(st)
	case kindStruct:
		lines = []string{checked(g.copyExpr(st, dt, "&dst.@D@", "&src.@S@"))}
	default:
		lines = []string{checked(g.engineExpr("&dst.@D@", "&src.@S@"))}
	}
	return lines
}

func (g *generator) sliceFlatLines(t types.Type) []string {
	return []string{
		"if src.@S@ != nil {",
		"  if dst.@D@ != nil && cap(dst.@D@) >= len(src.@S@) && !@R@ {",
		"    dst.@D@ = dst.@D@[:len(src.@S@)]",
		"    copy(dst.@D@, src.@S@)",
		"  } else {",
		fmt.Sprintf("    to := make(%s, len(src.@S@))", g.typeStr(t)),
		"    copy(to, src.@S@)",
		"    dst.@D@ = to",
		"  }",
		"} else {",
		"  dst.@D@ = nil",
		"}",
	}
}

func (g *generator) sliceStructLines(srcType, dstType types.Type) []string {
	elem, dstElem := srcType.Underlying().(*types.Slice).Elem(), dstType.Underlying().(*types.Slice).Elem()
	newArray := fmt.Sprintf("make(%s, len(from))", g.typeStr(dstType))
	lines := []string{"to := " + newArray}
	if !holdsListOf(dstElem, elem) {
		lines = []string{
			"to := dst.@D@",
			"if dst.@D@ != nil && cap(dst.@D@) >= len(src.@S@) && !@R@ {",
			"  to = to[:len(from)]",
			"} else {",
			"  to = " + newArray,
			"}",
		}
	} else if !types.Identical(dstElem, elem) || hasSkipTag(dstElem, true, map[types.Type]bool{}) {
		// The new array must start with what the copy leaves alone in the old elements.
		return []string{checked(g.engineExpr("&dst.@D@", "&src.@S@"))}
	}
	lines = append(lines,
		"for i := range from {",
		checked(g.copyExpr(elem, dstElem, "&to[i]", "&from[i]")),
		"}",
		"dst.@D@ = to",
	)
	return g.guardAgg(lines, needsAggTrack(elem), "Slice")
}

// guardAgg wraps the copy of a non-nil src field in the engine's cycle tracking when its elements can lead back to it.
// from outlives the write to dst, which can be the same slice or map header as src.
func (g *generator) guardAgg(body []string, track bool, kind string) []string {
	out := []string{"if from := src.@S@; from != nil {"}
	if !track {
		out = append(out, indent(body)...)
	} else {
		g.usesCtx = true
		out = append(out,
			fmt.Sprintf("  skip, err := genrt.Enter%s(c, src.@S@)", kind),
			"  if err != nil { return err }",
			"  if skip {",
			"    dst.@D@ = nil",
			"  } else {",
		)
		out = append(out, indent(indent(body))...)
		out = append(out, fmt.Sprintf("    genrt.Leave%s(c, from)", kind), "  }")
	}
	return append(out, "} else {", "  dst.@D@ = nil", "}")
}

func indent(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = "  " + l
	}
	return out
}

// needsAggTrack mirrors the engine: a value reaching a map, slice or interface without crossing a pointer can close a cycle.
func needsAggTrack(t types.Type) bool {
	switch u := t.Underlying().(type) {
	case *types.Interface, *types.Map, *types.Slice:
		return true
	case *types.Array:
		return needsAggTrack(u.Elem())
	case *types.Struct:
		for i := 0; i < u.NumFields(); i++ {
			if needsAggTrack(u.Field(i).Type()) {
				return true
			}
		}
	}
	return false
}

func (g *generator) mapLines(t types.Type, complex bool) []string {
	m := t.Underlying().(*types.Map)
	lines := []string{
		fmt.Sprintf("to := make(%s, len(from))", g.typeStr(t)),
		"for k, v := range from {",
	}
	if complex {
		key := "k"
		if !isFlatGoType(m.Key()) {
			// The engine deep-copies keys that hold references, so dst never shares them with src.
			key = "dstKey"
			lines = append(lines,
				fmt.Sprintf("  var dstKey %s", g.typeStr(m.Key())),
				"  "+checked(g.engineExpr("&dstKey", "&k")),
			)
		}
		lines = append(lines,
			fmt.Sprintf("  var dstVal %s", g.typeStr(m.Elem())),
			"  "+checked(g.engineExpr("&dstVal", "&v")),
			"  to["+key+"] = dstVal",
		)
	} else {
		lines = append(lines, "  to[k] = v")
	}
	return g.guardAgg(append(lines, "}", "dst.@D@ = to"), complex && needsAggTrack(m.Elem()), "Map")
}

func (g *generator) pointerLines(t types.Type) []string {
	pt := t.Underlying().(*types.Pointer)
	_, known := g.copiers[[2]types.Type{pt.Elem(), pt.Elem()}]
	if known && isFlatGoType(pt.Elem()) {
		return []string{
			"if src.@S@ != nil {",
			fmt.Sprintf("  to := new(%s)", g.typeStr(pt.Elem())),
			"  " + checked(g.copyExpr(pt.Elem(), pt.Elem(), "to", "src.@S@")),
			"  dst.@D@ = to",
			"} else {",
			"  dst.@D@ = nil",
			"}",
		}
	}
	if !known && isFlatGoType(pt.Elem()) {
		return []string{
			"if src.@S@ != nil {",
			"  v := *src.@S@",
			"  dst.@D@ = &v",
			"} else {",
			"  dst.@D@ = nil",
			"}",
		}
	}
	call := g.copyExpr(pt.Elem(), pt.Elem(), "to", "src.@S@")
	g.usesCtx = true
	// Pointers are where cycles close, so they are tracked exactly like the engine's pointer plan.
	return []string{
		"if src.@S@ != nil {",
		"  skip, err := genrt.EnterPtr(c, src.@S@)",
		"  if err != nil { return err }",
		"  if skip {",
		"    dst.@D@ = nil",
		"  } else {",
		fmt.Sprintf("    to := new(%s)", g.typeStr(pt.Elem())),
		"    err = " + call,
		"    genrt.LeavePtr(c, src.@S@)",
		"    if err != nil { return err }",
		"    dst.@D@ = to",
		"  }",
		"} else {",
		"  dst.@D@ = nil",
		"}",
	}
}

// ── Templates ─────────────────────────────────────────────────────────────────

var fileTmpl = template.Must(template.New("file").Funcs(template.FuncMap{
	"join":    strings.Join,
	"ctxName": ctxName,
}).Parse(`// Code generated by fastcopier-gen. DO NOT EDIT.

//go:build !fastcopier_no_gen

package {{.PkgName}}

{{if or .NeedsRuntime .NeedsGenrt .Imports}}import (
{{- if .NeedsRuntime}}
	fastcopier "github.com/expego/fastcopier"
{{- end}}
{{- if .NeedsGenrt}}
	"github.com/expego/fastcopier/genrt"
{{- end}}
{{- range .Imports}}
	{{.}}
{{- end}}
)
{{end}}{{if .NeedsGenrt}}
const _ = genrt.V1
{{end}}{{if .NeedsRuntime}}
func init() {
{{- range .Funcs}}{{if not .Skip}}
	{{if .Ctx}}genrt.RegisterTaggedContextCopier({{ctxName .FuncName}}{{else}}fastcopier.RegisterTaggedCopier({{.FuncName}}{{end}}, {{printf "%q" $.Tag}})
{{- end}}{{end}}
}
{{end}}{{range .Funcs}}
// {{.FuncName}} copies src into dst with zero reflection overhead.
{{if .Skip}}// It is not registered: fastcopier.Copy already assigns this flat type directly.
{{else}}// It is auto-registered with {{if .Ctx}}genrt.RegisterTaggedContextCopier{{else}}fastcopier.RegisterTaggedCopier{{end}} so that
// fastcopier.Copy(&dst, &src) routes here automatically.
{{end}}// You may also call it directly for the lowest possible overhead.
func {{.FuncName}}(dst *{{.DstType}}, src *{{.SrcType}}) error {
{{- if .Ctx}}
	c := genrt.{{if eq $.Tag "fastcopier"}}AcquireContext(){{else}}AcquireTaggedContext({{printf "%q" $.Tag}}){{end}}
	err := {{ctxName .FuncName}}(dst, src, c)
	genrt.ReleaseContext(c)
	return err
}

func {{ctxName .FuncName}}(dst *{{.DstType}}, src *{{.SrcType}}, c *fastcopier.Context) error {
{{- end}}
{{- range .Lines}}
	{{.}}
{{- end}}
	return nil
}
{{end}}`))

// ── Helpers ───────────────────────────────────────────────────────────────────

func splitComma(s string) []string {
	var out []string
	for p := range strings.SplitSeq(s, ",") {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// supportedPairs drops pairs the reflection engine must handle, warning on warnOut.
func supportedPairs(pairs []typePair) []typePair {
	kept := make([]typePair, 0, len(pairs))
	for _, p := range pairs {
		if r := unsupportedReason(p.Dst, p.Src); r != "" {
			warnSkip(p, r)
			continue
		}
		kept = append(kept, p)
	}
	// Dropping a pair can orphan a field that relied on its copier, so iterate to a fixpoint.
	for changed := true; changed; {
		changed = false
		copiers := newCopierSet(kept)
		next := make([]typePair, 0, len(kept))
		for _, p := range kept {
			if r := mismatchReason(p.Dst, p.Src, copiers); r != "" {
				warnSkip(p, r)
				changed = true
				continue
			}
			next = append(next, p)
		}
		kept = next
	}
	return kept
}

func warnSkip(p typePair, reason string) {
	_, _ = fmt.Fprintf(warnOut, "fastcopier-gen: skipping %s -> %s (%s); reflection handles it\n",
		p.Src.Obj().Name(), p.Dst.Obj().Name(), reason)
}
