//go:build !fastcopier_no_gen

package gentest_test

import (
	"errors"
	"reflect"
	"testing"

	fastcopier "github.com/expego/fastcopier"

	"github.com/expego/fastcopier/internal/gentest"
)

type twinCycNode struct {
	Val  int
	Next *twinCycNode
}

type twinCycHolder struct {
	Nodes map[string]*twinCycNode
}

func genChain(n *gentest.CycNode) []int {
	var out []int
	for i := 0; n != nil && i < 8; i++ {
		out, n = append(out, n.Val), n.Next
	}
	return out
}

func twinChain(n *twinCycNode) []int {
	var out []int
	for i := 0; n != nil && i < 8; i++ {
		out, n = append(out, n.Val), n.Next
	}
	return out
}

func cycPair() (*gentest.CycNode, *twinCycNode) {
	g1, g2 := &gentest.CycNode{Val: 1}, &gentest.CycNode{Val: 2}
	g1.Next, g2.Next = g2, g1
	t1, t2 := &twinCycNode{Val: 1}, &twinCycNode{Val: 2}
	t1.Next, t2.Next = t2, t1
	return g1, t1
}

func TestGeneratedCopierHonoursCircularSkip(t *testing.T) {
	g, tw := cycPair()
	skip := fastcopier.WithCircularReferencePolicy(fastcopier.CircularRefSkip)

	var gd gentest.CycNode
	var td twinCycNode
	if err := fastcopier.Copy(&gd, g, skip); err != nil {
		t.Fatalf("generated: %v", err)
	}
	if err := fastcopier.Copy(&td, tw, skip); err != nil {
		t.Fatalf("engine: %v", err)
	}
	if got, want := genChain(&gd), twinChain(&td); !reflect.DeepEqual(got, want) {
		t.Errorf("generated chain %v, engine chain %v", got, want)
	}
}

func TestGeneratedCopierReportsCycleByDefault(t *testing.T) {
	g, tw := cycPair()
	var gd gentest.CycNode
	var td twinCycNode
	if err := fastcopier.Copy(&gd, g); !errors.Is(err, fastcopier.ErrCircularReference) {
		t.Errorf("generated via Copy: err = %v, want ErrCircularReference", err)
	}
	if err := fastcopier.Copy(&td, tw); !errors.Is(err, fastcopier.ErrCircularReference) {
		t.Fatalf("engine: err = %v, want ErrCircularReference", err)
	}
	if err := gentest.CopyCycNodeToCycNode(&gd, g); !errors.Is(err, fastcopier.ErrCircularReference) {
		t.Errorf("direct call: err = %v, want ErrCircularReference", err)
	}
}

func TestGeneratedFallbackKeepsCallerOptions(t *testing.T) {
	g, tw := cycPair()
	skip := fastcopier.WithCircularReferencePolicy(fastcopier.CircularRefSkip)

	var gd gentest.CycHolder
	var td twinCycHolder
	if err := fastcopier.Copy(&gd, &gentest.CycHolder{Nodes: map[string]*gentest.CycNode{"a": g}}, skip); err != nil {
		t.Fatalf("generated: %v", err)
	}
	if err := fastcopier.Copy(&td, &twinCycHolder{Nodes: map[string]*twinCycNode{"a": tw}}, skip); err != nil {
		t.Fatalf("engine: %v", err)
	}
	if got, want := genChain(gd.Nodes["a"]), twinChain(td.Nodes["a"]); !reflect.DeepEqual(got, want) {
		t.Errorf("generated chain %v, engine chain %v", got, want)
	}
}

func TestGeneratedCopierAcyclic(t *testing.T) {
	src := &gentest.CycNode{Val: 1, Next: &gentest.CycNode{Val: 2}}
	var dst gentest.CycNode
	if err := fastcopier.Copy(&dst, src); err != nil {
		t.Fatal(err)
	}
	if got := genChain(&dst); !reflect.DeepEqual(got, []int{1, 2}) {
		t.Errorf("chain = %v", got)
	}
	if dst.Next == src.Next {
		t.Error("pointee shared with src")
	}
	var again gentest.CycNode
	if err := gentest.CopyCycNodeToCycNode(&again, src); err != nil || !reflect.DeepEqual(genChain(&again), []int{1, 2}) {
		t.Errorf("direct call: %v, %v", genChain(&again), err)
	}
}
