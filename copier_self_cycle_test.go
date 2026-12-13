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
