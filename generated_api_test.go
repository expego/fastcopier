package fastcopier

import (
	"errors"
	"reflect"
	"testing"
)

type ctxSrc struct{ N *ctxNode }
type ctxDst struct{ N *ctxNode }
type ctxNode struct {
	V    int
	Next *ctxNode
}

func TestRegisterTaggedContextCopierReceivesContext(t *testing.T) {
	var sawSkip bool
	RegisterTaggedContextCopier(func(dst *ctxDst, src *ctxSrc, c *Context) error {
		sawSkip = c.CircularRef == CircularRefSkip
		return c.CopyInto(&dst.N, &src.N)
	}, DefaultTagName)
	defer customRegistry.Delete(customKey{dstType: reflect.TypeFor[ctxDst](), srcType: reflect.TypeFor[ctxSrc]()})

	a, b := &ctxNode{V: 1}, &ctxNode{V: 2}
	a.Next, b.Next = b, a
	var dst ctxDst
	if err := Copy(&dst, &ctxSrc{N: a}, WithCircularReferencePolicy(CircularRefSkip)); err != nil {
		t.Fatal(err)
	}
	if !sawSkip || dst.N == nil || dst.N.Next == nil {
		t.Errorf("sawSkip=%v dst=%+v: options must reach the copier and nested copies", sawSkip, dst.N)
	}
	// A bare (non-addressable) src takes the boxing path.
	if err := Copy(&dst, ctxSrc{N: &ctxNode{V: 3}}); err != nil || dst.N.V != 3 {
		t.Errorf("value src: err=%v dst=%+v", err, dst.N)
	}
}

func TestContextEnterLeavePtr(t *testing.T) {
	c := AcquireContext()
	defer ReleaseContext(c)
	n := &ctxNode{}
	if skip, err := c.EnterPtr(n); skip || err != nil {
		t.Fatalf("first enter: skip=%v err=%v", skip, err)
	}
	if _, err := c.EnterPtr(n); !errors.Is(err, ErrCircularReference) {
		t.Errorf("re-enter err = %v, want ErrCircularReference", err)
	}
	c.LeavePtr(n)
	if skip, err := c.EnterPtr(n); skip || err != nil {
		t.Errorf("enter after leave: skip=%v err=%v", skip, err)
	}
	if err := c.CopyInto(nil, n); err == nil {
		t.Error("CopyInto(nil dst) must fail")
	}
	if err := c.CopyInto(&ctxNode{}, 5); err == nil {
		t.Error("CopyInto with an unresolvable plan must fail")
	}
}
