package fastcopier

import (
	"encoding/json"
	"testing"
)

type esItem struct{ N int }

type esDeep struct {
	P *int
	S []string
}

type esNamed []string

type esDTO struct {
	Tags   []string
	Items  []esItem
	Deep   []esDeep
	Named  esNamed
	Absent []string
	Nested [][]string
	ByKey  map[string][]string
	Ptr    *[]string
	Any    any
	Arr    [1][]string
}

func newEsDTO() esDTO {
	empty := []string{}
	return esDTO{
		Tags: []string{}, Items: []esItem{}, Deep: []esDeep{}, Named: esNamed{},
		Nested: [][]string{{}}, ByKey: map[string][]string{"k": {}},
		Ptr: &empty, Any: []string{}, Arr: [1][]string{{}},
	}
}

const esDTOJSON = `{"Tags":[],"Items":[],"Deep":[],"Named":[],"Absent":null,"Nested":[[]],` +
	`"ByKey":{"k":[]},"Ptr":[],"Any":[],"Arr":[[]]}`

func esJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestEmptySliceStaysNonNil(t *testing.T) {
	tests := []struct {
		name string
		run  func() (any, error)
		want string
	}{
		{"top-level flat", func() (any, error) {
			var dst []string
			return &dst, Copy(&dst, &[]string{})
		}, `[]`},
		{"top-level struct elems", func() (any, error) {
			var dst []esItem
			return &dst, Copy(&dst, &[]esItem{})
		}, `[]`},
		{"top-level non-flat elems", func() (any, error) {
			var dst []esDeep
			return &dst, Copy(&dst, &[]esDeep{})
		}, `[]`},
		{"nil src stays nil", func() (any, error) {
			dst, src := []string{"x"}, []string(nil)
			return &dst, Copy(&dst, &src)
		}, `null`},
		{"every struct field shape", func() (any, error) {
			var dst esDTO
			src := newEsDTO()
			return &dst, Copy(&dst, &src)
		}, esDTOJSON},
		{"Clone", func() (any, error) {
			got, err := Clone(newEsDTO())
			return got, err
		}, esDTOJSON},
		{"Clone top-level", func() (any, error) {
			return Clone([]string{})
		}, `[]`},
		{"Map", func() (any, error) {
			return Map[esItem, esItem]([]esItem{})
		}, `[]`},
		{"Merge into zero dst", func() (any, error) {
			var dst esDTO
			src := newEsDTO()
			return &dst, Merge(&dst, &src)
		}, esDTOJSON},
		{"struct to map", func() (any, error) {
			dst := map[string]any{}
			src := struct{ Tags []string }{Tags: []string{}}
			return dst, Copy(&dst, &src)
		}, `{"Tags":[]}`},
		{"map to struct", func() (any, error) {
			var dst struct{ Tags []string }
			src := map[string]any{"Tags": []string{}}
			return &dst, Copy(&dst, &src)
		}, `{"Tags":[]}`},
		{"map of empty slices", func() (any, error) {
			var dst map[string][]string
			return &dst, Copy(&dst, &map[string][]string{"a": {}})
		}, `{"a":[]}`},
		{"empty map stays non-nil", func() (any, error) {
			var dst map[string]int
			return &dst, Copy(&dst, &map[string]int{})
		}, `{}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.run()
			if err != nil {
				t.Fatal(err)
			}
			if j := esJSON(t, got); j != tt.want {
				t.Errorf("json = %s, want %s", j, tt.want)
			}
		})
	}
}

func TestEmptySliceReplacesPopulatedDst(t *testing.T) {
	tests := []struct {
		name string
		dst  []esDeep
		src  []esDeep
	}{
		{"cap reuse", append(make([]esDeep, 0, 4), esDeep{S: []string{"a"}}), []esDeep{}},
		{"populated len", []esDeep{{}, {}}, []esDeep{}},
		{"empty non-nil dst", []esDeep{}, []esDeep{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := Copy(&tt.dst, &tt.src); err != nil {
				t.Fatal(err)
			}
			if tt.dst == nil || len(tt.dst) != 0 {
				t.Errorf("dst = %#v, want empty non-nil", tt.dst)
			}
		})
	}
}

func TestEmptySliceJSONStaysArray(t *testing.T) {
	type dto struct {
		Tags []string `json:"tags"`
	}
	got, err := Clone(dto{Tags: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	if j := esJSON(t, got); j != `{"tags":[]}` {
		t.Errorf("json = %s, want {\"tags\":[]}", j)
	}
}

// Pins the engine's zero definition: reflect.Value.IsZero says an empty non-nil slice is not zero.
func TestMergeEmptySliceIsNotZero(t *testing.T) {
	tests := []struct {
		name string
		src  []string
		want string
	}{
		{"empty non-nil overwrites", []string{}, `[]`},
		{"nil keeps dst", nil, `["keep"]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dst := struct{ Tags []string }{Tags: []string{"keep"}}
			src := struct{ Tags []string }{Tags: tt.src}
			if err := Merge(&dst, &src); err != nil {
				t.Fatal(err)
			}
			if j := esJSON(t, dst.Tags); j != tt.want {
				t.Errorf("Tags = %s, want %s", j, tt.want)
			}
		})
	}
}
