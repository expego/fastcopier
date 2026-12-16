package genrt

import "reflect"

// SlicesOverlap reports whether the arrays behind a and b, up to capacity, share memory.
func SlicesOverlap[E any](a, b []E) bool {
	// Not a call to MixedSlicesOverlap: that measured over 10% slower per check.
	if cap(a) == 0 || cap(b) == 0 {
		return false
	}
	size := reflect.TypeFor[E]().Size()
	if size == 0 {
		return false
	}
	pa, pb := reflect.ValueOf(&a[:1][0]).Pointer(), reflect.ValueOf(&b[:1][0]).Pointer()
	return pa < pb+uintptr(cap(b))*size && pb < pa+uintptr(cap(a))*size
}

// MixedSlicesOverlap is SlicesOverlap for different element types.
func MixedSlicesOverlap[A, B any](a []A, b []B) bool {
	if cap(a) == 0 || cap(b) == 0 {
		return false
	}
	sa, sb := reflect.TypeFor[A]().Size(), reflect.TypeFor[B]().Size()
	if sa == 0 || sb == 0 {
		return false
	}
	// reflect gives the data address without unsafe; ranges are half-open [start, start+cap*size).
	pa, pb := reflect.ValueOf(&a[:1][0]).Pointer(), reflect.ValueOf(&b[:1][0]).Pointer()
	return pa < pb+uintptr(cap(b))*sb && pb < pa+uintptr(cap(a))*sa
}

// PointsInto reports whether s, which has capacity, starts inside *dst or *src, as a slice of an array field does.
func PointsInto[E, D, S any](s []E, dst *D, src *S) bool {
	p := reflect.ValueOf(&s[:1][0]).Pointer()
	return p-reflect.ValueOf(dst).Pointer() < reflect.TypeFor[D]().Size() || p-reflect.ValueOf(src).Pointer() < reflect.TypeFor[S]().Size()
}
