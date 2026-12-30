package fastcopier

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"runtime"
	"testing"
	"time"
)

type scalarDst[T any] struct {
	P *T
	N *T `fastcopier:",nilonzero"`
	K *T `fastcopier:",keepzero"`
	V T
}

type scalarSrc[P any] struct{ P, N, K, V P }

// scalarCase copies each value and a pointer to it to pointers of type *T, which must be nil only for a zero under nilonzero.
func scalarCase[T, S any](vals ...S) func(*testing.T) {
	return func(t *testing.T) {
		for _, v := range vals {
			zero := reflect.ValueOf(v).IsZero()
			want := fmt.Sprintf("%#v", reflect.ValueOf(v).Convert(reflect.TypeFor[T]())) // tells -0 from 0 and equates NaNs
			for _, on := range []bool{false, true} {
				var fromVal, fromPtr scalarDst[T]
				mustCopy(t, &fromVal, scalarSrc[S]{v, v, v, v}, WithNilOnZero(on))
				mustCopy(t, &fromPtr, scalarSrc[*S]{&v, &v, &v, &v}, WithNilOnZero(on))
				for _, d := range []scalarDst[T]{fromVal, fromPtr} {
					if (d.P == nil) != (zero && on) || (d.N == nil) != zero || d.K == nil {
						t.Fatalf("%#v, option %v: nil pointers in %+v", v, on, d)
					}
					for _, p := range []*T{d.P, d.N, d.K, &d.V} {
						if p != nil && fmt.Sprintf("%#v", *p) != want {
							t.Errorf("%#v, option %v: got %#v", v, on, *p)
						}
					}
				}
			}
		}
	}
}

type scalarStr string

func TestScalarFields(t *testing.T) {
	negZero := math.Copysign(0, -1)
	t.Run("string", scalarCase[string]("", "x"))
	t.Run("named src", scalarCase[string](scalarStr(""), scalarStr("x")))
	t.Run("named dst", scalarCase[scalarStr]("", "x"))
	t.Run("bool", scalarCase[bool](false, true))
	t.Run("int8", scalarCase[int8](int8(0), math.MinInt8))
	t.Run("uint16", scalarCase[uint16](uint16(0), math.MaxUint16))
	t.Run("float32", scalarCase[float32](float32(0), float32(negZero), 1.5))
	t.Run("float64", scalarCase[float64](0, negZero, math.NaN(), 1.5))
	for ptr, copyTo := range typedPtrs { // a wrong type in the table panics
		dst := reflect.New(ptr).Elem()
		if copyTo(dst, reflect.Zero(ptr.Elem()), false); dst.IsNil() {
			t.Errorf("%v is nil", ptr)
		}
	}
	t.Run("struct", scalarCase[time.Time](time.Time{}, time.Unix(1, 0).UTC()))
}

func TestScalarShortcutsGiveWay(t *testing.T) {
	on, errCopier := WithNilOnZero(true), errors.New("copier ran")
	defer ClearCache()
	defer customRegistry.Delete(typePair{reflect.TypeFor[string](), reflect.TypeFor[scalarStr]()})
	type into struct {
		P *string
		A string
		Q *string
	}
	type intoSrc into
	runRegCases(t, []regCase{
		{"an empty src reaches a copier registered after the first use", func() (any, error) {
			if got, err := copyOnto(struct{ A *string }{}, struct{ A scalarStr }{}, on); err != nil {
				return got, err
			}
			RegisterCopier(func(_ *string, _ *scalarStr) error { return errCopier })
			return copyOnto(struct{ A *string }{}, struct{ A scalarStr }{}, on)
		}, nil, errCopier},
		{"Merge writes through the old pointer and keeps old map entries", func() (any, error) {
			d := nzKinds{P: ptrTo(1), M: map[int]int{1: 1}}
			alias := d.P
			err := Merge(&d, nzKinds{P: new(int), M: map[int]int{}}, on)
			return []int{*alias, len(d.M)}, err
		}, []int{0, 1}, nil},
		{"a shared zero is copied once, also if it changes", func() (any, error) {
			var d into
			err := Copy(&d, intoSrc{&d.A, "x", &d.A}, on, WithPreserveSharing(true))
			return d.Q, err
		}, (*string)(nil), nil},
	})
}

func TestInterfaceSharesOnlyPlainValues(t *testing.T) {
	type refs struct{ S []int }
	build := func(n int) []any {
		return []any{scalarStr("x"), []int{n}, map[int]int{1: n}, &n, refs{[]int{n}}, [1]*int{&n}}
	}
	src := build(1)
	got, err := Clone(src)
	src[1].([]int)[0], src[2].(map[int]int)[1], *src[3].(*int), src[4].(refs).S[0] = 2, 2, 2, 2
	if err != nil || !reflect.DeepEqual(got, build(1)) || !reflect.DeepEqual(src, build(2)) {
		t.Errorf("got %#v, %v", got, err)
	}
}

// A value taken from a struct into an interface must not keep that whole struct in memory.
func TestCopy_InterfaceDoesNotRetainSrc(t *testing.T) {
	type big struct {
		T   time.Time
		Buf [1 << 20]byte
	}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	kept := make([]struct{ T any }, 20)
	for i := range kept {
		mustCopy(t, &kept[i], big{T: time.Now()})
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	if grown := int64(after.HeapAlloc) - int64(before.HeapAlloc); grown > 5<<20 {
		t.Errorf("20 copies of a time keep %d bytes", grown)
	}
	runtime.KeepAlive(kept)
}
