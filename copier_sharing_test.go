package fastcopier

import (
	"errors"
	"reflect"
	"sync"
	"testing"
)

type shLeaf struct {
	V    int
	Tags []string
	M    map[string]int
}

type shLeafDTO struct{ V int }

type shPair struct{ A, B *shLeaf }

type shMixedPair struct {
	A *shLeafDTO
	B *shLeaf
}

type shIfacePair struct{ X, Y any }

type shMapPair struct {
	Ptrs  map[string]*shLeaf
	M1    map[string]int
	M2    map[string]int
	Items []*shLeaf
}

type shNode struct {
	Name string
	Next *shNode
	Any  any
}

type shDept struct {
	Name    string
	Manager *shEmp
	Staff   []shEmp
}

type shEmp struct {
	Name   string
	Tags   map[string]string
	Scores []float64
	Dept   *shDept
	Boss   *shEmp
}

type shOrg struct {
	Depts []shDept
	Emps  []shEmp
	Meta  map[string]string
}

type shInner struct{ X int }

type shOuter struct {
	First shInner
	Y     int
}

type shAddrHolder struct {
	O *shOuter
	I *shInner
}

type shRegHolder struct {
	Name string
	P    shPair
	Q    *shPair
}

var sharePolicies = []struct {
	name   string
	policy CircularRefPolicy
}{
	{"error-policy", CircularRefError},
	{"skip-policy", CircularRefSkip},
}

func shareOpts(p CircularRefPolicy) []Option {
	return []Option{WithPreserveSharing(true), WithCircularReferencePolicy(p)}
}

// buildShOrg mirrors makeOrganisation: one manager and one dept, in a cycle, referenced from many places.
func buildShOrg() *shOrg {
	mgr := &shEmp{Name: "mgr", Tags: map[string]string{"l": "s"}, Scores: []float64{9}}
	dept := &shDept{Name: "eng", Manager: mgr}
	mgr.Dept = dept
	dept.Staff = []shEmp{{Name: "staff", Dept: dept, Boss: mgr}}
	org := &shOrg{Meta: map[string]string{"r": "NA"}}
	for i := 0; i < 3; i++ {
		org.Depts = append(org.Depts, shDept{Name: "d", Manager: mgr})
	}
	for i := 0; i < 4; i++ {
		org.Emps = append(org.Emps, shEmp{
			Name: "e", Tags: map[string]string{"k": "v"}, Scores: []float64{1, 2},
			Dept: dept, Boss: mgr,
		})
	}
	return org
}

func buildShNodeLoop() *shNode {
	n := &shNode{Name: "n"}
	n.Next = n
	n.Any = n
	return n
}

func buildShMapPair() *shMapPair {
	l := &shLeaf{V: 1, Tags: []string{"a"}, M: map[string]int{"x": 1}}
	m := map[string]int{"k": 1}
	return &shMapPair{Ptrs: map[string]*shLeaf{"a": l, "b": l}, M1: m, M2: m, Items: []*shLeaf{l, l}}
}

func buildShPair() *shPair {
	l := &shLeaf{V: 7, Tags: []string{"t"}, M: map[string]int{"m": 1}}
	return &shPair{A: l, B: l}
}

// ── 1. Independence ───────────────────────────────────────────────────────────

func TestPreserveSharing_Independence(t *testing.T) {
	cases := []struct {
		name  string
		build func() any
		dst   func() any
	}{
		{"org-graph", func() any { return buildShOrg() }, func() any { return new(shOrg) }},
		{"self-loop-node", func() any { return buildShNodeLoop() }, func() any { return new(shNode) }},
		{"maps-and-slices", func() any { return buildShMapPair() }, func() any { return new(shMapPair) }},
		{"shared-pair", func() any { return buildShPair() }, func() any { return new(shPair) }},
	}
	for _, pol := range sharePolicies {
		for _, tc := range cases {
			t.Run(pol.name+"/"+tc.name, func(t *testing.T) {
				src, dst := tc.build(), tc.dst()
				if err := Copy(dst, src, shareOpts(pol.policy)...); err != nil {
					t.Fatalf("Copy: %v", err)
				}
				assertNoSharedRefs(t, dst, src)
				mutateGraph(reflect.ValueOf(src), map[shRefKey]bool{})
				if want := tc.build(); !reflect.DeepEqual(dst, want) {
					t.Fatalf("dst changed after mutating src:\n got %+v\nwant %+v", dst, want)
				}
			})
		}
	}
}

type shRefKey struct {
	ptr uintptr
	typ reflect.Type
	n   int
}

func assertNoSharedRefs(t *testing.T, dst, src any) {
	t.Helper()
	srcRefs := map[uintptr]bool{}
	collectRefs(reflect.ValueOf(src), srcRefs, map[shRefKey]bool{})
	dstRefs := map[uintptr]bool{}
	collectRefs(reflect.ValueOf(dst), dstRefs, map[shRefKey]bool{})
	if len(dstRefs) == 0 {
		t.Fatal("walker found no references in dst")
	}
	for p := range dstRefs {
		if srcRefs[p] {
			t.Fatalf("dst references src storage at %#x", p)
		}
	}
}

// collectRefs records every pointer, map and non-empty slice backing reachable from v.
func collectRefs(v reflect.Value, refs map[uintptr]bool, seen map[shRefKey]bool) {
	switch v.Kind() { //nolint:exhaustive
	case reflect.Pointer, reflect.Map, reflect.Slice:
		if v.IsNil() || (v.Kind() == reflect.Slice && v.Cap() == 0) {
			return
		}
		if v.Kind() == reflect.Pointer && v.Type().Elem().Size() == 0 {
			return
		}
		key := shRefKey{ptr: v.Pointer(), typ: v.Type(), n: refLen(v)}
		if seen[key] {
			return
		}
		seen[key] = true
		refs[key.ptr] = true
		walkChildren(v, func(c reflect.Value) { collectRefs(c, refs, seen) })
	default:
		walkChildren(v, func(c reflect.Value) { collectRefs(c, refs, seen) })
	}
}

func refLen(v reflect.Value) int {
	if v.Kind() == reflect.Pointer {
		return 0
	}
	return v.Len()
}

// walkChildren calls fn on each directly contained value of v.
func walkChildren(v reflect.Value, fn func(reflect.Value)) {
	switch v.Kind() { //nolint:exhaustive
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			fn(v.Elem())
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			fn(v.Field(i))
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			fn(v.Index(i))
		}
	case reflect.Map:
		iter := v.MapRange()
		for iter.Next() {
			fn(iter.Value())
		}
	}
}

// mutateGraph changes every settable scalar reachable from v and clears every reachable map.
func mutateGraph(v reflect.Value, seen map[shRefKey]bool) {
	switch v.Kind() { //nolint:exhaustive
	case reflect.Pointer, reflect.Map, reflect.Slice:
		if v.IsNil() {
			return
		}
		key := shRefKey{ptr: v.Pointer(), typ: v.Type(), n: refLen(v)}
		if seen[key] {
			return
		}
		seen[key] = true
	case reflect.Int:
		if v.CanSet() {
			v.SetInt(v.Int() + 1000)
		}
	case reflect.Float64:
		if v.CanSet() {
			v.SetFloat(v.Float() + 1000)
		}
	case reflect.String:
		if v.CanSet() {
			v.SetString(v.String() + "-mutated")
		}
	}
	walkChildren(v, func(c reflect.Value) { mutateGraph(c, seen) })
	if v.Kind() == reflect.Map {
		for _, k := range v.MapKeys() {
			v.SetMapIndex(k, reflect.Value{})
		}
	}
}

// ── 2. Sharing isomorphism ────────────────────────────────────────────────────

func TestPreserveSharing_SharedPointers(t *testing.T) {
	shared := buildShPair()
	equal := &shPair{A: &shLeaf{V: 7}, B: &shLeaf{V: 7}}
	cases := []struct {
		name     string
		src      *shPair
		wantSame bool
	}{
		{"same pointer stays shared", shared, true},
		{"equal but distinct stay distinct", equal, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var dst shPair
			if err := Copy(&dst, tc.src, WithPreserveSharing(true)); err != nil {
				t.Fatalf("Copy: %v", err)
			}
			if dst.A == tc.src.A || dst.B == tc.src.B {
				t.Fatal("dst aliases src")
			}
			if (dst.A == dst.B) != tc.wantSame {
				t.Fatalf("dst.A==dst.B is %v, want %v", dst.A == dst.B, tc.wantSame)
			}
			if dst.A.V != 7 || dst.B.V != 7 {
				t.Fatalf("values not copied: %+v %+v", dst.A, dst.B)
			}
		})
	}
}

func TestPreserveSharing_SharedThroughContainers(t *testing.T) {
	src := buildShMapPair()
	var dst shMapPair
	if err := Copy(&dst, src, WithPreserveSharing(true)); err != nil {
		t.Fatalf("Copy: %v", err)
	}
	l := dst.Ptrs["a"]
	if l == nil || l == src.Ptrs["a"] {
		t.Fatalf("map value not deep-copied: %p", l)
	}
	if dst.Ptrs["b"] != l || dst.Items[0] != l || dst.Items[1] != l {
		t.Fatal("pointer shared via map values and slice elements must stay shared")
	}
	// v1 scope: maps and slices themselves are copied per reference.
	if reflect.ValueOf(dst.M1).Pointer() == reflect.ValueOf(dst.M2).Pointer() {
		t.Fatal("maps are not memoised in v1; expected two dst maps")
	}
}

func TestPreserveSharing_InterfaceHoldingPointers(t *testing.T) {
	l := &shLeaf{V: 3}
	src := shIfacePair{X: l, Y: l}
	var dst shIfacePair
	if err := Copy(&dst, &src, WithPreserveSharing(true)); err != nil {
		t.Fatalf("Copy: %v", err)
	}
	x, okX := dst.X.(*shLeaf)
	y, okY := dst.Y.(*shLeaf)
	if !okX || !okY || x != y || x == l || x.V != 3 {
		t.Fatalf("interface-held pointer not shared: x=%p y=%p src=%p", x, y, l)
	}
}

func TestPreserveSharing_SameSrcPointerToDifferentDstTypes(t *testing.T) {
	l := &shLeaf{V: 5}
	src := shPair{A: l, B: l}
	var dst shMixedPair
	if err := Copy(&dst, &src, WithPreserveSharing(true)); err != nil {
		t.Fatalf("Copy: %v", err)
	}
	if dst.A == nil || dst.A.V != 5 || dst.B == nil || dst.B.V != 5 || dst.B == l {
		t.Fatalf("got A=%+v B=%+v", dst.A, dst.B)
	}
}

// ── 3. Cycles ─────────────────────────────────────────────────────────────────

func TestPreserveSharing_Cycles(t *testing.T) {
	for _, pol := range sharePolicies {
		t.Run(pol.name+"/self-loop", func(t *testing.T) {
			src := buildShNodeLoop()
			dst, err := Clone(src, shareOpts(pol.policy)...)
			if err != nil {
				t.Fatalf("Clone: %v", err)
			}
			if dst == src || dst.Next != dst || dst.Any != any(dst) {
				t.Fatalf("self-loop not rebuilt: dst=%p next=%p any=%v", dst, dst.Next, dst.Any)
			}
		})
		t.Run(pol.name+"/root-self-reference", func(t *testing.T) {
			src := buildShNodeLoop()
			var dst shNode
			if err := Copy(&dst, src, shareOpts(pol.policy)...); err != nil {
				t.Fatalf("Copy: %v", err)
			}
			if dst.Next != &dst || dst.Any != any(&dst) {
				t.Fatalf("root cycle should close on &dst: next=%p any=%v dst=%p", dst.Next, dst.Any, &dst)
			}
		})
		t.Run(pol.name+"/mgr-dept-2-cycle", func(t *testing.T) {
			src := buildShOrg()
			var dst shOrg
			if err := Copy(&dst, src, shareOpts(pol.policy)...); err != nil {
				t.Fatalf("Copy: %v", err)
			}
			assertShOrgShape(t, &dst, src)
		})
	}
}

func assertShOrgShape(t *testing.T, dst, src *shOrg) {
	t.Helper()
	dept := dst.Emps[0].Dept
	if dept == nil || dept == src.Emps[0].Dept {
		t.Fatalf("dept not deep-copied: %p", dept)
	}
	mgr := dept.Manager
	if mgr == nil || mgr.Dept != dept || mgr.Dept.Manager != mgr {
		t.Fatal("mgr <-> dept cycle not rebuilt")
	}
	for i := range dst.Emps {
		if dst.Emps[i].Dept != dept || dst.Emps[i].Boss != mgr {
			t.Fatalf("emp %d does not share dept/mgr", i)
		}
	}
	for i := range dst.Depts {
		if dst.Depts[i].Manager != mgr {
			t.Fatalf("dept %d does not share mgr", i)
		}
	}
	staff := dept.Staff
	if len(staff) != 1 || staff[0].Dept != dept || staff[0].Boss != mgr {
		t.Fatal("cycle through slice-of-struct field not rebuilt")
	}
}

// ── 4. Memo key is (address, type) ────────────────────────────────────────────

func TestPreserveSharing_SameAddressDifferentType(t *testing.T) {
	o := &shOuter{First: shInner{X: 1}, Y: 2}
	src := shAddrHolder{O: o, I: &o.First}
	var dst shAddrHolder
	if err := Copy(&dst, &src, WithPreserveSharing(true)); err != nil {
		t.Fatalf("Copy: %v", err)
	}
	if dst.O == nil || dst.O == o || dst.O.First.X != 1 || dst.O.Y != 2 {
		t.Fatalf("outer wrong: %+v", dst.O)
	}
	if dst.I == nil || dst.I == &o.First || dst.I.X != 1 {
		t.Fatalf("inner wrong: %+v", dst.I)
	}
}

// ── 5. Memo scoping ───────────────────────────────────────────────────────────

func TestPreserveSharing_MemoScopedPerCall(t *testing.T) {
	src := buildShPair()
	var d1, d2 shPair
	if err := Copy(&d1, src, WithPreserveSharing(true)); err != nil {
		t.Fatal(err)
	}
	if err := Copy(&d2, src, WithPreserveSharing(true)); err != nil {
		t.Fatal(err)
	}
	if d1.A == d2.A || d1.A != d1.B || d2.A != d2.B {
		t.Fatalf("calls must not share a memo: d1=%p/%p d2=%p/%p", d1.A, d1.B, d2.A, d2.B)
	}
}

func TestPreserveSharing_ResetClearsMemo(t *testing.T) {
	ctx := newContext()
	ctx.PreserveSharing = true
	ctx.prepare()
	var dst shPair
	src := buildShPair()
	plan, err := resolvePlan(ctx, reflect.TypeOf(dst), reflect.TypeOf(*src))
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Copy(reflect.ValueOf(&dst).Elem(), reflect.ValueOf(src).Elem(), ctx); err != nil {
		t.Fatal(err)
	}
	if len(ctx.memo) == 0 {
		t.Fatal("memo was not used")
	}
	ctx.reset()
	if len(ctx.memo) != 0 || ctx.PreserveSharing {
		t.Fatalf("reset left %d memo entries", len(ctx.memo))
	}
}

func TestPreserveSharing_ResetDropsLargeMemo(t *testing.T) {
	ctx := newContext()
	for i := 0; i <= maxPooledMemo; i++ {
		ctx.remember(memoKey{ptr: uintptr(i + 1)}, reflect.Value{})
	}
	ctx.reset()
	if ctx.memo != nil {
		t.Fatalf("pooled Context kept a %d-entry memo", len(ctx.memo))
	}
}

func TestPreserveSharing_Concurrent(t *testing.T) {
	src := buildShOrg()
	const workers, iters = 8, 50
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				dst, err := Clone(*src, WithPreserveSharing(true))
				if err != nil {
					errs <- err
					return
				}
				if dst.Emps[0].Dept.Manager != dst.Emps[1].Boss || dst.Emps[0].Dept == src.Emps[0].Dept {
					errs <- errors.New("sharing broken under concurrency")
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

// ── 6. Option off ─────────────────────────────────────────────────────────────

func TestPreserveSharing_OffKeepsExpansion(t *testing.T) {
	for _, opts := range [][]Option{nil, {WithPreserveSharing(false)}} {
		src := buildShPair()
		var dst shPair
		if err := Copy(&dst, src, opts...); err != nil {
			t.Fatalf("Copy: %v", err)
		}
		if dst.A == dst.B || dst.A == src.A {
			t.Fatalf("option off must expand shared pointers: A=%p B=%p", dst.A, dst.B)
		}
		var n shNode
		if err := Copy(&n, buildShNodeLoop(), opts...); !errors.Is(err, ErrCircularReference) {
			t.Fatalf("option off must keep CircularRefError, got %v", err)
		}
	}
}

// ── 7. Registered copiers are bypassed ────────────────────────────────────────

func TestPreserveSharing_BypassesRegisteredCopier(t *testing.T) {
	called := false
	RegisterCopier(func(dst, src *shPair) error {
		called = true
		dst.A, dst.B = &shLeaf{V: src.A.V}, &shLeaf{V: src.B.V}
		return nil
	})
	defer customRegistry.Delete(customKey{dstType: reflectTypeOf[shPair](), srcType: reflectTypeOf[shPair]()})

	p := buildShPair()
	src := shRegHolder{Name: "h", P: *p, Q: p}
	var dst shRegHolder
	if err := Copy(&dst, &src, WithPreserveSharing(true)); err != nil {
		t.Fatalf("Copy: %v", err)
	}
	if called {
		t.Fatal("registered copier must be bypassed when sharing is preserved")
	}
	if dst.P.A != dst.P.B || dst.P.A != dst.Q.A || dst.Q.A == p.A {
		t.Fatal("sharing not preserved through the registered type pair")
	}
	var off shRegHolder
	if err := Copy(&off, &src); err != nil || !called {
		t.Fatalf("option off must still use the registered copier: err=%v called=%v", err, called)
	}
}

// ── 8. Clone, Map and Merge ───────────────────────────────────────────────────

func TestPreserveSharing_CloneAndMap(t *testing.T) {
	org := buildShOrg()
	cl, err := Clone(*org, WithPreserveSharing(true))
	if err != nil {
		t.Fatalf("Clone: %v", err)
	}
	assertShOrgShape(t, &cl, org)

	out, err := Map[shEmp, shEmp](org.Emps, WithPreserveSharing(true))
	if err != nil {
		t.Fatalf("Map: %v", err)
	}
	d := out[0].Dept
	if d == nil || d == org.Emps[0].Dept || out[1].Dept != d || d.Manager != out[2].Boss || d.Manager.Dept != d {
		t.Fatal("Map did not preserve sharing")
	}
}

func TestPreserveSharing_NoOpUnderMerge(t *testing.T) {
	src := buildShPair()
	var dst shPair
	if err := Merge(&dst, src, WithPreserveSharing(true)); err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if dst.A == dst.B {
		t.Fatal("Merge must ignore WithPreserveSharing")
	}
	var n shNode
	if err := Merge(&n, buildShNodeLoop(), WithPreserveSharing(true)); !errors.Is(err, ErrCircularReference) {
		t.Fatalf("Merge must keep CircularRefPolicy, got %v", err)
	}
}
