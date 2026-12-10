package fastcopier

import "reflect"

// typedMapFn copies src into a fresh dst map natively; false means the caller must use the generic path.
type typedMapFn func(dst, src reflect.Value) bool

// typedSliceFn copies src into dst with native make/copy; false means the caller must use the generic path.
type typedSliceFn func(dst, src reflect.Value, ctx *Context) bool

func typedMap[K comparable, V any]() typedMapFn {
	return func(dst, src reflect.Value) bool {
		if !src.CanInterface() || !dst.CanSet() {
			return false
		}
		m, ok := reflect.TypeAssert[map[K]V](src)
		if !ok {
			return false
		}
		d := make(map[K]V, len(m))
		for k, v := range m {
			d[k] = v
		}
		dst.Set(reflect.ValueOf(d))
		return true
	}
}

// typedMapFor returns the native copier for t, or nil when t is not on the menu.
func typedMapFor(t reflect.Type) typedMapFn {
	switch t {
	case reflect.TypeFor[map[string]string]():
		return typedMap[string, string]()
	case reflect.TypeFor[map[string]int]():
		return typedMap[string, int]()
	case reflect.TypeFor[map[string]int64]():
		return typedMap[string, int64]()
	case reflect.TypeFor[map[string]float64]():
		return typedMap[string, float64]()
	case reflect.TypeFor[map[string]bool]():
		return typedMap[string, bool]()
	case reflect.TypeFor[map[int]string]():
		return typedMap[int, string]()
	case reflect.TypeFor[map[int]int]():
		return typedMap[int, int]()
	case reflect.TypeFor[map[int64]string]():
		return typedMap[int64, string]()
	}
	return nil
}

func typedSlice[E any]() typedSliceFn {
	return func(dst, src reflect.Value, ctx *Context) bool {
		if !src.CanInterface() || !dst.CanInterface() || !dst.CanAddr() {
			return false
		}
		s, ok := reflect.TypeAssert[[]E](src)
		if !ok {
			return false
		}
		dp, ok := reflect.TypeAssert[*[]E](dst.Addr())
		if !ok {
			return false
		}
		// Same reuse rule as slicePlan.resize; a fresh make is always non-nil, so `[]` survives.
		if cap(*dp) > 0 && cap(*dp) >= len(s) && !overlaps(dst, src) && !ctx.blocked(dst) {
			*dp = (*dp)[:len(s)]
		} else {
			*dp = make([]E, len(s))
		}
		copy(*dp, s)
		return true
	}
}

// typedSliceFor returns the native copier for t, or nil when t is not on the menu.
func typedSliceFor(t reflect.Type) typedSliceFn {
	switch t {
	case reflect.TypeFor[[]string]():
		return typedSlice[string]()
	case reflect.TypeFor[[]int]():
		return typedSlice[int]()
	case reflect.TypeFor[[]int64]():
		return typedSlice[int64]()
	case reflect.TypeFor[[]int32]():
		return typedSlice[int32]()
	case reflect.TypeFor[[]float64]():
		return typedSlice[float64]()
	case reflect.TypeFor[[]byte]():
		return typedSlice[byte]()
	case reflect.TypeFor[[]bool]():
		return typedSlice[bool]()
	}
	return nil
}
