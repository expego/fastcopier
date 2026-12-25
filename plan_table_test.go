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

func resolveDefault(t *testing.T, dst, src reflect.Type) plan {
	t.Helper()
	ctx := acquireContext("")
	defer releaseContext(ctx)
	p, err := resolvePlan(ctx, dst, src)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPlanTable_ClearCacheRebuildsPlans(t *testing.T) {
	typ := reflect.TypeFor[ptSrc]()
	ptCopy(t)
	before := resolveDefault(t, reflect.TypeFor[ptDst](), typ)
	if again := resolveDefault(t, reflect.TypeFor[ptDst](), typ); again != before {
		t.Fatal("repeated lookups must return the cached plan")
	}
	ClearCache()
	after := resolveDefault(t, reflect.TypeFor[ptDst](), typ)
	if after == before {
		t.Error("ClearCache must drop the plan held by the lookup table")
	}
	if d := ptCopy(t); d.Name != "n" || len(d.Tags) != 1 {
		t.Errorf("copy after ClearCache = %+v", d)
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
	return customKey{dstType: reflect.TypeFor[ptRegDst](), srcType: reflect.TypeFor[ptRegSrc]()}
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
	for i := range 3 {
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

// ptHookPlan is a registered plan that runs hook while the engine is building the plans around it.
type ptHookPlan struct{ hook func() }

func (ptHookPlan) Copy(_, _ reflect.Value, _ *Context) error { return nil }

func (p ptHookPlan) BoundTag() string { p.hook(); return "" }

func TestPlanTable_RegistrationDuringBuild(t *testing.T) {
	type hooked struct{ V int }
	type outer struct {
		R ptRegSrc
		H hooked
		I any
	}
	type outerDst struct {
		R ptRegDst
		H hooked
		I any
	}
	hookKey := customKey{dstType: reflect.TypeFor[hooked](), srcType: reflect.TypeFor[hooked]()}
	defer customRegistry.Delete(hookKey)
	defer customRegistry.Delete(ptRegKey())
	customRegistry.Store(hookKey, ptHookPlan{hook: sync.OnceFunc(func() {
		RegisterCopier(func(dst *ptRegDst, _ *ptRegSrc) error { dst.V = 42; return nil })
	})})

	// I is planned after the registration, in the same call that still holds the old plan of R.
	src := outer{R: ptRegSrc{V: 1}, I: []string{"a"}}
	for i, want := range []int{1, 42} {
		var d outerDst
		if err := Copy(&d, &src); err != nil || d.R.V != want {
			t.Errorf("copy %d: V = %d, err = %v, want %d", i, d.R.V, err, want)
		}
	}
}

func TestPlanTable_FailedBuildKeepsTable(t *testing.T) {
	ptCopy(t)
	before, n := plans.Load(), plans.Load().n
	if err := Copy(&struct{ V chan int }{}, &struct{ V []int }{}); err == nil {
		t.Fatal("want an error")
	}
	if plans.Load() != before || before.n != n {
		t.Error("a failed build must not change the table")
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
	key := customKey{dstType: reflect.TypeFor[*ptNode](), srcType: reflect.TypeFor[*ptNode]()}
	defer customRegistry.Delete(key)
	copyList := func() ptHolder {
		var d ptNode
		if err := Copy(&d, ptList()); err != nil {
			t.Fatal(err)
		}
		return ptHolder{N: &d}
	}
	count := func(n *ptNode) (c int) {
		for ; n != nil; n = n.Next {
			c++
		}
		return
	}
	for i := range 2 {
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
		// The registered copier now replaces the list at the first pointer edge.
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
	for range workers {
		wg.Go(func() {
			<-start
			for i := range 200 {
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
		})
	}
	close(start)
	wg.Wait()
}

func TestPlanTable_ConcurrentFirstUseMatchesSequential(t *testing.T) {
	type src struct {
		Name string
		In   struct{ C chan int }
	}
	type dst struct {
		Name string
		In   struct{ C map[string]int }
	}
	want := fmt.Sprint(Copy(&dst{}, &src{}))
	for range 500 {
		ClearCache()
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				var d dst
				if err := Copy(&d, &src{Name: "n"}); fmt.Sprint(err) != want || d.Name != "" {
					t.Errorf("Copy: err = %v, want %s; dst = %+v", err, want, d)
				}
			})
			wg.Go(func() {
				if _, err := Inspect(&dst{}, &src{}); fmt.Sprint(err) != want {
					t.Errorf("Inspect: err = %v, want %s", err, want)
				}
			})
			wg.Go(func() {
				if l, err := Clone(*ptList()); err != nil || !reflect.DeepEqual(&l, ptList()) {
					t.Errorf("recursive type: %+v, %v", l, err)
				}
			})
		}
		if wg.Wait(); t.Failed() {
			return
		}
	}
}

func TestPlanTable_ReadersWhileTableGrows(t *testing.T) {
	ClearCache()
	src := make([]reflect.Value, 100)
	for i := range src {
		src[i] = reflect.New(reflect.StructOf([]reflect.StructField{
			{Name: "N", Type: reflect.TypeFor[*ptNode]()},
			{Name: fmt.Sprint("F", i), Type: reflect.TypeFor[[]int]()},
		}))
		src[i].Elem().Field(0).Set(reflect.ValueOf(ptList()))
		src[i].Elem().Field(1).Set(reflect.ValueOf([]int{i}))
	}
	var wg sync.WaitGroup
	for w := range 8 {
		wg.Go(func() {
			for i := range src {
				s := src[(i+w*5)%len(src)]
				d := reflect.New(s.Type().Elem())
				if err := Copy(d.Interface(), s.Interface()); err != nil || !reflect.DeepEqual(d.Interface(), s.Interface()) {
					t.Errorf("%v: err = %v, dst = %+v", s.Type(), err, d)
				}
			}
		})
	}
	wg.Wait()
	for _, s := range src {
		if typ := s.Type().Elem(); plans.Load().get(keyFor(typ, typ, defaultFlags)) == nil {
			t.Errorf("no plan stored for %v", typ)
		}
	}
}

func TestPlanTable_RegisterWhileCopying(t *testing.T) {
	type flat struct{ V int }
	type src struct{ F flat }
	type dst struct{ F flat }
	key := customKey{dstType: reflect.TypeFor[flat](), srcType: reflect.TypeFor[flat]()}
	defer customRegistry.Delete(key)

	var registered atomic.Bool
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				seen := registered.Load() // read before the copy: the registration already returned
				var d dst
				if err := Copy(&d, &src{flat{1}}); err != nil {
					t.Error(err)
					return
				}
				if seen && d.F.V != 42 {
					t.Errorf("copy started after RegisterCopier returned used the old plan (V=%d)", d.F.V)
					return
				}
			}
		})
	}
	for range 50 { // let the table fill with the reflection plan first
		var d dst
		_ = Copy(&d, &src{flat{1}})
	}
	RegisterCopier(func(d, _ *flat) error { d.V = 42; return nil })
	registered.Store(true)
	for range 2000 {
		var d dst
		if err := Copy(&d, &src{flat{1}}); err != nil || d.F.V != 42 {
			t.Fatalf("main goroutine: err=%v V=%d", err, d.F.V)
		}
	}
	close(stop)
	wg.Wait()
}

func TestPlanTable_ConcurrentInvalidation(t *testing.T) {
	var wg sync.WaitGroup
	stop := make(chan struct{})
	for range 8 {
		wg.Go(func() {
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
		})
	}
	for i := range 200 {
		ClearCache()
		if i%10 == 0 {
			SetDefaultTagName(fmt.Sprintf("fastcopier%d", i%20))
		}
	}
	SetDefaultTagName(DefaultTagName)
	close(stop)
	wg.Wait()
}
