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
	keepZero  bool // WithNilOnZero leaves this field alone
	renamed   bool // true when key came from an explicit tag rename

	parent    *fieldMeta // embedded field that promotes this one; nil for a direct field
	index     []int
	ambiguous bool
	copied    bool                  // has a plan of its own
	peerKeys  map[string]*fieldMeta // for a copied embedded struct: the keys of the struct on the other side; nil means all
	ownKeys   map[string]*fieldMeta // for a copied embedded dst struct with virtual tags: its keys under them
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

// isRetagged reports whether virtual tags took m's key from it inside an embedded struct that was copied whole.
func (m *fieldMeta) isRetagged() bool {
	for e := m.parent; e != nil; e = e.parent {
		if e.ownKeys == nil {
			continue
		}
		if own := e.ownKeys[m.key]; own == nil || !slices.Equal(own.index, m.index[len(e.index):]) {
			return true
		}
	}
	return false
}

// isMatched is isCopied, but a whole copy counts only if the struct on the other side has m's key or m was retagged.
func (m *fieldMeta) isMatched() bool {
	if m.isRetagged() {
		return true // the whole copy decided it, as it would with struct tags
	}
	for e := m.parent; e != nil; e = e.parent {
		if peer := e.peerKeys[m.key]; e.copied && (e.peerKeys == nil || peer != nil && peer.field.IsExported()) {
			return true
		}
	}
	return m.copied
}

// setCopied marks m as planned with a field of type peer on the other side; virtual holds peer's tags, if it is a dst.
func (m *fieldMeta) setCopied(peer reflect.Type, tagName string, virtual map[string]string) {
	m.copied = true
	if !m.field.Anonymous || peer == m.field.Type {
		return
	}
	if peer = derefType(peer); peer.Kind() == reflect.Struct {
		m.peerKeys = parseStructFields(peer, tagName, false, virtual).byKey
	}
}

// keepOwnKeys records the keys virtual tags give an embedded dst struct, as its promoted fields were parsed without them.
func (m *fieldMeta) keepOwnKeys(virtual map[string]string, tagName string) {
	if virtual != nil && m.field.Anonymous {
		m.ownKeys = parseStructFields(derefType(m.field.Type), tagName, false, virtual).byKey
	}
}

// derefType strips one pointer from t.
func derefType(t reflect.Type) reflect.Type {
	if t.Kind() == reflect.Pointer {
		return t.Elem()
	}
	return t
}

// applyTag configures m from its virtual tag if it has one, else from its struct tag.
func applyTag(m *fieldMeta, tagName string, virtual map[string]string) {
	value, ok := virtual[m.field.Name]
	if !ok {
		value, ok = m.field.Tag.Lookup(tagName)
	}
	m.key = m.field.Name
	if ok {
		applyTagValue(m, value)
	}
}

// applyTagValue parses one tag value into m and returns an option it does not know, if any.
func applyTagValue(m *fieldMeta, value string) (unknown string) {
	name, opts, _ := strings.Cut(value, ",")
	switch {
	case name == "-":
		m.ignored = true
	case name != "":
		m.key = name
		m.renamed = true
	}

	for opt := range strings.SplitSeq(opts, ",") {
		switch opt {
		case "":
		case "required":
			m.required = !m.ignored
		case "nilonzero":
			m.nilOnZero = nillableKinds&(1<<m.field.Type.Kind()) != 0
		case "keepzero":
			m.keepZero = true
		default:
			unknown = opt
		}
	}
	return unknown
}

// structFields holds the fields of a struct that a key reaches, shallowest first and in declaration order.
type structFields struct {
	typ    reflect.Type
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
// With flatten, as for maps, embedded fields are no keys themselves. virtual replaces tags of typ's own fields.
func parseStructFields(typ reflect.Type, tagName string, flatten bool, virtual map[string]string) structFields {
	n := typ.NumField()
	fs := structFields{typ: typ, list: make([]*fieldMeta, 0, n), byKey: make(map[string]*fieldMeta, n)}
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
				m := newFieldMeta(e, i, tagName, virtual)
				if m.ignored {
					continue
				}
				next = appendEmbedded(next, m, e.repeated)
				if !flatten || !m.field.Anonymous {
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

func newFieldMeta(e embeddedStruct, i int, tagName string, virtual map[string]string) *fieldMeta {
	sf := e.typ.Field(i)
	m := &fieldMeta{field: &sf, parent: e.field, index: sf.Index, ambiguous: e.repeated}
	if e.field != nil {
		m.index = append(slices.Clone(e.field.index), i)
		virtual = nil // promoted fields belong to another struct
	}
	applyTag(m, tagName, virtual)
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

// maxPtrChain bounds the pointers and interfaces followed outside a copy, as a chain can lead back to itself (type P *P).
const maxPtrChain = 64

// nilOnZeroValue sets a nillable value to nil when its inner value is zero/empty; keepStructs spares a pointer to a struct.
func nilOnZeroValue(val reflect.Value, keepStructs bool) {
	inner := val
	for range maxPtrChain {
		switch inner.Kind() { //nolint:exhaustive
		case reflect.Pointer, reflect.Interface:
			inner = inner.Elem()
			if !inner.IsValid() || inner.IsZero() {
				if !keepStructs || !inner.IsValid() || !hasSettableFields(inner.Type()) {
					val.SetZero()
				}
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
