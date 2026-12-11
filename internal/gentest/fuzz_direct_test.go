//go:build !fastcopier_no_gen

package gentest_test

import (
	"testing"

	"github.com/expego/fastcopier/internal/fuzzref"
	"github.com/expego/fastcopier/internal/gentest"
)

func checkDirect(t *testing.T, data []byte) {
	t.Helper()
	g := &fzGen{b: data}
	src := complexVal(g)
	dst := complexVal(g)
	before := fuzzref.Dump(&src, fuzzref.Opts{Cap: true})
	want := fuzzref.Dump(refPtr(src), fuzzref.Opts{})
	if err := gentest.CopyComplexToComplex(&dst, &src); err != nil {
		t.Fatal(err)
	}
	if got := fuzzref.Dump(&dst, fuzzref.Opts{}); got != want {
		t.Fatalf("direct: dst != reference\nwant %s\ngot  %s\ninput %v", want, got, data)
	}
	if got := fuzzref.Dump(&src, fuzzref.Opts{Cap: true}); got != before {
		t.Fatalf("direct: src changed\ninput %v", data)
	}
	checkSelfCopy(t, "direct", data, func(x *gentest.Complex) error { return gentest.CopyComplexToComplex(x, x) })
}
