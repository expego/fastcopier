package fastcopier

import "testing"

type regTagSrc struct{ A int }
type regTagDst struct{ A int }

func TestRegisterTaggedCopier_SkippedWhenTagDiffers(t *testing.T) {
	calls := 0
	RegisterTaggedCopier(func(dst *regTagDst, src *regTagSrc) error {
		calls++
		dst.A = -1
		return nil
	}, "gentag")

	var d regTagDst
	if err := Copy(&d, &regTagSrc{A: 7}); err != nil {
		t.Fatal(err)
	}
	if calls != 0 || d.A != 7 {
		t.Errorf("default tag: calls=%d dst=%+v, want reflection (0 calls, A=7)", calls, d)
	}

	if err := Copy(&d, &regTagSrc{A: 7}, WithTagName("gentag")); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || d.A != -1 {
		t.Errorf("matching WithTagName: calls=%d dst=%+v, want registered copier", calls, d)
	}

	SetDefaultTagName("gentag")
	defer SetDefaultTagName("fastcopier")
	if err := Copy(&d, &regTagSrc{A: 7}); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Errorf("matching default tag: calls=%d, want 2", calls)
	}
}

func TestRegisterCopier_UntaggedIgnoresTag(t *testing.T) {
	type s struct{ A int }
	type d struct{ A int }
	calls := 0
	RegisterCopier(func(dst *d, src *s) error { calls++; return nil })
	if err := Copy(&d{}, &s{}, WithTagName("whatever")); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Errorf("hand-written copier skipped under custom tag: calls=%d", calls)
	}
}
