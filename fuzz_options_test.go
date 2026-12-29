package fastcopier_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	fastcopier "github.com/expego/fastcopier"
	"github.com/expego/fastcopier/internal/fuzzref"
)

// The options under test are never their own oracle: WithFieldTags and WithNilOnZero are compared with a copy into a
// twin type carrying real struct tags, WithFields with a full copy that gets dst's old values back outside the mask.

type OFlat struct {
	N int
	S string
}

type OSLeaf struct {
	UID       int
	Name, Sec string
	Note, Zed *int
	Tags      []int
}

type ODLeaf struct {
	ID        int
	Name, Sec string
	Note, Zed *int
	Tags      []int
}

type OSEmb struct {
	EA int
	EP *int
	ES []int
}

type ODEmb struct {
	EA, EID int
	EP      *int
	ES      []int
}

type OSRoot struct {
	ID                 int
	Title              string
	Opt, Keep          *int
	Val                int
	Any                any
	Ints, Ints2        []int
	Flats              []OFlat
	M                  map[string]int
	Leaf, ValLeaf      OSLeaf
	PLeaf, Twin, Deref *OSLeaf
	Leaves             []OSLeaf
	PLeaves            []*OSLeaf
	ByKey              map[string]OSLeaf
	PByKey             map[string]*OSLeaf
	Arr                [2]OSLeaf
	OSEmb
}

// ODRoot stands for a type that cannot be tagged.
type ODRoot struct {
	Key                  int
	Title                string
	Opt, Keep, Val       *int
	Any                  any
	Ints, Ints2          []int
	Flats                []OFlat
	M                    map[string]int
	Leaf, Deref          ODLeaf
	PLeaf, Twin, ValLeaf *ODLeaf
	Leaves               []ODLeaf
	PLeaves              []*ODLeaf
	ByKey                map[string]ODLeaf
	PByKey               map[string]*ODLeaf
	Arr                  [2]ODLeaf
	ODEmb
}

// oVirtual is both what WithFieldTags gets and what the twin types carry as struct tags.
var (
	oVirtual = map[reflect.Type]map[string]string{
		reflect.TypeFor[ODRoot](): {"Key": "ID,required", "Title": "-", "Opt": ",nilonzero", "Keep": ",keepzero", "Val": ",keepzero", "ODEmb": "OSEmb"},
		reflect.TypeFor[ODLeaf](): {"ID": "UID", "Sec": "-", "Note": ",nilonzero", "Zed": ",keepzero", "Tags": ",keepzero"},
		reflect.TypeFor[ODEmb]():  {"EID": "EA", "EP": ",keepzero"},
	}
	// oTags is shared by every input, as a user's option value would be.
	oTags = fastcopier.WithFieldTags(
		fastcopier.TagsFor[ODRoot, OSRoot](oVirtual[reflect.TypeFor[ODRoot]()]),
		fastcopier.TagsFor[ODLeaf, OSLeaf](oVirtual[reflect.TypeFor[ODLeaf]()]),
		fastcopier.TagsFor[ODEmb, OSEmb](oVirtual[reflect.TypeFor[ODEmb]()]),
	)
)

// oRetag rebuilds t with the struct tags tag gives; a type that gets none stays itself.
func oRetag(t reflect.Type, tag func(reflect.Type, reflect.StructField) string) reflect.Type {
	switch t.Kind() { //nolint:exhaustive
	case reflect.Pointer:
		return reflect.PointerTo(oRetag(t.Elem(), tag))
	case reflect.Slice:
		return reflect.SliceOf(oRetag(t.Elem(), tag))
	case reflect.Array:
		return reflect.ArrayOf(t.Len(), oRetag(t.Elem(), tag))
	case reflect.Map:
		return reflect.MapOf(t.Key(), oRetag(t.Elem(), tag))
	case reflect.Struct:
		fields, changed := make([]reflect.StructField, t.NumField()), false
		for i := range fields {
			f := t.Field(i)
			out := reflect.StructField{Name: f.Name, Type: oRetag(f.Type, tag), Anonymous: f.Anonymous}
			if v := tag(t, f); v != "" {
				out.Tag = reflect.StructTag(`fastcopier:"` + v + `"`)
			}
			fields[i], changed = out, changed || out.Tag != "" || out.Type != f.Type
		}
		if changed {
			return reflect.StructOf(fields)
		}
	}
	return t
}

// oTwin tags t with the virtual tags, or only their ",keepzero" marks, and with nilZero spells the option out.
func oTwin(t reflect.Type, virtual, nilZero bool) reflect.Type {
	return oRetag(t, func(st reflect.Type, f reflect.StructField) string {
		v := oVirtual[st][f.Name]
		keep := strings.HasSuffix(v, ",keepzero")
		if !virtual {
			v = ""
			if keep {
				v = ",keepzero"
			}
		}
		// The option spares pointers to structs; no fuzz type chains pointers or puts a struct in an interface.
		if f.Type.Kind() == reflect.Pointer && f.Type.Elem().Kind() == reflect.Struct {
			return v
		}
		switch f.Type.Kind() { //nolint:exhaustive
		case reflect.Pointer, reflect.Interface, reflect.Slice, reflect.Map:
			if nilZero && !keep && !strings.HasSuffix(v, ",nilonzero") {
				v += ",nilonzero"
			}
		}
		return v
	})
}

// oFill builds values from the input; equal shapes get equal values, so a twin can be filled like its original.
type oFill struct {
	g     *fzGen
	ints  *slicePool[int]
	flats *slicePool[OFlat]
	ptrs  map[reflect.Type][]reflect.Value // src pointers, for sharing; nil while filling dst
}

func oPools(seed int) (*slicePool[int], *slicePool[OFlat]) {
	return newSlicePool(2, 5, func(a, i int) int { return seed + a*10 + i }),
		newSlicePool(2, 4, func(a, i int) OFlat { return OFlat{seed + a*10 + i, "f"} })
}

// fill sets v; nested marks memory behind a pointer, element or map, where aliasing goes undetected (README).
func (f *oFill) fill(v reflect.Value, nested bool) {
	switch v.Kind() { //nolint:exhaustive
	case reflect.Int:
		v.SetInt(int64(f.g.n(3)))
	case reflect.String:
		v.SetString([]string{"", "a", "b"}[f.g.n(3)])
	case reflect.Struct:
		for i := range v.NumField() {
			f.fill(v.Field(i), nested)
		}
	case reflect.Array:
		for i := range v.Len() {
			f.fill(v.Index(i), true)
		}
	case reflect.Pointer:
		f.pointer(v)
	case reflect.Slice:
		f.slice(v, nested)
	case reflect.Map:
		if k := f.g.n(4); k > 0 {
			v.Set(reflect.MakeMap(v.Type()))
			for _, key := range []string{"a", "b"}[:k-1] {
				e := reflect.New(v.Type().Elem()).Elem()
				f.fill(e, true)
				v.SetMapIndex(reflect.ValueOf(key), e)
			}
		}
	case reflect.Interface:
		zeroOrOne := f.g.n(2)
		if x := []any{nil, zeroOrOne, &zeroOrOne, []int{}, []int{zeroOrOne}}[f.g.n(5)]; x != nil {
			v.Set(reflect.ValueOf(x))
		}
	}
}

func (f *oFill) pointer(v reflect.Value) {
	k, old := f.g.n(4), f.ptrs[v.Type()]
	switch {
	case k == 0:
	case k == 1 && len(old) > 0:
		v.Set(old[f.g.n(len(old))])
		f.g.hit("shared-pointer")
	default:
		v.Set(reflect.New(v.Type().Elem()))
		f.fill(v.Elem(), true)
		if f.ptrs != nil {
			f.ptrs[v.Type()] = append(old, v.Elem().Addr())
		}
	}
}

func (f *oFill) slice(v reflect.Value, nested bool) {
	switch {
	case !nested && v.Type() == reflect.TypeFor[[]int]():
		v.Set(reflect.ValueOf(f.ints.pick(f.g)))
	case !nested && v.Type() == reflect.TypeFor[[]OFlat]():
		v.Set(reflect.ValueOf(f.flats.pick(f.g)))
	default:
		if k := f.g.n(5); k > 0 {
			v.Set(reflect.MakeSlice(v.Type(), (k-1)%3, (k-1)%3+f.g.n(3)))
			for i := range v.Len() {
				f.fill(v.Index(i), true)
			}
		}
	}
}

const (
	oOther = iota // OSRoot into ODRoot
	oSame         // OSRoot into OSRoot
	oClone        // Clone of OSRoot
)

const (
	oFresh = iota
	oOwn   // dst holds its own data
	oAlias // dst's value-held slices can share src's arrays
)

type oCase struct {
	data                                 []byte // fills src and dst
	kind, mode                           int
	virtual, nilZero, merge, share, only bool
	mask                                 []string
}

func oDecode(data []byte) oCase {
	g := &fzGen{b: data, st: map[string]int{}}
	bits := g.n(256)
	c := oCase{virtual: bits&1 != 0, nilZero: bits&2 != 0, merge: bits&4 != 0, share: bits&8 != 0, only: bits&16 != 0}
	c.kind, c.mode = []int{oOther, oOther, oSame, oClone}[g.n(4)], g.n(3)
	if c.kind == oClone {
		c.mode = oFresh
	}
	if c.only {
		var keys []string
		for f := range reflect.TypeFor[OSRoot]().Fields() {
			keys = append(keys, f.Name)
		}
		// Virtual tags do not reach promoted fields (README), so a mask cannot select one by them.
		if !c.virtual || c.kind != oOther {
			keys = append(keys, "EA", "EP", "ES")
		}
		bytes := []int{g.n(256), g.n(256), g.n(256)}
		for i, k := range keys {
			if bytes[i/8]&(1<<(i%8)) != 0 {
				c.mask = append(c.mask, k)
			}
		}
		if len(c.mask) == 0 {
			c.mask = []string{keys[g.n(len(keys))]}
		}
		// A mask that leaves out a ",required" field is an error by design, so the required key is always named.
		if c.virtual && c.kind == oOther {
			c.mask = append(c.mask, "ID")
		}
	}
	c.data = data[min(g.i, len(data)):]
	return c
}

// build returns a src and a dst of dstType; each call is independent and equal calls give equal values.
func (c oCase) build(dstType reflect.Type) (src, dst reflect.Value, st map[string]int) {
	g := &fzGen{b: c.data, st: map[string]int{}}
	f := &oFill{g: g, ptrs: map[reflect.Type][]reflect.Value{}}
	f.ints, f.flats = oPools(1000)
	src, dst = reflect.New(reflect.TypeFor[OSRoot]()), reflect.New(dstType)
	f.fill(src.Elem(), false)
	if c.mode != oFresh {
		f.ptrs = nil // Merge writes through dst pointers, so dst's are all its own
		if c.mode == oOwn {
			f.ints, f.flats = oPools(9000)
		}
		f.fill(dst.Elem(), false)
	}
	return src, dst, g.st
}

// reference is the expected dst, made without any option under test.
func (c oCase) reference(t *testing.T, dstType reflect.Type) reflect.Value {
	t.Helper()
	src, dst, _ := c.build(dstType)
	opts := []fastcopier.Option{fastcopier.WithPreserveSharing(c.share), fastcopier.WithSkipZeroFields(c.merge)}
	if err := fastcopier.Copy(dst.Interface(), src.Interface(), opts...); err != nil {
		t.Fatalf("reference: %v", err)
	}
	if c.only {
		_, old, _ := c.build(dstType)
		c.restore(dst.Elem(), old.Elem())
	}
	return dst
}

// restore puts old's value back into every field of the outermost struct that the mask does not name.
func (c oCase) restore(dst, old reflect.Value) {
	for i := range dst.NumField() {
		f := dst.Type().Field(i)
		key, _, _ := strings.Cut(f.Tag.Get("fastcopier"), ",")
		if key == "" || key == "-" {
			key = f.Name
		}
		switch {
		case slices.Contains(c.mask, key):
		case f.Anonymous:
			c.restore(dst.Field(i), old.Field(i))
		default:
			dst.Field(i).Set(old.Field(i))
		}
	}
}

func (c oCase) subject(dst, src reflect.Value) (reflect.Value, error) {
	opts := []fastcopier.Option{fastcopier.WithPreserveSharing(c.share), fastcopier.WithNilOnZero(c.nilZero)}
	if c.virtual {
		opts = append(opts, oTags)
	}
	opts = append(opts, fastcopier.WithFields(c.mask...))
	if c.kind == oClone {
		if c.merge {
			opts = append(opts, fastcopier.WithSkipZeroFields(true))
		}
		out, err := fastcopier.Clone(*src.Interface().(*OSRoot), opts...)
		return reflect.ValueOf(&out), err
	}
	if c.merge {
		return dst, fastcopier.Merge(dst.Interface(), src.Interface(), opts...)
	}
	return dst, fastcopier.Copy(dst.Interface(), src.Interface(), opts...)
}

func (c oCase) types() (subject, reference reflect.Type) {
	if c.kind != oOther {
		s := reflect.TypeFor[OSRoot]()
		return s, oTwin(s, false, c.nilZero)
	}
	d := reflect.TypeFor[ODRoot]()
	reference = oTwin(d, c.virtual, c.nilZero)
	if c.virtual {
		return d, reference
	}
	return oTwin(d, false, false), reference
}

type oSpan struct{ lo, hi uintptr }

// oSpans lists the memory of every pointee, slice array and map reachable from v, which may be cyclic.
func oSpans(v reflect.Value, out []oSpan) []oSpan {
	var own oSpan
	switch v.Kind() { //nolint:exhaustive
	case reflect.Pointer:
		if !v.IsNil() {
			own = oSpan{v.Pointer(), v.Pointer() + v.Type().Elem().Size()}
		}
	case reflect.Slice:
		if v.Cap() > 0 {
			own = oSpan{v.Pointer(), v.Pointer() + uintptr(v.Cap())*v.Type().Elem().Size()}
		}
	case reflect.Map:
		if !v.IsNil() {
			own = oSpan{v.Pointer(), v.Pointer() + 1}
		}
	}
	if own.lo != 0 {
		if slices.Contains(out, own) {
			return out
		}
		out = append(out, own)
	}
	switch v.Kind() { //nolint:exhaustive
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			out = oSpans(v.Elem(), out)
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			out = oSpans(v.Index(i), out)
		}
	case reflect.Map:
		for it := v.MapRange(); it.Next(); {
			out = oSpans(it.Value(), out)
		}
	case reflect.Struct:
		for i := range v.NumField() {
			out = oSpans(v.Field(i), out)
		}
	}
	return out
}

func (s oSpan) within(list []oSpan) bool {
	return slices.ContainsFunc(list, func(o oSpan) bool { return s.lo < o.hi && o.lo < s.hi })
}

func checkOptions(t *testing.T, data []byte) map[string]int {
	t.Helper()
	c := oDecode(data)
	subjectType, referenceType := c.types()
	src, dst, st := c.build(subjectType)
	graph := fuzzref.Opts{Graph: c.share}
	before := fuzzref.Dump(src.Interface(), fuzzref.Opts{Cap: true, Graph: c.share})
	old := oSpans(dst, nil)[1:] // the first span is dst itself
	dst, err := c.subject(dst, src)
	if err != nil {
		t.Fatalf("%+v: %v", c, err)
	}
	if got := fuzzref.Dump(src.Interface(), fuzzref.Opts{Cap: true, Graph: c.share}); got != before {
		t.Fatalf("%+v: src changed\nbefore %s\nafter  %s\ninput %v", c, before, got, data)
	}
	want := fuzzref.Dump(c.reference(t, referenceType).Interface(), graph)
	if got := fuzzref.Dump(dst.Interface(), graph); got != want {
		t.Fatalf("%+v: dst != reference\nwant %s\ngot  %s\ninput %v", c, want, got, data)
	}
	// Merge and WithFields leave fields alone, so dst may keep what it already shared with src.
	keeps, srcSpans := c.merge || c.only, oSpans(src, nil)
	for _, s := range oSpans(dst, nil)[1:] {
		if s.within(srcSpans) && !(keeps && s.within(old)) {
			t.Fatalf("%+v: dst shares memory with src\ndst %s\ninput %v", c, want, data)
		}
	}
	for name, on := range map[string]bool{
		"virtual": c.virtual, "nil-on-zero": c.nilZero, "merge": c.merge, "share": c.share, "fields": c.only,
		"same-type": c.kind == oSame, "clone": c.kind == oClone, "dst-own": c.mode == oOwn, "dst-alias": c.mode == oAlias,
	} {
		if on {
			st[name]++
		}
	}
	return st
}

func FuzzDifferentialOptions(f *testing.F) {
	for _, s := range fzSeeds() {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data []byte) { checkOptions(t, data) })
}

// TestDifferentialOptionsSweep makes plain go test exercise the option combinations deterministically.
func TestDifferentialOptionsSweep(t *testing.T) {
	sweep(t, 7, 3000, 60, 300, checkOptions, "virtual", "nil-on-zero", "merge", "share", "fields",
		"same-type", "clone", "dst-own", "dst-alias", "shared-pointer", "exact-reuse", "fresh-cap")
}
