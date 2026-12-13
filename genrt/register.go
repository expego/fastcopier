package genrt

import (
	"reflect"

	"github.com/expego/fastcopier"
)

// RegisterTaggedContextCopier is fastcopier.RegisterTaggedCopier for generated copiers that also receive the call's Context.
func RegisterTaggedContextCopier[Dst, Src any](fn func(dst *Dst, src *Src, c *fastcopier.Context) error, tag string) {
	if fn == nil {
		panic("fastcopier: registering a nil copy function")
	}
	storePlan(reflect.TypeFor[Dst](), reflect.TypeFor[Src](), &ctxPlan[Dst, Src]{fn: fn, tag: tag})
}

// ctxPlan is an engine plan around a generated copier that takes the call's Context.
type ctxPlan[Dst, Src any] struct {
	fn  func(*Dst, *Src, *fastcopier.Context) error
	tag string
}

// BoundTag, CtxFree and CtxFn are the optional hooks package fastcopier probes on registered plans.
func (p *ctxPlan[Dst, Src]) BoundTag() string { return p.tag }

func (p *ctxPlan[Dst, Src]) CtxFree() bool { return false }

func (p *ctxPlan[Dst, Src]) CtxFn() func(*Dst, *Src, *fastcopier.Context) error { return p.fn }

// Copy implements the engine's plan interface.
func (p *ctxPlan[Dst, Src]) Copy(dst, src reflect.Value, ctx *fastcopier.Context) error {
	// dst is always addressable: it comes from reflect.ValueOf(dstPtr).Elem().
	dstPtr := (*Dst)(dst.Addr().UnsafePointer())
	if src.CanAddr() {
		return p.fn(dstPtr, (*Src)(src.Addr().UnsafePointer()), ctx)
	}
	// A bare (non-pointer) src is boxed once to get an addressable copy.
	v := src.Interface().(Src)
	return p.fn(dstPtr, &v, ctx)
}
