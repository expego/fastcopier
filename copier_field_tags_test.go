package fastcopier

import (
	"slices"
	"sync"
	"testing"
)

// ftIn is a src type; ftOut is its dst, which stands for a type that cannot be tagged.
type ftIn struct {
	UserID, Title, Secret string
	Note                  *string
}

type ftOut struct {
	ID, Title, Secret string
	Note              *string
}

func ftTags() Option {
	return WithFieldTags(TagsFor[ftOut, ftIn](map[string]string{"ID": "UserID", "Secret": "-", "Note": ",nilonzero"}))
}

var ftWant = ftOut{ID: "u", Title: "t"}

func ftSrc() ftIn { return ftIn{UserID: "u", Title: "t", Secret: "s", Note: new(string)} }

// Embedded structs, promoted by the outer pair and paired as a unit only when their keys match.
type (
	FtBaseIn  struct{ X, Z string }
	FtBaseOut struct{ Y, Z string }
	ftEmbIn   struct{ FtBaseIn }
	ftEmbOut  struct{ FtBaseOut }
)

func TestWithFieldTags(t *testing.T) {
	type tagged struct {
		ID string `fastcopier:"Title"`
	}
	type wrapIn struct {
		List []*ftIn
		One  *ftIn
		V    any
	}
	type wrapOut struct {
		List []ftOut
		One  *ftOut
		V    ftOut
	}
	type recIn struct {
		UserID     string
		Note, Kept *string
		Next       *recIn
	}
	type recOut struct {
		ID         string
		Note, Kept *string
		Next       *recOut
	}
	recTags := WithFieldTags(TagsFor[recOut, recIn](map[string]string{"ID": "UserID", "Note": ",nilonzero", "Kept": ",keepzero"}))
	inner := TagsFor[FtBaseOut, FtBaseIn](map[string]string{"Y": "X"})
	emb := ftEmbIn{FtBaseIn{X: "x", Z: "z"}}
	src := ftSrc()
	runRegCases(t, []regCase{
		{"rename, skip, nilonzero", func() (any, error) { return copyOnto(ftOut{}, src, ftTags()) }, ftWant, nil},
		{"skipped field keeps dst", func() (any, error) {
			return copyOnto(ftOut{Secret: "old"}, src, ftTags())
		}, ftOut{ID: "u", Title: "t", Secret: "old"}, nil},
		{"replaces the struct tag, whatever the key", func() (any, error) {
			return copyOnto(tagged{}, ftSrc(), WithTagName("x"), WithFieldTags(TagsFor[tagged, ftIn](map[string]string{"ID": "UserID"})))
		}, tagged{"u"}, nil},
		{"replaces the struct tag in effect", func() (any, error) {
			return copyOnto(tagged{}, ftSrc(), WithFieldTags(TagsFor[tagged, ftIn](map[string]string{"ID": "UserID"})))
		}, tagged{"u"}, nil},
		{"required", func() (any, error) {
			_, err := copyOnto(ftOut{}, src, WithFieldTags(TagsFor[ftOut, ftIn](map[string]string{"ID": ",required"})))
			return nil, err
		}, nil, ErrFieldRequireCopying},
		{"nested in slices, pointers and interfaces", func() (any, error) {
			return copyOnto(wrapOut{}, wrapIn{List: []*ftIn{&src}, One: &src, V: src}, ftTags())
		}, wrapOut{List: []ftOut{ftWant}, One: &ftWant, V: ftWant}, nil},
		{"at every level of a recursive type", func() (any, error) {
			in := recIn{UserID: "a", Next: &recIn{UserID: "b", Note: new(string), Kept: new(string)}}
			return copyOnto(recOut{}, in, recTags, WithNilOnZero(true))
		}, recOut{ID: "a", Next: &recOut{ID: "b", Kept: new(string)}}, nil},
		{"mask matches the renamed key", func() (any, error) {
			return copyOnto(ftOut{}, src, ftTags(), WithFields("UserID"))
		}, ftOut{ID: "u"}, nil},
		{"last option wins", func() (any, error) {
			return copyOnto(ftOut{}, src, ftTags(), WithFieldTags())
		}, ftOut{Title: "t", Secret: "s", Note: new(string)}, nil},
		{"struct to map ignores them", func() (any, error) {
			m, err := copyOnto(map[string]any(nil), ftOut{ID: "u"}, ftTags())
			return m.(map[string]any)["ID"], err
		}, "u", nil},
		{"embedded pair does nothing for promoted fields", func() (any, error) {
			return copyOnto(ftEmbOut{}, emb, WithFieldTags(inner))
		}, ftEmbOut{FtBaseOut{Z: "z"}}, nil},
		{"embedded pair applies once paired by key", func() (any, error) {
			opt := WithFieldTags(inner, TagsFor[ftEmbOut, ftEmbIn](map[string]string{"FtBaseOut": "FtBaseIn"}))
			ip, err := Inspect(&ftEmbOut{}, &emb, opt)
			if err != nil || len(ip.Skipped) != 0 {
				return ip, err
			}
			return copyOnto(ftEmbOut{}, emb, opt)
		}, ftEmbOut{FtBaseOut{Y: "x", Z: "z"}}, nil},
		{"Inspect shows the rename", func() (any, error) {
			ip, err := Inspect(&ftOut{}, &src, ftTags())
			if err != nil {
				return nil, err
			}
			keys := []string{}
			for _, f := range ip.Fields {
				keys = append(keys, f.SrcField+">"+f.DstField)
			}
			return slices.Contains(keys, "UserID>ID") && !slices.Contains(keys, "Secret>Secret"), nil
		}, true, nil},
	})
}

func TestWithFieldTags_Panics(t *testing.T) {
	pair := TagsFor[ftOut, ftIn](nil)
	for name, fn := range map[string]func(){
		"dst not a struct": func() { TagsFor[*ftOut, ftIn](nil) },
		"src not a struct": func() { TagsFor[ftOut, int](nil) },
		"same type":        func() { TagsFor[ftOut, ftOut](nil) },
		"unknown field":    func() { TagsFor[ftOut, ftIn](map[string]string{"UserID": "ID"}) },
		"promoted field":   func() { TagsFor[ftEmbOut, ftEmbIn](map[string]string{"Y": "X"}) },
		"unknown option":   func() { TagsFor[ftOut, ftIn](map[string]string{"Note": ",nilonezro"}) },
		"duplicate pair":   func() { WithFieldTags(pair, pair) },
		"unexported field": func() { TagsFor[struct{ ID, id string }, ftIn](map[string]string{"id": "ID"}) },
		"zero FieldTags":   func() { WithFieldTags(FieldTags{}) },
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Error("no panic")
				}
			}()
			fn()
		})
	}
}

func TestWithFieldTags_Cache(t *testing.T) {
	type hook struct{}
	type in1 struct{ N int }
	type in2 struct{ N int }
	type src struct {
		H hook
		V any
	}
	type dst struct {
		H hook
		V in2
	}
	var mid func()
	RegisterCopier(func(*hook, *hook) error {
		if mid != nil {
			mid()
		}
		return nil
	})
	opt := WithFieldTags(TagsFor[dst, src](nil))
	ctx := newContext()
	opt(ctx)
	size := func() (n int) {
		if tab := ctx.fieldTags.table.Load(); tab != nil && tab.gen == plans.Load().gen {
			n = tab.n
		}
		return n
	}
	run := func() (d dst) {
		mustCopy(t, &d, &src{V: in1{1}}, opt)
		return d
	}
	run()
	n, global := size(), plans.Load().n
	run()
	if n == 0 || size() != n || plans.Load().n != global {
		t.Errorf("option table %d then %d, global %d then %d", n, size(), global, plans.Load().n)
	}
	// A call that outlives its generation must not read the plans the option built in it.
	mid = func() { RegisterCopier(func(d *in2, _ *in1) error { d.N = 2; return nil }) }
	if got := run(); got.V.N != 2 || size() != 0 {
		t.Errorf("mid-call registration: %+v, table %d", got, size())
	}
	for name, reset := range map[string]func(){"ClearCache": ClearCache, "SetDefaultTagName": func() { SetDefaultTagName(DefaultTagName) }} {
		mid = nil
		run()
		reset()
		if size() != 0 {
			t.Errorf("%s: table still current", name)
		}
	}
}

func TestWithFieldTags_BypassesCopierAndIsConcurrent(t *testing.T) {
	type out struct{ ID string }
	RegisterCopier(func(d *out, _ *ftIn) error { d.ID = "copier"; return nil })
	opt := WithFieldTags(TagsFor[out, ftIn](map[string]string{"ID": "UserID"}))
	ClearCache()
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for i := range 50 {
				got, err := Map[out]([]ftIn{ftSrc()}, opt)
				plain, err2 := Map[out]([]ftIn{ftSrc()})
				if err != nil || err2 != nil || got[0].ID != "u" || plain[0].ID != "copier" {
					t.Error(got, plain, err, err2)
					return
				}
				if i%10 == 0 {
					ClearCache()
				}
			}
		})
	}
	wg.Wait()
}

// FtZB is paired with FtZA as one embedded field; FtZBReal and FtZBKept are its twins with real struct tags.
type (
	FtZA     struct{ UID, Sec, Name string }
	FtZB     struct{ ID, Extra, Name string }
	FtZBReal struct {
		ID    string `fastcopier:"UID"`
		Extra string `fastcopier:"-"`
		Name  string
	}
	FtZBKept struct {
		ID    string `fastcopier:"UID"`
		Extra string `fastcopier:",keepzero"`
		Name  string
	}
	ftZSrc struct {
		FtZA
		ID, Extra string
	}
	ftZPtrSrc struct {
		*FtZA
		ID, Extra string
	}
	ftZDst struct {
		FtZB `fastcopier:"FtZA"`
	}
	ftZPtrDst struct {
		*FtZB `fastcopier:"FtZA"`
	}
	ftZPlain struct{ FtZB }
)

func ftCopy[D, S any](t *testing.T, src S, opts ...Option) (dst D) {
	t.Helper()
	mustCopy(t, &dst, &src, opts...)
	return dst
}

func TestWithFieldTags_EmbeddedPairMatchesStructTags(t *testing.T) {
	za := FtZA{UID: "inner", Sec: "sec", Name: "n"}
	src, ptr := ftZSrc{za, "outer", "extra"}, ftZPtrSrc{&za, "outer", "extra"}
	pair := WithFieldTags(TagsFor[FtZB, FtZA](map[string]string{"ID": "UID", "Extra": "-"}))
	outer := WithFieldTags(TagsFor[FtZB, FtZA](map[string]string{"ID": "UID", "Extra": "-"}),
		TagsFor[ftZPlain, ftZSrc](map[string]string{"FtZB": "FtZA"}))
	kept := WithFieldTags(TagsFor[FtZB, FtZA](map[string]string{"ID": "UID", "Extra": ",keepzero"}))
	want := FtZB(ftCopy[struct {
		FtZBReal `fastcopier:"FtZA"`
	}](t, src).FtZBReal)
	wantKept := FtZB(ftCopy[struct {
		FtZBKept `fastcopier:"FtZA"`
	}](t, src).FtZBKept)
	for name, c := range map[string]struct{ got, want FtZB }{
		"value":        {ftCopy[ftZDst](t, src, pair).FtZB, want},
		"pointer":      {*ftCopy[ftZPtrDst](t, ptr, pair).FtZB, want},
		"outer listed": {ftCopy[ftZPlain](t, src, outer).FtZB, want},
		"key kept":     {ftCopy[ftZDst](t, src, kept).FtZB, wantKept},
	} {
		if c.got != c.want {
			t.Errorf("%s: %+v, struct tags give %+v", name, c.got, c.want)
		}
	}
}

func TestWithFieldTags_EmbeddedPairInspectSkipped(t *testing.T) {
	type FtYA struct{ Name, Secret string }
	type FtYB struct{ Name, Secret string }
	type src struct{ FtYA }
	type dst struct {
		FtYB `fastcopier:"FtYA"`
	}
	ip, err := Inspect(&dst{}, &src{}, WithFieldTags(TagsFor[FtYB, FtYA](map[string]string{"Secret": "-"})))
	if err != nil || !slices.Equal(ip.Skipped, []string{"FtYA.Secret"}) {
		t.Errorf("Skipped = %v, %v", ip, err)
	}
}
