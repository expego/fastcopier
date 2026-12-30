package fastcopier

import (
	"reflect"
	"sync"
	"sync/atomic"
)

// typePair is a (dst, src) type pair, the key for registered copiers, field tags and Inspect.
type typePair struct {
	dstType reflect.Type
	srcType reflect.Type
}

// registry holds user-registered Plans; every write drops the lookup table so registrations win over cached plans.
type registry struct {
	m    sync.Map
	flat atomic.Bool // some pair of one flat type was registered, so flat types need a look inside
}

func (r *registry) Load(k typePair) (any, bool) { return r.m.Load(k) }

func (r *registry) Store(k typePair, v any) {
	r.m.Store(k, v)
	if k.dstType == k.srcType && isFlatType(k.srcType) {
		r.flat.Store(true)
	}
	resetPlans() // after the stores: a build that missed them has the old generation
}

// customRegistry maps (dstType, srcType) pairs to user-registered Plans.
var customRegistry registry

// RegisterCopier makes Copy call fn for every Dst←Src pair, at the root or nested; a later registration for the same pair replaces it.
func RegisterCopier[Dst, Src any](fn func(dst *Dst, src *Src) error) {
	if fn == nil {
		panic("fastcopier: registering a nil copy function")
	}
	key := typePair{dstType: reflect.TypeFor[Dst](), srcType: reflect.TypeFor[Src]()}
	customRegistry.Store(key, &registeredFuncPlan[Dst, Src]{fn: fn})
}

// registeredFuncPlan wraps a user-provided copy function as a plan.
type registeredFuncPlan[Dst, Src any] struct {
	fn func(*Dst, *Src) error
}

// ctxFree lets modeFor run the plan without a copyCtx.
func (p *registeredFuncPlan[Dst, Src]) ctxFree() bool { return true }

// Copy implements plan; registered functions manage their own cycles.
func (p *registeredFuncPlan[Dst, Src]) Copy(dst, src reflect.Value, ctx *copyCtx) error {
	if ctx != nil {
		ctx.copierRan = true
		if ctx.borrowed { // fn may reuse the arrays it finds in dst
			ctx.detachShared(dst, make(map[[2]any]reflect.Value))
		}
	}
	// dst is addressable: it comes from reflect.ValueOf(dstPtr).Elem().
	dstPtr := (*Dst)(dst.Addr().UnsafePointer())

	if src.CanAddr() {
		return p.fn(dstPtr, (*Src)(src.Addr().UnsafePointer()))
	}

	// A bare src value is boxed once.
	v := src.Interface().(Src)
	return p.fn(dstPtr, &v)
}
