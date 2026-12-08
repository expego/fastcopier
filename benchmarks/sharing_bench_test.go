package benchmarks

import (
	"testing"

	fastcopier "github.com/expego/fastcopier"
)

// Option-ON counterparts of the FastCopier benchmarks. The option bypasses registered
// copiers, so with generated code the Simple/Nested/Complex rows measure the reflection engine.

func sharedSimpleSrc() BenchSimple {
	return BenchSimple{Name: "John Doe", Age: 30, Email: "john@example.com", Score: 95.5, Active: true}
}

func sharedNestedSrc() BenchNested {
	return BenchNested{
		ID:      1,
		Profile: BenchSimple{Name: "Jane Doe", Age: 25, Email: "jane@example.com", Score: 88.0, Active: true},
		Tags:    []string{"golang", "performance", "testing"},
		Scores:  []int{1, 2, 3, 4, 5},
	}
}

func sharedComplexSrc() BenchComplex {
	return BenchComplex{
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
}

// benchCopyShared runs Copy with sharing preserved; dst and src must be pointers.
func benchCopyShared(b *testing.B, dst, src any) {
	opts := []fastcopier.Option{fastcopier.WithPreserveSharing(true)}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := fastcopier.Copy(dst, src, opts...); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkFastCopier_SimpleShared(b *testing.B) {
	src := sharedSimpleSrc()
	var dst BenchSimple
	benchCopyShared(b, &dst, &src)
}

func BenchmarkFastCopier_NestedShared(b *testing.B) {
	src := sharedNestedSrc()
	var dst BenchNested
	benchCopyShared(b, &dst, &src)
}

func BenchmarkFastCopier_ComplexShared(b *testing.B) {
	src := sharedComplexSrc()
	var dst BenchComplex
	benchCopyShared(b, &dst, &src)
}

// BenchmarkFastCopier_DeepShared copies the Organisation graph isomorphically (1 Employee, 1 Department).
func BenchmarkFastCopier_DeepShared(b *testing.B) {
	src := makeOrganisation()
	var dst Organisation
	benchCopyShared(b, &dst, &src)
}

func BenchmarkClone_DeepShared(b *testing.B) {
	src := makeOrganisation()
	opts := []fastcopier.Option{fastcopier.WithPreserveSharing(true)}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := fastcopier.Clone(src, opts...); err != nil {
			b.Fatal(err)
		}
	}
}
