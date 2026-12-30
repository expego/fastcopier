package fastcopier

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"testing"
	"time"
)

type scalarDst[T any] struct {
	P *T
	N *T `fastcopier:",nilonzero"`
	K *T `fastcopier:",keepzero"`
	V T
}

type scalarSrc[P, V any] struct {
	P, N, K P
	V       V
}

// scalarCase copies each value and a pointer to it to pointers of type *T, which must be nil only for a zero under nilonzero.
func scalarCase[T, S any](vals ...S) func(*testing.T) {
	return func(t *testing.T) {
		for _, v := range vals {
			zero := reflect.ValueOf(v).IsZero()
			want := fmt.Sprintf("%#v", reflect.ValueOf(v).Convert(reflect.TypeFor[T]())) // tells -0 from 0 and equates NaNs
			for _, on := range []bool{false, true} {
				var fromVal, fromPtr scalarDst[T]
				mustCopy(t, &fromVal, scalarSrc[S, S]{v, v, v, v}, WithNilOnZero(on))
				mustCopy(t, &fromPtr, scalarSrc[*S, *S]{&v, &v, &v, &v}, WithNilOnZero(on))
				for _, d := range []scalarDst[T]{fromVal, fromPtr} {
					if (d.P == nil) != (zero && on) || (d.N == nil) != zero || d.K == nil {
						t.Fatalf("%#v, option %v: nil pointers in %+v", v, on, d)
					}
					for _, p := range []*T{d.P, d.N, d.K, &d.V} {
						if p != nil && (any(p) == any(&v) || fmt.Sprintf("%#v", *p) != want) {
							t.Errorf("%#v, option %v: got %#v at %p", v, on, *p, p)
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
	t.Run("widened", scalarCase[int64](int32(0), -1))
	for ptr, copyTo := range typedPtrs { // a wrong type in the table panics
		dst := reflect.New(ptr).Elem()
		if copyTo(dst, reflect.Zero(ptr.Elem()), false); dst.IsNil() {
			t.Errorf("%v is nil", ptr)
		}
	}
	t.Run("struct", scalarCase[time.Time](time.Time{}, time.Unix(1, 0).UTC()))
}

func TestScalarShortcutsGiveWay(t *testing.T) {
	on := WithNilOnZero(true)
	errEmpty := errors.New("empty")
	defer ClearCache()
	defer customRegistry.Delete(typePair{reflect.TypeFor[string](), reflect.TypeFor[scalarStr]()})
	type ptrs struct{ A, B *string }
	type regs struct{ A, B scalarStr }
	type into struct {
		P *string
		A string
		Q *string
	}
	type intoSrc into
	copyRegs := func(a scalarStr) (any, error) { return copyOnto(ptrs{}, regs{a, "b"}, on) }
	runRegCases(t, []regCase{
		{"copier registered after the first use", func() (any, error) {
			if got, err := copyRegs(""); err != nil || got.(ptrs).A != nil {
				return got, err
			}
			RegisterCopier(func(dst *string, src *scalarStr) error {
				if *dst = "got " + string(*src); *src == "" {
					return errEmpty
				}
				return nil
			})
			return copyRegs("a")
		}, ptrs{ptrTo("got a"), ptrTo("got b")}, nil},
		{"an empty src still reaches the copier", func() (any, error) { return copyRegs("") }, nil, errEmpty},
		{"a zero still fails to convert", func() (any, error) {
			return copyOnto(ptrs{}, struct{ A int }{}, on)
		}, nil, ErrTypeNonCopyable},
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
