package fastcopier

import (
	"errors"
	"reflect"
	"runtime/debug"
	"testing"
)

type rdstKid struct {
	Val  int
	Kids []rdstKid
}

type rdstPtrSlice struct {
	Val  int
	Kids []*rdstPtrSlice
}

type rdstPtrMap struct {
	Val  int
	Kids map[string]*rdstPtrMap
}

type rdstPtrArr struct {
	Val  int
	Kids [2]*rdstPtrArr
}

type rdstIface struct {
	Val int
	A   any
}

func TestCopyOntoReachableDst(t *testing.T) {
	// Small stack limit so an infinite recursion fails quickly instead of growing to 1 GiB.
	old := debug.SetMaxStack(4 << 20)
	defer debug.SetMaxStack(old)

	t.Run("slice of structs/chain", func(t *testing.T) {
		x := &rdstKid{Val: 1, Kids: []rdstKid{{Val: 3}, {Val: 2}}}
		want := rdstKid{Val: 1, Kids: []rdstKid{{Val: 3}, {Val: 2}}}
		if err := Copy(&x.Kids[1], x); err != nil {
			t.Fatalf("Copy: %v", err)
		}
		if !reflect.DeepEqual(x.Kids[1], want) {
			t.Fatalf("got %+v, want %+v", x.Kids[1], want)
		}
		if &x.Kids[1].Kids[0] == &x.Kids[0] {
			t.Fatal("dst slice aliased src slice")
		}
	})

	t.Run("slice of structs/cycle", func(t *testing.T) {
		a := make([]rdstKid, 1)
		b := make([]rdstKid, 1)
		a[0] = rdstKid{Val: 1, Kids: b}
		b[0] = rdstKid{Val: 2, Kids: a}
		if err := Copy(&a[0], &b[0]); !errors.Is(err, ErrCircularReference) {
			t.Fatalf("err = %v, want ErrCircularReference", err)
		}
		if a[0].Val != 1 || len(a[0].Kids) != 1 || &a[0].Kids[0] != &b[0] {
			t.Fatalf("dst mutated on error: %+v", a[0])
		}
	})

	t.Run("slice of pointers/chain", func(t *testing.T) {
		y := &rdstPtrSlice{Val: 2}
		x := &rdstPtrSlice{Val: 1, Kids: []*rdstPtrSlice{{Val: 3}, y}}
		want := &rdstPtrSlice{Val: 1, Kids: []*rdstPtrSlice{{Val: 3}, {Val: 2}}}
		if err := Copy(y, x); err != nil {
			t.Fatalf("Copy: %v", err)
		}
		if !reflect.DeepEqual(y, want) {
			t.Fatalf("got %+v, want %+v", y, want)
		}
		if y.Kids[1] == y {
			t.Fatal("dst pointer aliased itself")
		}
	})

	t.Run("slice of pointers/cycle", func(t *testing.T) {
		a, b := &rdstPtrSlice{Val: 1}, &rdstPtrSlice{Val: 2}
		a.Kids = []*rdstPtrSlice{b}
		b.Kids = []*rdstPtrSlice{{Val: 3}, a}
		if err := Copy(a, b); !errors.Is(err, ErrCircularReference) {
			t.Fatalf("err = %v, want ErrCircularReference", err)
		}
		if a.Val != 1 || len(a.Kids) != 1 || a.Kids[0] != b {
			t.Fatalf("dst mutated on error: %+v", a)
		}
	})

	t.Run("map of pointers/chain", func(t *testing.T) {
		y := &rdstPtrMap{Val: 2}
		x := &rdstPtrMap{Val: 1, Kids: map[string]*rdstPtrMap{"a": {Val: 3}, "y": y}}
		want := &rdstPtrMap{Val: 1, Kids: map[string]*rdstPtrMap{"a": {Val: 3}, "y": {Val: 2}}}
		if err := Copy(y, x); err != nil {
			t.Fatalf("Copy: %v", err)
		}
		if !reflect.DeepEqual(y, want) {
			t.Fatalf("got %+v, want %+v", y, want)
		}
		if y.Kids["y"] == y {
			t.Fatal("dst map entry aliased dst")
		}
	})

	t.Run("map of pointers/cycle", func(t *testing.T) {
		a, b := &rdstPtrMap{Val: 1}, &rdstPtrMap{Val: 2}
		a.Kids = map[string]*rdstPtrMap{"b": b}
		b.Kids = map[string]*rdstPtrMap{"a": a}
		if err := Copy(a, b); !errors.Is(err, ErrCircularReference) {
			t.Fatalf("err = %v, want ErrCircularReference", err)
		}
		if a.Val != 1 || len(a.Kids) != 1 || a.Kids["b"] != b {
			t.Fatalf("dst mutated on error: %+v", a)
		}
	})

	t.Run("array of pointers/chain", func(t *testing.T) {
		y := &rdstPtrArr{Val: 2}
		x := &rdstPtrArr{Val: 1, Kids: [2]*rdstPtrArr{{Val: 3}, y}}
		want := &rdstPtrArr{Val: 1, Kids: [2]*rdstPtrArr{{Val: 3}, {Val: 2}}}
		if err := Copy(y, x); err != nil {
			t.Fatalf("Copy: %v", err)
		}
		if !reflect.DeepEqual(y, want) {
			t.Fatalf("got %+v, want %+v", y, want)
		}
		if y.Kids[1] == y {
			t.Fatal("dst array entry aliased dst")
		}
	})

	t.Run("array of pointers/cycle", func(t *testing.T) {
		a, b := &rdstPtrArr{Val: 1}, &rdstPtrArr{Val: 2}
		a.Kids = [2]*rdstPtrArr{b, nil}
		b.Kids = [2]*rdstPtrArr{{Val: 3}, a}
		if err := Copy(a, b); !errors.Is(err, ErrCircularReference) {
			t.Fatalf("err = %v, want ErrCircularReference", err)
		}
		if a.Val != 1 || a.Kids[0] != b || a.Kids[1] != nil {
			t.Fatalf("dst mutated on error: %+v", a)
		}
	})

	t.Run("interface/chain", func(t *testing.T) {
		y := &rdstIface{Val: 2}
		x := &rdstIface{Val: 1, A: y}
		want := &rdstIface{Val: 1, A: &rdstIface{Val: 2}}
		if err := Copy(y, x); err != nil {
			t.Fatalf("Copy: %v", err)
		}
		if !reflect.DeepEqual(y, want) {
			t.Fatalf("got %+v, want %+v", y, want)
		}
		if y.A.(*rdstIface) == y {
			t.Fatal("dst interface aliased dst")
		}
	})

	t.Run("interface/cycle", func(t *testing.T) {
		a, b := &rdstIface{Val: 1}, &rdstIface{Val: 2}
		a.A, b.A = b, a
		if err := Copy(a, b); !errors.Is(err, ErrCircularReference) {
			t.Fatalf("err = %v, want ErrCircularReference", err)
		}
		if a.Val != 1 || a.A != b {
			t.Fatalf("dst mutated on error: %+v", a)
		}
	})

	t.Run("root slice/cycle", func(t *testing.T) {
		var a, b []any
		a = make([]any, 1, 4)
		a[0] = &b
		b = []any{1, &a}
		if err := Copy(&a, &b); !errors.Is(err, ErrCircularReference) {
			t.Fatalf("err = %v, want ErrCircularReference", err)
		}
		if len(a) != 1 || a[0] != &b {
			t.Fatalf("dst mutated on error: %+v", a)
		}
	})

	t.Run("root map/cycle", func(t *testing.T) {
		a := map[string]any{}
		b := map[string]any{}
		a["b"] = &b
		b["a"] = &a
		if err := Copy(&a, &b); !errors.Is(err, ErrCircularReference) {
			t.Fatalf("err = %v, want ErrCircularReference", err)
		}
		if len(a) != 1 || a["b"] != &b {
			t.Fatalf("dst mutated on error: %+v", a)
		}
	})

	t.Run("root array/cycle", func(t *testing.T) {
		var a, b [2]any
		a[0] = &b
		b[1] = &a
		if err := Copy(&a, &b); !errors.Is(err, ErrCircularReference) {
			t.Fatalf("err = %v, want ErrCircularReference", err)
		}
		if a[0] != &b || a[1] != nil {
			t.Fatalf("dst mutated on error: %+v", a)
		}
	})
}

func BenchmarkCopyReachable_Recursive(b *testing.B) {
	src := rdstPtrSlice{Val: 1, Kids: []*rdstPtrSlice{{Val: 2}, {Val: 3}}}
	var dst rdstPtrSlice
	b.ReportAllocs()
	for b.Loop() {
		if err := Copy(&dst, &src); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCopyReachable_Interface(b *testing.B) {
	src := rdstIface{Val: 1, A: &rdstIface{Val: 2}}
	var dst rdstIface
	b.ReportAllocs()
	for b.Loop() {
		if err := Copy(&dst, &src); err != nil {
			b.Fatal(err)
		}
	}
}
