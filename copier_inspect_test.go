package fastcopier_test

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/expego/fastcopier"
)

type inBase struct{ Value int }

type inItem struct{ A, B int }

type inSrc struct {
	UserName string `fastcopier:"Name"`
	Count    int
	Item     inItem
	Tags     []string
	Email    string
	Internal string `fastcopier:"-"`
	Fn       func()
}

type inDst struct {
	Name     string
	Count    int64
	Item     inItem
	Tags     []string
	Internal string
	Fn       chan int
}

type inWhole struct {
	At   time.Time
	Done chan int
}

type inPtrEmbed struct{ *InEmbed }

type InEmbed struct{ Value int }

func TestInspect(t *testing.T) {
	ignore := fastcopier.WithIgnoreNonCopyableTypes(true)
	item, nilItem := &inItem{1, 2}, (*inItem)(nil)
	for _, tt := range []struct {
		name         string
		dst, src     any
		fields, skip string
	}{
		{"every action", &inDst{}, &inSrc{}, "[{UserName Name string string " + fastcopier.ActionAssign + "} {Count Count int int64 " + fastcopier.ActionConvert +
			"} {Item Item fastcopier_test.inItem fastcopier_test.inItem assign} {Tags Tags []string []string " + fastcopier.ActionDeepCopy +
			"} {Fn Fn func() chan int " + fastcopier.ActionSkip + "}]", "[Email]"},
		{"values copied whole", &inWhole{}, &inWhole{}, "[{At At time.Time time.Time assign} {Done Done chan int chan int assign}]", "[]"},
		{"through an embedded pointer", &inPtrEmbed{}, inBase{}, "[{Value Value int int assign}]", "[]"},
		{"slice", &[]inItem{}, &[]inItem{}, "[{[]fastcopier_test.inItem []fastcopier_test.inItem []fastcopier_test.inItem []fastcopier_test.inItem deep-copy}]", "[]"},
		{"map", &map[string]int{}, &map[string]int{}, "[{map[string]int map[string]int map[string]int map[string]int deep-copy}]", "[]"},
		{"pointer", &item, &item, "[{fastcopier_test.inItem fastcopier_test.inItem fastcopier_test.inItem fastcopier_test.inItem assign}]", "[]"},
		{"pointer to value", &inItem{}, &item, "[{fastcopier_test.inItem fastcopier_test.inItem fastcopier_test.inItem fastcopier_test.inItem assign}]", "[]"},
		{"value to pointer", &nilItem, inItem{}, "[{fastcopier_test.inItem fastcopier_test.inItem fastcopier_test.inItem fastcopier_test.inItem assign}]", "[]"},
		{"convert", new(int64), 1, "[{int int64 int int64 convert}]", "[]"},
		{"skip", new(chan int), "s", "[{string chan int string chan int skip}]", "[]"},
	} {
		plan, err := fastcopier.Inspect(tt.dst, tt.src, ignore)
		if err != nil {
			t.Errorf("%s: %v", tt.name, err)
		} else if f, s := fmt.Sprint(plan.Fields), fmt.Sprint(plan.Skipped); f != tt.fields || s != tt.skip {
			t.Errorf("%s: got %s, skipped %s; want %s, %s", tt.name, f, s, tt.fields, tt.skip)
		}
	}
}

func TestInspect_String(t *testing.T) {
	type Src struct {
		Name  string
		Count int
		Extra string
	}
	type Dst struct {
		Name  string
		Count int64
	}
	plan, err := fastcopier.Inspect(&Dst{}, &Src{})
	if err != nil {
		t.Fatal(err)
	}
	want := `Copy fastcopier_test.Src → fastcopier_test.Dst
  Name                 → Name                  [string]  assign
  Count                → Count                 int → int64  [convert]
  skipped (not copied): [Extra]
`
	if got := plan.String(); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestMustPrepare_Panics(t *testing.T) {
	type nestedSrc struct{ In struct{ F func() } }
	type nestedDst struct{ In struct{ F chan int } }
	for name, register := range map[string]func(){
		"dst not a pointer": func() { fastcopier.MustPrepare(inBase{}, &inBase{}) },
		"nil copier":        func() { fastcopier.RegisterCopier[inBase, inBase](nil) },
		"nil dst":           func() { fastcopier.MustPrepare(nil, &inBase{}, fastcopier.WithFields()) },
		"unknown name":      func() { fastcopier.MustPrepare(&inBase{}, &inBase{}, fastcopier.WithFields("Nope")) },
		"nested field":      func() { fastcopier.MustPrepare(&nestedDst{}, &nestedSrc{}, fastcopier.WithFields("In")) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			register()
		}()
	}
}

type (
	nsLeaf    struct{ ID, Note string }
	nsLeafDTO struct{ ID string }
	nsItem    struct{ Leaf nsLeaf }
	nsItemDTO struct{ Leaf nsLeafDTO }
	nsNode    struct {
		Val, Lost string
		Next      *nsNode
	}
	nsNodeDTO struct {
		Val  string
		Next *nsNodeDTO
	}
	NsBase   struct{ Code, Gone string }
	NsLeft   struct{ Ref string }
	NsRight  struct{ Ref string }
	nsReg    struct{ A, B string }
	nsRegDTO struct{ A string }
	nsTagged struct {
		A string
		B string `fastcopier:"-"`
		C string `fastcopier:"A"`
		S []int
	}
	NsPing struct {
		*NsPong `fastcopier:"E"`
		X       int
	}
	NsPong struct {
		*NsPing `fastcopier:"E"`
		Y       int
	}
)

// nsShape reports each field as "src>dst", then the skipped ones.
func nsShape(t *testing.T, dst, src any, options ...fastcopier.Option) string {
	t.Helper()
	plan, err := fastcopier.Inspect(dst, src, options...)
	if err != nil {
		t.Fatal(err)
	}
	var fields []string
	for _, f := range plan.Fields {
		fields = append(fields, f.SrcField+">"+f.DstField)
	}
	return fmt.Sprint(fields, plan.Skipped)
}

func TestInspect_Nested(t *testing.T) {
	fastcopier.RegisterCopier(func(*nsRegDTO, *nsReg) error { return nil })
	type view struct{ Code, Extra string }
	type kind struct {
		NsBase
		Extra string
	}
	type both struct {
		NsLeft
		NsRight
	}
	type whole struct {
		NsBase `fastcopier:"Base"`
	}
	type wholeDTO struct{ Base struct{ Code string } }
	type twice struct{ A, B nsItem }
	type twiceDTO struct{ A, B nsItemDTO }
	type maps struct {
		M map[string]*nsLeaf
		A [1]nsLeaf
	}
	type mapsDTO struct {
		M map[string]nsLeafDTO
		A []*nsLeafDTO
	}
	type same struct{ In nsTagged }
	type sameDTO struct{ In nsTagged }
	type ping struct {
		*NsPing `fastcopier:"E"`
	}
	type pong struct {
		*NsPong `fastcopier:"E"`
		X, Y    int
	}
	type reg struct{ R nsReg }
	type regDTO struct{ R nsRegDTO }
	tags := fastcopier.WithFieldTags(fastcopier.TagsFor[nsLeafDTO, nsLeaf](map[string]string{"ID": "Note"}))
	for _, tt := range []struct {
		name     string
		dst, src any
		options  []fastcopier.Option
		want     string
	}{
		{"promoted through an embedded struct", &view{}, &kind{}, nil, "[Extra>Extra Code>Code] [Gone]"},
		{"ambiguous promoted fields", &struct{ Ref string }{}, &both{}, nil, "[] [NsLeft.Ref NsRight.Ref]"},
		{"embedded pair copied as one field", &wholeDTO{}, &whole{}, nil,
			"[NsBase>Base NsBase.Code>Base.Code] [NsBase.Gone]"},
		{"same pair twice", &twiceDTO{}, &twice{}, nil,
			"[A>A A.Leaf>A.Leaf A.Leaf.ID>A.Leaf.ID B>B] [A.Leaf.Note]"},
		{"recursion", &nsNodeDTO{}, &nsNode{}, nil, "[Val>Val Next>Next] [Lost]"},
		{"slice root", &[]nsItemDTO{}, &[]nsItem{}, nil,
			"[[]fastcopier_test.nsItem>[]fastcopier_test.nsItemDTO Leaf>Leaf Leaf.ID>Leaf.ID] [Leaf.Note]"},
		{"map and array", &mapsDTO{}, &maps{}, nil, "[M>M M.ID>M.ID A>A] [M.Note]"},
		{"same-type pair with a skip tag and a key used twice", &sameDTO{}, &same{}, nil, "[In>In] [In.A]"},
		{"structs that embed each other", &pong{}, &ping{}, nil, "[NsPing>NsPong NsPing.NsPong>NsPong.NsPing " +
			"NsPing.NsPong.NsPing>NsPong.NsPing.NsPong NsPing.NsPong.NsPing.NsPong>NsPong.NsPing.NsPong.NsPing " +
			"NsPing.NsPong.NsPing.Y>NsPong.NsPing.NsPong.Y NsPing.NsPong.X>NsPong.NsPing.X NsPing.Y>NsPong.Y X>X Y>Y] []"},
		{"registered copier", &regDTO{}, &reg{}, nil, "[R>R] []"},
		{"field tags", &nsItemDTO{}, &nsItem{}, []fastcopier.Option{tags}, "[Leaf>Leaf Leaf.Note>Leaf.ID] [Leaf.ID]"},
		{"mask", &twiceDTO{}, &twice{}, []fastcopier.Option{fastcopier.WithFields("B")},
			"[B>B B.Leaf>B.Leaf B.Leaf.ID>B.Leaf.ID] [A B.Leaf.Note]"},
		{"mask on a recursive type", &nsNodeDTO{}, &nsNode{}, []fastcopier.Option{fastcopier.WithFields("Next")},
			"[Next>Next Next.Val>Next.Val Next.Next>Next.Next] [Val Lost Next.Lost]"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := nsShape(t, tt.dst, tt.src, tt.options...); got != tt.want {
				t.Errorf("got %s, want %s", got, tt.want)
			}
		})
	}
}

// Two pointers to embed per level give 2^levels paths, but the plan must grow by the same number of entries per level.
func TestInspect_EmbeddedGrowth(t *testing.T) {
	pair := func(levels int, embed bool) any {
		field := func(name string, i int, typ reflect.Type) reflect.StructField {
			tag := reflect.StructTag(fmt.Sprintf(`fastcopier:"%s%d"`, name, i))
			return reflect.StructField{Name: fmt.Sprint(name, i), Type: typ, Tag: tag, Anonymous: embed && typ.Kind() == reflect.Pointer}
		}
		num, below := reflect.TypeFor[int](), []reflect.StructField(nil)
		for i := levels; ; i-- {
			a := reflect.StructOf(append(slices.Clone(below), field("Fa", i, num)))
			b := reflect.StructOf(append(slices.Clone(below), field("Fb", i, num)))
			if i == 0 {
				return reflect.New(a).Interface()
			}
			if below = []reflect.StructField{field("A", i, reflect.PointerTo(a)), field("B", i, reflect.PointerTo(b))}; !embed {
				below = append(below, field("Fa", i, num), field("Fb", i, num))
			}
		}
	}
	var sizes [2]int
	for i, levels := range []int{5, 10} {
		plan, err := fastcopier.Inspect(pair(levels, false), pair(levels, true))
		if err != nil {
			t.Fatal(err)
		}
		sizes[i] = len(plan.Fields)
	}
	if sizes[1] > 3*sizes[0] {
		t.Errorf("5 levels give %d entries, 10 levels %d", sizes[0], sizes[1])
	}
}

func TestInspect_NestedString(t *testing.T) {
	plan, err := fastcopier.Inspect(&nsItemDTO{}, &nsItem{})
	if err != nil {
		t.Fatal(err)
	}
	want := `Copy fastcopier_test.nsItem → fastcopier_test.nsItemDTO
  Leaf                 → Leaf                  fastcopier_test.nsLeaf → fastcopier_test.nsLeafDTO  [deep-copy]
  Leaf.ID              → Leaf.ID               [string]  assign
  skipped (not copied): [Leaf.Note]
`
	if got := plan.String(); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// walkStrings calls fn for every exported string reachable from v, naming promoted fields as Go selectors do.
func walkStrings(v reflect.Value, path string, fn func(string, reflect.Value)) {
	switch v.Kind() {
	case reflect.String:
		fn(strings.TrimSuffix(path, "."), v)
	case reflect.Pointer:
		if !v.IsNil() {
			walkStrings(v.Elem(), path, fn)
		}
	case reflect.Slice:
		for i := range v.Len() {
			walkStrings(v.Index(i), path, fn)
		}
	case reflect.Struct:
		for i := range v.NumField() {
			f := v.Type().Field(i)
			name := path + f.Name + "."
			promotes := func(p reflect.StructField) bool { return len(p.Index) > 1 && p.Index[0] == i }
			if f.Anonymous && slices.ContainsFunc(reflect.VisibleFields(v.Type()), promotes) {
				name = path // VisibleFields omits ambiguous and shadowed fields, which keep the full path
			}
			walkStrings(v.Field(i), name, fn)
		}
	}
}

func TestInspect_SkippedMatchesCopy(t *testing.T) {
	type src struct {
		NsBase
		Items []*nsItem
		One   nsNode
		Top   string
	}
	type dst struct {
		Code  string
		Items []nsItemDTO
		One   *nsNodeDTO
	}
	type bothSrc struct {
		NsLeft
		NsRight
		Leaf *nsLeaf
	}
	type bothDst struct {
		Ref  string
		Leaf nsLeafDTO
	}
	for _, tt := range []struct{ dst, src any }{
		{&dst{}, &src{Items: []*nsItem{{}}, One: nsNode{Next: nil}}},
		{&bothDst{}, &bothSrc{Leaf: &nsLeaf{}}},
	} {
		n, names := 0, map[string]string{}
		walkStrings(reflect.ValueOf(tt.src), "", func(path string, v reflect.Value) {
			n++
			v.SetString(fmt.Sprint(n))
			names[v.String()] = path
		})
		if err := fastcopier.Copy(tt.dst, tt.src); err != nil {
			t.Fatal(err)
		}
		walkStrings(reflect.ValueOf(tt.dst), "", func(_ string, v reflect.Value) { delete(names, v.String()) })
		plan, err := fastcopier.Inspect(tt.dst, tt.src)
		if err != nil {
			t.Fatal(err)
		}
		var want []string
		for _, path := range names {
			want = append(want, path)
		}
		slices.Sort(want)
		slices.Sort(plan.Skipped)
		if !slices.Equal(plan.Skipped, want) {
			t.Errorf("%T: skipped %v, the copy lost %v", tt.src, plan.Skipped, want)
		}
	}
}
