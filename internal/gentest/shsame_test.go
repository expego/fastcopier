package gentest_test

import (
	"testing"

	fastcopier "github.com/expego/fastcopier"

	"github.com/expego/fastcopier/internal/gentest"
)

type twinShSame struct {
	A int
	B int `fastcopier:"A"`
}

func TestSameTypeTagShadowMatchesEngine(t *testing.T) {
	src := gentest.ShSame{A: 1, B: 2}
	tw := twinShSame{A: 1, B: 2}
	seed := gentest.ShSame{A: 90, B: 91}
	twSeed := twinShSame{A: 90, B: 91}

	t.Run("Copy", func(t *testing.T) {
		g, e := seed, twSeed
		if err := fastcopier.Copy(&g, &src); err != nil {
			t.Fatal(err)
		}
		if err := fastcopier.Copy(&e, &tw); err != nil {
			t.Fatal(err)
		}
		if g.A != e.A || g.B != e.B {
			t.Errorf("generated %+v, engine %+v", g, e)
		}
	})
	t.Run("Clone", func(t *testing.T) {
		g, err := fastcopier.Clone(src)
		if err != nil {
			t.Fatal(err)
		}
		e, err := fastcopier.Clone(tw)
		if err != nil {
			t.Fatal(err)
		}
		if g.A != e.A || g.B != e.B {
			t.Errorf("generated %+v, engine %+v", g, e)
		}
	})
}
