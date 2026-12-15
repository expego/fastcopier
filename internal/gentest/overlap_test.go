//go:build !fastcopier_no_gen

package gentest_test

import (
	"fmt"
	"testing"

	fastcopier "github.com/expego/fastcopier"

	"github.com/expego/fastcopier/internal/gentest"
)

// twinOv is not registered, so Copy on it runs the reflection engine.
type twinOv gentest.OvSlices

type ovCopy func(dst, src *gentest.OvSlices) error

var ovRoutes = map[string]ovCopy{
	"generated": func(d, s *gentest.OvSlices) error { return fastcopier.Copy(d, s) },
	"direct":    gentest.CopyOvSlicesToOvSlices,
	"engine":    func(d, s *gentest.OvSlices) error { return fastcopier.Copy((*twinOv)(d), (*twinOv)(s)) },
}

func ovFresh() gentest.OvSlices {
	return gentest.OvSlices{
		F:  make([]int, 3, 8),
		G:  []int{9, 9},
		Ls: []gentest.OvLeaf{{V: 1}, {V: 2}},
	}
}

// ovObserve reports which of dst's arrays share memory with each older value's arrays.
func ovObserve(dst *gentest.OvSlices, olds ...*gentest.OvSlices) string {
	var out string
	for i, o := range olds {
		if len(o.F) > 0 && len(dst.F) > 0 {
			o.F[0] = -100 - i
			out += fmt.Sprintf("F~%d:%v ", i, dst.F[0] == -100-i)
		}
		if len(o.G) > 0 && len(dst.G) > 0 {
			o.G[0] = -200 - i
			out += fmt.Sprintf("G~%d:%v ", i, dst.G[0] == -200-i)
		}
		if len(o.Ls) > 0 && len(dst.Ls) > 0 {
			o.Ls[0].V = -300 - i
			out += fmt.Sprintf("Ls~%d:%v ", i, dst.Ls[0].V == -300-i)
		}
	}
	return out
}

func TestOverlapMatchesEngine(t *testing.T) {
	run := func(t *testing.T, cp ovCopy, d, s gentest.OvSlices, withOld bool) string {
		t.Helper()
		old := d
		if err := cp(&d, &s); err != nil {
			t.Fatal(err)
		}
		if withOld {
			return ovObserve(&d, &old, &s)
		}
		return ovObserve(&d, &s)
	}
	scenarios := map[string]func() (d, s gentest.OvSlices, withOld bool){
		"dst is a copy of src header": func() (gentest.OvSlices, gentest.OvSlices, bool) {
			s := ovFresh()
			return s, s, false
		},
		"dst.G aliases dst.F": func() (gentest.OvSlices, gentest.OvSlices, bool) {
			d := ovFresh()
			d.G = d.F[:2]
			return d, ovFresh(), true
		},
		"dst.G aliases src.F": func() (gentest.OvSlices, gentest.OvSlices, bool) {
			s, d := ovFresh(), ovFresh()
			d.G = s.F[:2]
			return d, s, true
		},
		"no overlap reuses dst arrays": func() (gentest.OvSlices, gentest.OvSlices, bool) {
			return ovFresh(), ovFresh(), true
		},
	}
	for name, mk := range scenarios {
		t.Run(name, func(t *testing.T) {
			d, s, w := mk()
			want := run(t, ovRoutes["engine"], d, s, w)
			for _, route := range []string{"generated", "direct"} {
				d, s, w := mk()
				if got := run(t, ovRoutes[route], d, s, w); got != want {
					t.Errorf("%s: got %q, engine %q", route, got, want)
				}
			}
		})
	}
}
