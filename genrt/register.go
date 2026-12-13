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
	copyFn := func(dst, src reflect.Value, ctx *fastcopier.Context) error {
		// dst is always addressable: it comes from reflect.ValueOf(dstPtr).Elem().
		dstPtr := (*Dst)(dst.Addr().UnsafePointer())
		if src.CanAddr() {
			return fn(dstPtr, (*Src)(src.Addr().UnsafePointer()), ctx)
		}
		// A bare (non-pointer) src is boxed once to get an addressable copy.
		v := src.Interface().(Src)
		return fn(dstPtr, &v, ctx)
	}
	storePlan(reflect.TypeFor[Dst](), reflect.TypeFor[Src](), copyFn, tag, false, fn)
}
