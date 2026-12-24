package benchmarks

import (
	"testing"

	barkimedesdeepcopy "github.com/barkimedes/go-deepcopy"
	fastcopier "github.com/expego/fastcopier"
	"github.com/jinzhu/copier"
	mitchellcopystructure "github.com/mitchellh/copystructure"
	mohaedeepcopy "github.com/mohae/deepcopy"
	tiendcdeepcopy "github.com/tiendc/go-deepcopy"
	"github.com/ulule/deepcopier"
)

// These types and values mirror the fixtures linked from go-deepcopy's README.
// Keep their shape stable so results remain comparable with upstream's table.
type upstreamSameStruct struct {
	S   string
	I   int
	I8  int8
	I16 int16
	I32 int32
	I64 int64
	U   uint
	U8  uint8
	U16 uint16
	U32 uint32
	U64 uint64
	F32 float32
	F64 float64
	B   bool
	SS  []string
}

var upstreamSameSource = upstreamSameStruct{
	S:   "string",
	I:   10,
	I8:  -8,
	I16: -16,
	I32: -32,
	I64: -64,
	U:   10,
	U8:  8,
	U16: 16,
	U32: 32,
	U64: 64,
	F32: 32,
	F64: 64,
	B:   true,
	SS:  []string{"string1", "string2", "string3", "string4", "string5"},
}

type upstreamSourceNested struct {
	S       string
	I       int
	I8      int8
	I16     int16
	I32     int32
	I64     int64
	U       uint
	U8      uint8
	U16     uint16
	U32     uint32
	U64     uint64
	F32     float32
	F64     float64
	B       bool
	NotCopy int
}

type upstreamSourceStruct struct {
	S   string
	I   int
	I8  int8
	I16 int16
	I32 int32
	I64 int64
	U   uint
	U8  uint8
	U16 uint16
	U32 uint32
	U64 uint64
	F32 float32
	F64 float64
	B   bool
	SS  []string
	V   upstreamSourceNested
}

type upstreamDestinationNested struct {
	S   string
	I   int
	I8  int8
	I16 int16
	I32 int32
	I64 int64
	U   uint
	U8  uint8
	U16 uint16
	U32 uint32
	U64 uint64
	F32 float32
	F64 float64
	B   bool
}

type upstreamDestinationStruct struct {
	S   string
	I   int
	I8  int8
	I16 int16
	I32 int32
	I64 int64
	U   uint
	U8  uint8
	U16 uint16
	U32 uint32
	U64 uint64
	F32 float32
	F64 float64
	B   bool
	SS  []string
	V   upstreamDestinationNested
}

var upstreamDifferentSource = upstreamSourceStruct{
	S:   "string",
	I:   10,
	I8:  -8,
	I16: -16,
	I32: -32,
	I64: -64,
	U:   10,
	U8:  8,
	U16: 16,
	U32: 32,
	U64: 64,
	F32: 32,
	F64: 64,
	B:   true,
	SS:  []string{"string1", "string2", "string3", "string4", "string5"},
	V: upstreamSourceNested{
		S: "string", I: 10, I8: -8, I16: -16, I32: -32, I64: -64,
		U: 10, U8: 8, U16: 16, U32: 32, U64: 64, F32: 32, F64: 64, B: true,
	},
}

func BenchmarkUpstreamSameType(b *testing.B) {
	b.Run("FastCopier", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			var dst upstreamSameStruct
			if err := fastcopier.Copy(&dst, &upstreamSameSource); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("Go-DeepCopy", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			var dst upstreamSameStruct
			if err := tiendcdeepcopy.Copy(&dst, &upstreamSameSource); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("ManualCopy", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			var dst upstreamSameStruct
			dst.S = upstreamSameSource.S
			dst.I = upstreamSameSource.I
			dst.I8 = upstreamSameSource.I8
			dst.I16 = upstreamSameSource.I16
			dst.I32 = upstreamSameSource.I32
			dst.I64 = upstreamSameSource.I64
			dst.U = upstreamSameSource.U
			dst.U8 = upstreamSameSource.U8
			dst.U16 = upstreamSameSource.U16
			dst.U32 = upstreamSameSource.U32
			dst.U64 = upstreamSameSource.U64
			dst.F32 = upstreamSameSource.F32
			dst.F64 = upstreamSameSource.F64
			dst.B = upstreamSameSource.B
			dst.SS = append(dst.SS, upstreamSameSource.SS...)
		}
	})
	b.Run("JinzhuCopier", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			var dst upstreamSameStruct
			if err := copier.Copy(&dst, &upstreamSameSource); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("JinzhuDeepCopy", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			var dst upstreamSameStruct
			if err := copier.CopyWithOption(&dst, &upstreamSameSource, copier.Option{DeepCopy: true}); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("ulule/deepcopier", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			var dst upstreamSameStruct
			if err := deepcopier.Copy(&upstreamSameSource).To(&dst); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("mohae/deepcopy", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if result := mohaedeepcopy.Copy(&upstreamSameSource); result == nil {
				b.Fatal("nil result")
			}
		}
	})
	b.Run("barkimedes/deepcopy", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if _, err := barkimedesdeepcopy.Anything(&upstreamSameSource); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("mitchellh/copystructure", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if _, err := mitchellcopystructure.Copy(&upstreamSameSource); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkUpstreamDifferentTypes(b *testing.B) {
	b.Run("FastCopier", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			var dst upstreamDestinationStruct
			if err := fastcopier.Copy(&dst, &upstreamDifferentSource); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("Go-DeepCopy", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			var dst upstreamDestinationStruct
			if err := tiendcdeepcopy.Copy(&dst, &upstreamDifferentSource); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("ManualCopy", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			var dst upstreamDestinationStruct
			dst.S = upstreamDifferentSource.S
			dst.I = upstreamDifferentSource.I
			dst.I8 = upstreamDifferentSource.I8
			dst.I16 = upstreamDifferentSource.I16
			dst.I32 = upstreamDifferentSource.I32
			dst.I64 = upstreamDifferentSource.I64
			dst.U = upstreamDifferentSource.U
			dst.U8 = upstreamDifferentSource.U8
			dst.U16 = upstreamDifferentSource.U16
			dst.U32 = upstreamDifferentSource.U32
			dst.U64 = upstreamDifferentSource.U64
			dst.F32 = upstreamDifferentSource.F32
			dst.F64 = upstreamDifferentSource.F64
			dst.B = upstreamDifferentSource.B
			dst.SS = append(dst.SS, upstreamDifferentSource.SS...)
			dst.V = upstreamDestinationNested{
				S: upstreamDifferentSource.V.S, I: upstreamDifferentSource.V.I,
				I8: upstreamDifferentSource.V.I8, I16: upstreamDifferentSource.V.I16,
				I32: upstreamDifferentSource.V.I32, I64: upstreamDifferentSource.V.I64,
				U: upstreamDifferentSource.V.U, U8: upstreamDifferentSource.V.U8,
				U16: upstreamDifferentSource.V.U16, U32: upstreamDifferentSource.V.U32,
				U64: upstreamDifferentSource.V.U64, F32: upstreamDifferentSource.V.F32,
				F64: upstreamDifferentSource.V.F64, B: upstreamDifferentSource.V.B,
			}
		}
	})
	b.Run("JinzhuCopier", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			var dst upstreamDestinationStruct
			if err := copier.Copy(&dst, &upstreamDifferentSource); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("JinzhuDeepCopy", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			var dst upstreamDestinationStruct
			if err := copier.CopyWithOption(&dst, &upstreamDifferentSource, copier.Option{DeepCopy: true}); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("ulule/deepcopier", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			var dst upstreamDestinationStruct
			if err := deepcopier.Copy(&upstreamDifferentSource).To(&dst); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("mohae/deepcopy", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if result := mohaedeepcopy.Copy(&upstreamDifferentSource); result == nil {
				b.Fatal("nil result")
			}
		}
	})
	b.Run("barkimedes/deepcopy", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if _, err := barkimedesdeepcopy.Anything(&upstreamDifferentSource); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("mitchellh/copystructure", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if _, err := mitchellcopystructure.Copy(&upstreamDifferentSource); err != nil {
				b.Fatal(err)
			}
		}
	})
}
