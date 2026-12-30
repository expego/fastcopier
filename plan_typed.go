package fastcopier

import (
	"maps"
	"reflect"
)

// typedMapFn copies src into a fresh dst map natively; false means the caller must use the generic path.
type typedMapFn func(dst, src reflect.Value) bool

// typedSliceFn copies src into dst with native make/copy; false means the caller must use the generic path.
type typedSliceFn func(dst, src reflect.Value, ctx *copyCtx) bool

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

func typedSlice[E any](dst, src reflect.Value, ctx *copyCtx) bool {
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

// typedPtrFn points dst to a new copy of the scalar src, or makes it nil if nils is set and src is zero.
type typedPtrFn func(dst, src reflect.Value, nils bool)

// typedPtrs holds the native copiers of pointers to scalars; src can be any type of the same kind.
// *float32 is left out, as Value.Float changes a signaling NaN.
var typedPtrs = map[reflect.Type]typedPtrFn{
	reflect.TypeFor[*string]():  func(dst, src reflect.Value, nils bool) { setPtr(dst, src, src.String(), nils) },
	reflect.TypeFor[*bool]():    func(dst, src reflect.Value, nils bool) { setPtr(dst, src, src.Bool(), nils) },
	reflect.TypeFor[*int]():     intPtr[int],
	reflect.TypeFor[*int8]():    intPtr[int8],
	reflect.TypeFor[*int16]():   intPtr[int16],
	reflect.TypeFor[*int32]():   intPtr[int32],
	reflect.TypeFor[*int64]():   intPtr[int64],
	reflect.TypeFor[*uint]():    uintPtr[uint],
	reflect.TypeFor[*uint8]():   uintPtr[uint8],
	reflect.TypeFor[*uint16]():  uintPtr[uint16],
	reflect.TypeFor[*uint32]():  uintPtr[uint32],
	reflect.TypeFor[*uint64]():  uintPtr[uint64],
	reflect.TypeFor[*float64](): func(dst, src reflect.Value, nils bool) { setPtr(dst, src, src.Float(), nils) },
}

func intPtr[T int | int8 | int16 | int32 | int64](dst, src reflect.Value, nils bool) {
	setPtr(dst, src, T(src.Int()), nils)
}

func uintPtr[T uint | uint8 | uint16 | uint32 | uint64](dst, src reflect.Value, nils bool) {
	setPtr(dst, src, T(src.Uint()), nils)
}

// setPtr points dst to a copy of v, the value of src.
func setPtr[T any](dst, src reflect.Value, v T, nils bool) {
	if nils && src.IsZero() { // v == 0 would also hold for -0.0
		dst.SetZero()
		return
	}
	p := new(T) // not &v, which would allocate for a nil too
	*p = v
	dst.Set(reflect.ValueOf(p))
}

// typedPtrFor returns the native copier from srcType to dstType, a pointer, or nil; Merge writes through old pointers.
func typedPtrFor(ctx *copyCtx, elem plan, dstType, srcType reflect.Type) typedPtrFn {
	if ctx.skipZeroFields || !keepsKind(elem, dstType.Elem(), srcType) {
		return nil
	}
	return typedPtrs[dstType]
}

// keepsKind reports whether elem copies srcType to dstType with one Set or a conversion to the same kind, so zero stays zero.
func keepsKind(elem plan, dstType, srcType reflect.Type) bool {
	switch elem.(type) {
	case assignPlan, opaquePlan, convertPlan:
		return dstType.Kind() == srcType.Kind()
	}
	return false
}

// setPlain is dst.Set(src) for two values of one type, without its type check and typed move for common scalars.
func setPlain(dst, src reflect.Value) {
	switch src.Kind() { //nolint:exhaustive
	case reflect.String:
		dst.SetString(src.String())
	case reflect.Bool:
		dst.SetBool(src.Bool())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		dst.SetInt(src.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		dst.SetUint(src.Uint())
	case reflect.Float64: // SetFloat changes a signaling NaN in a float32
		dst.SetFloat(src.Float())
	default:
		dst.Set(src)
	}
}
