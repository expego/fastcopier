package fastcopier

import "testing"

type rvInnerN struct {
	V int
	S []int
}
type rvOuterN struct {
	I rvInnerN
	M map[string]int
}

func TestRegisterCopier_AfterOuterPlanCachedAffectsNestedField(t *testing.T) {
	var warm rvOuterN
	if err := Copy(&warm, &rvOuterN{I: rvInnerN{V: 1}, M: map[string]int{"a": 1}}); err != nil {
		t.Fatal(err)
	}
	key := customKey{dstType: reflectTypeOf[rvInnerN](), srcType: reflectTypeOf[rvInnerN]()}
	RegisterCopier(func(dst *rvInnerN, src *rvInnerN) error { dst.V = src.V + 100; return nil })
	defer customRegistry.Delete(key)

	var d rvOuterN
	if err := Copy(&d, &rvOuterN{I: rvInnerN{V: 1}}); err != nil {
		t.Fatal(err)
	}
	if d.I.V != 101 {
		t.Fatalf("registered copier ignored for cached nested plan: V=%d", d.I.V)
	}

	customRegistry.Delete(key)
	var d2 rvOuterN
	if err := Copy(&d2, &rvOuterN{I: rvInnerN{V: 1}}); err != nil {
		t.Fatal(err)
	}
	if d2.I.V != 1 {
		t.Fatalf("deleted copier still used for nested field: V=%d", d2.I.V)
	}
}
