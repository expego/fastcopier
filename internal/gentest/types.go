// Package gentest provides types used to validate the fastcopier-gen code generator.
// This package is intentionally simple so it can be used as generator input.
package gentest

import (
	"bytes"
	"math/big"
	"net/url"
	"time"
	"unsafe"
)

//go:generate go run -C ../../cmd/fastcopier-gen . -pkg=../../internal/gentest -types=Simple,Nested,Complex -out=copy_gen.go
//go:generate go run -C ../../cmd/fastcopier-gen . -pkg=../../internal/gentest -src=UserEntity -dst=UserDTO -out=copy_user_gen.go
//go:generate go run -C ../../cmd/fastcopier-gen . -pkg=../../internal/gentest -types=Tagged,TaggedInner -out=copy_tagged_gen.go
//go:generate go run -C ../../cmd/fastcopier-gen . -pkg=../../internal/gentest -src=TagRenameSrc -dst=TagRenameDst -out=copy_tagrename_gen.go
//go:generate go run -C ../../cmd/fastcopier-gen . -pkg=../../internal/gentest -types=NilOnZero -out=copy_nilonzero_gen.go
//go:generate go run -C ../../cmd/fastcopier-gen . -pkg=../../internal/gentest -src=RequiredSrc -dst=RequiredDst -out=copy_required_gen.go
//go:generate go run -C ../../cmd/fastcopier-gen . -pkg=../../internal/gentest -types=PtrEmbed,EmbBase -out=copy_ptrembed_gen.go
//go:generate go run -C ../../cmd/fastcopier-gen . -pkg=../../internal/gentest -types=Handles -out=copy_handles_gen.go
//go:generate go run -C ../../cmd/fastcopier-gen . -pkg=../../internal/gentest -types=RawHolder -out=copy_rawholder_gen.go
//go:generate go run -C ../../cmd/fastcopier-gen . -pkg=../../internal/gentest -tag=copier -src=AltTagSrc -dst=AltTagDst -out=copy_alttag_gen.go
//go:generate go run -C ../../cmd/fastcopier-gen . -pkg=../../internal/gentest -src=ConvSrc -dst=ConvDst -out=copy_conv_gen.go
//go:generate go run -C ../../cmd/fastcopier-gen . -pkg=../../internal/gentest -src=StrSrc -dst=StrDst -out=copy_str_gen.go
//go:generate go run -C ../../cmd/fastcopier-gen . -pkg=../../internal/gentest -src=PtrValSrc -dst=PtrValDst -out=copy_ptrval_gen.go
//go:generate go run -C ../../cmd/fastcopier-gen . -pkg=../../internal/gentest -src=ValPtrSrc -dst=ValPtrDst -out=copy_valptr_gen.go
//go:generate go run -C ../../cmd/fastcopier-gen . -pkg=../../internal/gentest -src=SliceSrc -dst=SliceDst -out=copy_slice_gen.go
//go:generate go run -C ../../cmd/fastcopier-gen . -pkg=../../internal/gentest -types=ShDirect -out=copy_shdirect_gen.go
//go:generate go run -C ../../cmd/fastcopier-gen . -pkg=../../internal/gentest -src=ShDirect -dst=ShFlat -out=copy_shflat_gen.go
//go:generate go run -C ../../cmd/fastcopier-gen . -pkg=../../internal/gentest -src=ShTagSrc -dst=ShTagDst -out=copy_shtag_gen.go
//go:generate go run -C ../../cmd/fastcopier-gen . -pkg=../../internal/gentest -src=ShEmbSrc -dst=ShNamedDst -out=copy_shnamed_gen.go
//go:generate go run -C ../../cmd/fastcopier-gen . -pkg=../../internal/gentest -src=ShTwo -dst=ShTwoFlat -out=copy_shtwo_gen.go
//go:generate go run -C ../../cmd/fastcopier-gen . -pkg=../../internal/gentest -types=CycNode,CycHolder -out=copy_cyc_gen.go
//go:generate go run -C ../../cmd/fastcopier-gen . -pkg=../../internal/gentest -types=CycKid,CycTree -out=copy_cycagg_gen.go
//go:generate go run -C ../../cmd/fastcopier-gen . -pkg=../../internal/gentest -types=ShSame -out=copy_shsame_gen.go
//go:generate go run -C ../../cmd/fastcopier-gen . -pkg=../../internal/gentest -types=OvLeaf,OvSlices -out=copy_ovslices_gen.go
//go:generate go run -C ../../cmd/fastcopier-gen . -pkg=../../internal/gentest -types=OvNestInner,OvNestOuter,OvNestEngine,OvNestArr,OvArr -out=copy_ovnest_gen.go
//go:generate go run -C ../../cmd/fastcopier-gen . -pkg=../../internal/gentest -types=NvIn,NvOut,SkIn,SkOut,RuIn,RuOut,TwoBuf -out=copy_ovnest2_gen.go
//go:generate go run -C ../../cmd/fastcopier-gen . -pkg=../../internal/gentest -types=PtrKinds -out=copy_ptrkinds_gen.go
//go:generate go run -C ../../cmd/fastcopier-gen . -pkg=../../internal/gentest -types=MapKeys -out=copy_mapkeys_gen.go
//go:generate go run -C ../../cmd/fastcopier-gen . -pkg=../../internal/gentest -src=PFull -dst=PBase -out=copy_pbase_gen.go
//go:generate go run -C ../../cmd/fastcopier-gen . -pkg=../../internal/gentest -src=PBase -dst=PFull -out=copy_pfull_gen.go
//go:generate go run -C ../../cmd/fastcopier-gen . -pkg=../../internal/gentest -src=PBase -dst=PTwin -out=copy_ptwin_gen.go
//go:generate go run -C ../../cmd/fastcopier-gen . -pkg=../../internal/gentest -types=KeepElem,KeepNode,KeepBox -out=copy_keep_gen.go

// Simple is a flat struct (all scalar fields) — the generator should emit
// a direct-assignment function with zero heap allocations.
type Simple struct {
	Name   string
	Age    int
	Email  string
	Score  float64
	Active bool
}

// Nested contains a flat struct field, slices, and a pointer — exercises the
// generator's slice-flat, struct, and pointer code paths.
type Nested struct {
	ID      int
	Profile Simple
	Tags    []string
	Scores  []int
}

// Complex exercises the full range of code paths: nested struct, struct slice,
// flat map, and scalar fields.
type Complex struct {
	ID       int
	Name     string
	Nested   Nested
	Items    []Simple
	Metadata map[string]string
}

// UserEntity / UserDTO are a cross-type copy pair used to test -src/-dst mode.
type UserEntity struct {
	ID       int
	Name     string
	Email    string
	Password string // private — not in DTO
}

// UserDTO is the public-facing representation of UserEntity.
type UserDTO struct {
	ID    int
	Name  string
	Email string
}

// TaggedInner has an ignored field, so it must never be copied by plain assignment.
type TaggedInner struct {
	A int
	B int `fastcopier:"-"`
}

// Tagged exercises ignore and rename tags plus pointer, map and slice fields.
type Tagged struct {
	Keep    int
	Skip    int    `fastcopier:"-"`
	Renamed string `fastcopier:"Label"`
	Inner   TaggedInner
	Rows    []TaggedInner
	Ptr     *Simple
	Nil     *Simple
	Meta    map[string]string
	Tags    []string
}

// TagRenameSrc / TagRenameDst pair a renamed source field with a plainly named destination field.
type TagRenameSrc struct {
	Full   string `fastcopier:"Name"`
	Hidden int    `fastcopier:"-"`
	Plain  int
}

// TagRenameDst receives Name from TagRenameSrc.Full.
type TagRenameDst struct {
	Name   string
	Hidden int
	Plain  int
}

// NilOnZero uses the nilonzero option, which generated code cannot honour.
type NilOnZero struct {
	Name string
	Ptr  *int     `fastcopier:",nilonzero"`
	Rows []string `fastcopier:",nilonzero"`
}

// RequiredSrc / RequiredDst: the destination demands a field the source lacks.
type RequiredSrc struct{ ID int }

// RequiredDst has a required field with no source counterpart.
type RequiredDst struct {
	ID   int
	Code string `fastcopier:",required"`
}

// EmbBase is promoted through the embedded pointer in PtrEmbed.
type EmbBase struct {
	ID   int
	Name string
}

// PtrEmbed promotes fields through an embedded pointer that may be nil.
type PtrEmbed struct {
	*EmbBase
	X int
}

type hiddenBase struct{ ID int }

// HiddenEmbed embeds an unexported pointer type; the engine does not promote through it.
type HiddenEmbed struct {
	*hiddenBase
	X int
}

// Handles holds reference-only kinds that reflection copies by reference.
type Handles struct {
	ID   int
	C    chan int
	F    func() int
	Name string
}

// RawHolder holds a kind the reflection engine reports as non-copyable.
type RawHolder struct {
	ID  int
	Raw unsafe.Pointer
}

// AltTagSrc / AltTagDst use the `copier` tag key and are generated with -tag=copier.
type AltTagSrc struct {
	Full   string `copier:"Name"`
	Hidden int    `copier:"-"`
	Plain  int
	In     AltTagIn
}

// AltTagIn has no copier of its own, so the generated one hands it to the engine.
type AltTagIn struct {
	A int
	B int `copier:"-"`
}

// AltTagDst receives Name from AltTagSrc.Full under the copier tag.
type AltTagDst struct {
	Name   string
	Hidden int
	Plain  int
	In     AltTagIn
}

// Level is a named integer; converting it to int is a plain Go conversion.
type Level int

// ConvSrc has same-named fields whose types differ but convert exactly like the engine.
type ConvSrc struct {
	Count int
	Ratio int
	Level Level
	Label string `fastcopier:"Name"`
	Big   int64
	Neg   float64
	Huge  float64
}

// ConvDst receives ConvSrc through numeric conversions and a tag rename.
type ConvDst struct {
	Count int64
	Ratio float64
	Level int
	Name  string
	Big   float32
	Neg   uint8
	Huge  int32
}

// StrSrc/StrDst: the engine turns an int into a rune string, so the pair is left to reflection.
type StrSrc struct{ Code int }

// StrDst receives Code as a rune string.
type StrDst struct{ Code string }

// PtrValSrc/PtrValDst: the engine's nil and pointer handling for *int -> int is not mirrored, so the pair is left to reflection.
type PtrValSrc struct{ N *int }

// PtrValDst receives the dereferenced value.
type PtrValDst struct{ N int }

// SliceSrc/SliceDst: element conversion is an engine feature, so the pair is left to reflection.
type SliceSrc struct{ Vals []int }

// SliceDst holds converted elements.
type SliceDst struct{ Vals []int64 }

// ValPtrSrc/ValPtrDst: the generator leaves int -> *int in a struct field to the engine.
type ValPtrSrc struct{ N int }

// ValPtrDst cannot receive a plain value.
type ValPtrDst struct{ N *int }

// ShBase and ShOther are embedded below to exercise key shadowing.
type ShBase struct {
	ID   int
	Name string
}

// ShOther promotes a Name that collides with ShBase.Name.
type ShOther struct {
	Name  string
	Extra int
}

// ShDirect declares ID directly, shadowing the promoted ShBase.ID.
type ShDirect struct {
	ShBase
	ID int
}

// ShFlat has no embedded field, so it receives the promoted fields of ShDirect.
type ShFlat struct {
	ID   int
	Name string
}

// ShTagSrc holds two fields under key A; the tag-renamed one wins.
type ShTagSrc struct {
	A int
	B int `fastcopier:"A"`
}

// ShTagDst receives key A.
type ShTagDst struct{ A int }

// ShEmbSrc embeds ShBase, which is itself the key "ShBase".
type ShEmbSrc struct{ ShBase }

// ShNamedDst has a plain field named like the embedded type.
type ShNamedDst struct{ ShBase ShBase }

// ShTwo promotes Name from two embedded structs.
type ShTwo struct {
	ShBase
	ShOther
}

// ShTwoFlat receives the promoted fields of ShTwo.
type ShTwoFlat struct {
	ID    int
	Name  string
	Extra int
}

// CycNode can point back at itself, so copying it needs cycle handling.
type CycNode struct {
	Val  int
	Next *CycNode
}

// CycHolder reaches CycNode through a map, which the generator copies via the engine.
type CycHolder struct {
	Nodes map[string]*CycNode
}

// CycKid reaches itself through a slice, so generated code must track slice cycles.
type CycKid struct {
	Val  int
	Kids []CycKid
}

// CycTree reaches itself through a map of struct values.
type CycTree struct {
	Name string
	Sub  map[string]CycTree
}

// ShSame holds two fields under key A in one type; the engine copies same-type pairs as a whole.
type ShSame struct {
	A int
	B int `fastcopier:"A"`
}

// OvLeaf is a slice element holding its own slice.
type OvLeaf struct {
	V    int
	Tags []string
}

// OvSlices has several slice fields so dst/src array overlap can be exercised.
type OvSlices struct {
	F  []int
	G  []int
	Ls []OvLeaf
}

// OvNestInner is a struct value nested in OvNestOuter; it has its own generated copier.
type OvNestInner struct {
	G []int
}

// OvNestPlain has no generated copier, so OvNestEngine copies it through the engine.
type OvNestPlain struct {
	G []int
}

// OvNestOuter has a slice beside a nested struct value with a slice, for overlap across that boundary.
type OvNestOuter struct {
	F  []int
	In OvNestInner
}

// OvNestEngine is OvNestOuter with a nested struct that only the engine copies.
type OvNestEngine struct {
	F  []int
	In OvNestPlain
}

// OvNestArr has slices in an array field, and two slices that only the engine copies.
type OvNestArr struct {
	F    []int
	In   [2]OvNestInner
	R, S [][]int
}

// OvArr has array fields that its slices can point into.
type OvArr struct {
	F      []int
	In     OvNestInner
	Arr    [2]int
	Plain  OvNestPlain
	Matrix [2]struct{ Row [2]int }
}

// NvIn has a slice the copy skips by tag; NvOut has enough slices that its own overlap checks pass
// the generator's limit.
type NvIn struct {
	N    int
	Tags []string
	Keep []string `fastcopier:"-"`
}

// NvOut puts NvIn beside four slices of the same element type.
type NvOut struct {
	A, B, C, D []string
	In         NvIn
}

// SkIn has a slice the copy skips by tag, inside SkOut.
type SkIn struct {
	G    []int
	Keep []int `fastcopier:"-"`
}

// SkOut has a slice that may share an array with SkIn's skipped slice.
type SkOut struct {
	F  []int
	In SkIn
}

// RuIn is nested in RuOut.
type RuIn struct {
	T []string
}

// RuOut has enough outer slices that its own overlap checks pass the generator's limit.
type RuOut struct {
	A, B, C, D, E []string
	In            RuIn
}

// TwoBuf has struct values from another package whose slices are unexported.
type TwoBuf struct {
	In, Out bytes.Buffer
	X, Y    big.Int
}

// PtrKinds holds pointers to package-qualified and unnamed pointee types.
type PtrKinds struct {
	T *time.Time
	U *url.URL
	M *map[string]*OvLeaf
	S *[]OvLeaf
	A *[2]OvLeaf
}

// MapKeys has a map whose keys are pointers, which the engine deep-copies.
type MapKeys struct {
	M map[*OvLeaf]int
	N map[[2]*int]string
}

// PBase has one field of each reference shape, to be copied to and from memory it shares.
type PBase struct {
	F  []int
	M  map[string]int
	P  *CycNode
	Ls []OvLeaf
	Ns map[string]*CycNode
	In OvNestInner
}

// PFull embeds PBase, so one value can be both sides of a cross-type copy.
type PFull struct {
	PBase
	X int
}

// PTwin has the layout of PBase, so a *PBase converts to *PTwin.
type PTwin PBase

// KeepElem has an any field next to a skipped one, so reusing it in a container must keep Skip.
type KeepElem struct {
	A    int
	Data any
	Skip int `fastcopier:"-"`
}

// KeepNode refers to itself through Kids.
type KeepNode struct {
	A    int
	Skip int `fastcopier:"-"`
	Kids []KeepNode
}

// KeepBox holds both element types in a slice, an array and as a nested value.
type KeepBox struct {
	S  []KeepElem
	R  [2]KeepElem
	N  []KeepNode
	M  [2]KeepNode
	In KeepElem
}
