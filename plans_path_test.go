package fastcopier

import (
	"errors"
	"testing"
)

type pathNode struct {
	Next *pathNode
	Kids []*pathNode
}

func pathChain(n int, closeLoop bool) *pathNode {
	head := &pathNode{}
	cur := head
	for range n - 1 {
		cur.Next = &pathNode{}
		cur = cur.Next
	}
	if closeLoop {
		cur.Next = head
	}
	return head
}

func TestPathStack_CycleBeyondSpillDepth(t *testing.T) {
	for _, n := range []int{3, maxPathDepth, maxPathDepth + 1, 3 * maxPathDepth} {
		var dst *pathNode
		err := Copy(&dst, pathChain(n, true))
		if !errors.Is(err, ErrCircularReference) {
			t.Fatalf("n=%d: want ErrCircularReference, got %v", n, err)
		}
		var skipped *pathNode
		if err := Copy(&skipped, pathChain(n, true), WithCircularReferencePolicy(CircularRefSkip)); err != nil {
			t.Fatalf("n=%d skip: %v", n, err)
		}
	}
}

func TestPathStack_AcyclicDeepAndReuse(t *testing.T) {
	src := pathChain(5*maxPathDepth, false)
	for range 3 {
		var dst *pathNode
		if err := Copy(&dst, src); err != nil {
			t.Fatal(err)
		}
		depth := 0
		for p := dst; p != nil; p = p.Next {
			depth++
		}
		if depth != 5*maxPathDepth {
			t.Fatalf("depth = %d", depth)
		}
	}
}
