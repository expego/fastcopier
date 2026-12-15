//go:build !fastcopier_no_gen

package gentest_test

import (
	"reflect"
	"testing"

	fastcopier "github.com/expego/fastcopier"

	"github.com/expego/fastcopier/internal/gentest"
)

// Generated copiers keep fields a copy does not write in reused slice and array elements, like the engine.
func TestGeneratedKeepsSkippedFieldsInContainers(t *testing.T) {
	box := func(a, skip int, data any, kids []gentest.KeepNode) gentest.KeepBox {
		e, n := gentest.KeepElem{A: a, Data: data, Skip: skip}, gentest.KeepNode{A: a, Skip: skip, Kids: kids}
		return gentest.KeepBox{S: []gentest.KeepElem{e, e}, R: [2]gentest.KeepElem{e, e}, N: []gentest.KeepNode{n, n}, M: [2]gentest.KeepNode{n, n}, In: e}
	}
	kids := []gentest.KeepNode{{A: 7}}
	src, want := box(10, 900, "new", kids), box(10, 70, "new", kids)
	for name, cp := range map[string]func(d, s *gentest.KeepBox) error{
		"Copy":   func(d, s *gentest.KeepBox) error { return fastcopier.Copy(d, s) },
		"direct": gentest.CopyKeepBoxToKeepBox,
	} {
		dst := box(1, 70, "old", nil)
		if err := cp(&dst, &src); err != nil || !reflect.DeepEqual(dst, want) {
			t.Errorf("%s: got %+v, %v; want %+v", name, dst, err, want)
		}
	}
}
