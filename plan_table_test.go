package fastcopier

import (
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
)

// Invalidation cases for the plan lookup in front of the registry and plan cache.

type ptSrc struct {
	Name string
	Tags []string
	Skip int `copier:"-"`
}

type ptDst struct {
	Name string
	Tags []string
	Skip int `copier:"-"`
}

func ptCopy(t *testing.T, opts ...Option) ptDst {
	t.Helper()
	var d ptDst
	if err := Copy(&d, &ptSrc{Name: "n", Tags: []string{"a"}, Skip: 9}, opts...); err != nil {
		t.Fatal(err)
	}
	return d
}

func resolveDefault(t *testing.T, dst, src reflect.Type) Plan {
	t.Helper()
	ctx := AcquireContext()
	defer ReleaseContext(ctx)
	p, err := resolvePlan(ctx, dst, src)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPlanTable_ClearCacheRebuildsPlans(t *testing.T) {
	typ := reflect.TypeOf(ptSrc{})
	ptCopy(t)
	before := resolveDefault(t, reflect.TypeOf(ptDst{}), typ)
	if again := resolveDefault(t, reflect.TypeOf(ptDst{}), typ); again != before {
		t.Fatal("repeated lookups must return the cached plan")
	}
	ClearCache()
	after := resolveDefault(t, reflect.TypeOf(ptDst{}), typ)
	if after == before {
		t.Error("ClearCache must drop the plan held by the lookup table")
	}
	if d := ptCopy(t); d.Name != "n" || len(d.Tags) != 1 {
		t.Errorf("copy after ClearCache = %+v", d)
	}
}

func TestPlanTable_SetDefaultTagNameSwitchesPlans(t *testing.T) {
	defer SetDefaultTagName(DefaultTagName)
	for i := 0; i < 2; i++ {
		if d := ptCopy(t); d.Skip != 9 {
			t.Fatalf("round %d default tag: Skip = %d, want copied (9)", i, d.Skip)
		}
		SetDefaultTagName("copier")
		if d := ptCopy(t); d.Skip != 0 {
			t.Fatalf("round %d copier tag: Skip = %d, want skipped (0)", i, d.Skip)
		}
		SetDefaultTagName(DefaultTagName)
	}
}

type ptRegSrc struct {
	V int
	S []int
}

type ptRegDst struct {
	V int
	S []int
}

func ptRegKey() customKey {
	return customKey{dstType: reflectTypeOf[ptRegDst](), srcType: reflectTypeOf[ptRegSrc]()}
}

func ptRegCopy(t *testing.T) ptRegDst {
	t.Helper()
	var d ptRegDst
	if err := Copy(&d, &ptRegSrc{V: 1, S: []int{1}}); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestPlanTable_RegistrationWinsAfterCaching(t *testing.T) {
	defer customRegistry.Delete(ptRegKey())
	for i := 0; i < 3; i++ {
		if d := ptRegCopy(t); d.V != 1 {
			t.Fatalf("round %d before registration: V = %d", i, d.V)
		}
		RegisterCopier(func(dst *ptRegDst, src *ptRegSrc) error { dst.V = 100 + i; return nil })
		if d := ptRegCopy(t); d.V != 100+i {
			t.Fatalf("round %d after RegisterCopier: V = %d, want %d", i, d.V, 100+i)
		}
		customRegistry.Delete(ptRegKey())
		if d := ptRegCopy(t); d.V != 1 {
			t.Fatalf("round %d after removal: V = %d, want reflection result 1", i, d.V)
		}
	}
}

func TestPlanTable_RegisterTaggedCopierAfterCaching(t *testing.T) {
	defer customRegistry.Delete(ptRegKey())
	defer SetDefaultTagName(DefaultTagName)
	ptRegCopy(t)
	RegisterTaggedCopier(func(dst *ptRegDst, src *ptRegSrc) error { dst.V = -5; return nil }, "ptbound")
	if d := ptRegCopy(t); d.V != 1 {
		t.Fatalf("tag mismatch must keep reflection, V = %d", d.V)
	}
	SetDefaultTagName("ptbound")
	if d := ptRegCopy(t); d.V != -5 {
		t.Fatalf("tag match must use the copier, V = %d", d.V)
	}
	SetDefaultTagName(DefaultTagName)
	if d := ptRegCopy(t); d.V != 1 {
		t.Fatalf("tag switched back: V = %d, want reflection", d.V)
	}
}

func TestPlanTable_RegisterTaggedContextCopierAfterCaching(t *testing.T) {
	defer customRegistry.Delete(ptRegKey())
	ptRegCopy(t)
	RegisterTaggedContextCopier(func(dst *ptRegDst, src *ptRegSrc, _ *Context) error { dst.V = -7; return nil }, DefaultTagName)
	if d := ptRegCopy(t); d.V != -7 {
		t.Fatalf("context copier not used, V = %d", d.V)
	}
	// Options that a registered copier cannot honour keep the reflection path.
	var d ptRegDst
	if err := Copy(&d, &ptRegSrc{V: 3}, WithSkipZeroFields(true)); err != nil || d.V != 3 {
		t.Fatalf("Merge-style copy: err=%v V=%d, want reflection (3)", err, d.V)
	}
}

func TestPlanTable_PerCallCachesDoNotLeak(t *testing.T) {
	ptCopy(t)
	if d := ptCopy(t, WithFields("Name")); d.Name != "n" || d.Tags != nil {
		t.Errorf("WithFields: %+v", d)
	}
	if d := ptCopy(t); len(d.Tags) != 1 {
		t.Errorf("plain copy after WithFields lost Tags: %+v", d)
	}
	if d := ptCopy(t, WithTagName("copier")); d.Skip != 0 {
		t.Errorf("WithTagName(copier): Skip = %d, want 0", d.Skip)
	}
	if d := ptCopy(t); d.Skip != 9 {
		t.Errorf("plain copy after WithTagName: Skip = %d, want 9", d.Skip)
	}
	if d := ptCopy(t, WithGlobalCache(false)); d.Name != "n" {
		t.Errorf("WithGlobalCache(false): %+v", d)
	}
}

type ptNode struct {
	V    int
	Next *ptNode
}

type ptHolder struct{ N *ptNode }

func ptList() *ptNode { return &ptNode{V: 1, Next: &ptNode{V: 2, Next: &ptNode{V: 3}}} }

func TestPlanTable_DeferredPlanSeesRegistration(t *testing.T) {
	// The recursive edge is the pointer pair, so that is what a registration must hit.
	key := customKey{dstType: reflectTypeOf[*ptNode](), srcType: reflectTypeOf[*ptNode]()}
	defer customRegistry.Delete(key)
	copyList := func() ptHolder {
		var d ptHolder
		if err := Copy(&d, &ptHolder{N: ptList()}); err != nil {
			t.Fatal(err)
		}
		return d
	}
	count := func(n *ptNode) (c int) {
		for ; n != nil; n = n.Next {
			c++
		}
		return
	}
	for i := 0; i < 2; i++ {
		if d := copyList(); count(d.N) != 3 || d.N.Next.Next.V != 3 {
			t.Fatalf("round %d: recursive copy broken", i)
		}
		var calls atomic.Int32
		RegisterCopier(func(dst **ptNode, src **ptNode) error {
			calls.Add(1)
			*dst = &ptNode{V: (*src).V + 1000}
			return nil
		})
		d := copyList()
		if calls.Load() == 0 || d.N.Next == nil || d.N.Next.V < 1000 {
			t.Fatalf("round %d: registration ignored by recursive plan, calls=%d next=%+v", i, calls.Load(), d.N.Next)
		}
		customRegistry.Delete(key)
		if d := copyList(); count(d.N) != 3 || d.N.Next.V != 2 {
			t.Fatalf("round %d: after removal list = %+v", i, d.N.Next)
		}
	}
}

type ptConcA struct {
	ID    int
	Items []string
	Meta  map[string]int
	Child *ptNode
}

type ptConcB struct {
	X, Y int
	Rows []ptConcA
}

func TestPlanTable_ConcurrentFirstUse(t *testing.T) {
	const workers = 32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for i := 0; i < 200; i++ {
				src := ptConcB{X: i, Y: -i, Rows: []ptConcA{{ID: i, Items: []string{"a"}, Meta: map[string]int{"k": i}, Child: ptList()}}}
				var dst ptConcB
				if err := Copy(&dst, &src); err != nil {
					t.Error(err)
					return
				}
				if !reflect.DeepEqual(dst, src) {
					t.Errorf("copy mismatch: %+v vs %+v", dst, src)
					return
				}
				if got, err := Clone(src); err != nil || !reflect.DeepEqual(got, src) {
					t.Errorf("clone mismatch: err=%v", err)
					return
				}
			}
		}()
	}
	close(start)
	wg.Wait()
}

func TestPlanTable_RegisterWhileCopying(t *testing.T) {
	type src struct{ V int }
	type dst struct{ V int }
	key := customKey{dstType: reflectTypeOf[dst](), srcType: reflectTypeOf[src]()}
	defer customRegistry.Delete(key)

	var registered atomic.Bool
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for w := 0; w < 16; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				seen := registered.Load() // read before the copy: the registration already returned
				var d dst
				if err := Copy(&d, &src{V: 1}); err != nil {
					t.Error(err)
					return
				}
				if seen && d.V != 42 {
					t.Errorf("copy started after RegisterCopier returned used the old plan (V=%d)", d.V)
					return
				}
			}
		}()
	}
	for i := 0; i < 50; i++ { // let the table fill with the reflection plan first
		var d dst
		_ = Copy(&d, &src{V: 1})
	}
	RegisterCopier(func(d *dst, s *src) error { d.V = 42; return nil })
	registered.Store(true)
	for i := 0; i < 2000; i++ {
		var d dst
		if err := Copy(&d, &src{V: 1}); err != nil || d.V != 42 {
			t.Fatalf("main goroutine: err=%v V=%d", err, d.V)
		}
	}
	close(stop)
	wg.Wait()
}

func TestPlanTable_ConcurrentInvalidation(t *testing.T) {
	var wg sync.WaitGroup
	stop := make(chan struct{})
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				var d ptDst
				if err := Copy(&d, &ptSrc{Name: "n", Tags: []string{"a"}}); err != nil || d.Name != "n" || len(d.Tags) != 1 {
					t.Errorf("err=%v d=%+v", err, d)
					return
				}
			}
		}()
	}
	for i := 0; i < 200; i++ {
		ClearCache()
		if i%10 == 0 {
			SetDefaultTagName(fmt.Sprintf("fastcopier%d", i%20))
		}
	}
	SetDefaultTagName(DefaultTagName)
	close(stop)
	wg.Wait()
}
