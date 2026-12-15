//go:build !fastcopier_no_gen

package gentest_test

import (
	"net/url"
	"reflect"
	"testing"
	"time"

	fastcopier "github.com/expego/fastcopier"

	"github.com/expego/fastcopier/internal/gentest"
)

// twinPtrKinds is not registered, so Copy on it runs the reflection engine.
type twinPtrKinds gentest.PtrKinds

func TestPtrKindsGeneratedMatchesEngine(t *testing.T) {
	now := time.Unix(1700000000, 5)
	m := map[string]*gentest.OvLeaf{"a": {V: 1}}
	s := []gentest.OvLeaf{{V: 2}}
	a := [2]gentest.OvLeaf{{V: 3}, {V: 4}}
	src := gentest.PtrKinds{T: &now, U: &url.URL{Scheme: "https", Host: "x"}, M: &m, S: &s, A: &a}

	var got gentest.PtrKinds
	if err := gentest.CopyPtrKindsToPtrKinds(&got, &src); err != nil {
		t.Fatal(err)
	}
	var want gentest.PtrKinds
	if err := fastcopier.Copy((*twinPtrKinds)(&want), (*twinPtrKinds)(&src)); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("generated %+v, engine %+v", got, want)
	}
	if got.T == src.T || got.M == src.M || got.S == src.S || got.A == src.A || got.U == src.U {
		t.Error("generated copy shares a pointer with src")
	}
	(*got.M)["a"].V = 99
	(*got.S)[0].V = 99
	if m["a"].V != 1 || s[0].V != 2 {
		t.Error("mutating the copy changed src")
	}
}
