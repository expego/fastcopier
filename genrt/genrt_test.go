package genrt_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/expego/fastcopier"
	"github.com/expego/fastcopier/genrt"
)

type ctxSrc struct{ N *ctxNode }
type ctxDst struct{ N *ctxNode }
type ctxNode struct {
	V    int
	Next *ctxNode
}

func TestRegisterTaggedContextCopierReceivesContext(t *testing.T) {
	var sawSkip bool
	genrt.RegisterTaggedContextCopier(func(dst *ctxDst, src *ctxSrc, c *fastcopier.Context) error {
		sawSkip = c.CircularRef == fastcopier.CircularRefSkip
		return genrt.CopyInto(c, &dst.N, &src.N)
	}, fastcopier.DefaultTagName)

	a, b := &ctxNode{V: 1}, &ctxNode{V: 2}
	a.Next, b.Next = b, a
	var dst ctxDst
	if err := fastcopier.Copy(&dst, &ctxSrc{N: a}, fastcopier.WithCircularReferencePolicy(fastcopier.CircularRefSkip)); err != nil {
		t.Fatal(err)
	}
	if !sawSkip || dst.N == nil || dst.N.Next == nil {
		t.Errorf("sawSkip=%v dst=%+v: options must reach the copier and nested copies", sawSkip, dst.N)
	}
	// A bare (non-addressable) src takes the boxing path.
	if err := fastcopier.Copy(&dst, ctxSrc{N: &ctxNode{V: 3}}); err != nil || dst.N.V != 3 {
		t.Errorf("value src: err=%v dst=%+v", err, dst.N)
	}
}

func TestContextEnterLeavePtr(t *testing.T) {
	c := genrt.AcquireContext()
	defer genrt.ReleaseContext(c)
	n := &ctxNode{}
	if skip, err := genrt.EnterPtr(c, n); skip || err != nil {
		t.Fatalf("first enter: skip=%v err=%v", skip, err)
	}
	if _, err := genrt.EnterPtr(c, n); !errors.Is(err, fastcopier.ErrCircularReference) {
		t.Errorf("re-enter err = %v, want fastcopier.ErrCircularReference", err)
	}
	genrt.LeavePtr(c, n)
	if skip, err := genrt.EnterPtr(c, n); skip || err != nil {
		t.Errorf("enter after leave: skip=%v err=%v", skip, err)
	}
	if err := genrt.CopyInto(c, nil, n); err == nil {
		t.Error("CopyInto(nil dst) must fail")
	}
	if err := genrt.CopyInto(c, &ctxNode{}, 5); err == nil {
		t.Error("CopyInto with an unresolvable plan must fail")
	}
}

type nilSrc struct{ X int }
type nilDst struct{ X int }

func TestReleaseContext_DoubleReleaseDoesNotShareContexts(t *testing.T) {
	c := genrt.AcquireContext()
	genrt.ReleaseContext(c)
	genrt.ReleaseContext(c)
	seen := map[*fastcopier.Context]bool{}
	for range 64 {
		a := genrt.AcquireContext()
		if seen[a] {
			t.Fatal("same Context handed out twice")
		}
		seen[a] = true
	}
}

func TestReleaseContext_NilIsNoop(t *testing.T) {
	genrt.ReleaseContext(nil)
}

func TestEnterLeavePtr_InvalidArgsDoNotPanic(t *testing.T) {
	c := genrt.AcquireContext()
	defer genrt.ReleaseContext(c)
	x := 1
	for _, v := range []any{nil, 5, "s", (*int)(nil), &x} {
		if _, err := genrt.EnterPtr(c, v); err != nil {
			t.Fatalf("EnterPtr(%v): %v", v, err)
		}
		genrt.LeavePtr(c, v)
	}
}

func TestRegisterCopier_NilFuncPanicsAtRegistration(t *testing.T) {
	cases := map[string]func(){
		"plain":   func() { fastcopier.RegisterCopier[nilDst, nilSrc](nil) },
		"tagged":  func() { fastcopier.RegisterTaggedCopier[nilDst, nilSrc](nil, "t") },
		"context": func() { genrt.RegisterTaggedContextCopier[nilDst, nilSrc](nil, "t") },
	}
	for name, f := range cases {
		t.Run(name, func(t *testing.T) {
			defer func() {
				r := recover()
				if s, _ := r.(string); !strings.Contains(s, "nil copy function") {
					t.Fatalf("want nil-fn panic, got %v", r)
				}
			}()
			f()
		})
	}
}

type rvB struct{ V int }
type rvAlias struct {
	B rvB
	P *rvB
}

func TestEnterPtr_SameAddressDifferentTypeIsNotACycle(t *testing.T) {
	c := genrt.AcquireContext()
	defer genrt.ReleaseContext(c)
	a := &rvAlias{}
	if _, err := genrt.EnterPtr(c, a); err != nil {
		t.Fatal(err)
	}
	if _, err := genrt.EnterPtr(c, &a.B); err != nil {
		t.Fatalf("false cycle: %v", err)
	}
	if _, err := genrt.EnterPtr(c, a); err == nil {
		t.Fatal("real cycle not detected")
	}
	genrt.LeavePtr(c, &a.B)
	genrt.LeavePtr(c, a)

	s := []struct {
		Raw [1]rvB
		N   int
	}{{}}
	_, err := genrt.EnterSlice(c, s)
	if _, inner := genrt.EnterSlice(c, s[0].Raw[:]); err != nil || inner != nil {
		t.Fatalf("false slice cycle: %v, %v", err, inner)
	}
}

type failing struct{ S []int }

// Generated code returns an error without leaving the slice it is in, and map to struct goes on with the next field.
func TestEnterSlice_SkippedErrorLeavesNoFalseCycle(t *testing.T) {
	genrt.RegisterTaggedContextCopier(func(dst, src *failing, c *fastcopier.Context) error {
		if _, err := genrt.EnterSlice(c, src.S); err != nil {
			return err
		}
		return genrt.CopyInto(c, new(chan int), &src.S) // the engine's ErrTypeNonCopyable is skipped
	}, fastcopier.DefaultTagName)

	f := failing{S: []int{1}}
	if err := fastcopier.Copy(&struct{ A, B failing }{}, map[string]failing{"A": f, "B": f}); err != nil {
		t.Errorf("slice copied twice: %v", err)
	}
	type holder struct {
		V int
		M map[string]failing
	}
	h := &holder{V: 1, M: map[string]failing{"A": f}}
	var dst struct {
		First  *struct{ M struct{ A failing } }
		Second *struct{ V int }
	}
	if err := fastcopier.Copy(&dst, struct{ First, Second *holder }{h, h}); err != nil || dst.Second.V != 1 {
		t.Errorf("pointer copied twice: %v, %+v", err, dst)
	}
	// Deeper than the Context's fixed path array.
	type deepSrc struct {
		Next *deepSrc
		M    map[string]failing
	}
	type deepDst struct {
		Next *deepDst
		M    struct{ A, B failing }
	}
	deep := &deepSrc{M: map[string]failing{"A": f, "B": f}}
	for range 20 {
		deep = &deepSrc{Next: deep}
	}
	if err := fastcopier.Copy(&deepDst{}, deep); err != nil {
		t.Errorf("slice copied twice past depth 16: %v", err)
	}
}

type regSrc struct{ V int }
type regDst struct{ V int }

func TestRegisterTaggedContextCopier_UsedByCopyAndClone(t *testing.T) {
	var sawCtx bool
	var d regDst
	if err := fastcopier.Copy(&d, &regSrc{V: 1}); err != nil || d.V != 1 {
		t.Fatalf("reflection before registration: %+v, %v", d, err)
	}
	genrt.RegisterTaggedContextCopier(func(dst *regDst, src *regSrc, c *fastcopier.Context) error {
		sawCtx = c != nil
		dst.V = -7
		return nil
	}, fastcopier.DefaultTagName)
	if err := fastcopier.Copy(&d, &regSrc{V: 3}); err != nil || d.V != -7 || !sawCtx {
		t.Fatalf("copier not used after caching: %+v, %v, ctx=%v", d, err, sawCtx)
	}
	// Options a registered copier cannot honour keep the reflection path.
	if err := fastcopier.Copy(&d, &regSrc{V: 3}, fastcopier.WithSkipZeroFields(true)); err != nil || d.V != 3 {
		t.Fatalf("Merge-style copy: %+v, %v, want reflection (3)", d, err)
	}

	genrt.RegisterTaggedContextCopier(func(dst *regSrc, src *regSrc, c *fastcopier.Context) error {
		sawCtx = c != nil
		dst.V = 77
		return nil
	}, fastcopier.DefaultTagName)
	for range 2 {
		sawCtx = false
		if got, err := fastcopier.Clone(regSrc{V: 1}); err != nil || got.V != 77 || !sawCtx {
			t.Errorf("Clone: %+v, %v, ctx=%v", got, err, sawCtx)
		}
	}
	if got, err := fastcopier.Clone(regSrc{V: 1}, fastcopier.WithTagName("other")); err != nil || got.V != 1 {
		t.Errorf("Clone with mismatched tag: %+v, %v, want reflection (1)", got, err)
	}
}
