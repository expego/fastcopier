//go:build !fastcopier_no_gen

package gentest_test

import (
	"reflect"
	"testing"

	fastcopier "github.com/expego/fastcopier"

	"github.com/expego/fastcopier/internal/gentest"
)

// twinOvNestEngine is not registered, so Copy on it runs the reflection engine.
type twinOvNestEngine gentest.OvNestEngine

// A nested struct value's dst slice that shares src's array must not be reused: the nested
// copier only checks its own struct, so the outer copier has to drop that slice first.
func TestGeneratedNestedSliceAliasingSrcSibling(t *testing.T) {
	t.Run("nested generated copier", func(t *testing.T) {
		run := func(cp func(d, s *gentest.OvNestOuter) error) (src, dst gentest.OvNestOuter) {
			src = gentest.OvNestOuter{F: []int{1, 2, 3}, In: gentest.OvNestInner{G: []int{7, 8, 9}}}
			dst = gentest.OvNestOuter{In: gentest.OvNestInner{G: src.F[:0:3]}}
			if err := cp(&dst, &src); err != nil {
				t.Fatal(err)
			}
			return src, dst
		}
		// A tag other than the one the copiers were generated for keeps the engine away from the
		// registered OvNestInner copier too.
		es, ed := run(func(d, s *gentest.OvNestOuter) error {
			return fastcopier.Copy(d, s, fastcopier.WithTagName("engine-only"))
		})
		for name, cp := range map[string]func(d, s *gentest.OvNestOuter) error{
			"generated": func(d, s *gentest.OvNestOuter) error { return fastcopier.Copy(d, s) },
			"direct":    gentest.CopyOvNestOuterToOvNestOuter,
		} {
			gs, gd := run(cp)
			if !reflect.DeepEqual(gs.F, []int{1, 2, 3}) {
				t.Errorf("%s: src.F = %v, want [1 2 3]", name, gs.F)
			}
			if !reflect.DeepEqual(es, gs) || !reflect.DeepEqual(ed, gd) {
				t.Errorf("%s differs from engine: src %+v vs %+v, dst %+v vs %+v", name, gs, es, gd, ed)
			}
		}
	})
	t.Run("nested engine copy", func(t *testing.T) {
		run := func(cp func(d, s *gentest.OvNestEngine) error) (src, dst gentest.OvNestEngine) {
			src = gentest.OvNestEngine{F: []int{1, 2, 3}, In: gentest.OvNestPlain{G: []int{7, 8, 9}}}
			dst = gentest.OvNestEngine{In: gentest.OvNestPlain{G: src.F[:0:3]}}
			if err := cp(&dst, &src); err != nil {
				t.Fatal(err)
			}
			return src, dst
		}
		es, ed := run(func(d, s *gentest.OvNestEngine) error {
			return fastcopier.Copy((*twinOvNestEngine)(d), (*twinOvNestEngine)(s))
		})
		gs, gd := run(func(d, s *gentest.OvNestEngine) error { return fastcopier.Copy(d, s) })
		if !reflect.DeepEqual(gs.F, []int{1, 2, 3}) {
			t.Errorf("src.F = %v, want [1 2 3]", gs.F)
		}
		if !reflect.DeepEqual(es, gs) || !reflect.DeepEqual(ed, gd) {
			t.Errorf("generated differs from engine: src %+v vs %+v, dst %+v vs %+v", gs, es, gd, ed)
		}
	})
	t.Run("no overlap keeps reuse", func(t *testing.T) {
		buf := make([]int, 0, 8)
		dst := gentest.OvNestOuter{In: gentest.OvNestInner{G: buf}}
		src := gentest.OvNestOuter{F: []int{1}, In: gentest.OvNestInner{G: []int{7, 8}}}
		if err := fastcopier.Copy(&dst, &src); err != nil {
			t.Fatal(err)
		}
		if &dst.In.G[0] != &buf[:1][0] {
			t.Error("dst.In.G was reallocated although it shares no array with src")
		}
	})
}
