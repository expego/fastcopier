package fastcopier

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"
)

type (
	recTree  map[string]recTree
	recList  []recList
	recMapSl map[string][]recMapSl
	recPtrM  map[string]*recPtrM
	recArr   [2]*recArr
	recMixed map[string][]*recMixed
	recPtr   *recPtr
	RecSelf  struct {
		*RecSelf
		X int
	}
	RecPing struct{ *RecPong }
	RecPong struct{ *RecPing }
	// Each level doubles the paths to the types below it.
	recTwice[T any]    struct{ A, B *T }
	recTwice4[T any]   = recTwice[recTwice[recTwice[recTwice[T]]]]
	recTwice16[T any]  = recTwice4[recTwice4[recTwice4[recTwice4[T]]]]
	recInStruct[T any] struct{ F T }
)

func recCases() []struct {
	name string
	val  any
} {
	p := recPtrM{"leaf": {}}
	return []struct {
		name string
		val  any
	}{
		{"map-of-self", recTree{"a": {"b": {}}, "c": nil}},
		{"slice-of-self", recList{{{nil}}, nil, nil}},
		{"map-of-slice-of-self", recMapSl{"x": {{"y": nil}}}},
		{"map-of-ptr-to-self", recPtrM{"p": &p}},
		{"array-of-ptr-self", recArr{{}, nil}},
		{"mixed", recMixed{"m": {&recMixed{"n": nil}}}},
		{"array-of-ptr-self in a struct", recInStruct[recArr]{recArr{{}, nil}}},
		{"ptr-to-self in a struct", recInStruct[recPtr]{new(recPtr)}},
		{"embeds a pointer to itself", RecSelf{&RecSelf{X: 2}, 1}},
		{"embed each other", RecPing{&RecPong{&RecPing{}}}},
		{"2^32 paths", recTwice16[recTwice16[int]]{}},
	}
}

// Run one case with -run when debugging: a stack overflow is fatal for the whole test binary.
func TestRecursiveTypes_CopyAndClone(t *testing.T) {
	for _, tc := range recCases() {
		t.Run(tc.name, func(t *testing.T) {
			// An endless plan build must fail the test, not hang the suite.
			hung := time.AfterFunc(20*time.Second, func() { panic(tc.name + ": plan build does not end") })
			defer hung.Stop()
			typ := reflect.TypeOf(tc.val)
			dst := reflect.New(typ)
			if err := Copy(dst.Interface(), tc.val); err != nil {
				t.Fatalf("Copy: %v", err)
			}
			if !reflect.DeepEqual(dst.Elem().Interface(), tc.val) {
				t.Errorf("got %#v, want %#v", dst.Elem().Interface(), tc.val)
			}
			if _, err := Inspect(reflect.New(typ).Interface(), tc.val); err != nil {
				t.Errorf("Inspect: %v", err)
			}
		})
	}
}

func TestRecursiveTypes_NoAliasing(t *testing.T) {
	src := recTree{"a": {"b": {}}}
	var dst recTree
	if err := Copy(&dst, src); err != nil {
		t.Fatal(err)
	}
	dst["a"]["b"]["c"] = nil
	dst["z"] = nil
	if len(src["a"]["b"]) != 0 || len(src) != 1 {
		t.Errorf("source mutated via dst: %#v", src)
	}

	ls := recList{{{nil}}}
	var ld recList
	if err := Copy(&ld, ls); err != nil {
		t.Fatal(err)
	}
	ld[0][0] = recList{nil}
	if len(ls[0][0]) != 1 {
		t.Errorf("slice source mutated via dst: %#v", ls)
	}
}

func TestRecursiveTypes_ValueCycle(t *testing.T) {
	cyclic := func() (any, any) {
		tr := recTree{}
		tr["self"] = tr
		l := recList{nil}
		l[0] = l
		return tr, l
	}
	tests := []struct {
		name   string
		policy CircularRefPolicy
		want   error
	}{
		{"error", CircularRefError, ErrCircularReference},
		{"skip", CircularRefSkip, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr, l := cyclic()
			for _, v := range []any{tr, l} {
				dst := reflect.New(reflect.TypeOf(v))
				err := Copy(dst.Interface(), v, WithCircularReferencePolicy(tt.policy))
				if !errors.Is(err, tt.want) {
					t.Errorf("%T: err = %v, want %v", v, err, tt.want)
				}
			}
		})
	}
	t.Run("skip-nils-back-reference", func(t *testing.T) {
		tr := recTree{}
		tr["self"] = tr
		var dst recTree
		if err := Copy(&dst, tr, WithCircularReferencePolicy(CircularRefSkip)); err != nil {
			t.Fatal(err)
		}
		if v, ok := dst["self"]; !ok || v != nil {
			t.Errorf("dst[self] = %#v, ok=%v; want present nil", v, ok)
		}
	})
}

// recSrc fails as a recA because of C, and as a recB because recB points back to recA.
type (
	recSrc struct {
		Name string
		A, B *recSrc
		C    chan int
	}
	recA struct {
		B *recB
		C map[string]int
	}
	recB struct {
		Name string
		A    *recA
	}
)

func TestRecursiveTypes_FailedBuildLeavesNoPlan(t *testing.T) {
	ClearCache()
	_, want := Inspect(&recB{}, &recSrc{})
	ClearCache()
	_, errA := Inspect(&recA{}, &recSrc{})
	if _, err := Inspect(&recB{}, &recSrc{}); errA == nil || err == nil || err.Error() != want.Error() {
		t.Errorf("recA: %v; then recB: %v, want %v", errA, err, want)
	}

	// Map to struct skips fields it cannot copy, so the failed A must not make B look copyable.
	var d struct {
		A recA
		B recB
	}
	if err := Copy(&d, map[string]recSrc{"B": {Name: "n", A: &recSrc{}}}); err != nil || d.B.Name != "" {
		t.Errorf("err = %v, dst = %+v; want B skipped", err, d)
	}
}

type orderPart struct {
	A, B []int
	Skip []int `fastcopier:"-"`
	Kids []orderItem
}

type orderItem struct{ Part orderPart }

// The type that was copied first must not decide which shared dst slices are found, nor which are replaced.
func TestRecursiveTypes_ResultDoesNotDependOnFirstType(t *testing.T) {
	part := func(a, b []int) orderPart { return orderPart{A: a, B: b, Skip: b} }
	for _, first := range []any{&orderPart{}, &orderItem{}, &SelfNode{}, &[]SelfNode{}} {
		t.Run(fmt.Sprintf("%T", first), func(t *testing.T) {
			ClearCache()
			mustCopy(t, first, first)
			shared, src := make([]int, 1), part([]int{1}, []int{2})

			inList := orderPart{Kids: []orderItem{{part(shared, shared)}}}
			mustCopy(t, &inList, &orderPart{Kids: []orderItem{{src}}})
			assertInts(t, "Kids[0].Part.A", inList.Kids[0].Part.A, 1)
			assertInts(t, "Kids[0].Part.B", inList.Kids[0].Part.B, 2)

			inField := orderItem{part(shared, shared)}
			mustCopy(t, &inField, &orderItem{src})
			if !sameArray(inField.Part.Skip, shared) {
				t.Error("a skipped slice was replaced")
			}

			failed, ring := SelfNode{Any: 1}, selfRing(1)
			if err := Copy(&failed, ring); !errors.Is(err, ErrCircularReference) || failed.Any != nil {
				t.Errorf("err = %v, Any = %v; want a cycle error and nil", err, failed.Any)
			}
		})
	}
}
