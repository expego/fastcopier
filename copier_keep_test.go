package fastcopier

import (
	"reflect"
	"sync/atomic"
	"testing"
)

type keepIn struct {
	A, B int
	Skip int `fastcopier:"-"`
	priv int
}

type keepInA struct{ A int }

type keepDst struct {
	M    keepIn
	Data any
}

type keepSrc[T any] struct {
	M    T
	Data any
}

type keepArrElem[T any] struct {
	I    T
	Data any
}

// keepCopy copies s into d and returns d, so table rows stay one line each.
func keepCopy[D, S any](d D, s S, o ...Option) func() (any, error) {
	return func() (any, error) { err := Copy(&d, &s, o...); return d, err }
}

// Fields the source does not write must keep dst's values, whatever kind of value the struct comes from.
func TestCopyKeepsUnwrittenFields(t *testing.T) {
	in := keepIn{A: 1, B: 99, Skip: 77, priv: 55}
	kept := func(a int) keepIn { return keepIn{A: a, B: 99, Skip: 77, priv: 55} }
	cases := []struct {
		name string
		run  func() (any, error)
		want any
	}{
		{"array of structs", keepCopy([2]keepArrElem[keepIn]{{I: in}, {I: in}}, [2]keepArrElem[keepInA]{{I: keepInA{10}}, {I: keepInA{20}}}),
			[2]keepArrElem[keepIn]{{I: kept(10)}, {I: kept(20)}}},
		{"struct from map", keepCopy(keepDst{M: in}, keepSrc[map[string]any]{M: map[string]any{"A": 10}}), keepDst{M: kept(10)}},
		{"struct from nil map", keepCopy(keepDst{M: in}, keepSrc[map[string]any]{}), keepDst{M: in}},
		{"struct from any", keepCopy(keepDst{M: in}, keepSrc[any]{M: keepInA{10}}), keepDst{M: kept(10)}},
		{"struct from any of same type", keepCopy(keepDst{M: in}, keepSrc[any]{M: keepIn{A: 10, B: 20, Skip: 3, priv: 4}}),
			keepDst{M: keepIn{A: 10, B: 20, Skip: 77, priv: 55}}},
		{"struct from nil any", keepCopy(keepDst{M: in}, keepSrc[any]{}), keepDst{}},
		{"struct from any of map", keepCopy(keepDst{M: in}, keepSrc[any]{M: map[string]any{"A": 10}}), keepDst{M: kept(10)}},
		{"struct from pointer", keepCopy(keepDst{M: in}, keepSrc[*keepInA]{M: &keepInA{10}}), keepDst{M: kept(10)}},
		{"struct from nil pointer", keepCopy(keepDst{M: in}, keepSrc[*keepInA]{}), keepDst{}},
		{"struct from struct", keepCopy(keepDst{M: in}, keepSrc[keepInA]{M: keepInA{10}}), keepDst{M: kept(10)}},
		{"same type", keepCopy(keepDst{M: in}, keepDst{M: keepIn{A: 10, B: 20, Skip: 3, priv: 4}}),
			keepDst{M: keepIn{A: 10, B: 20, Skip: 77, priv: 55}}},
		{"top-level map, nested map", keepCopy(keepDst{M: in, Data: 5}, map[string]any{"M": map[string]any{"A": 10}}), keepDst{M: kept(10), Data: 5}},
		{"top-level map, struct", keepCopy(keepDst{M: in, Data: 5}, map[string]any{"M": keepInA{10}}), keepDst{M: kept(10), Data: 5}},
		{"top-level map, nil value", keepCopy(keepDst{M: in, Data: 5}, map[string]any{"M": nil}), keepDst{Data: 5}},
		{"array from array of any", keepCopy([2]keepIn{in, in}, [2]any{keepInA{10}, map[string]any{"A": 20}}), [2]keepIn{kept(10), kept(20)}},
		{"array from array of maps", keepCopy([2]keepIn{in, in}, [2]map[string]any{{"A": 10}, nil}), [2]keepIn{kept(10), in}},
		{"array longer than src", keepCopy([3]keepIn{in, in, in}, [2]any{keepInA{10}, keepInA{20}}), [3]keepIn{kept(10), kept(20), {}}},
		{"array from shorter slice", keepCopy([2]keepIn{in, in}, []any{keepInA{10}}), [2]keepIn{kept(10), {}}},
		{"WithFields", keepCopy(keepDst{M: in, Data: 5}, keepSrc[keepInA]{M: keepInA{10}, Data: 6}, WithFields("Data")), keepDst{M: in, Data: 6}},
		{"skip zero fields", keepCopy(keepDst{M: in, Data: 5}, keepSrc[any]{M: keepInA{10}}, WithSkipZeroFields(true)), keepDst{M: kept(10), Data: 5}},
	}
	for _, tc := range cases {
		got, err := tc.run()
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %+v, %v; want %+v", tc.name, got, err, tc.want)
		}
	}
}

type keepLocked struct {
	L struct {
		Cnt  atomic.Int64 `fastcopier:"-"`
		priv atomic.Int64
		A    int
	}
	Data any
}

// Atomic fields are skipped or unexported, so every kind of source leaves them alone.
func TestCopyKeepsAtomicFields(t *testing.T) {
	var l keepLocked
	l.L.Cnt.Store(7)
	l.L.priv.Store(8)
	cases := []struct {
		name  string
		src   any
		wantA int
	}{
		{"no matching field", &keepSrc[any]{M: 1, Data: 2}, 0},
		{"from any", &struct{ L, Data any }{L: keepInA{3}}, 3},
		{"from map", &map[string]any{"L": map[string]any{"A": 4}}, 4},
	}
	for _, tc := range cases {
		if err := Copy(&l, tc.src); err != nil || l.L.Cnt.Load() != 7 || l.L.priv.Load() != 8 || l.L.A != tc.wantA {
			t.Errorf("%s: Cnt %d, priv %d, A %d, err %v; want 7, 8, %d", tc.name, l.L.Cnt.Load(), l.L.priv.Load(), l.L.A, err, tc.wantA)
		}
	}
}

type keepEmbed struct {
	*keepInA
	Data any
}

// An unexported embedded pointer the source does not name stays in place.
func TestCopyKeepsUnexportedEmbeddedPointer(t *testing.T) {
	e := keepEmbed{keepInA: &keepInA{5}}
	keep := e.keepInA
	if err := Copy(&e, &keepSrc[keepInA]{Data: 1}); err != nil || e.keepInA != keep || e.A != 5 || e.Data != 1 {
		t.Errorf("got %+v (same pointer %v), err %v", e, e.keepInA == keep, err)
	}
}
