//go:build !fastcopier_no_gen

package gentest_test

import (
	"reflect"
	"testing"

	fastcopier "github.com/expego/fastcopier"

	"github.com/expego/fastcopier/internal/gentest"
)

// Copy(&x, &x) through a generated same-type copier must leave x unchanged, as the engine does.
func TestGeneratedSelfCopy(t *testing.T) {
	mk := func() gentest.Complex {
		return gentest.Complex{ID: 1, Name: "c",
			Nested:   gentest.Nested{ID: 2, Tags: []string{"a"}, Scores: []int{1, 2}},
			Items:    []gentest.Simple{{Name: "s"}},
			Metadata: map[string]string{"k": "v"}}
	}
	for name, cp := range map[string]func(d, s *gentest.Complex) error{
		"generated": func(d, s *gentest.Complex) error { return fastcopier.Copy(d, s) },
		"direct":    gentest.CopyComplexToComplex,
	} {
		x := mk()
		if err := cp(&x, &x); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(x, mk()) {
			t.Errorf("%s: self-copy changed x:\n got  %+v\n want %+v", name, x, mk())
		}
	}
}
