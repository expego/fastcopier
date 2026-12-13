// Package genbridge lets genrt reach the root package's unexported engine without an import cycle.
//
// The root package stores each hook in its init; genrt asserts them to concrete func types at var
// initialisation, because this package cannot name *fastcopier.Context.
package genbridge

// Hooks set by package fastcopier; the expected func type is listed per hook.
var (
	// AcquireContext is func() *fastcopier.Context.
	AcquireContext any
	// ReleaseContext is func(*fastcopier.Context).
	ReleaseContext any
	// CopyInto is func(c *fastcopier.Context, dst, src any) error.
	CopyInto any
	// EnterPtr is func(c *fastcopier.Context, p any) (skip bool, err error).
	EnterPtr any
	// LeavePtr is func(c *fastcopier.Context, p any).
	LeavePtr any
	// EnterAgg is func(c *fastcopier.Context, ptr uintptr, n int, kind reflect.Kind) (skip bool, err error).
	EnterAgg any
	// LeaveAgg is func(c *fastcopier.Context, ptr uintptr, n int, kind reflect.Kind).
	LeaveAgg any
	// StorePlan is func(dst, src reflect.Type, copyFn func(dst, src reflect.Value, ctx *fastcopier.Context) error, tag string, ctxFree bool, ctxFn any).
	StorePlan any
)
