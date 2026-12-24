//go:build !fastcopier_no_gen

// Benchmarks for fastcopier-gen output: Manual_* is the ceiling, GeneratedDirect_* calls CopyXToX,
// Generated_Via_Copy_* goes through fastcopier.Copy. Run with -tags fastcopier_no_gen for pure reflection.

package benchmarks

import (
	"testing"

	fastcopier "github.com/expego/fastcopier"
)

// ── Simple Struct ─────────────────────────────────────────────────────────────

// BenchmarkGenerated_Via_Copy_Simple measures Copy dispatching to the registered generated copier.
func BenchmarkGenerated_Via_Copy_Simple(b *testing.B) {
	src := BenchSimple{Name: "John Doe", Age: 30, Email: "john@example.com", Score: 95.5, Active: true}
	var dst BenchSimple
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := fastcopier.Copy(&dst, &src); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkGeneratedDirect_Simple calls the generated function directly — zero
// dispatch overhead, closest to the manual baseline.
func BenchmarkGeneratedDirect_Simple(b *testing.B) {
	src := BenchSimple{Name: "John Doe", Age: 30, Email: "john@example.com", Score: 95.5, Active: true}
	var dst BenchSimple
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := CopyBenchSimpleToBenchSimple(&dst, &src); err != nil {
			b.Fatal(err)
		}
	}
}

// ── Nested Struct ─────────────────────────────────────────────────────────────

// BenchmarkGenerated_Via_Copy_Nested shows fastcopier.Copy() dispatch to the
// generated CopyBenchNestedToBenchNested.
func BenchmarkGenerated_Via_Copy_Nested(b *testing.B) {
	src := BenchNested{
		ID:      1,
		Profile: BenchSimple{Name: "Jane Doe", Age: 25, Email: "jane@example.com", Score: 88.0, Active: true},
		Tags:    []string{"golang", "performance", "testing"},
		Scores:  []int{1, 2, 3, 4, 5},
	}
	var dst BenchNested
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := fastcopier.Copy(&dst, &src); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkGeneratedDirect_Nested calls CopyBenchNestedToBenchNested directly.
func BenchmarkGeneratedDirect_Nested(b *testing.B) {
	src := BenchNested{
		ID:      1,
		Profile: BenchSimple{Name: "Jane Doe", Age: 25, Email: "jane@example.com", Score: 88.0, Active: true},
		Tags:    []string{"golang", "performance", "testing"},
		Scores:  []int{1, 2, 3, 4, 5},
	}
	var dst BenchNested
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := CopyBenchNestedToBenchNested(&dst, &src); err != nil {
			b.Fatal(err)
		}
	}
}

// ── Complex Struct ────────────────────────────────────────────────────────────

// BenchmarkGenerated_Via_Copy_Complex shows fastcopier.Copy() dispatch to the
// generated CopyBenchComplexToBenchComplex.
func BenchmarkGenerated_Via_Copy_Complex(b *testing.B) {
	src := BenchComplex{
		ID:   100,
		Name: "Complex Test",
		Nested: BenchNested{
			ID:      1,
			Profile: BenchSimple{Name: "Nested Profile", Age: 35, Email: "nested@example.com"},
			Tags:    []string{"tag1", "tag2"},
			Scores:  []int{10, 20, 30},
		},
		Items:    []BenchSimple{{Name: "Item1", Age: 10}, {Name: "Item2", Age: 20}, {Name: "Item3", Age: 30}},
		Metadata: map[string]string{"key1": "value1", "key2": "value2", "key3": "value3"},
	}
	var dst BenchComplex
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := fastcopier.Copy(&dst, &src); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkGeneratedDirect_Complex calls CopyBenchComplexToBenchComplex directly.
func BenchmarkGeneratedDirect_Complex(b *testing.B) {
	src := BenchComplex{
		ID:   100,
		Name: "Complex Test",
		Nested: BenchNested{
			ID:      1,
			Profile: BenchSimple{Name: "Nested Profile", Age: 35, Email: "nested@example.com"},
			Tags:    []string{"tag1", "tag2"},
			Scores:  []int{10, 20, 30},
		},
		Items:    []BenchSimple{{Name: "Item1", Age: 10}, {Name: "Item2", Age: 20}, {Name: "Item3", Age: 30}},
		Metadata: map[string]string{"key1": "value1", "key2": "value2", "key3": "value3"},
	}
	var dst BenchComplex
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := CopyBenchComplexToBenchComplex(&dst, &src); err != nil {
			b.Fatal(err)
		}
	}
}
