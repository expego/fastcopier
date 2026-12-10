package fastcopier

import "reflect"

// This file is the surface generated copiers use to honour the caller's options and cycle state.

// RegisterTaggedContextCopier is RegisterTaggedCopier for generated copiers that also receive the call's Context.
func RegisterTaggedContextCopier[Dst, Src any](fn func(dst *Dst, src *Src, c *Context) error, tag string) {
	var zeroDst Dst
	var zeroSrc Src
	dstType := reflect.TypeOf(&zeroDst).Elem()
	srcType := reflect.TypeOf(&zeroSrc).Elem()
	p := &registeredFuncPlan[Dst, Src]{ctxFn: fn, tag: tag}
	customRegistry.Store(customKey{dstType: dstType, srcType: srcType}, Plan(p))
}

// AcquireContext returns a pooled Context with default options for calling a generated copier directly; pair it with ReleaseContext.
func AcquireContext() *Context {
	c := ctxPool.Get().(*Context)
	c.prepare()
	return c
}

// ReleaseContext returns c to the pool.
func ReleaseContext(c *Context) {
	c.reset()
	ctxPool.Put(c)
}

// CopyInto copies src into dst under c's options and cycle state, as a nested step of an enclosing copy.
func (c *Context) CopyInto(dst, src any) error {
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

// EnterPtr marks the non-nil pointer p as being copied; skip reports a cycle under CircularRefSkip, and a cycle under CircularRefError returns an error.
func (c *Context) EnterPtr(p any) (skip bool, err error) {
	return checkCircularRef(reflect.ValueOf(p), c)
}

// LeavePtr undoes EnterPtr once p has been copied.
func (c *Context) LeavePtr(p any) {
	delete(c.visited, reflect.ValueOf(p).Pointer())
}
