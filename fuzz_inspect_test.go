package fastcopier_test

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	fastcopier "github.com/expego/fastcopier"
	"github.com/expego/fastcopier/internal/fuzzref"
)

// iFill sets every field to variant 1, except the one at target and all below it, which get variant k.
type iFill struct {
	target string
	k      int
	paths  map[string]string // to the type and name that declare the field; "" for an embedded one
	open   map[reflect.Type]int
}

func (f *iFill) fill(v reflect.Value, at string, k int) {
	switch v.Kind() { //nolint:exhaustive
	case reflect.Struct:
		f.fields(v, at, k)
	case reflect.Int, reflect.Int8:
		v.SetInt(int64(k))
	case reflect.String:
		v.SetString(fmt.Sprint(k))
	case reflect.Pointer:
		if v.Type().Elem().Kind() != reflect.Struct || f.open[v.Type().Elem()] < 2 {
			v.Set(reflect.New(v.Type().Elem()))
			f.fill(v.Elem(), at, k)
		}
	case reflect.Slice:
		if v.Type().Elem().Kind() != reflect.Struct || f.open[v.Type().Elem()] < 2 {
			v.Set(reflect.MakeSlice(v.Type(), 1, 1))
			f.fill(v.Index(0), at, k)
		}
	case reflect.Array:
		for i := range v.Len() {
			f.fill(v.Index(i), at, k)
		}
	case reflect.Map:
		v.Set(reflect.MakeMap(v.Type()))
		for _, key := range []string{"a", "R"} { // R is required in SMRec
			e := reflect.New(v.Type().Elem()).Elem()
			f.fill(e, at, k)
			v.SetMapIndex(reflect.ValueOf(key), e)
		}
	case reflect.Interface:
		v.Set(reflect.ValueOf(k))
	}
}

// fields names fields as Inspect does: promoted ones bare.
func (f *iFill) fields(v reflect.Value, at string, k int) {
	if v.Type() == reflect.TypeFor[time.Time]() {
		v.Set(reflect.ValueOf(time.Unix(int64(k), 0).UTC()))
		return
	}
	f.open[v.Type()]++
	defer func() { f.open[v.Type()]-- }()
	for i := range v.NumField() {
		sf := v.Type().Field(i)
		if !sf.IsExported() || sf.Tag.Get("fastcopier") == "-" {
			continue
		}
		path, vk := at+sf.Name, k
		f.paths[path] = v.Type().String() + "." + sf.Name
		if path == f.target {
			vk = f.k
		}
		below := path + "."
		if sf.Anonymous {
			below, f.paths[path] = at, ""
		}
		if vk > 0 {
			f.fill(v.Field(i), below, vk)
		}
	}
}

func iBuild(t reflect.Type, target string, k int) (reflect.Value, map[string]string) {
	f := &iFill{target: target, k: k, paths: map[string]string{}, open: map[reflect.Type]int{}}
	v := reflect.New(t)
	f.fill(v.Elem(), "", 1)
	return v, f.paths
}

// iExcused reports whether Skipped may leave out a field without effect: it holds the fields to list itself,
// or it is listed at the first place of its struct, inside a listed field or inside one with the action "skip".
func iExcused(plan *fastcopier.InspectPlan, paths map[string]string, path string) bool {
	for p := range paths {
		if paths[path] == "" || strings.HasPrefix(p, path+".") {
			return true
		}
	}
	inside := func(outer string) bool { return strings.HasPrefix(path+".", outer+".") }
	return slices.ContainsFunc(plan.Skipped, func(p string) bool { return paths[p] == paths[path] || inside(p) }) ||
		slices.ContainsFunc(plan.Fields, func(m fastcopier.FieldMapping) bool { return m.Action == "skip" && inside(m.SrcField) })
}

// iCheck changes each src field, fails unless those without effect on dst are the ones in Skipped, and returns how many are.
func iCheck(t *testing.T, dstType, srcType reflect.Type, opts []fastcopier.Option) (skipped int) {
	t.Helper()
	run := func(src reflect.Value) (string, error) {
		dst := reflect.New(dstType)
		err := fastcopier.Copy(dst.Interface(), src.Interface(), opts...)
		return fuzzref.Dump(dst.Interface(), fuzzref.Opts{}), err
	}
	base, paths := iBuild(srcType, "", 0)
	plan, err := fastcopier.Inspect(reflect.New(dstType).Interface(), base.Interface(), opts...)
	want, copyErr := run(base)
	if err != nil || copyErr != nil {
		t.Fatalf("%v → %v: Inspect err %v, Copy err %v", srcType, dstType, err, copyErr)
	}
	for i, path := range plan.Skipped {
		for p, decl := range paths { // Inspect names an embedded field that is copied as one, here its fields are promoted
			if rest, ok := strings.CutPrefix(path, p+"."); ok && decl == "" {
				path = p[:strings.LastIndex(p, ".")+1] + rest
			}
		}
		plan.Skipped[i] = path
		if _, ok := paths[path]; !ok {
			t.Fatalf("%v → %v: Skipped names %q, which is no src field of %v", srcType, dstType, path, paths)
		}
		for _, k := range []int{0, 2} {
			changed, _ := iBuild(srcType, path, k)
			if got, err := run(changed); err != nil || got != want {
				t.Fatalf("%v → %v: %q is in Skipped but changes dst (err %v)\nfrom %s\nto   %s", srcType, dstType, path, err, want, got)
			}
		}
	}
	for path := range paths {
		changed, _ := iBuild(srcType, path, 2)
		if reflect.DeepEqual(changed.Interface(), base.Interface()) || iExcused(plan, paths, path) {
			continue // too deep to be filled, or a documented exception
		}
		if got, err := run(changed); err != nil || got == want {
			t.Errorf("%v → %v: %q has no effect on dst (err %v) but is not in Skipped %v", srcType, dstType, path, err, plan.Skipped)
		}
	}
	return len(plan.Skipped)
}

type SMIntsEmb struct{ E int }

type SMInts struct {
	SMIntsEmb
	A int `fastcopier:"a"`
	N int8
	Z int `fastcopier:"-"`
}

// TestInspectMatchesCopy changes one src field at a time, for the type pairs of the fuzz targets and each option set.
func TestInspectMatchesCopy(t *testing.T) {
	type Base struct{ A, B int }
	type BaseDTO struct{ A int }
	type src struct {
		Base
		Other Base
	}
	type dst struct {
		BaseDTO `fastcopier:"Base"`
		B       int
		Other   BaseDTO
	}
	pair := func(dst, src any, tags fastcopier.Option) (p struct {
		dst, src reflect.Type
		tags     fastcopier.Option
	}) {
		p.dst, p.src, p.tags = reflect.TypeOf(dst), reflect.TypeOf(src), tags
		return p
	}
	names := []string{"ID", "Title", "Leaf", "PLeaves", "Ints", "EA", "Next", "Vals", "Name", "One", "Base"}
	recTags := fastcopier.WithFieldTags(fastcopier.TagsFor[GDNode, GSNode](map[string]string{"Key": "ID", "Sec": "-"}))
	for _, p := range []struct {
		dst, src reflect.Type
		tags     fastcopier.Option
	}{
		pair(ODRoot{}, OSRoot{}, oTags), pair(OSRoot{}, OSRoot{}, oTags),
		pair(FzRoot{}, FzRoot{}, nil), pair(FzFresh{}, FzFresh{}, nil), pair(FzFreshHid{}, FzFreshHid{}, nil),
		pair(GDNode{}, GSNode{}, recTags), pair(GSNode{}, GSNode{}, nil),
		pair(MBox{}, SMBox{}, smNoTags), pair(SMBox{}, MBox{}, smNoTags),
		pair(map[string]any{}, SMRec{}, smNoTags), pair(map[string]int{}, SMInts{}, smNoTags),
		pair(dst{}, src{}, nil), pair([]OSRoot{}, []OSRoot{}, oTags), pair([]*GSNode{}, []*GSNode{}, nil),
	} {
		// WithFields rejects a name the pair lacks.
		known := slices.DeleteFunc(slices.Clone(names), func(name string) bool {
			_, err := fastcopier.Inspect(reflect.New(p.dst).Interface(), reflect.New(p.src).Interface(), fastcopier.WithFields(name))
			return errors.Is(err, fastcopier.ErrValueInvalid)
		})
		skipped := 0
		for bits := range 32 {
			opts := []fastcopier.Option{fastcopier.WithNilOnZero(bits&1 != 0), fastcopier.WithSkipZeroFields(bits&2 != 0),
				fastcopier.WithPreserveSharing(bits&4 != 0)}
			if bits&8 != 0 && p.tags != nil {
				opts = append(opts, p.tags)
			}
			if bits&16 != 0 {
				opts = append(opts, fastcopier.WithFields(known...))
			}
			skipped += iCheck(t, p.dst, p.src, opts)
		}
		// Pairs of one type without tags that skip, and maps, have nothing to list.
		if p.dst != p.src && p.dst.Kind() == reflect.Struct && skipped == 0 {
			t.Errorf("%v → %v: no skipped field was checked", p.src, p.dst)
		}
	}
}
