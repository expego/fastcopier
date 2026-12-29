package fastcopier_test

import (
	"fmt"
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
		{"every action", &inDst{}, &inSrc{}, "[{Name Name string string assign} {Count Count int int64 convert} " +
			"{Item Item fastcopier_test.inItem fastcopier_test.inItem assign} {Tags Tags []string []string deep-copy} " +
			"{Fn Fn func() chan int skip}]", "[Email]"},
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
  skipped (no dst match): [Extra]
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
