package gentest_test

import (
	"testing"

	fastcopier "github.com/expego/fastcopier"

	"github.com/expego/fastcopier/internal/gentest"
)

// twinMapKeys is not registered, so Copy on it runs the reflection engine.
type twinMapKeys gentest.MapKeys

// keySharing reports how many dst keys are the very pointers held by src.
func keySharing(dst, src gentest.MapKeys) (m, n int) {
	for k := range dst.M {
		if _, ok := src.M[k]; ok {
			m++
		}
	}
	for k := range dst.N {
		if _, ok := src.N[k]; ok {
			n++
		}
	}
	return m, n
}

func TestMapKeysDeepCopiedLikeEngine(t *testing.T) {
	x := 7
	src := gentest.MapKeys{
		M: map[*gentest.OvLeaf]int{{V: 1}: 10, {V: 2}: 20},
		N: map[[2]*int]string{{&x, nil}: "a"},
	}
	var gen, eng gentest.MapKeys
	if err := fastcopier.Copy(&gen, &src); err != nil {
		t.Fatal(err)
	}
	if err := fastcopier.Copy((*twinMapKeys)(&eng), (*twinMapKeys)(&src)); err != nil {
		t.Fatal(err)
	}
	gm, gn := keySharing(gen, src)
	em, en := keySharing(eng, src)
	if gm != em || gn != en {
		t.Errorf("shared keys: generated (%d,%d), engine (%d,%d)", gm, gn, em, en)
	}
	if len(gen.M) != 2 || len(gen.N) != 1 {
		t.Errorf("lens: %d %d", len(gen.M), len(gen.N))
	}
}
