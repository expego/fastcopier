//go:build !fastcopier_no_gen

package gentest_test

import (
	"reflect"
	"testing"

	fastcopier "github.com/expego/fastcopier"

	"github.com/expego/fastcopier/internal/gentest"
)

// engineCopy bypasses registered copiers (sharing is unsupported by them); the data below has no pointers.
func engineCopy(t *testing.T, dst, src any) {
	t.Helper()
	if err := fastcopier.Copy(dst, src, fastcopier.WithPreserveSharing(true)); err != nil {
		t.Fatal(err)
	}
}

func TestShadowedKeysMatchEngine(t *testing.T) {
	base := gentest.ShBase{ID: 1, Name: "base"}
	cases := []struct {
		name string
		gen  func() (any, error)
		eng  func() any
		want any
	}{
		{
			name: "direct field beats promoted (same type)",
			gen: func() (any, error) {
				d := gentest.ShDirect{ShBase: gentest.ShBase{ID: 90, Name: "old"}, ID: 91}
				err := gentest.CopyShDirectToShDirect(&d, &gentest.ShDirect{ShBase: base, ID: 7})
				return d, err
			},
			eng: func() any {
				d := gentest.ShDirect{ShBase: gentest.ShBase{ID: 90, Name: "old"}, ID: 91}
				engineCopy(t, &d, &gentest.ShDirect{ShBase: base, ID: 7})
				return d
			},
			want: gentest.ShDirect{ShBase: base, ID: 7},
		},
		{
			name: "direct field beats promoted (cross type)",
			gen: func() (any, error) {
				var d gentest.ShFlat
				err := gentest.CopyShDirectToShFlat(&d, &gentest.ShDirect{ShBase: base, ID: 7})
				return d, err
			},
			eng: func() any {
				var d gentest.ShFlat
				engineCopy(t, &d, &gentest.ShDirect{ShBase: base, ID: 7})
				return d
			},
			want: gentest.ShFlat{ID: 7, Name: "base"},
		},
		{
			name: "tag-renamed field beats plain",
			gen: func() (any, error) {
				var d gentest.ShTagDst
				err := gentest.CopyShTagSrcToShTagDst(&d, &gentest.ShTagSrc{A: 1, B: 2})
				return d, err
			},
			eng: func() any {
				var d gentest.ShTagDst
				engineCopy(t, &d, &gentest.ShTagSrc{A: 1, B: 2})
				return d
			},
			want: gentest.ShTagDst{A: 2},
		},
		{
			name: "embedded field is itself a key",
			gen: func() (any, error) {
				var d gentest.ShNamedDst
				err := gentest.CopyShEmbSrcToShNamedDst(&d, &gentest.ShEmbSrc{ShBase: base})
				return d, err
			},
			eng: func() any {
				var d gentest.ShNamedDst
				engineCopy(t, &d, &gentest.ShEmbSrc{ShBase: base})
				return d
			},
			want: gentest.ShNamedDst{ShBase: base},
		},
		{
			name: "same promoted key from two embedded structs",
			gen: func() (any, error) {
				var d gentest.ShTwoFlat
				err := gentest.CopyShTwoToShTwoFlat(&d, &gentest.ShTwo{ShBase: base, ShOther: gentest.ShOther{Name: "other", Extra: 5}})
				return d, err
			},
			eng: func() any {
				var d gentest.ShTwoFlat
				engineCopy(t, &d, &gentest.ShTwo{ShBase: base, ShOther: gentest.ShOther{Name: "other", Extra: 5}})
				return d
			},
			want: gentest.ShTwoFlat{ID: 1, Name: "other", Extra: 5},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.eng()
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("engine = %+v, want %+v (test expectation is stale)", got, tc.want)
			}
			gen, err := tc.gen()
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(gen, got) {
				t.Errorf("generated = %+v, engine = %+v", gen, got)
			}
		})
	}
}
