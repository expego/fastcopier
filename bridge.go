package fastcopier

import (
	"reflect"

	"github.com/expego/fastcopier/internal/genbridge"
)

// The hooks give package genrt, which serves generated code, access to the unexported engine.
func init() {
	genbridge.AcquireContext = acquireContext
	genbridge.ReleaseContext = releaseContext
	genbridge.CopyInto = copyInto
	genbridge.EnterPtr = enterPtr
	genbridge.LeavePtr = leavePtr
	genbridge.EnterAgg = enterAggHook
	genbridge.LeaveAgg = leaveAggHook
	genbridge.StorePlan = storePlan
}

// enterPtr marks the non-nil pointer p as in progress and pairs with leavePtr; other values are ignored.
// It returns skip=true when the caller should zero dst, and an error on a cycle under CircularRefError.
func enterPtr(c *Context, p any) (skip bool, err error) {
	v := reflect.ValueOf(p)
	if v.Kind() != reflect.Pointer || v.IsNil() {
		return false, nil
	}
	key := ptrKey{v.Pointer(), typeID(v.Type())}
	if c.onPath(key) || c.visited[key] {
		return c.cycle()
	}
	if c.visited == nil {
		c.visited = make(map[ptrKey]bool, 4)
	}
	c.visited[key] = true
	return false, nil
}

func leavePtr(c *Context, p any) {
	if v := reflect.ValueOf(p); v.Kind() == reflect.Pointer && !v.IsNil() {
		delete(c.visited, ptrKey{v.Pointer(), typeID(v.Type())})
	}
}

func enterAggHook(c *Context, ptr uintptr, n int, kind reflect.Kind) (skip bool, err error) {
	_, skip, err = c.enterAgg(aggKey{ptr: ptr, n: n, kind: kind})
	return skip, err
}

func leaveAggHook(c *Context, ptr uintptr, n int, kind reflect.Kind) {
	c.leaveAgg(aggKey{ptr: ptr, n: n, kind: kind})
}

// bridgedPlan wraps a generated copier registered via package genrt.
type bridgedPlan struct {
	copyFn  func(dst, src reflect.Value, ctx *Context) error
	tag     string
	noCtx   bool
	ctxFn   any // func(*Dst, *Src, *Context) error for direct typed Clone calls
}

func (p *bridgedPlan) Copy(dst, src reflect.Value, ctx *Context) error {
	return p.copyFn(dst, src, ctx)
}

func (p *bridgedPlan) boundTag() string { return p.tag }

func (p *bridgedPlan) ctxFree() bool { return p.noCtx }

func storePlan(dst, src reflect.Type, copyFn func(dst, src reflect.Value, ctx *Context) error, tag string, ctxFree bool, ctxFn any) {
	customRegistry.Store(customKey{dstType: dst, srcType: src}, plan(&bridgedPlan{
		copyFn: copyFn,
		tag:    tag,
		noCtx:  ctxFree,
		ctxFn:  ctxFn,
	}))
}

func acquireContext() *Context {
	c := ctxPool.Get().(*Context)
	c.prepare()
	c.acquired.Store(true)
	return c
}

// releaseContext returns c to the pool; nil, repeated and non-acquired releases are no-ops.
func releaseContext(c *Context) {
	if c == nil || !c.acquired.CompareAndSwap(true, false) {
		return
	}
	c.reset()
	ctxPool.Put(c)
}

func copyInto(c *Context, dst, src any) error {
	dstVal, srcVal, dstType, err := validateAndDeref(dst, src)
	if err != nil {
		return err
	}
	plan, err := resolvePlan(c, dstType, srcVal.Type())
	if err != nil {
		return err
	}
	return plan.Copy(dstVal, srcVal, c)
}
