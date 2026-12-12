package main

import (
	"go/types"
	"reflect"
	"strings"
)

// fieldMeta mirrors the engine's fieldMeta: one field with its matching key and access path.
type fieldMeta struct {
	v       *types.Var
	key     string
	renamed bool
	done    bool
	path    string // dotted selector from the root struct, e.g. "Base.ID"
	nested  []*fieldMeta
}

func (m *fieldMeta) markDone() {
	m.done = true
	for _, n := range m.nested {
		n.markDone()
	}
}

// fieldSet is the engine's parseStructFields result for one struct.
type fieldSet struct {
	directKeys, inheritedKeys []string
	direct, inherited         map[string]*fieldMeta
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

// parseFields ports the engine's parseStructFields rules, including its last-wins handling of promoted keys.
func parseFields(st *types.Struct) fieldSet {
	fs := fieldSet{direct: map[string]*fieldMeta{}, inherited: map[string]*fieldMeta{}}
	for i := 0; i < st.NumFields(); i++ {
		f := st.Field(i)
		key, renamed, ignored := tagKey(f, st.Tag(i))
		if ignored {
			continue
		}
		m := &fieldMeta{v: f, key: key, renamed: renamed, path: f.Name()}
		if existing, dup := fs.direct[key]; dup {
			if !existing.renamed && renamed {
				fs.direct[key] = m
			}
		} else {
			fs.directKeys = append(fs.directKeys, key)
			fs.direct[key] = m
		}
		if canPromoteThrough(f) {
			for _, d := range promotedFields(f, m.path) {
				fs.inheritedKeys = append(fs.inheritedKeys, d.key)
				fs.inherited[d.key] = d
				m.nested = append(m.nested, d)
			}
		}
	}
	return fs
}

// promotedFields ports parseNestedFields: keys seen twice at one level are ambiguous and dropped.
func promotedFields(emb *types.Var, prefix string) []*fieldMeta {
	st := embeddedStruct(emb)
	if st == nil {
		return nil
	}
	result := map[string]*fieldMeta{}
	var order []string
	ambiguous := map[string]bool{}
	add := func(key string, m *fieldMeta) bool {
		if ambiguous[key] {
			return false
		}
		if _, exists := result[key]; exists {
			ambiguous[key] = true
			delete(result, key)
			return false
		}
		result[key] = m
		order = append(order, key)
		return true
	}
	for i := 0; i < st.NumFields(); i++ {
		f := st.Field(i)
		key, renamed, ignored := tagKey(f, st.Tag(i))
		if ignored {
			continue
		}
		m := &fieldMeta{v: f, key: key, renamed: renamed, path: prefix + "." + f.Name()}
		if !add(key, m) {
			continue
		}
		if canPromoteThrough(f) {
			for _, d := range promotedFields(f, m.path) {
				if add(d.key, d) {
					m.nested = append(m.nested, d)
				}
			}
		}
	}
	out := make([]*fieldMeta, 0, len(result))
	for _, k := range order {
		// Go map iteration order is random in the engine; sorted source order is the deterministic equivalent.
		if m, ok := result[k]; ok {
			out = append(out, m)
		}
	}
	return out
}

// fieldPair matches a destination field with its source counterpart.
type fieldPair struct {
	DstField, SrcField *types.Var
	DstPath, SrcPath   string
}

// matchFields pairs dst and src fields exactly like the engine's structPlan.initField.
func matchFields(dst, src *types.Named) []fieldPair {
	return matchStructFields(dst.Underlying().(*types.Struct), src.Underlying().(*types.Struct))
}

// matchStructFields is matchFields for struct types, named or not.
func matchStructFields(dst, src *types.Struct) []fieldPair {
	sf := parseFields(src)
	df := parseFields(dst)
	var pairs []fieldPair
	for _, key := range append(append([]string(nil), sf.directKeys...), sf.inheritedKeys...) {
		sm := sf.direct[key]
		if sm == nil {
			sm = sf.inherited[key]
		}
		if sm == nil || sm.done || !sm.v.Exported() {
			continue
		}
		dm := df.direct[key]
		if dm == nil {
			dm = df.inherited[key]
		}
		if dm == nil || dm.done || !dm.v.Exported() {
			continue
		}
		pairs = append(pairs, fieldPair{DstField: dm.v, SrcField: sm.v, DstPath: dm.path, SrcPath: sm.path})
		dm.markDone()
		sm.markDone()
	}
	return pairs
}
