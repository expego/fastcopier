package fastcopier

import (
	"fmt"
	"reflect"
	"testing"
)

func intSliceStruct(n int) reflect.Type {
	fields := make([]reflect.StructField, n)
	for i := range fields {
		fields[i] = reflect.StructField{Name: fmt.Sprintf("S%d", i), Type: reflect.TypeOf([]int(nil))}
	}
	return reflect.StructOf(fields)
}

func fieldInts(v reflect.Value, i int) []int { return v.Field(i).Interface().([]int) }

// Shared dst arrays get a fresh copy while unshared ones keep being reused, at every guard size.
func TestGuard_SharedBlockedUnsharedReused(t *testing.T) {
	for _, n := range []int{2, 3, maxBlockedSpans, maxBlockedSpans + 1, 16, 17, 20} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			typ := intSliceStruct(n)
			src, dst := reflect.New(typ).Elem(), reflect.New(typ).Elem()
			shared := make([]int, 0, 4)
			own := make([][]int, n)
			for i := 0; i < n; i++ {
				src.Field(i).Set(reflect.ValueOf([]int{i, i + 100}))
				own[i] = make([]int, 0, 4)
				if i < 2 {
					dst.Field(i).Set(reflect.ValueOf(shared))
				} else {
					dst.Field(i).Set(reflect.ValueOf(own[i]))
				}
			}
			mustCopy(t, dst.Addr().Interface(), src.Addr().Interface())
			for i := 0; i < n; i++ {
				assertInts(t, fmt.Sprintf("S%d", i), fieldInts(dst, i), i, i+100)
			}
			for i := 2; i < n; i++ {
				if n <= maxBlockedSpans+1 && !sameArray(fieldInts(dst, i), own[i]) {
					t.Errorf("S%d unshared array was not reused", i)
				}
			}
		})
	}
}

// A dst slice that overlaps only part of a src slice, or a later src field, is still protected.
func TestGuard_SrcOverlapVariants(t *testing.T) {
	for _, n := range []int{2, 5, 17} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			typ := intSliceStruct(n)
			src, dst := reflect.New(typ).Elem(), reflect.New(typ).Elem()
			for i := 0; i < n; i++ {
				src.Field(i).Set(reflect.ValueOf([]int{i, i + 100, i + 200, i + 300}))
			}
			last := fieldInts(src, n-1)
			dst.Field(0).Set(reflect.ValueOf(last[2:2:4])) // tail of the last src field
			dst.Field(1).Set(reflect.ValueOf(make([]int, 0, 4)))
			mustCopy(t, dst.Addr().Interface(), src.Addr().Interface())
			assertInts(t, "src last", fieldInts(src, n-1), n-1, n+99, n+199, n+299)
			assertInts(t, "dst0", fieldInts(dst, 0), 0, 100, 200, 300)
		})
	}
}

type guardOne struct{ A []int }

type guardTwo struct{ A, B []int }

// The dst struct has a single slice, so only src overlap can force a fresh array.
func TestGuard_SingleDstSliceAgainstWiderSrc(t *testing.T) {
	src := guardTwo{A: []int{1, 2}, B: []int{3, 4}}
	dst := guardOne{A: src.B[:0:2]}
	mustCopy(t, &dst, &src)
	assertInts(t, "src.B", src.B, 3, 4)
	assertInts(t, "dst.A", dst.A, 1, 2)
}

// With nothing to reuse in dst (nil or zero capacity), copies still succeed and allocate fresh arrays.
func TestGuard_FreshDstAndZeroCapacity(t *testing.T) {
	src := guardTwo{A: []int{1, 2}, B: []int{3}}
	var fresh guardTwo
	mustCopy(t, &fresh, &src)
	assertInts(t, "A", fresh.A, 1, 2)
	assertInts(t, "B", fresh.B, 3)
	empty := guardTwo{A: []int{}, B: src.A[:0:0]}
	mustCopy(t, &empty, &src)
	assertInts(t, "A", empty.A, 1, 2)
	assertInts(t, "B", empty.B, 3)
	assertInts(t, "src.A", src.A, 1, 2)
}

// Each struct element of a slice is guarded on its own: sharing between elements is not detected, within one is.
func TestGuard_StructElementsGuardedIndividually(t *testing.T) {
	src := []guardTwo{{A: []int{1, 2}, B: []int{3}}, {A: []int{4}, B: []int{5, 6}}}
	shared := make([]int, 0, 2)
	dst := []guardTwo{{A: shared, B: shared}, {A: make([]int, 0, 2), B: make([]int, 0, 2)}}
	own := dst[1].A
	mustCopy(t, &dst, &src)
	assertInts(t, "0.A", dst[0].A, 1, 2)
	assertInts(t, "0.B", dst[0].B, 3)
	assertInts(t, "1.A", dst[1].A, 4)
	if !sameArray(dst[1].A, own) {
		t.Error("element 1 array was not reused")
	}
}
