package fastcopier

import (
	"reflect"
	"sync"
)

// customKey identifies a registered copier by its (dst, src) type pair.
type customKey struct {
	dstType reflect.Type
	srcType reflect.Type
}

// registry holds user-registered Plans; every write drops the lookup table so registrations win over cached plans.
type registry struct{ m sync.Map }

func (r *registry) Load(k customKey) (any, bool) { return r.m.Load(k) }

func (r *registry) Store(k customKey, v any) {
	r.m.Store(k, v)
	resetPlans() // after the store: a racing insert read its epoch before it
}

func (r *registry) Delete(k customKey) {
	r.m.Delete(k)
	resetPlans()
}

// customRegistry maps (dstType, srcType) pairs to user-registered Plans.
var customRegistry registry

// RegisterCopier registers a zero-reflection copy function for Dst←Src copies.
//
// When fastcopier.Copy(&dst, &src) is called and the concrete types of dst
// and src match Dst and Src exactly, fn is called directly — the reflection
// engine is bypassed entirely.
//
// Typical usage is in an init() function inside a file produced by
// fastcopier-gen:
//
//	func init() {
//	    fastcopier.RegisterCopier(CopyUserEntityToUserDTO)
//	}
//
// RegisterCopier is safe for concurrent use. Registering the same type pair
// twice overwrites the previous entry.
func RegisterCopier[Dst, Src any](fn func(dst *Dst, src *Src) error) {
	registerCopier(fn, "")
}

// RegisterTaggedCopier is RegisterCopier for generated code: fn is bypassed
// whenever the struct tag key in effect differs from tag.
func RegisterTaggedCopier[Dst, Src any](fn func(dst *Dst, src *Src) error, tag string) {
	registerCopier(fn, tag)
}

func registerCopier[Dst, Src any](fn func(dst *Dst, src *Src) error, tag string) {
	mustHaveCopyFunc(fn == nil)
	var zeroDst Dst
	var zeroSrc Src
	dstType := reflect.TypeOf(&zeroDst).Elem()
	srcType := reflect.TypeOf(&zeroSrc).Elem()
	p := &registeredFuncPlan[Dst, Src]{fn: fn, tag: tag}
	customRegistry.Store(customKey{dstType: dstType, srcType: srcType}, Plan(p))
}

// registeredFuncPlan wraps a user-provided copy function as a Plan.
// It uses unsafe.Pointer for the hot path (zero allocation) and falls back
// to reflect.Value.Interface() when src is not addressable (rare: the caller
// passed a non-pointer value as src).
type registeredFuncPlan[Dst, Src any] struct {
	fn    func(*Dst, *Src) error
	ctxFn func(*Dst, *Src, *Context) error // set instead of fn by generated copiers that need the call's Context
	tag   string                           // generation-time tag key; empty for hand-written copiers
}

func (p *registeredFuncPlan[Dst, Src]) boundTag() string { return p.tag }

// ctxFree reports whether the copier never reads the call Context.
func (p *registeredFuncPlan[Dst, Src]) ctxFree() bool { return p.ctxFn == nil }

// registeredPlanApplies reports whether a registered plan may serve ctx's tag key.
func registeredPlanApplies(p Plan, ctx *Context) bool {
	b, ok := p.(interface{ boundTag() string })
	return !ok || b.boundTag() == "" || b.boundTag() == ctx.effectiveTagName()
}

// Copy implements Plan; only ctxFn copiers use ctx, plain ones manage their own cycles.
func (p *registeredFuncPlan[Dst, Src]) Copy(dst, src reflect.Value, ctx *Context) error {
	// dst is always addressable: it comes from reflect.ValueOf(dstPtr).Elem().
	dstPtr := (*Dst)(dst.Addr().UnsafePointer())

	// src is addressable when the caller passed a pointer (the common case,
	// because Copy() dereferences the src pointer upfront in fastcopier.go).
	if src.CanAddr() {
		return p.call(dstPtr, (*Src)(src.Addr().UnsafePointer()), ctx)
	}

	// Rare: src was passed as a bare value (not a pointer).
	// Box it once to get an addressable copy, then call fn.
	v := src.Interface().(Src)
	return p.call(dstPtr, &v, ctx)
}

func (p *registeredFuncPlan[Dst, Src]) call(dst *Dst, src *Src, ctx *Context) error {
	if p.ctxFn != nil {
		return p.ctxFn(dst, src, ctx)
	}
	return p.fn(dst, src)
}

// resetPlans drops both plan caches: outer plans bake in nested plans, so a registry change must rebuild them.
func resetPlans() {
	globalCache.clear()
	invalidatePlans()
}
