package fastcopier

import "reflect"

// This file is the surface generated copiers use to honour the caller's options and cycle state.

// RegisterTaggedContextCopier is RegisterTaggedCopier for generated copiers that also receive the call's Context.
func RegisterTaggedContextCopier[Dst, Src any](fn func(dst *Dst, src *Src, c *Context) error, tag string) {
	mustHaveCopyFunc(fn == nil)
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
	c.acquired.Store(true)
	return c
}

// ReleaseContext returns c to the pool; nil, repeated and non-acquired releases are no-ops.
func ReleaseContext(c *Context) {
	if c == nil || !c.acquired.CompareAndSwap(true, false) {
		return
	}
	c.reset()
	ctxPool.Put(c)
}

// mustHaveCopyFunc panics at registration so a nil fn never reaches copy time.
func mustHaveCopyFunc(isNil bool) {
	if isNil {
		panic("fastcopier: registering a nil copy function")
	}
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
	v := reflect.ValueOf(p)
	if v.Kind() != reflect.Pointer {
		return false, nil
	}
	return checkCircularRef(v, c)
}

// LeavePtr undoes EnterPtr once p has been copied.
func (c *Context) LeavePtr(p any) {
	if v := reflect.ValueOf(p); v.Kind() == reflect.Pointer {
		if !v.IsNil() {
			delete(c.visited, ptrKey{v.Pointer(), typeID(v.Type())})
		}
	}
}

// EnterSlice marks a non-empty slice as being copied; skip reports a cycle under CircularRefSkip, and a cycle under CircularRefError returns an error.
func EnterSlice[S ~[]E, E any](c *Context, s S) (skip bool, err error) {
	if len(s) == 0 {
		return false, nil
	}
	_, skip, err = c.enterAgg(reflect.ValueOf(s))
	return skip, err
}

// LeaveSlice undoes EnterSlice once s has been copied.
func LeaveSlice[S ~[]E, E any](c *Context, s S) {
	if len(s) > 0 {
		c.leaveAgg(aggKeyOf(reflect.ValueOf(s)))
	}
}

// EnterMap is EnterSlice for maps.
func EnterMap[M ~map[K]V, K comparable, V any](c *Context, m M) (skip bool, err error) {
	if len(m) == 0 {
		return false, nil
	}
	_, skip, err = c.enterAgg(reflect.ValueOf(m))
	return skip, err
}

// LeaveMap undoes EnterMap once m has been copied.
func LeaveMap[M ~map[K]V, K comparable, V any](c *Context, m M) {
	if len(m) > 0 {
		c.leaveAgg(aggKeyOf(reflect.ValueOf(m)))
	}
}

func aggKeyOf(v reflect.Value) aggKey {
	return aggKey{ptr: v.Pointer(), n: v.Len(), kind: v.Kind()}
}
