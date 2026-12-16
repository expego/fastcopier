package fastcopier

import (
	"errors"
	"reflect"
	"testing"
)

type SelfNode struct {
	V    []int
	Next *SelfNode
	Kids []SelfNode
	Refs []*SelfNode
	M    map[string]*SelfNode
	Any  any
}

type selfEmbed struct {
	Tags []string
	*SelfNode
}

// selfRing returns the first node of a ring of n nodes linked through Next.
func selfRing(n int) *SelfNode {
	first := &SelfNode{V: []int{1}}
	last := first
	for i := 1; i < n; i++ {
		last.Next = &SelfNode{V: []int{i + 1}}
		last = last.Next
	}
	last.Next = first
	return first
}

// deepNext puts end below more pointers than a Context tracks without its map.
func deepNext(end *SelfNode) *SelfNode {
	for range maxPathDepth + 4 {
		end = &SelfNode{Next: end}
	}
	return end
}

// Run one case with -run when debugging: a stack overflow is fatal for the whole test binary.
func TestCopy_CyclicOverlap(t *testing.T) {
	link := func(set func(a, b *SelfNode)) func() (any, any) {
		return func() (any, any) {
			a, b := &SelfNode{V: []int{1}}, &SelfNode{V: []int{2}}
			set(a, b)
			return a, a
		}
	}
	circ := ErrCircularReference
	tests := []struct {
		name       string
		build      func() (dst, src any)
		plain, mrg error
	}{
		{"self loop", func() (any, any) { r := selfRing(1); return r, r }, circ, circ},
		{"ring of 3", func() (any, any) { r := selfRing(3); return r, r }, circ, circ},
		{"ring below the tracked depth", func() (any, any) { r := deepNext(selfRing(2)); return r, r }, circ, circ},
		{"shared below the tracked depth", func() (any, any) {
			s := &SelfNode{V: []int{1}}
			r := deepNext(&SelfNode{Refs: []*SelfNode{s, s}})
			return r, r
		}, nil, nil},
		{"no slice fields", func() (any, any) { n := buildShNodeLoop(); return n, n }, nil, circ},
		{"through a slice", link(func(a, b *SelfNode) { a.Next, b.Refs = b, []*SelfNode{a} }), circ, nil},
		{"through slice values", link(func(a, b *SelfNode) { a.Next, b.Kids = b, []SelfNode{{Next: a}} }), circ, nil},
		{"through a map", link(func(a, b *SelfNode) { a.Next, b.M = b, map[string]*SelfNode{"a": a} }), circ, nil},
		{"through an interface", link(func(a, b *SelfNode) { a.Next, b.Any = b, a }), circ, nil},
		{"only below a nested field", link(func(a, b *SelfNode) { a.Next, b.Next = b, b }), circ, circ},
		{"embedded pointer", func() (any, any) { e := &selfEmbed{[]string{"t"}, selfRing(2)}; return e, e }, circ, circ},
		{"root map field only", link(func(a, _ *SelfNode) { a.M = map[string]*SelfNode{"a": a} }), nil, nil},
		{"ring onto its next", func() (any, any) { r := selfRing(2); return r, r.Next }, circ, circ},
		{"ring next onto it", func() (any, any) { r := selfRing(3); return r.Next, r }, circ, circ},
		{"parent onto child", func() (any, any) {
			a := &SelfNode{V: []int{1}, Next: &SelfNode{V: []int{2}}}
			return a.Next, a
		}, nil, nil},
		{"parent onto slice element", func() (any, any) {
			a := &SelfNode{Kids: []SelfNode{{V: []int{2}}}}
			return &a.Kids[0], a
		}, nil, nil},
	}
	for _, tt := range tests {
		for _, m := range []struct {
			name string
			want error
			opts []Option
		}{
			{"default", tt.plain, nil},
			{"skip", nil, []Option{WithCircularReferencePolicy(CircularRefSkip)}},
			{"sharing", nil, []Option{WithPreserveSharing(true)}},
			{"merge", tt.mrg, []Option{WithSkipZeroFields(true)}},
		} {
			t.Run(tt.name+"/"+m.name, func(t *testing.T) {
				dst, src := tt.build()
				if err := Copy(dst, src, m.opts...); !errors.Is(err, m.want) {
					t.Fatalf("err = %v, want %v", err, m.want)
				}
				if dst != src {
					return
				}
				want, fresh := tt.build()
				if m.name == "skip" && tt.plain != nil { // cut like a copy into a fresh dst
					want = reflect.New(reflect.TypeOf(want).Elem()).Interface()
					if err := Copy(want, fresh, m.opts...); err != nil {
						t.Fatal(err)
					}
				}
				if !reflect.DeepEqual(dst, want) {
					t.Errorf("got %+v, want %+v", dst, want)
				}
			})
		}
	}
}

type selfTree struct {
	V   []int
	In  struct{ Kids []selfTree }
	Arr [2][]selfTree
}

// selfForest is a root of another type that owns SelfNode elements.
type selfForest struct {
	Kids []SelfNode
	V    []int
}

// selfKids builds depth levels of three elements each, with a different V everywhere.
func selfKids(depth int, n *int) []SelfNode {
	if depth == 0 {
		return nil
	}
	kids := make([]SelfNode, 3)
	for i := range kids {
		*n++
		kids[i] = SelfNode{V: []int{*n}, Kids: selfKids(depth-1, n)}
	}
	return kids
}

func selfTrees(depth int, n *int) selfTree {
	*n++
	t := selfTree{V: []int{*n}}
	for range min(depth, 1) * 3 {
		t.In.Kids = append(t.In.Kids, selfTrees(depth-1, n))
		t.Arr[1] = append(t.Arr[1], selfTrees(depth-1, n))
	}
	return t
}

func TestCopy_RootFromItsOwnSliceElement(t *testing.T) {
	type grove struct {
		Kids []selfForest
		V    []int
	}
	type list struct {
		Kids *[]list
		V    []int
	}
	n := 0
	for name, build := range map[string]func() (dst, src any){
		"one level":         func() (any, any) { q := &SelfNode{Kids: selfKids(4, &n)}; return q, &q.Kids[0] },
		"later element":     func() (any, any) { q := &SelfNode{Kids: selfKids(4, &n)}; return q, &q.Kids[1] },
		"two levels":        func() (any, any) { q := &SelfNode{Kids: selfKids(4, &n)}; return q, &q.Kids[0].Kids[0] },
		"two levels, later": func() (any, any) { q := &SelfNode{Kids: selfKids(4, &n)}; return q, &q.Kids[1].Kids[1] },
		"three levels":      func() (any, any) { q := &SelfNode{Kids: selfKids(6, &n)}; return q, &q.Kids[0].Kids[0].Kids[0] },
		"pointer variable":  func() (any, any) { q := &SelfNode{Kids: selfKids(4, &n)}; p := &q.Kids[0]; return q, &p },
		"slice roots":       func() (any, any) { q := selfKids(4, &n); return &q, &q[0].Kids },
		"nested struct":     func() (any, any) { q := selfTrees(3, &n); return &q, &q.In.Kids[0] },
		"array":             func() (any, any) { q := selfTrees(4, &n); return &q, &q.Arr[1][1].Arr[1][1] },
		"cross-type":        func() (any, any) { q := &selfForest{Kids: selfKids(4, &n)}; return q, &q.Kids[0] },
		"cross-type, deep":  func() (any, any) { q := &selfForest{Kids: selfKids(4, &n)}; return q, &q.Kids[1].Kids[1] },
		"by value":          func() (any, any) { q := &SelfNode{Kids: selfKids(4, &n)}; return q, q.Kids[0] },
		"by value, deep":    func() (any, any) { q := &SelfNode{Kids: selfKids(6, &n)}; return q, q.Kids[1].Kids[1] },
		"shallow copy":      func() (any, any) { q := &SelfNode{Kids: selfKids(4, &n)}; k := q.Kids[0]; return q, &k },
		"slice by value":    func() (any, any) { q := selfKids(4, &n); return &q, q[0].Kids },
		"three types": func() (any, any) {
			q := &grove{Kids: []selfForest{{selfKids(3, &n), []int{0}}, {}, {}}}
			return q, q.Kids[0]
		},
		"pointer to slice": func() (any, any) {
			q := &struct {
				Kids []list
				V    []int
			}{Kids: []list{{&[]list{{V: []int{2}}}, []int{1}}}}
			return q, &q.Kids[0]
		},
	} {
		t.Run(name, func(t *testing.T) {
			dst, src := build()
			want := reflect.New(reflect.TypeOf(dst).Elem()).Interface()
			mustCopy(t, want, src)
			mustCopy(t, dst, src)
			if !reflect.DeepEqual(dst, want) {
				t.Errorf("got  %+v\nwant %+v", dst, want)
			}
		})
	}
}

func TestCopy_NewArrayKeepsWhatReuseKept(t *testing.T) {
	type note struct {
		Note int `fastcopier:"-"`
		V    []int
		Kids []note
	}
	for kids, opts := range [][]Option{nil, {WithSkipZeroFields(true)}} { // only Merge keeps Kids
		q := note{Kids: []note{{Note: 1, V: []int{1}, Kids: []note{{V: []int{2}}}}}}
		err := Copy(&q, q.Kids[0], opts...)
		if k := q.Kids[0]; err != nil || q.V[0] != 1 || k.V[0] != 2 || k.Note != 1 || len(k.Kids) != kids {
			t.Errorf("err = %v, got %+v, want Note 1 and %d Kids kept", err, q, kids)
		}
	}
}

func TestCopy_SliceChangedWhileItIsCopied(t *testing.T) {
	type node struct {
		V    int
		Kids []*node
	}
	type array struct{ Kids [2]*node }
	type tree struct {
		V    int
		Kids []tree
	}
	type treeDTO struct {
		V    int
		Kids []treeDTO
	}
	two := func() []*node { return []*node{{V: 1, Kids: []*node{{V: 9}}}, {V: 2}} }
	for name, tt := range map[string]struct {
		want int
		run  func() (got int, err error)
	}{
		"src, the old dst element stays": {3, func() (int, error) {
			b := &node{Kids: two()}
			a := &node{Kids: []*node{b, {V: 3}}}
			err := Merge(a, b)
			return a.Kids[1].V, err
		}},
		"src, into an array": {3, func() (int, error) {
			b := &node{Kids: two()}
			a := &array{Kids: [2]*node{b, {V: 3}}}
			err := Merge(a, b)
			return a.Kids[1].V, err
		}},
		"dst behind its own pointer": {1, func() (int, error) {
			a := &node{}
			a.Kids = []*node{a, {V: 3}}
			err := Merge(a, &node{Kids: two()})
			return len(a.Kids), err
		}},
		"dst inside its own array": {0, func() (int, error) {
			kids := make([]treeDTO, 2)
			kids[0].Kids = kids
			err := Copy(&kids[0], &tree{Kids: []tree{{V: 1, Kids: []tree{{V: 9}}}, {V: 2}}})
			return len(kids[0].Kids), err
		}},
		"dst slices of an array that they lead back to": {2, func() (int, error) {
			var dst struct{ E struct{ Kids [2]tree } }
			kids := dst.E.Kids[:]
			kids[0].Kids, kids[1].Kids = kids[:1], kids
			err := Merge(&dst, &struct{ E map[string][]tree }{map[string][]tree{"Kids": {{V: 1}, {V: 2}}}})
			return kids[1].V, err
		}},
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := tt.run(); err != nil || got != tt.want {
				t.Errorf("got %d, %v; want %d", got, err, tt.want)
			}
		})
	}
}
