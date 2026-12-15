package fastcopier

import (
	"reflect"
	"testing"
)

type SimpleStruct struct {
	Name   string
	Age    int
	Email  string
	Score  float64
	Active bool
}

type NestedStruct struct {
	ID      int
	Profile SimpleStruct
	Tags    []string
}

type ComplexStruct struct {
	ID       int
	Name     string
	Nested   NestedStruct
	Items    []SimpleStruct
	Metadata map[string]string
}

func TestCopyComplexStruct(t *testing.T) {
	src := ComplexStruct{
		ID:   100,
		Name: "Complex Test",
		Nested: NestedStruct{
			ID: 1,
			Profile: SimpleStruct{
				Name:   "Nested Profile",
				Age:    35,
				Email:  "nested@example.com",
				Score:  88.0,
				Active: true,
			},
			Tags: []string{"tag1", "tag2"},
		},
		Items: []SimpleStruct{
			{Name: "Item1", Age: 10},
			{Name: "Item2", Age: 20},
		},
		Metadata: map[string]string{
			"key1": "value1",
			"key2": "value2",
		},
	}

	var dst ComplexStruct
	err := Copy(&dst, &src)
	if err != nil {
		t.Fatalf("Copy failed: %v", err)
	}

	if !reflect.DeepEqual(dst, src) {
		t.Errorf("got %+v, want %+v", dst, src)
	}
}

func TestCopyNilPointer(t *testing.T) {
	var src *SimpleStruct
	var dst SimpleStruct

	err := Copy(&dst, src)
	if err == nil {
		t.Error("Expected error for nil src, got nil")
	}
}

func TestCopyNonPointer(t *testing.T) {
	src := SimpleStruct{Name: "Test"}
	dst := SimpleStruct{}

	err := Copy(dst, src)
	if err == nil {
		t.Error("Expected error for non-pointer arguments, got nil")
	}
}

func TestCopyTypeConversion(t *testing.T) {
	type Source struct {
		Age   int32
		Score float32
	}

	type Destination struct {
		Age   int64
		Score float64
	}

	src := Source{Age: 30, Score: 95.5}
	var dst Destination

	err := Copy(&dst, &src)
	if err != nil {
		t.Fatalf("Copy failed: %v", err)
	}

	if dst.Age != int64(src.Age) {
		t.Errorf("Age conversion failed: got %d, want %d", dst.Age, int64(src.Age))
	}
	if dst.Score != float64(src.Score) {
		t.Errorf("Score conversion failed: got %f, want %f", dst.Score, float64(src.Score))
	}
}

func TestCopyPartialFields(t *testing.T) {
	type Source struct {
		Name  string
		Age   int
		Email string
	}

	type Destination struct {
		Name string
		Age  int
	}

	src := Source{Name: "John", Age: 30, Email: "john@example.com"}
	var dst Destination

	err := Copy(&dst, &src)
	if err != nil {
		t.Fatalf("Copy failed: %v", err)
	}

	if dst.Name != src.Name {
		t.Errorf("Name mismatch")
	}
	if dst.Age != src.Age {
		t.Errorf("Age mismatch")
	}
}
