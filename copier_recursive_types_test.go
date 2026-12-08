package fastcopier

import (
	"errors"
	"reflect"
	"testing"
)

type (
	recTree  map[string]recTree
	recList  []recList
	recMapSl map[string][]recMapSl
	recPtrM  map[string]*recPtrM
	recArr   [2]*recArr
	recMixed map[string][]*recMixed
)

func recCases() []struct {
	name string
	val  any
} {
	p := recPtrM{"leaf": {}}
	return []struct {
		name string
		val  any
	}{
		{"map-of-self", recTree{"a": {"b": {}}, "c": nil}},
		{"slice-of-self", recList{{{nil}}, nil, nil}},
		{"map-of-slice-of-self", recMapSl{"x": {{"y": nil}}}},
		{"map-of-ptr-to-self", recPtrM{"p": &p}},
		{"array-of-ptr-self", recArr{{}, nil}},
		{"mixed", recMixed{"m": {&recMixed{"n": nil}}}},
	}
}

// Run one case with -run when debugging: a stack overflow is fatal for the whole test binary.
func TestRecursiveTypes_CopyAndClone(t *testing.T) {
	for _, tc := range recCases() {
		t.Run(tc.name, func(t *testing.T) {
			typ := reflect.TypeOf(tc.val)
			dst := reflect.New(typ)
			if err := Copy(dst.Interface(), tc.val); err != nil {
				t.Fatalf("Copy: %v", err)
			}
			if !reflect.DeepEqual(dst.Elem().Interface(), tc.val) {
				t.Errorf("got %#v, want %#v", dst.Elem().Interface(), tc.val)
			}
			if _, err := Inspect(reflect.New(typ).Interface(), tc.val); err != nil {
				t.Errorf("Inspect: %v", err)
			}
		})
	}
}

func TestRecursiveTypes_NoAliasing(t *testing.T) {
	src := recTree{"a": {"b": {}}}
	var dst recTree
	if err := Copy(&dst, src); err != nil {
		t.Fatal(err)
	}
	dst["a"]["b"]["c"] = nil
	dst["z"] = nil
	if len(src["a"]["b"]) != 0 || len(src) != 1 {
		t.Errorf("source mutated via dst: %#v", src)
	}

	ls := recList{{{nil}}}
	var ld recList
	if err := Copy(&ld, ls); err != nil {
		t.Fatal(err)
	}
	ld[0][0] = recList{nil}
	if len(ls[0][0]) != 1 {
		t.Errorf("slice source mutated via dst: %#v", ls)
	}
}

func TestRecursiveTypes_ValueCycle(t *testing.T) {
	cyclic := func() (any, any) {
		tr := recTree{}
		tr["self"] = tr
		l := recList{nil}
		l[0] = l
		return tr, l
	}
	tests := []struct {
		name   string
		policy CircularRefPolicy
		want   error
	}{
		{"error", CircularRefError, ErrCircularReference},
		{"skip", CircularRefSkip, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr, l := cyclic()
			for _, v := range []any{tr, l} {
				dst := reflect.New(reflect.TypeOf(v))
				err := Copy(dst.Interface(), v, WithCircularReferencePolicy(tt.policy))
				if !errors.Is(err, tt.want) {
					t.Errorf("%T: err = %v, want %v", v, err, tt.want)
				}
			}
		})
	}
	t.Run("skip-nils-back-reference", func(t *testing.T) {
		tr := recTree{}
		tr["self"] = tr
		var dst recTree
		if err := Copy(&dst, tr, WithCircularReferencePolicy(CircularRefSkip)); err != nil {
			t.Fatal(err)
		}
		if v, ok := dst["self"]; !ok || v != nil {
			t.Errorf("dst[self] = %#v, ok=%v; want present nil", v, ok)
		}
	})
}
