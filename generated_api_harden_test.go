package fastcopier

import (
	"strings"
	"testing"
)

func TestReleaseContext_DoubleReleaseDoesNotShareContexts(t *testing.T) {
	c := AcquireContext()
	ReleaseContext(c)
	ReleaseContext(c)
	seen := map[*Context]bool{}
	for range 64 {
		a := AcquireContext()
		if seen[a] {
			t.Fatal("same Context handed out twice")
		}
		seen[a] = true
	}
}

func TestReleaseContext_NilIsNoop(t *testing.T) {
	ReleaseContext(nil)
}

func TestEnterLeavePtr_InvalidArgsDoNotPanic(t *testing.T) {
	c := AcquireContext()
	defer ReleaseContext(c)
	x := 1
	for _, v := range []any{nil, 5, "s", (*int)(nil), &x} {
		if _, err := c.EnterPtr(v); err != nil {
			t.Fatalf("EnterPtr(%v): %v", v, err)
		}
		c.LeavePtr(v)
	}
}

func TestRegisterCopier_NilFuncPanicsAtRegistration(t *testing.T) {
	cases := map[string]func(){
		"plain":   func() { RegisterCopier[regDst, regSrc](nil) },
		"tagged":  func() { RegisterTaggedCopier[regDst, regSrc](nil, "t") },
		"context": func() { RegisterTaggedContextCopier[regDst, regSrc](nil, "t") },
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
