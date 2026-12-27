package fastcopier

import (
	"reflect"
	"slices"
	"strings"
)

// fieldMeta holds copying configuration for a single struct field.
type fieldMeta struct {
	field     *reflect.StructField
	key       string // matching name (tag rename or field name)
	ignored   bool
	required  bool
	nilOnZero bool
	renamed   bool // true when key came from an explicit tag rename

	parent    *fieldMeta // embedded field that promotes this one; nil for a direct field
	index     []int
	ambiguous bool
	copied    bool                  // has a plan of its own
	peerKeys  map[string]*fieldMeta // for a copied embedded struct: the keys of the struct on the other side; nil means all
}

// isCopied reports whether m has a plan of its own or lies in an embedded struct that was copied whole.
func (m *fieldMeta) isCopied() bool {
	for e := m.parent; e != nil; e = e.parent {
		if e.copied {
			return true
		}
	}
	return m.copied
}

// isMatched is isCopied, but a whole copy counts only if the struct on the other side has m's key.
func (m *fieldMeta) isMatched() bool {
	for e := m.parent; e != nil; e = e.parent {
		if peer := e.peerKeys[m.key]; e.copied && (e.peerKeys == nil || peer != nil && peer.field.IsExported()) {
			return true
		}
	}
	return m.copied
}

// setCopied marks m as planned with a field of type peer on the other side.
func (m *fieldMeta) setCopied(peer reflect.Type, tagName string) {
	m.copied = true
	if !m.field.Anonymous || peer == m.field.Type {
		return
	}
	if peer.Kind() == reflect.Pointer {
		peer = peer.Elem()
	}
	if peer.Kind() == reflect.Struct {
		m.peerKeys = parseStructFields(peer, tagName, false).byKey
	}
}

// applyTag parses the struct tag on m and fills in its configuration.
func applyTag(m *fieldMeta, tagName string) {
	tagValue, ok := m.field.Tag.Lookup(tagName)
	m.key = m.field.Name
	if !ok {
		return
	}

	name, opts, _ := strings.Cut(tagValue, ",")
	switch {
	case name == "-":
		m.ignored = true
	case name != "":
		m.key = name
		m.renamed = true
	}

	for opt := range strings.SplitSeq(opts, ",") {
		switch opt {
		case "required":
			if !m.ignored {
				m.required = true
			}
		case "nilonzero":
			if nillableKinds&(1<<m.field.Type.Kind()) != 0 {
				m.nilOnZero = true
			}
		}
	}
}

// structFields holds the fields of a struct that a key reaches, shallowest first and in declaration order.
type structFields struct {
	list   []*fieldMeta
	byKey  map[string]*fieldMeta
	hidden bool         // some field is reached by no key
	lost   []*fieldMeta // the promoted ones among them that are tagged required
}

// embeddedStruct is a struct type whose fields are promoted at one depth.
type embeddedStruct struct {
	typ      reflect.Type
	field    *fieldMeta // nil for the outermost struct
	repeated bool       // reached more than once at this depth, so all its keys are ambiguous
}

// parseStructFields resolves keys like Go resolves selectors: the shallowest field wins, a tie promotes nothing.
// With flatten, as for maps, embedded fields are no keys themselves.
func parseStructFields(typ reflect.Type, tagName string, flatten bool) structFields {
	n := typ.NumField()
	fs := structFields{list: make([]*fieldMeta, 0, n), byKey: make(map[string]*fieldMeta, n)}
	seen := map[reflect.Type]bool{}
	for level := []embeddedStruct{{typ: typ}}; len(level) > 0; {
		var next []embeddedStruct
		for _, e := range level {
			if seen[e.typ] {
				fs.hidden = true // its keys are already taken at a shallower depth
				continue
			}
			seen[e.typ] = true
			for i := range e.typ.NumField() {
				m := newFieldMeta(e, i, tagName)
				if m.ignored {
					continue
				}
				next = appendEmbedded(next, m, e.repeated)
				if !(flatten && m.field.Anonymous) {
					fs.add(m)
				}
			}
		}
		level = next
	}
	if fs.hidden {
		fs.dropHidden()
	}
	return fs
}

func newFieldMeta(e embeddedStruct, i int, tagName string) *fieldMeta {
	sf := e.typ.Field(i)
	m := &fieldMeta{field: &sf, parent: e.field, index: sf.Index, ambiguous: e.repeated}
	if e.field != nil {
		m.index = append(slices.Clone(e.field.index), i)
	}
	applyTag(m, tagName)
	return m
}

// add records m under its key unless a shallower or, at the same depth, a tag-renamed field has that key.
func (fs *structFields) add(m *fieldMeta) {
	fs.list = append(fs.list, m)
	old := fs.byKey[m.key]
	fs.hidden = fs.hidden || old != nil || m.ambiguous
	switch {
	case old == nil:
		fs.byKey[m.key] = m
	case len(old.index) < len(m.index):
	case old.renamed != m.renamed:
		if m.renamed {
			fs.byKey[m.key] = m
		}
	case m.parent != nil: // of two direct fields the first one wins
		old.ambiguous = true
	}
}

// dropHidden leaves only the fields their key reaches.
func (fs *structFields) dropHidden() {
	all := fs.list
	fs.list = make([]*fieldMeta, 0, len(fs.byKey))
	for _, m := range all {
		wins := fs.byKey[m.key] == m
		if wins && !m.ambiguous {
			fs.list = append(fs.list, m)
			continue
		}
		if wins {
			delete(fs.byKey, m.key)
		}
		if m.required && m.parent != nil {
			fs.lost = append(fs.lost, m)
		}
	}
}

// appendEmbedded adds the struct embedded by m, if any, to the structs of the next depth, each type once.
func appendEmbedded(next []embeddedStruct, m *fieldMeta, repeated bool) []embeddedStruct {
	if !canPromoteThrough(m.field) {
		return next
	}
	typ := m.field.Type
	if typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if typ.Kind() != reflect.Struct {
		return next
	}
	if i := slices.IndexFunc(next, func(e embeddedStruct) bool { return e.typ == typ }); i >= 0 {
		next[i].repeated = true
		return next
	}
	return append(next, embeddedStruct{typ, m, repeated})
}

// canPromoteThrough reports whether fields promoted via sf can be set; reflect cannot allocate through an unexported embedded pointer.
func canPromoteThrough(sf *reflect.StructField) bool {
	return sf.Anonymous && (sf.IsExported() || sf.Type.Kind() != reflect.Pointer)
}

// fieldByIndexInit traverses a nested field path, initialising nil pointers along the way.
func fieldByIndexInit(v reflect.Value, index []int) reflect.Value {
	for _, idx := range index {
		if v.Kind() == reflect.Pointer {
			if v.IsNil() {
				v.Set(reflect.New(v.Type().Elem()))
			}
			v = v.Elem()
		}
		v = v.Field(idx)
	}
	return v
}

// fieldSetZero sets a nested field to its zero value, ignoring nil-pointer traversal errors.
func fieldSetZero(v reflect.Value, index []int) {
	if len(index) == 1 {
		v.Field(index[0]).SetZero()
		return
	}
	f, err := v.FieldByIndexErr(index)
	if err == nil && f.IsValid() {
		f.SetZero()
	}
}

// maxNilChain bounds the pointers nilOnZeroValue follows, as a chain can lead back to itself (type P *P).
const maxNilChain = 64

// nilOnZeroValue sets a nillable value to nil when its inner value is zero/empty.
func nilOnZeroValue(val reflect.Value) {
	inner := val
	for range maxNilChain {
		switch inner.Kind() { //nolint:exhaustive
		case reflect.Pointer, reflect.Interface:
			inner = inner.Elem()
			if !inner.IsValid() || inner.IsZero() {
				val.SetZero()
				return
			}
		case reflect.Slice, reflect.Map:
			if inner.Len() == 0 {
				val.SetZero()
			}
			return
		default:
			return
		}
	}
}
