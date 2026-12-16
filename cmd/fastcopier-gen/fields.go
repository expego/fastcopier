package main

import (
	"go/types"
	"maps"
	"reflect"
	"slices"
	"strings"
)

// fieldMeta mirrors the engine's fieldMeta: one field with its matching key and access path.
type fieldMeta struct {
	v         *types.Var
	key       string
	renamed   bool
	parent    *fieldMeta // embedded field that promotes this one; nil for a direct field
	depth     int
	path      string // dotted selector from the root struct, e.g. "Base.ID"
	ambiguous bool
	copied    bool
	peerKeys  map[string]*fieldMeta // for a copied embedded struct: the keys of the source struct; nil means all
}

// isMatched mirrors the engine: m is paired itself, or a whole copy of an embedded struct around it fills its key.
func (m *fieldMeta) isMatched() bool {
	for e := m.parent; e != nil; e = e.parent {
		if peer := e.peerKeys[m.key]; e.copied && (e.peerKeys == nil || peer != nil && peer.v.Exported()) {
			return true
		}
	}
	return m.copied
}

// setCopied marks m as paired with a source field of type peer.
func (m *fieldMeta) setCopied(peer types.Type) {
	m.copied = true
	if !m.v.Anonymous() || types.Identical(peer, m.v.Type()) {
		return
	}
	if st := structBehind(peer); st != nil {
		m.peerKeys = parseFields(st).byKey
	}
}

// fieldSet is the engine's structFields: the fields a key reaches, shallowest first.
type fieldSet struct {
	list  []*fieldMeta
	byKey map[string]*fieldMeta
}

// tagKey parses a field's tag like the engine's applyTag.
func tagKey(f *types.Var, tag string) (key string, renamed, ignored bool) {
	val, ok := reflect.StructTag(tag).Lookup(tagName)
	if !ok {
		return f.Name(), false, false
	}
	name, _, _ := strings.Cut(val, ",")
	switch name {
	case "-":
		return "", false, true
	case "":
		return f.Name(), false, false
	}
	return name, true, false
}

// canPromoteThrough mirrors the engine: reflection cannot allocate through an unexported embedded pointer.
func canPromoteThrough(f *types.Var) bool {
	if !f.Anonymous() {
		return false
	}
	_, isPtr := f.Type().(*types.Pointer)
	return f.Exported() || !isPtr
}

// embedded is a struct whose fields are promoted at one depth; repeated means it is reached more than once there.
type embedded struct {
	st       *types.Struct
	field    *fieldMeta
	repeated bool
}

// parseFields ports the engine's parseStructFields: the shallowest field wins, a tie promotes nothing.
func parseFields(st *types.Struct) fieldSet {
	var all []*fieldMeta
	byKey := map[string]*fieldMeta{}
	seen := map[*types.Struct]bool{}
	for level := []embedded{{st: st}}; len(level) > 0; {
		var next []embedded
		for _, e := range level {
			if seen[e.st] {
				continue
			}
			seen[e.st] = true
			for i := range e.st.NumFields() {
				m, ignored := newFieldMeta(e, i)
				if ignored {
					continue
				}
				all = append(all, m)
				addField(byKey, m)
				next = appendEmbedded(next, m, e.repeated)
			}
		}
		level = next
	}
	maps.DeleteFunc(byKey, func(_ string, m *fieldMeta) bool { return m.ambiguous })
	list := slices.DeleteFunc(all, func(m *fieldMeta) bool { return byKey[m.key] != m })
	return fieldSet{list: list, byKey: byKey}
}

func newFieldMeta(e embedded, i int) (m *fieldMeta, ignored bool) {
	f := e.st.Field(i)
	key, renamed, ignored := tagKey(f, e.st.Tag(i))
	m = &fieldMeta{v: f, key: key, renamed: renamed, parent: e.field, path: f.Name(), ambiguous: e.repeated}
	if e.field != nil {
		m.depth, m.path = e.field.depth+1, e.field.path+"."+f.Name()
	}
	return m, ignored
}

// addField records m unless a shallower or, at the same depth, a tag-renamed field has its key.
func addField(byKey map[string]*fieldMeta, m *fieldMeta) {
	old := byKey[m.key]
	switch {
	case old == nil:
		byKey[m.key] = m
	case old.depth < m.depth:
	case old.renamed != m.renamed:
		if m.renamed {
			byKey[m.key] = m
		}
	case m.parent != nil: // of two direct fields the first one wins
		old.ambiguous = true
	}
}

// appendEmbedded adds the struct embedded by m, if any, to the structs of the next depth, each type once.
func appendEmbedded(next []embedded, m *fieldMeta, repeated bool) []embedded {
	st := embeddedStruct(m.v)
	if st == nil || !canPromoteThrough(m.v) {
		return next
	}
	if i := slices.IndexFunc(next, func(e embedded) bool { return e.st == st }); i >= 0 {
		next[i].repeated = true
		return next
	}
	return append(next, embedded{st, m, repeated})
}

// fieldPair matches a destination field with its source counterpart.
type fieldPair struct {
	DstField, SrcField *types.Var
	DstPath, SrcPath   string
	dst, src           *fieldMeta
}

// nameable reports whether code in pkg can write the path of m.
func (m *fieldMeta) nameable(pkg *types.Package) bool {
	return m == nil || (m.v.Exported() || m.v.Pkg() == pkg) && m.parent.nameable(pkg)
}

// matchFields pairs dst and src fields exactly like the engine's structPlan.initField.
func matchFields(dst, src *types.Named) []fieldPair {
	return matchStructFields(dst.Underlying().(*types.Struct), src.Underlying().(*types.Struct))
}

// matchStructFields is matchFields for struct types, named or not.
func matchStructFields(dst, src *types.Struct) []fieldPair {
	sf, df := parseFields(src), parseFields(dst)
	var pairs []fieldPair
	var match func(key string)
	match = func(key string) {
		sm, dm := sf.byKey[key], df.byKey[key]
		if sm == nil || dm == nil || !sm.v.Exported() {
			return
		}
		if dm.parent != nil {
			match(dm.parent.key) // a whole copy of the embedded struct would overwrite dm, so it goes first
		}
		if dm.isMatched() || !dm.v.Exported() {
			return
		}
		pairs = append(pairs, fieldPair{DstField: dm.v, SrcField: sm.v, DstPath: dm.path, SrcPath: sm.path, dst: dm, src: sm})
		dm.setCopied(sm.v.Type())
	}
	for _, sm := range sf.list {
		match(sm.key)
	}
	return pairs
}
