package fastcopier

import "testing"

type rvB struct{ V int }
type rvAlias struct {
	B rvB
	P *rvB
}
type rvWrap struct{ A *rvAlias }

type rvFirst struct {
	In rvB
	P  *rvAlias
}

func TestCopy_PointerToFirstFieldIsNotACycle(t *testing.T) {
	a := &rvAlias{B: rvB{V: 7}}
	a.P = &a.B
	var dst rvWrap
	if err := Copy(&dst, &rvWrap{A: a}); err != nil {
		t.Fatalf("false cycle: %v", err)
	}
	if dst.A == nil || dst.A.B.V != 7 || dst.A.P == nil || dst.A.P.V != 7 {
		t.Fatalf("bad copy: %+v", dst.A)
	}
}

func TestEnterPtr_SameAddressDifferentTypeIsNotACycle(t *testing.T) {
	c := AcquireContext()
	defer ReleaseContext(c)
	a := &rvAlias{}
	if _, err := c.EnterPtr(a); err != nil {
		t.Fatal(err)
	}
	if _, err := c.EnterPtr(&a.B); err != nil {
		t.Fatalf("false cycle: %v", err)
	}
	if _, err := c.EnterPtr(a); err == nil {
		t.Fatal("real cycle not detected")
	}
	c.LeavePtr(&a.B)
	c.LeavePtr(a)
}
