package fastcopier

import (
	"fmt"
	"maps"
	"reflect"
	"sync/atomic"
)

// FieldTags holds per-field tag values for one (Dst, Src) struct pair.
type FieldTags struct {
	dst, src reflect.Type
	tags     map[string]string // by Go field name of dst; never nil once built by TagsFor
}

// TagsFor maps Go field names declared directly in Dst to tag values ("Name", "-", ",nilonzero", "Name,required"), panicking on bad input.
func TagsFor[Dst, Src any](tags map[string]string) FieldTags {
	dst, src := reflect.TypeFor[Dst](), reflect.TypeFor[Src]()
	// Differing types keep the virtual tags away from the whole-value shortcuts, which need identical ones.
	if dst.Kind() != reflect.Struct || src.Kind() != reflect.Struct || dst == src {
		panic(fmt.Sprintf("fastcopier.TagsFor: need two different struct types, got %v and %v", dst, src))
	}
	for name, value := range tags {
		checkTag(dst, name, value)
	}
	own := make(map[string]string, len(tags))
	maps.Copy(own, tags)
	return FieldTags{dst: dst, src: src, tags: own}
}

// checkTag panics unless dst declares a field called name and value has only known options.
func checkTag(dst reflect.Type, name, value string) {
	for sf := range dst.Fields() {
		if sf.Name != name {
			continue
		}
		if !sf.IsExported() {
			panic(fmt.Sprintf("fastcopier.TagsFor: field %v.%s is unexported", dst, name))
		}
		if opt := applyTagValue(&fieldMeta{field: &sf}, value); opt != "" {
			panic(fmt.Sprintf("fastcopier.TagsFor: unknown tag option %q on field %v.%s", opt, dst, name))
		}
		return
	}
	panic(fmt.Sprintf("fastcopier.TagsFor: %v declares no field %q", dst, name))
}

// fieldTagSet is the state of one WithFieldTags value, shared by every call that uses it.
type fieldTagSet struct {
	pairs map[customKey]map[string]string
	table atomic.Pointer[planTable] // plans built with these tags; written under plansMu
}

// WithFieldTags applies the given tags as if written on Dst's fields when copying from Src; build it once and reuse it, as a new value rebuilds its plans.
// The last one in a call wins, struct↔map copies ignore it, a listed pair bypasses its registered copier, and a zero or repeated pair panics.
// Fields promoted from an embedded struct keep their struct tags, so a rename in it cannot take a key that only the outer src has.
func WithFieldTags(pairs ...FieldTags) Option {
	set := &fieldTagSet{pairs: make(map[customKey]map[string]string, len(pairs))}
	for _, p := range pairs {
		if p.dst == nil {
			panic("fastcopier.WithFieldTags: zero FieldTags; build each one with TagsFor")
		}
		key := customKey{dstType: p.dst, srcType: p.src}
		if _, ok := set.pairs[key]; ok {
			panic(fmt.Sprintf("fastcopier.WithFieldTags: pair (%v, %v) listed twice", p.dst, p.src))
		}
		set.pairs[key] = p.tags
	}
	return func(ctx *copyCtx) { ctx.fieldTags = set }
}

// virtualTags returns the tags listed for a pair, or nil if the pair is not listed.
func (ctx *copyCtx) virtualTags(dstType, srcType reflect.Type) map[string]string {
	if ctx.fieldTags == nil {
		return nil
	}
	return ctx.fieldTags.pairs[customKey{dstType: dstType, srcType: srcType}]
}

// planRef is where this call's plans are read and published.
func (ctx *copyCtx) planRef() *atomic.Pointer[planTable] {
	if ctx.fieldTags != nil {
		return &ctx.fieldTags.table
	}
	return &plans
}

// cachedPlan returns a published plan, only while the generation this call started in lasts.
func (ctx *copyCtx) cachedPlan(key planKey) *tableEntry {
	t := plans.Load()
	if t.gen != ctx.planGen {
		return nil
	}
	if ctx.fieldTags != nil {
		if t = ctx.fieldTags.table.Load(); t == nil || t.gen != ctx.planGen {
			return nil
		}
	}
	return t.get(key)
}
