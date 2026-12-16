package fastcopier

import (
	"maps"
	"reflect"
)

// typedMapFn copies src into a fresh dst map natively; false means the caller must use the generic path.
type typedMapFn func(dst, src reflect.Value) bool

// typedSliceFn copies src into dst with native make/copy; false means the caller must use the generic path.
type typedSliceFn func(dst, src reflect.Value, ctx *Context) bool

// typedMaps and typedSlices hold the native copiers of common flat types.
var (
	typedMaps = map[reflect.Type]typedMapFn{
		reflect.TypeFor[map[string]string]():  typedMap[string, string],
		reflect.TypeFor[map[string]int]():     typedMap[string, int],
		reflect.TypeFor[map[string]int64]():   typedMap[string, int64],
		reflect.TypeFor[map[string]float64](): typedMap[string, float64],
		reflect.TypeFor[map[string]bool]():    typedMap[string, bool],
		reflect.TypeFor[map[int]string]():     typedMap[int, string],
		reflect.TypeFor[map[int]int]():        typedMap[int, int],
		reflect.TypeFor[map[int64]string]():   typedMap[int64, string],
	}
	typedSlices = map[reflect.Type]typedSliceFn{
		reflect.TypeFor[[]string]():  typedSlice[string],
		reflect.TypeFor[[]int]():     typedSlice[int],
		reflect.TypeFor[[]int64]():   typedSlice[int64],
		reflect.TypeFor[[]int32]():   typedSlice[int32],
		reflect.TypeFor[[]float64](): typedSlice[float64],
		reflect.TypeFor[[]byte]():    typedSlice[byte],
		reflect.TypeFor[[]bool]():    typedSlice[bool],
	}
)

func typedMap[K comparable, V any](dst, src reflect.Value) bool {
	if !src.CanInterface() || !dst.CanSet() {
		return false
	}
	m, ok := reflect.TypeAssert[map[K]V](src)
	if ok {
		dst.Set(reflect.ValueOf(maps.Clone(m)))
	}
	return ok
}

func typedSlice[E any](dst, src reflect.Value, ctx *Context) bool {
	if !src.CanInterface() || !dst.CanInterface() || !dst.CanAddr() {
		return false
	}
	s, ok := reflect.TypeAssert[[]E](src)
	if !ok {
		return false
	}
	d, ok := reflect.TypeAssert[*[]E](dst.Addr())
	if !ok {
		return false
	}
	if cap(*d) > 0 && reusable(dst, src, len(s), ctx) {
		*d = (*d)[:len(s)]
	} else {
		*d = make([]E, len(s)) // never nil, so an empty src stays empty
	}
	copy(*d, s)
	return true
}
