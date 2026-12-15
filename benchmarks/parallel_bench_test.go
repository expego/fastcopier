package benchmarks

import (
	"testing"

	fastcopier "github.com/expego/fastcopier"
)

// Parallel rows show plan lookup under contention (every goroutine hits the same type pair).

func BenchmarkFastCopier_Parallel_Simple(b *testing.B) {
	src := sharedSimpleSrc()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		var dst BenchSimple
		for pb.Next() {
			if err := fastcopier.Copy(&dst, &src); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkFastCopier_Parallel_Nested(b *testing.B) {
	src := sharedNestedSrc()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		var dst BenchNested
		for pb.Next() {
			if err := fastcopier.Copy(&dst, &src); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkClone_Parallel_Nested(b *testing.B) {
	src := sharedNestedSrc()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if _, err := fastcopier.Clone(src); err != nil {
				b.Fatal(err)
			}
		}
	})
}
