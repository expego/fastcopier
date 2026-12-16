package fastcopier

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// Circular Reference Tests

type Node struct {
	Value int
	Next  *Node
}

func TestCopyCircularReference(t *testing.T) {
	for n := 1; n <= 3; n++ {
		first := &Node{Value: 1}
		last := first
		for i := 2; i <= n; i++ {
			last.Next = &Node{Value: i}
			last = last.Next
		}
		last.Next = first

		var dst Node
		err := Copy(&dst, first)
		if !errors.Is(err, ErrCircularReference) || !strings.Contains(err.Error(), "circular reference") {
			t.Errorf("ring of %d: got %v, want a circular reference error", n, err)
		}
	}
}

// Embedded Struct Tests

func TestCopyEmbeddedStruct(t *testing.T) {
	type Base struct {
		ID   int
		Name string
	}

	type Source struct {
		Base
		Email string
	}

	type Destination struct {
		ID    int
		Name  string
		Email string
	}

	src := Source{
		ID: 1, Name: "John",
		Email: "john@example.com",
	}

	var dst Destination
	err := Copy(&dst, &src)
	if err != nil {
		t.Fatalf("Copy failed: %v", err)
	}

	if dst.ID != src.ID {
		t.Errorf("ID mismatch: got %d, want %d", dst.ID, src.ID)
	}
	if dst.Name != src.Name {
		t.Errorf("Name mismatch: got %s, want %s", dst.Name, src.Name)
	}
	if dst.Email != src.Email {
		t.Errorf("Email mismatch")
	}
}

func TestCopyEmbeddedStructBothSides(t *testing.T) {
	type Base struct {
		ID   int
		Name string
	}

	type Source struct {
		Base
		Email string
	}

	type Destination struct {
		Base
		Email string
	}

	src := Source{
		ID: 1, Name: "John",
		Email: "john@example.com",
	}

	var dst Destination
	err := Copy(&dst, &src)
	if err != nil {
		t.Fatalf("Copy failed: %v", err)
	}

	if dst.ID != src.ID {
		t.Errorf("ID mismatch")
	}
	if dst.Name != src.Name {
		t.Errorf("Name mismatch")
	}
	if dst.Email != src.Email {
		t.Errorf("Email mismatch")
	}
}

func TestCopy_EmbeddedPromotion(t *testing.T) {
	type Base struct{ ID, N int }
	type Other struct{ ID, Extra int }
	type Mid struct {
		Base
		ID int
	}
	type Mid2 struct{ Base }
	type Renamed struct {
		Num int `fastcopier:"ID"`
	}
	type skipped struct {
		Base
		ID int `fastcopier:"-"`
	}
	type partBase struct {
		Other `fastcopier:"Base"`
		N     int
	}
	type X struct{ X int }
	type flat struct{ ID, N, Extra int }
	type whole struct {
		N    int
		Base Base
	}
	base, mid := Base{1, 2}, Mid{Base{1, 2}, 3}
	for _, tc := range []struct {
		name           string
		src, dst, want any
	}{
		{"direct beats promoted", &mid, &flat{}, &flat{ID: 3, N: 2}},
		{"shallowest wins", &struct{ Mid }{mid}, &flat{}, &flat{ID: 3, N: 2}},
		{"shallowest wins in dst", &flat{ID: 7}, &struct{ Mid }{}, &struct{ Mid }{Mid{ID: 7}}},
		{"shallowest wins from a map", map[string]int{"ID": 7}, &struct{ Mid }{}, &struct{ Mid }{Mid{ID: 7}}},
		{"shallowest wins to a map", &struct{ Mid }{mid}, &map[string]int{}, &map[string]int{"ID": 3, "N": 2}},
		{"embedded name is no map key", &struct{ X }{X{5}}, &map[string]int{}, &map[string]int{"X": 5}},
		{"same depth is ambiguous", &struct {
			Base
			Other
		}{base, Other{3, 4}}, &flat{}, &flat{N: 2, Extra: 4}},
		{"one type twice at one depth", &struct {
			Mid
			Mid2
		}{mid, Mid2{base}}, &flat{}, &flat{ID: 3}},
		{"tag beats name at one depth", &struct {
			Base
			Renamed
		}{base, Renamed{3}}, &flat{}, &flat{ID: 3, N: 2}},
		{"skipped field hides nothing", &skipped{base, 3}, &flat{}, &flat{ID: 1, N: 2}},
		{"whole embedded struct and its field", &struct{ Mid }{mid}, &whole{}, &whole{2, base}},
		{"field the whole embedded struct lacks", &partBase{Other{1, 4}, 5}, &struct{ Base }{}, &struct{ Base }{Base{1, 5}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mustCopy(t, tc.dst, tc.src)
			if !reflect.DeepEqual(tc.dst, tc.want) {
				t.Errorf("got %+v, want %+v", tc.dst, tc.want)
			}
		})
	}

	type Req struct {
		ID int `fastcopier:",required"`
	}
	var dst struct {
		Base
		Req
	}
	for _, src := range []any{flat{ID: 1}, map[string]int{"ID": 1}} {
		if err := Copy(&dst, src); !errors.Is(err, ErrFieldRequireCopying) {
			t.Errorf("%T to an ambiguous required field: %v", src, err)
		}
	}
	if p, err := Inspect(&whole{}, partBase{}); err != nil || fmt.Sprint(p.Skipped) != "[Extra]" {
		t.Errorf("Inspect: %+v, %v; ID is copied inside Base, Extra is not", p, err)
	}
}

// Interface Tests

func TestCopyInterfaceField(t *testing.T) {
	type Source struct {
		Value any
	}

	type Destination struct {
		Value any
	}

	src := Source{Value: "test string"}
	var dst Destination

	err := Copy(&dst, &src)
	if err != nil {
		t.Fatalf("Copy failed: %v", err)
	}

	if dst.Value != src.Value {
		t.Errorf("Value mismatch: got %v, want %v", dst.Value, src.Value)
	}
}

func TestCopyNilInterface(t *testing.T) {
	type Source struct {
		Value any
	}

	type Destination struct {
		Value any
	}

	src := Source{Value: nil}
	var dst Destination

	err := Copy(&dst, &src)
	if err != nil {
		t.Fatalf("Copy failed: %v", err)
	}

	if dst.Value != nil {
		t.Errorf("Value should be nil, got %v", dst.Value)
	}
}

func TestCopyInterfaceWithStruct(t *testing.T) {
	type Inner struct {
		Name string
	}

	type Source struct {
		Value any
	}

	type Destination struct {
		Value any
	}

	src := Source{Value: Inner{Name: "test"}}
	var dst Destination

	err := Copy(&dst, &src)
	if err != nil {
		t.Fatalf("Copy failed: %v", err)
	}

	inner, ok := dst.Value.(Inner)
	if !ok {
		t.Errorf("Value should be Inner type")
	}
	if inner.Name != "test" {
		t.Errorf("Inner.Name mismatch")
	}
}

// Channel Tests

func TestCopyChannelField(t *testing.T) {
	type Source struct {
		Ch chan int
	}

	type Destination struct {
		Ch chan int
	}

	ch := make(chan int, 1)
	ch <- 42

	src := Source{Ch: ch}
	var dst Destination

	err := Copy(&dst, &src)
	if err != nil {
		t.Fatalf("Copy failed: %v", err)
	}

	// Channels should be copied by reference
	if dst.Ch != src.Ch {
		t.Error("Channel should be copied by reference")
	}

	// Verify it's the same channel
	val := <-dst.Ch
	if val != 42 {
		t.Errorf("Channel value mismatch: got %d, want 42", val)
	}
}

func TestCopyNilChannel(t *testing.T) {
	type Source struct {
		Ch chan int
	}

	type Destination struct {
		Ch chan int
	}

	src := Source{Ch: nil}
	var dst Destination

	err := Copy(&dst, &src)
	if err != nil {
		t.Fatalf("Copy failed: %v", err)
	}

	if dst.Ch != nil {
		t.Error("Channel should be nil")
	}
}

// Function Tests

func TestCopyFunctionField(t *testing.T) {
	type Source struct {
		Fn func(int) int
	}

	type Destination struct {
		Fn func(int) int
	}

	fn := func(x int) int { return x * 2 }
	src := Source{Fn: fn}
	var dst Destination

	err := Copy(&dst, &src)
	if err != nil {
		t.Fatalf("Copy failed: %v", err)
	}

	// Functions should be copied by reference
	if dst.Fn == nil {
		t.Error("Function should not be nil")
	}

	result := dst.Fn(5)
	if result != 10 {
		t.Errorf("Function result mismatch: got %d, want 10", result)
	}
}

func TestCopyNilFunction(t *testing.T) {
	type Source struct {
		Fn func()
	}

	type Destination struct {
		Fn func()
	}

	src := Source{Fn: nil}
	var dst Destination

	err := Copy(&dst, &src)
	if err != nil {
		t.Fatalf("Copy failed: %v", err)
	}

	if dst.Fn != nil {
		t.Error("Function should be nil")
	}
}

// Complex Pointer Tests

func TestCopyPointerToPointer(t *testing.T) {
	type Source struct {
		Value **int
	}

	type Destination struct {
		Value **int
	}

	val := 42
	ptr := &val
	src := Source{Value: &ptr}
	var dst Destination

	err := Copy(&dst, &src)
	if err != nil {
		t.Fatalf("Copy failed: %v", err)
	}

	if dst.Value == nil {
		t.Error("Value should not be nil")
	}
	if *dst.Value == nil {
		t.Error("*Value should not be nil")
	}
	if **dst.Value != 42 {
		t.Errorf("**Value mismatch: got %d, want 42", **dst.Value)
	}
}

func TestCopyPointerToSlice(t *testing.T) {
	type Source struct {
		Items *[]int
	}

	type Destination struct {
		Items *[]int
	}

	items := []int{1, 2, 3}
	src := Source{Items: &items}
	var dst Destination

	err := Copy(&dst, &src)
	if err != nil {
		t.Fatalf("Copy failed: %v", err)
	}

	if dst.Items == nil {
		t.Error("Items should not be nil")
	}
	if len(*dst.Items) != 3 {
		t.Errorf("Items length mismatch: got %d, want 3", len(*dst.Items))
	}
}

func TestCopyPointerToMap(t *testing.T) {
	type Source struct {
		Data *map[string]int
	}

	type Destination struct {
		Data *map[string]int
	}

	data := map[string]int{"a": 1, "b": 2}
	src := Source{Data: &data}
	var dst Destination

	err := Copy(&dst, &src)
	if err != nil {
		t.Fatalf("Copy failed: %v", err)
	}

	if dst.Data == nil {
		t.Error("Data should not be nil")
	}
	if len(*dst.Data) != 2 {
		t.Errorf("Data length mismatch: got %d, want 2", len(*dst.Data))
	}
}

func TestCopyNilPointerToPointer(t *testing.T) {
	type Source struct {
		Value **int
	}

	type Destination struct {
		Value **int
	}

	src := Source{Value: nil}
	var dst Destination

	err := Copy(&dst, &src)
	if err != nil {
		t.Fatalf("Copy failed: %v", err)
	}

	if dst.Value != nil {
		t.Error("Value should be nil")
	}
}

// Mixed Complex Tests

func TestCopySliceOfPointers(t *testing.T) {
	type Source struct {
		Items []*int
	}

	type Destination struct {
		Items []*int
	}

	val1, val2 := 1, 2
	src := Source{Items: []*int{&val1, &val2}}
	var dst Destination

	err := Copy(&dst, &src)
	if err != nil {
		t.Fatalf("Copy failed: %v", err)
	}

	if len(dst.Items) != 2 {
		t.Errorf("Items length mismatch")
	}
	if *dst.Items[0] != 1 || *dst.Items[1] != 2 {
		t.Error("Items values mismatch")
	}
}

func TestCopyMapWithPointerValues(t *testing.T) {
	type Source struct {
		Data map[string]*int
	}

	type Destination struct {
		Data map[string]*int
	}

	val1, val2 := 10, 20
	src := Source{Data: map[string]*int{"a": &val1, "b": &val2}}
	var dst Destination

	err := Copy(&dst, &src)
	if err != nil {
		t.Fatalf("Copy failed: %v", err)
	}

	if len(dst.Data) != 2 {
		t.Errorf("Data length mismatch")
	}
	if *dst.Data["a"] != 10 || *dst.Data["b"] != 20 {
		t.Error("Data values mismatch")
	}
}
