package fastcopier

import "reflect"

// SlicesOverlap reports whether the arrays behind a and b, up to capacity, share memory; for generated code only.
func SlicesOverlap[A, B any](a []A, b []B) bool {
	ca, cb := cap(a), cap(b)
	if ca == 0 || cb == 0 {
		return false
	}
	sa, sb := reflect.TypeFor[A]().Size(), reflect.TypeFor[B]().Size()
	if sa == 0 || sb == 0 {
		return false
	}
	// reflect gives the data address without unsafe; ranges are half-open [start, start+cap*size).
	pa, pb := reflect.ValueOf(&a[:1][0]).Pointer(), reflect.ValueOf(&b[:1][0]).Pointer()
	return pa < pb+uintptr(cb)*sb && pb < pa+uintptr(ca)*sa
}
