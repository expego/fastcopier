package fastcopier_test

import (
	"errors"
	"maps"
	"reflect"
	"slices"
	"testing"

	fastcopier "github.com/expego/fastcopier"
	"github.com/expego/fastcopier/internal/fuzzref"
)

// Struct to map and map to struct, checked against a reference written from the README rules. Clone takes one type, so it has no part.

type SMEmb struct {
	E  int
	EP *int
}

type SMRec struct {
	SMEmb
	A int `fastcopier:"a"`
	S string
	H string `fastcopier:"-"`
	R int    `fastcopier:",required"`
	P *int   `fastcopier:",nilonzero"`
	L []int  `fastcopier:",keepzero"`
	M map[string]int
}

type SMBox struct {
	One  SMRec
	Opt  *SMRec
	Many []SMRec
	By   map[string]SMRec
}

type MBox struct {
	One, Opt map[string]any
	Many     []map[string]any
	By       map[string]map[string]any
}

var (
	smKeys   = []string{"E", "EP", "a", "S", "R", "P", "L", "M"}
	smFields = []string{"E", "EP", "A", "S", "R", "P", "L", "M"}
	// Listed for a struct pair only, so no struct↔map copy may follow them.
	smNoTags = fastcopier.WithFieldTags(fastcopier.TagsFor[SMRec, SMEmb](map[string]string{"S": "-", "A": "zz"}))
)

const (
	smBoxToMaps = iota
	smMapsToBox
	smAnyToBox
	smRecToAny
	smAnyToRec
	smTypedToRec
	smRecToTyped // a string field cannot go into map[string]int64
	smShapes
)

type smCase struct {
	data                               []byte
	shape                              int
	nilZero, merge, share, tags, stale bool
	ignore                             bool // only for the one shape that has fields to drop
	mask                               []string
}

func smDecode(data []byte) smCase {
	g := &fzGen{b: data, st: map[string]int{}}
	bits := g.n(64)
	c := smCase{shape: g.n(smShapes), nilZero: bits&1 != 0, merge: bits&2 != 0, share: bits&4 != 0, tags: bits&8 != 0, stale: bits&16 != 0}
	c.ignore = bits&32 != 0 && c.shape == smRecToTyped
	box := []string{"One", "Opt", "Many", "By"}
	keys := [smShapes][]string{box, box, box, smKeys, smKeys, smKeys, smKeys}[c.shape]
	on, picked := g.n(2) == 1, g.n(256)
	for i, key := range keys {
		// The required field mostly stays in, as a mask without it only fails.
		if on && (picked&(1<<i) != 0 || key == "R" && g.n(4) > 0) {
			c.mask = append(c.mask, key)
		}
	}
	c.data = data[min(g.i, len(data)):]
	return c
}

// smKeeps reports whether mask lets key be copied.
func smKeeps(mask []string, key string) bool { return mask == nil || slices.Contains(mask, key) }

type smGen struct{ g *fzGen }

func (s smGen) ptr() *int {
	if k := s.g.n(3); k > 0 {
		k--
		return &k
	}
	return nil
}

func (s smGen) rec() SMRec {
	r := SMRec{SMEmb: SMEmb{s.g.n(2), s.ptr()}, A: s.g.n(2), S: []string{"", "a"}[s.g.n(2)], H: "h", R: s.g.n(2), P: s.ptr(),
		L: [][]int{nil, {}, {2, 1}}[s.g.n(3)], M: []map[string]int{nil, {}, {"k": 0}}[s.g.n(3)]}
	if r.EP != nil && s.g.n(3) == 0 {
		r.P = r.EP
		s.g.hit("shared-pointer")
	}
	return r
}

// value is what a map holds for a field: of its type, convertible to it, unfit or nil.
func (s smGen) value(field reflect.Type) any {
	n := s.g.n(3)
	switch s.g.n(6) {
	case 0:
		return nil
	case 1:
		s.g.hit("misfit")
		return true
	case 2:
		if field.Kind() == reflect.Int {
			return []any{int32(n), &n}[s.g.n(2)]
		}
		if field.Kind() == reflect.Pointer {
			return n
		}
	}
	v := reflect.ValueOf(s.rec()).FieldByName(map[reflect.Kind]string{reflect.Int: "A", reflect.String: "S",
		reflect.Pointer: "P", reflect.Slice: "L", reflect.Map: "M"}[field.Kind()])
	return v.Interface()
}

// entries is a map for SMRec, now and then nil; R mostly fits, so that most copies of a box succeed.
func (s smGen) entries() map[string]any {
	if s.g.n(8) == 7 {
		s.g.hit("nil-map")
		return nil
	}
	m := map[string]any{"H": "h", "A": 9}
	for i, key := range smKeys {
		f, _ := reflect.TypeFor[SMRec]().FieldByName(smFields[i])
		if s.g.n(4) > 0 {
			m[key] = s.value(f.Type)
		}
	}
	if s.g.n(8) > 0 {
		m["R"] = s.g.n(2)
	}
	return m
}

func (s smGen) box() SMBox {
	b := SMBox{}
	if s.g.n(3) > 0 {
		b.One = s.rec()
	}
	if s.g.n(2) > 0 {
		r := s.rec()
		b.Opt = &r
	}
	if k := s.g.n(4); k > 0 {
		b.Many = make([]SMRec, k-1)
		for i := range b.Many {
			b.Many[i] = s.rec()
		}
	}
	if k := s.g.n(3); k > 0 {
		b.By = map[string]SMRec{}
		for _, key := range []string{"a", "b"}[:k-1] {
			b.By[key] = s.rec()
		}
	}
	return b
}

// maps is a src for SMBox.
func (s smGen) maps() MBox {
	b := MBox{One: s.entries(), Opt: s.entries()}
	if k := s.g.n(4); k > 0 {
		b.Many = make([]map[string]any, k-1)
		for i := range b.Many {
			b.Many[i] = s.entries()
		}
	}
	if k := s.g.n(3); k > 0 {
		b.By = map[string]map[string]any{}
		for _, key := range []string{"a", "b"}[:k-1] {
			b.By[key] = s.entries()
		}
	}
	return b
}

// smPut adds the entry of every unmasked field of a struct to the map m, replacing m unless merging.
// A field that cannot go into the map is left out, as the option to ignore it asks.
func smPut(m, rec reflect.Value, keys, fields, mask []string, merge bool) {
	if m.IsNil() || !merge {
		m.Set(reflect.MakeMap(m.Type()))
	}
	elem := m.Type().Elem()
	for i, key := range keys {
		f := rec.FieldByName(fields[i])
		if !smKeeps(mask, key) || merge && f.IsZero() {
			continue
		}
		v := reflect.ValueOf(fuzzref.Ref(f.Interface()))
		if elem.Kind() == reflect.Int64 && v.Kind() == reflect.Pointer {
			if v = v.Elem(); !v.IsValid() {
				v = reflect.Zero(elem)
			}
		}
		if v.CanConvert(elem) {
			m.SetMapIndex(reflect.ValueOf(key), v.Convert(elem))
		}
	}
}

// smStore sets dst to the map value v and reports false when v does not fit it.
func smStore(dst, v reflect.Value, merge bool) bool {
	if v.Kind() == reflect.Interface {
		v = v.Elem()
	}
	switch {
	case !v.IsValid():
		dst.SetZero()
	case v.Type() == dst.Type():
		c := reflect.ValueOf(fuzzref.Ref(v.Interface()))
		if merge && dst.Kind() == reflect.Map && !dst.IsNil() && !c.IsNil() {
			m := reflect.ValueOf(maps.Clone(dst.Interface().(map[string]int)))
			for it := c.MapRange(); it.Next(); {
				m.SetMapIndex(it.Key(), it.Value())
			}
			c = m
		}
		dst.Set(c)
	case dst.Kind() == reflect.Int && v.Kind() == reflect.Int32:
		dst.SetInt(v.Int())
	case dst.Kind() == reflect.Int && v.Type() == reflect.TypeFor[*int]():
		if v.IsNil() {
			dst.SetZero()
		} else {
			dst.Set(v.Elem())
		}
	case dst.Type() == reflect.TypeFor[*int]() && v.Kind() == reflect.Int:
		n := int(v.Int())
		dst.Set(reflect.ValueOf(&n))
	default:
		return false
	}
	return true
}

// smFill is the map to struct rule for SMRec; a map that fails leaves dst as it was.
func (c smCase) smFill(dst *SMRec, m any, mask []string) error {
	if !smKeeps(mask, "R") {
		return fastcopier.ErrFieldRequireCopying
	}
	rec := *dst // no rule below writes into what a field holds
	src, out := reflect.ValueOf(m), reflect.ValueOf(&rec).Elem()
	var missing error
	for i, key := range smKeys {
		if !smKeeps(mask, key) {
			continue
		}
		v := src.MapIndex(reflect.ValueOf(key))
		f, _ := out.Type().FieldByName(smFields[i])
		required := f.Tag.Get("fastcopier") == ",required"
		switch {
		case !v.IsValid():
			if required {
				missing = fastcopier.ErrFieldRequireCopying
			}
		case c.merge && v.IsZero():
			// A typed map's values are checked at plan build, so a zero one does not hide that it cannot fit.
			if required && v.Kind() != reflect.Interface && !smStore(reflect.New(f.Type).Elem(), v, false) {
				return fastcopier.ErrTypeNonCopyable
			}
		case !smStore(out.FieldByIndex(f.Index), v, c.merge):
			if required {
				return fastcopier.ErrTypeNonCopyable
			}
		default:
			(&gRef{nilZero: c.nilZero}).nilIfEmpty(out.FieldByIndex(f.Index), string(f.Tag))
		}
	}
	if missing == nil {
		*dst = rec
	}
	return missing
}

// toBox fills SMBox from the maps get returns; an error skips the field in a map and ends the copy of a struct.
func (c smCase) toBox(dst *SMBox, get func(string) reflect.Value, fromMap bool) error {
	for _, name := range []string{"One", "Opt", "Many", "By"} {
		v := get(name)
		if !v.IsValid() || !smKeeps(c.mask, name) || c.merge && v.IsZero() {
			continue
		}
		if v.Kind() == reflect.Interface {
			v = v.Elem()
		}
		if err := c.toBoxField(dst, name, v.Interface()); err != nil {
			if !fromMap {
				return err
			}
			continue
		}
		f, _ := reflect.TypeFor[SMBox]().FieldByName(name)
		(&gRef{nilZero: c.nilZero}).nilIfEmpty(reflect.ValueOf(dst).Elem().FieldByIndex(f.Index), "")
	}
	return nil
}

func (c smCase) toBoxField(dst *SMBox, name string, v any) error {
	switch m := v.(type) {
	case map[string]any:
		if name == "One" {
			return c.smFill(&dst.One, m, nil)
		}
		r := &SMRec{}
		if err := c.smFill(r, m, nil); err != nil {
			return err
		}
		dst.Opt = r
	case []map[string]any:
		var out []SMRec
		if m != nil {
			out = make([]SMRec, len(m))
		}
		for i := range m {
			if err := c.smFill(&out[i], m[i], nil); err != nil {
				return err
			}
		}
		dst.Many = out
	case map[string]map[string]any:
		var out map[string]SMRec
		if m != nil {
			out = map[string]SMRec{}
		}
		for k := range m {
			var r SMRec
			if err := c.smFill(&r, m[k], nil); err != nil {
				return err
			}
			out[k] = r
		}
		dst.By = out
	}
	return nil
}

// toMaps is the struct to struct copy of SMBox into MBox.
func (c smCase) toMaps(dst *MBox, src SMBox) {
	put := func(m *map[string]any, r SMRec) {
		smPut(reflect.ValueOf(m).Elem(), reflect.ValueOf(r), smKeys, smFields, nil, c.merge)
	}
	in, out := reflect.ValueOf(src), reflect.ValueOf(dst).Elem()
	for i := range in.NumField() {
		name, f := in.Type().Field(i).Name, in.Field(i)
		if !smKeeps(c.mask, name) || c.merge && f.IsZero() {
			continue
		}
		d := out.FieldByName(name)
		switch {
		case f.Kind() != reflect.Struct && f.IsNil():
			d.SetZero()
			continue
		case name == "One":
			put(&dst.One, src.One)
		case name == "Opt":
			put(&dst.Opt, *src.Opt)
		case name == "Many":
			dst.Many = make([]map[string]any, len(src.Many))
			for k := range src.Many {
				put(&dst.Many[k], src.Many[k])
			}
		default:
			dst.By = map[string]map[string]any{}
			for k, r := range src.By {
				var m map[string]any
				put(&m, r)
				dst.By[k] = m
			}
		}
		(&gRef{nilZero: c.nilZero}).nilIfEmpty(d, "")
	}
}

// build returns src and dst for the shape; equal calls give equal values.
func (c smCase) build() (src, dst any, st map[string]int) {
	s := smGen{g: &fzGen{b: c.data, st: map[string]int{}}}
	switch c.shape {
	case smBoxToMaps:
		src, dst = new(s.box()), &MBox{}
		if c.stale {
			dst = &MBox{One: map[string]any{"stale": 1}}
		}
	case smMapsToBox, smAnyToBox:
		m := s.maps()
		if src, dst = &m, &(SMBox{}); c.shape == smAnyToBox {
			src = map[string]any{"One": m.One, "Opt": m.Opt, "Many": m.Many, "By": m.By, "zz": 1}
		}
	case smRecToAny:
		src, dst = new(s.rec()), new(map[string]any)
	case smRecToTyped:
		src, dst = new(s.rec()), new(map[string]int64)
	case smAnyToRec:
		src, dst = s.entries(), &SMRec{}
	default:
		src, dst = smTyped(s), &SMRec{}
	}
	if c.stale {
		smStale(dst)
	}
	return src, dst, s.g.st
}

func smTyped(s smGen) map[string]int {
	if s.g.n(8) == 7 {
		return nil
	}
	m := map[string]int{}
	for _, key := range smKeys {
		if s.g.n(4) > 0 {
			m[key] = s.g.n(3)
		}
	}
	return m
}

// smStale gives dst data of its own; slices and maps of nested structs stay nil, as dst reuses them.
func smStale(dst any) {
	stale := SMRec{SMEmb: SMEmb{E: 7}, S: "old", H: "old", L: []int{7, 7}, M: map[string]int{"o": 1}}
	switch d := dst.(type) {
	case *SMRec:
		*d = stale
	case *SMBox:
		d.One = stale
	case *map[string]any:
		*d = map[string]any{"stale": 1}
	case *map[string]int64:
		*d = map[string]int64{"stale": 1}
	}
}

// reference turns dst into the expected result of copying src, or returns the sentinel the copy must fail with.
func (c smCase) reference(dst, src any) error {
	switch d := dst.(type) {
	case *MBox:
		c.toMaps(d, *src.(*SMBox))
	case *SMBox:
		if m, ok := src.(map[string]any); ok {
			return c.toBox(d, func(n string) reflect.Value { return reflect.ValueOf(m).MapIndex(reflect.ValueOf(n)) }, true)
		}
		return c.toBox(d, reflect.ValueOf(src).Elem().FieldByName, false)
	case *SMRec:
		return c.smFill(d, src, c.mask)
	case *map[string]any:
		smPut(reflect.ValueOf(d).Elem(), reflect.ValueOf(src).Elem(), smKeys, smFields, c.mask, c.merge)
	case *map[string]int64:
		if !c.ignore && slices.ContainsFunc([]string{"S", "L", "M"}, func(k string) bool { return smKeeps(c.mask, k) }) {
			return fastcopier.ErrTypeNonCopyable
		}
		smPut(reflect.ValueOf(d).Elem(), reflect.ValueOf(src).Elem(), smKeys, smFields, c.mask, c.merge)
	}
	return nil
}

func (c smCase) subject(dst, src any) error {
	opts := []fastcopier.Option{fastcopier.WithNilOnZero(c.nilZero), fastcopier.WithPreserveSharing(c.share),
		fastcopier.WithFields(c.mask...), fastcopier.WithIgnoreNonCopyableTypes(c.ignore)}
	if c.tags {
		opts = append(opts, smNoTags)
	}
	run := fastcopier.Copy
	if c.merge {
		run = fastcopier.Merge
	}
	return run(dst, src, opts...)
}

func checkStructMap(t *testing.T, data []byte) map[string]int {
	t.Helper()
	c := smDecode(data)
	src, dst, st := c.build()
	before, srcSpans := fuzzref.Dump(src, fuzzref.Opts{}), oSpans(reflect.ValueOf(src), nil)
	wantSrc, wantDst, _ := c.build()
	wantErr := c.reference(wantDst, wantSrc)
	err := c.subject(dst, src)
	if after := fuzzref.Dump(src, fuzzref.Opts{}); after != before {
		t.Fatalf("%+v: src changed\nbefore %s\nafter  %s\ninput %v", c, before, after, data)
	}
	if !errors.Is(err, wantErr) {
		t.Fatalf("%+v: err = %v, want %v\nsrc %s\ninput %v", c, err, wantErr, before, data)
	}
	if wantErr != nil {
		st["error"]++
		return st
	}
	want := fuzzref.Dump(wantDst, fuzzref.Opts{})
	for range 2 {
		got, spans := fuzzref.Dump(dst, fuzzref.Opts{}), oSpans(reflect.ValueOf(dst), nil)
		if got != want {
			t.Fatalf("%+v: dst != reference\nsrc  %s\nwant %s\ngot  %s\ninput %v", c, before, want, got, data)
		}
		if slices.ContainsFunc(spans[1:], func(s oSpan) bool { return s.within(srcSpans) }) {
			t.Fatalf("%+v: dst shares memory with src\ndst %s\ninput %v", c, got, data)
		}
		smCheckSharing(t, c, src, dst)
		if err := c.subject(dst, src); err != nil {
			t.Fatalf("%+v: second copy: %v\ninput %v", c, err, data)
		}
	}
	c.count(st)
	return st
}

// smCheckSharing requires the two map entries of one src pointer to be one pointer exactly under sharing.
func smCheckSharing(t *testing.T, c smCase, src, dst any) {
	t.Helper()
	r, ok := src.(*SMRec)
	d, isMap := dst.(*map[string]any)
	if !ok || !isMap || r.EP == nil || r.EP != r.P || !smKeeps(c.mask, "EP") || !smKeeps(c.mask, "P") {
		return
	}
	if same := (*d)["EP"] == (*d)["P"]; same != (c.share && !c.merge) {
		t.Fatalf("%+v: shared pointer stayed shared = %v", c, same)
	}
}

func (c smCase) count(st map[string]int) {
	st[[]string{"box-to-maps", "maps-to-box", "any-to-box", "rec-to-any", "any-to-rec", "typed-to-rec",
		"rec-to-typed"}[c.shape]]++
	for name, on := range map[string]bool{
		"nil-on-zero": c.nilZero, "merge": c.merge, "share": c.share, "fields": c.mask != nil, "tags": c.tags, "stale": c.stale, "ignore": c.ignore,
	} {
		if on {
			st[name]++
		}
	}
}

func FuzzDifferentialStructMap(f *testing.F) {
	for _, s := range fzSeeds() {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data []byte) { checkStructMap(t, data) })
}

// TestDifferentialStructMapSweep makes plain go test exercise struct↔map deterministically.
func TestDifferentialStructMapSweep(t *testing.T) {
	sweep(t, 13, 4000, 100, 200, checkStructMap, "box-to-maps", "maps-to-box", "any-to-box", "rec-to-any", "any-to-rec",
		"typed-to-rec", "rec-to-typed", "error", "misfit", "nil-on-zero", "merge", "share", "fields",
		"tags", "stale", "shared-pointer", "nil-map", "ignore")
}
