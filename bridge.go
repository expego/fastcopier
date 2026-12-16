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
	genbridge.EnterAgg = func(c *Context, ptr uintptr, n int, elem uintptr) (bool, error) {
		return c.enterOrSkip(pathKey{ptr, elem, n})
	}
	genbridge.LeaveAgg = func(c *Context, ptr uintptr, n int, elem uintptr) { c.leave(pathKey{ptr, elem, n}) }
	genbridge.StorePlan = storePlan
}

// enterOrSkip is enter for generated code: skip=true means the caller should zero dst.
func (ctx *Context) enterOrSkip(key pathKey) (skip bool, err error) {
	if ctx.enter(key) {
		return false, nil
	}
	err = ctx.cycleError(key)
	return err == nil, err
}

// enterPtr marks the non-nil pointer p as in progress and pairs with leavePtr; other values are ignored.
func enterPtr(c *Context, p any) (skip bool, err error) {
	v := reflect.ValueOf(p)
	if v.Kind() != reflect.Pointer || v.IsNil() {
		return false, nil
	}
	return c.enterOrSkip(pointerKey(v))
}

func leavePtr(c *Context, p any) {
	if v := reflect.ValueOf(p); v.Kind() == reflect.Pointer && !v.IsNil() {
		c.leave(pointerKey(v))
	}
}

// storePlan spells out the plan interface because genrt asserts this exact func type and cannot name plan.
func storePlan(dst, src reflect.Type, p interface {
	Copy(dst, src reflect.Value, ctx *Context) error
}) {
	customRegistry.Store(customKey{dstType: dst, srcType: src}, p)
}

func acquireContext(tag string) *Context {
	c := ctxPool.Get().(*Context)
	if tag != plans.Load().tag { // an explicit TagName bypasses the plan cache
		c.TagName = tag
	}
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
