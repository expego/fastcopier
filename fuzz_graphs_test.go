package fastcopier_test

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	fastcopier "github.com/expego/fastcopier"
	"github.com/expego/fastcopier/internal/fuzzref"
)

// Recursive types and cycles, checked against gRef, a small model of the README rules.
// Left out as a known limit: dst sharing between a field and an element.

type GSNode struct {
	ID    int
	Name  string
	Sec   string
	Note  *int
	Next  *GSNode
	Kids  []*GSNode `fastcopier:",keepzero"`
	Vals  []GSNode
	ByKey map[string]*GSNode
	Any   any
}

// GDNode stands for a recursive type that cannot be tagged.
type GDNode struct {
	Key   int
	Name  string
	Sec   string
	Note  *int
	Next  *GDNode
	Kids  []*GDNode
	Vals  []GDNode
	ByKey map[string]*GDNode
	Any   any
}

var (
	gVirtual = map[string]string{"Key": "ID", "Sec": "-", "Note": ",nilonzero", "Vals": ",keepzero"}
	gTags    = fastcopier.WithFieldTags(fastcopier.TagsFor[GDNode, GSNode](gVirtual))
)

type gKey struct {
	p      uintptr
	n      int
	st, dt reflect.Type
}

type gRef struct {
	nilZero, merge, share, virtual, cycled bool
	mask                                   []string // of the outermost struct
	memo                                   map[gKey]reflect.Value
	path                                   map[gKey]bool
}

func (r *gRef) copy(dst, src reflect.Value) {
	switch src.Kind() { //nolint:exhaustive
	case reflect.Pointer:
		r.pointer(dst, src)
	case reflect.Slice, reflect.Map:
		r.aggregate(dst, src)
	case reflect.Interface:
		if src.IsNil() {
			dst.SetZero()
			return
		}
		n := reflect.New(src.Elem().Type()).Elem()
		r.copy(n, src.Elem())
		dst.Set(n)
	case reflect.Struct:
		if src.Type() == reflect.TypeFor[time.Time]() {
			dst.Set(src)
			return
		}
		r.structv(dst, src, nil)
	default:
		dst.Set(src)
	}
}

// enter cuts the back-reference of a cycle; the caller deletes k when it reports true.
func (r *gRef) enter(k gKey, dst reflect.Value) bool {
	if r.path[k] {
		r.cycled = true
		dst.SetZero()
		return false
	}
	if r.path == nil {
		r.path = map[gKey]bool{}
	}
	r.path[k] = true
	return true
}

func (r *gRef) pointer(dst, src reflect.Value) {
	if src.IsNil() {
		dst.SetZero()
		return
	}
	k := gKey{p: src.Pointer(), st: src.Type().Elem(), dt: dst.Type().Elem()}
	if r.share {
		if v, ok := r.memo[k]; ok {
			dst.Set(v)
			return
		}
		v := reflect.New(k.dt)
		r.memo[k] = v
		r.copy(v.Elem(), src.Elem())
		dst.Set(v)
		return
	}
	k.dt = nil // a cycle is one of src, whatever type each visit copies into
	if !r.enter(k, dst) {
		return
	}
	defer delete(r.path, k)
	if r.merge && !dst.IsNil() {
		r.copy(dst.Elem(), src.Elem())
		return
	}
	v := reflect.New(dst.Type().Elem())
	r.copy(v.Elem(), src.Elem())
	dst.Set(v)
}

// aggregate copies a slice or map; only values that hold another one by value can close a cycle without a pointer.
func (r *gRef) aggregate(dst, src reflect.Value) {
	if src.IsNil() {
		dst.SetZero()
		return
	}
	elem := src.Type().Elem().Kind()
	if src.Len() > 0 && (elem == reflect.Struct || elem == reflect.Interface) {
		k := gKey{p: src.Pointer(), n: src.Len(), st: src.Type().Elem()}
		if !r.enter(k, dst) {
			return
		}
		defer delete(r.path, k)
	}
	if src.Kind() == reflect.Slice {
		s := reflect.MakeSlice(dst.Type(), src.Len(), src.Len())
		// Old elements survive in an array big enough to reuse, for Merge and between different element types.
		if (r.merge || dst.Type().Elem() != src.Type().Elem()) && dst.Cap() >= src.Len() {
			reflect.Copy(s, dst)
		}
		for i := range src.Len() {
			r.copy(s.Index(i), src.Index(i))
		}
		dst.Set(s)
		return
	}
	m := dst
	if dst.IsNil() || !r.merge {
		m = reflect.MakeMap(dst.Type())
	}
	for it := src.MapRange(); it.Next(); {
		v := reflect.New(dst.Type().Elem()).Elem()
		r.copy(v, it.Value())
		m.SetMapIndex(it.Key(), v)
	}
	dst.Set(m)
}

func (r *gRef) structv(dst, src reflect.Value, mask []string) {
	cross := dst.Type() != src.Type()
	for i := range src.NumField() {
		name := src.Type().Field(i).Name
		to := name
		if cross && r.virtual && name == "ID" {
			to = "Key"
		}
		df, ok := dst.Type().FieldByName(to)
		tag := df.Tag.Get("fastcopier")
		if cross && r.virtual {
			tag = gVirtual[to]
		}
		s := src.Field(i)
		if !ok || tag == "-" || mask != nil && !slices.Contains(mask, name) || r.merge && s.IsZero() {
			continue
		}
		d := dst.FieldByIndex(df.Index)
		r.copy(d, s)
		r.nilIfEmpty(d, tag)
	}
}

// nilIfEmpty is the rule of ",nilonzero" and WithNilOnZero.
func (r *gRef) nilIfEmpty(v reflect.Value, tag string) {
	if k := v.Kind(); k != reflect.Pointer && k != reflect.Interface && k != reflect.Slice && k != reflect.Map {
		return
	}
	explicit := strings.Contains(tag, ",nilonzero")
	if !explicit && (!r.nilZero || strings.Contains(tag, ",keepzero")) {
		return
	}
	x := v
	for x.Kind() == reflect.Pointer || x.Kind() == reflect.Interface {
		if x = x.Elem(); !x.IsValid() || x.IsZero() {
			// The option alone keeps a zero struct that has settable fields, which time.Time has not.
			if explicit || !x.IsValid() || x.Kind() != reflect.Struct || x.Type() == reflect.TypeFor[time.Time]() {
				v.SetZero()
			}
			return
		}
	}
	if (x.Kind() == reflect.Slice || x.Kind() == reflect.Map) && x.Len() == 0 {
		v.SetZero()
	}
}

// gGraph builds a few nodes; without back edges pointers only lead to later ones.
type gGraph struct {
	g      *fzGen
	nodes  []*GSNode
	notes  []*int
	back   bool
	keys   int
	filled bool // every node has ID 1
}

func gBuild(g *fzGen, back bool, keys int) *GSNode {
	return gBuildAll(g, &gGraph{back: back, keys: keys})[0]
}

func gBuildAll(g *fzGen, b *gGraph) []*GSNode {
	b.g, b.notes = g, []*int{nil, new(int), new(int)}
	*b.notes[2] = 1
	for range 1 + g.n(4) {
		b.nodes = append(b.nodes, &GSNode{})
	}
	for i, n := range b.nodes {
		b.fill(n, i)
		b.children(n, i)
	}
	return b.nodes
}

func (b *gGraph) pick(i int) *GSNode {
	k := b.g.n(len(b.nodes) + 2)
	if k >= len(b.nodes) || !b.back && k <= i {
		return nil
	}
	if k <= i {
		b.g.hit("back-edge")
	}
	return b.nodes[k]
}

func (b *gGraph) fill(n *GSNode, i int) {
	n.ID, n.Name, n.Sec = b.g.n(3), []string{"", "a"}[b.g.n(2)], []string{"", "s"}[b.g.n(2)]
	n.Note, n.Next, n.Any = b.notes[b.g.n(3)], b.pick(i), b.any(i)
	if b.filled {
		n.ID, n.Any = 1, b.pick(i)
	}
}

func (b *gGraph) children(n *GSNode, i int) {
	if k := b.g.n(4); k > 0 {
		n.Kids = make([]*GSNode, k-1)
		for j := range n.Kids {
			n.Kids[j] = b.pick(i)
		}
	}
	if k := b.g.n(4); k > 0 {
		n.Vals = make([]GSNode, k-1)
		for j := range n.Vals {
			b.fill(&n.Vals[j], i)
		}
		if b.back && len(n.Vals) > 0 && b.g.n(6) == 0 {
			n.Vals[0].Vals = n.Vals
			b.g.hit("slice-cycle")
		}
	}
	if k := b.g.n(3); k > 0 {
		n.ByKey = map[string]*GSNode{}
		for _, key := range []string{"a", "b"}[:min(k-1, b.keys)] {
			n.ByKey[key] = b.pick(i)
		}
	}
}

// any yields interface contents: structs, pointers and empty values at some depth.
func (b *gGraph) any(i int) any {
	zero, one := 0, any(0)
	switch b.g.n(20) {
	case 1:
		return b.g.n(2)
	case 2:
		return [][]int{{}, {0}}[b.g.n(2)]
	case 3:
		return b.pick(i)
	case 4:
		return GSNode{}
	case 5:
		return &GSNode{}
	case 6:
		return GSNode{Next: b.pick(i), Kids: []*GSNode{}, Note: &zero}
	case 7:
		return []any{b.pick(i), 0, GSNode{}}
	case 8:
		return map[string]any{"a": b.pick(i)}
	case 9:
		one = b.pick(i)
		return &one
	case 10:
		return [][]any{{new(time.Time), &zero, new([]int), new(*GSNode)}, {}}[b.g.n(2)]
	case 11:
		return new(time.Time)
	case 12:
		return []any{new(*GSNode), &[]int{}, map[string]any{}}[b.g.n(3)]
	case 13:
		if b.back {
			m, s := map[string]any{}, make([]any, 1)
			m["a"], s[0] = m, s
			b.g.hit("any-cycle")
			return []any{m, s}[b.g.n(2)]
		}
	}
	return nil
}

const (
	gCross = iota // GSNode into GDNode
	gSame         // GSNode into GSNode
	gClone        // Clone of GSNode
)

type gCase struct {
	data                                                []byte
	kind                                                int
	virtual, nilZero, merge, share, only, skip, prefill bool
	back                                                bool
	mask                                                []string
}

func gDecode(data []byte) gCase {
	g := &fzGen{b: data, st: map[string]int{}}
	bits := g.n(256)
	c := gCase{virtual: bits&1 != 0, nilZero: bits&2 != 0, merge: bits&4 != 0, share: bits&8 != 0,
		only: bits&16 != 0, skip: bits&32 != 0, prefill: bits&64 != 0, back: bits&128 != 0}
	c.kind = []int{gCross, gCross, gSame, gClone}[g.n(4)]
	c.prefill = c.prefill && c.kind != gClone
	if c.only {
		bits := g.n(256) | g.n(2)<<8
		for i := range reflect.TypeFor[GSNode]().NumField() {
			if f := reflect.TypeFor[GSNode]().Field(i).Name; bits&(1<<i) != 0 || f == "Next" && bits == 0 {
				c.mask = append(c.mask, f)
			}
		}
	}
	c.data = data[min(g.i, len(data)):]
	return c
}

// build returns src, a dst holding a tree of its own when prefill is set, and the patterns generated.
func (c gCase) build() (*GSNode, any, map[string]int) {
	g := &fzGen{b: c.data, st: map[string]int{}}
	keys := 2
	if c.share {
		keys = 1 // the order of map entries would decide where a shared node is first copied
	}
	src := gBuild(g, c.back, keys)
	var dst any = &GDNode{}
	if c.kind != gCross {
		dst = &GSNode{}
	}
	if c.prefill {
		(&gRef{}).copy(reflect.ValueOf(dst).Elem(), reflect.ValueOf(gBuild(g, false, 2)).Elem())
		gKnot(g, reflect.ValueOf(dst).Elem())
	}
	return src, dst, g.st
}

// gKnot makes slices of the tree dst share arrays, also with the slice that holds them.
// Kids are shared only between elements, as sharing between a field and an element is not detected.
func gKnot(g *fzGen, dst reflect.Value) {
	nodes := []reflect.Value{dst}
	if next := dst.FieldByName("Next"); !next.IsNil() {
		nodes = append(nodes, next.Elem())
	}
	roots := len(nodes)
	for i := 0; i < len(nodes); i++ {
		for vals, j := nodes[i].FieldByName("Vals"), 0; j < vals.Len(); j++ {
			nodes = append(nodes, vals.Index(j))
		}
	}
	for range g.n(4) {
		a, b := g.n(len(nodes)), g.n(len(nodes))
		nodes[a].FieldByName("Vals").Set(nodes[b].FieldByName("Vals"))
		if a >= roots && b >= roots {
			nodes[a].FieldByName("Kids").Set(nodes[b].FieldByName("Kids"))
		}
		g.hit("dst-knot")
	}
}

func (c gCase) reference(src *GSNode, dst any) *gRef {
	r := &gRef{nilZero: c.nilZero, merge: c.merge, share: c.share && !c.merge, virtual: c.virtual, memo: map[gKey]reflect.Value{}}
	d, s := reflect.ValueOf(dst).Elem(), reflect.ValueOf(src).Elem()
	if c.kind != gClone { // Clone takes src by value, so no pointer leads to its root
		r.memo[gKey{p: s.UnsafeAddr(), st: s.Type(), dt: d.Type()}] = d.Addr()
	}
	r.structv(d, s, c.mask)
	return r
}

func (c gCase) subject(src *GSNode, dst any) (any, error) {
	opts := []fastcopier.Option{fastcopier.WithPreserveSharing(c.share), fastcopier.WithNilOnZero(c.nilZero),
		fastcopier.WithFields(c.mask...)}
	if c.virtual {
		opts = append(opts, gTags)
	}
	if c.skip {
		opts = append(opts, fastcopier.WithCircularReferencePolicy(fastcopier.CircularRefSkip))
	}
	if c.kind == gClone {
		out, err := fastcopier.Clone(*src, append(opts, fastcopier.WithSkipZeroFields(c.merge))...)
		return &out, err
	}
	if c.merge {
		return dst, fastcopier.Merge(dst, src, opts...)
	}
	return dst, fastcopier.Copy(dst, src, opts...)
}

func checkGraphs(t *testing.T, data []byte) map[string]int {
	t.Helper()
	c := gDecode(data)
	src, dst, st := c.build()
	before, srcSpans := fuzzref.Dump(src, fuzzref.Opts{Graph: true}), oSpans(reflect.ValueOf(src), nil)
	wantSrc, wantDst, _ := c.build()
	ref := c.reference(wantSrc, wantDst)
	got, err := c.subject(src, dst)
	if after := fuzzref.Dump(src, fuzzref.Opts{Graph: true}); after != before {
		t.Fatalf("%+v: src changed\nbefore %s\nafter  %s\ninput %v", c, before, after, data)
	}
	if fails := ref.cycled && !c.skip; fails || err != nil {
		if !fails || !errors.Is(err, fastcopier.ErrCircularReference) {
			t.Fatalf("%+v: err = %v, reference cycle = %v\nsrc %s\ninput %v", c, err, ref.cycled, before, data)
		}
		st["cycle-error"]++
		return st
	}
	want := fuzzref.Dump(wantDst, fuzzref.Opts{Graph: ref.share})
	for range 2 {
		dump, spans := fuzzref.Dump(got, fuzzref.Opts{Graph: ref.share}), oSpans(reflect.ValueOf(got), nil)
		if dump != want {
			t.Fatalf("%+v: dst != reference\nwant %s\ngot  %s\ninput %v", c, want, dump, data)
		}
		for _, s := range spans[1:] { // the first span is dst itself
			if s.within(srcSpans) {
				t.Fatalf("%+v: dst shares memory with src\ndst %s\ninput %v", c, dump, data)
			}
		}
		if c.kind == gClone {
			break
		}
		if got, err = c.subject(src, got); err != nil {
			t.Fatalf("%+v: second copy: %v\ninput %v", c, err, data)
		}
	}
	c.count(st, ref)
	return st
}

func (c gCase) count(st map[string]int, ref *gRef) {
	for name, on := range map[string]bool{
		"virtual": c.virtual, "nil-on-zero": c.nilZero, "merge": c.merge, "share": ref.share, "fields": c.only,
		"cycle-cut": ref.cycled, "prefill": c.prefill, "cross": c.kind == gCross, "clone": c.kind == gClone,
	} {
		if on {
			st[name]++
		}
	}
}

// checkOverlap copies between two nodes of one graph. The result may mix old and new values, but the call must end,
// and a copy that succeeds must leave no value it has not filled: every node starts with ID 1.
func checkOverlap(t *testing.T, data []byte) map[string]int {
	t.Helper()
	g := &fzGen{b: data, st: map[string]int{}}
	bits, i, j := g.n(8), g.n(5), g.n(5)
	nodes := gBuildAll(g, &gGraph{back: true, keys: 2, filled: true})
	dst, src := nodes[i%len(nodes)], nodes[j%len(nodes)]
	opts := []fastcopier.Option{fastcopier.WithSkipZeroFields(bits&3 != 0), fastcopier.WithNilOnZero(bits&4 != 0)}
	if err := fastcopier.Copy(dst, src, opts...); err != nil {
		if !errors.Is(err, fastcopier.ErrCircularReference) {
			t.Fatalf("err = %v\ninput %v", err, data)
		}
		g.hit("overlap-error")
		return g.st
	}
	g.hit("overlap-ok")
	if dump := fuzzref.Dump([]*GSNode{dst, src}, fuzzref.Opts{Graph: true}); strings.Contains(dump, "ID=0") {
		t.Fatalf("a node was linked but not filled: %s\ninput %v", dump, data)
	}
	return g.st
}

func FuzzDifferentialGraphs(f *testing.F) {
	for _, s := range fzSeeds() {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		checkGraphs(t, data)
		checkOverlap(t, data)
	})
}

// TestDifferentialGraphsSweep makes plain go test exercise the recursive shapes deterministically.
func TestDifferentialGraphsSweep(t *testing.T) {
	sweep(t, 11, 3000, 40, 200, checkGraphs, "virtual", "nil-on-zero", "merge", "share", "fields", "cycle-error",
		"cycle-cut", "prefill", "cross", "clone", "back-edge", "slice-cycle", "any-cycle", "dst-knot")
	sweep(t, 97, 3000, 30, 40, checkOverlap, "overlap-ok", "overlap-error", "back-edge")
}
