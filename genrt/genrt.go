package genrt

import (
	"reflect"

	"github.com/expego/fastcopier"
	"github.com/expego/fastcopier/internal/genbridge"
)

// V1 marks the current genrt API generation so generated code fails to compile after an incompatible change.
const V1 = true

// The hooks are bound once at init so each call is a single indirect call, with no per-call type assertion.
var (
	acquireContext = genbridge.AcquireContext.(func() *fastcopier.Context)
	releaseContext = genbridge.ReleaseContext.(func(*fastcopier.Context))
	copyInto       = genbridge.CopyInto.(func(c *fastcopier.Context, dst, src any) error)
	enterPtr       = genbridge.EnterPtr.(func(c *fastcopier.Context, p any) (bool, error))
	leavePtr       = genbridge.LeavePtr.(func(c *fastcopier.Context, p any))
	enterAgg       = genbridge.EnterAgg.(func(c *fastcopier.Context, ptr uintptr, n int, kind reflect.Kind) (bool, error))
	leaveAgg       = genbridge.LeaveAgg.(func(c *fastcopier.Context, ptr uintptr, n int, kind reflect.Kind))
	storePlan      = genbridge.StorePlan.(func(dst, src reflect.Type, copyFn func(dst, src reflect.Value, ctx *fastcopier.Context) error, tag string, ctxFree bool, ctxFn any))
)

// AcquireContext returns a pooled Context with default options for calling a generated copier directly; pair it with ReleaseContext.
func AcquireContext() *fastcopier.Context { return acquireContext() }

// ReleaseContext returns c to the pool; nil, repeated and non-acquired releases are no-ops.
func ReleaseContext(c *fastcopier.Context) { releaseContext(c) }

// CopyInto copies src into dst under c's options and cycle state, as a nested step of an enclosing copy.
func CopyInto(c *fastcopier.Context, dst, src any) error { return copyInto(c, dst, src) }

// EnterPtr marks the non-nil pointer p as being copied; skip reports a cycle under CircularRefSkip, and a cycle under CircularRefError returns an error.
func EnterPtr(c *fastcopier.Context, p any) (skip bool, err error) { return enterPtr(c, p) }

// LeavePtr undoes EnterPtr once p has been copied.
func LeavePtr(c *fastcopier.Context, p any) { leavePtr(c, p) }

// EnterSlice marks a non-empty slice as being copied; skip reports a cycle under CircularRefSkip, and a cycle under CircularRefError returns an error.
func EnterSlice[S ~[]E, E any](c *fastcopier.Context, s S) (skip bool, err error) {
	if len(s) == 0 {
		return false, nil
	}
	return enterAgg(c, reflect.ValueOf(s).Pointer(), len(s), reflect.Slice)
}

// LeaveSlice undoes EnterSlice once s has been copied.
func LeaveSlice[S ~[]E, E any](c *fastcopier.Context, s S) {
	if len(s) > 0 {
		leaveAgg(c, reflect.ValueOf(s).Pointer(), len(s), reflect.Slice)
	}
}

// EnterMap is EnterSlice for maps.
func EnterMap[M ~map[K]V, K comparable, V any](c *fastcopier.Context, m M) (skip bool, err error) {
	if len(m) == 0 {
		return false, nil
	}
	return enterAgg(c, reflect.ValueOf(m).Pointer(), len(m), reflect.Map)
}

// LeaveMap undoes EnterMap once m has been copied.
func LeaveMap[M ~map[K]V, K comparable, V any](c *fastcopier.Context, m M) {
	if len(m) > 0 {
		leaveAgg(c, reflect.ValueOf(m).Pointer(), len(m), reflect.Map)
	}
}
