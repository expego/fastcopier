package benchmarks

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	fastcopier "github.com/expego/fastcopier"
	"github.com/jinzhu/copier"
)

type refID struct {
	addr uintptr
	typ  reflect.Type
}

// walkRefs calls visit once for every non-empty slice, map and pointer reachable from v.
func walkRefs(v reflect.Value, path string, seen map[refID]bool, visit func(id refID, path string)) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice:
		if v.IsNil() || (v.Kind() == reflect.Slice && v.Cap() == 0) {
			return
		}
		id := refID{v.Pointer(), v.Type()}
		if seen[id] {
			return
		}
		seen[id] = true
		visit(id, path)
	}
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			walkRefs(v.Elem(), path, seen, visit)
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			walkRefs(v.Index(i), path, seen, visit)
		}
	case reflect.Map:
		for it := v.MapRange(); it.Next(); {
			walkRefs(it.Key(), path, seen, visit)
			walkRefs(it.Value(), path, seen, visit)
		}
	case reflect.Struct:
		for i := range v.NumField() {
			walkRefs(v.Field(i), strings.TrimPrefix(path+"."+v.Type().Field(i).Name, "."), seen, visit)
		}
	}
}

// sharedRefs returns the field paths where dst uses memory that src also uses.
func sharedRefs(src, dst any) []string {
	inSrc := map[refID]bool{}
	walkRefs(reflect.ValueOf(src), "", inSrc, func(refID, string) {})
	var shared []string
	walkRefs(reflect.ValueOf(dst), "", map[refID]bool{}, func(id refID, path string) {
		if inSrc[id] && !slices.Contains(shared, path) {
			shared = append(shared, path)
		}
	})
	slices.Sort(shared)
	return shared
}

// assertJinzhuDeep checks a DeepCopy:true copy, into a fresh and then a reused dst.
func assertJinzhuDeep[D, S any](t *testing.T, src *S) {
	t.Helper()
	var want, dst D
	if err := fastcopier.Copy(&want, src); err != nil {
		t.Fatal(err)
	}
	for _, pass := range []string{"fresh", "reused"} {
		if err := copier.CopyWithOption(&dst, src, copier.Option{DeepCopy: true}); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(dst, want) {
			t.Errorf("%s dst: got %+v, want %+v", pass, dst, want)
		}
		if got := sharedRefs(src, &dst); len(got) > 0 {
			t.Errorf("%s dst shares memory with src at %v", pass, got)
		}
	}
}

// The README lists jinzhu DeepCopy among the deep copiers; this is what entitles it to.
func TestJinzhuDeepCopySharing(t *testing.T) {
	simple := BenchSimple{Name: "John Doe", Age: 30, Email: "john@example.com", Score: 95.5, Active: true}
	nested, complexSrc := sharedNestedSrc(), sharedComplexSrc()
	t.Run("Simple", func(t *testing.T) { assertJinzhuDeep[BenchSimple](t, &simple) })
	t.Run("Nested", func(t *testing.T) { assertJinzhuDeep[BenchNested](t, &nested) })
	t.Run("Complex", func(t *testing.T) { assertJinzhuDeep[BenchComplex](t, &complexSrc) })
	t.Run("UpstreamSameType", func(t *testing.T) { assertJinzhuDeep[upstreamSameStruct](t, &upstreamSameSource) })
	t.Run("UpstreamDifferentTypes", func(t *testing.T) {
		assertJinzhuDeep[upstreamDestinationStruct](t, &upstreamDifferentSource)
	})
}

// Guards the detector itself: default jinzhu shares, so a silent walker would fail here.
func TestSharingDetectorFindsShallowCopy(t *testing.T) {
	src := sharedComplexSrc()
	var dst BenchComplex
	if err := copier.Copy(&dst, &src); err != nil {
		t.Fatal(err)
	}
	if got := sharedRefs(&src, &dst); len(got) == 0 {
		t.Fatal("no sharing found in a shallow copy")
	} else {
		t.Log("jinzhu default shares:", got)
	}
}
