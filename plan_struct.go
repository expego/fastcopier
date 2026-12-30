package fastcopier

import (
	"reflect"
	"slices"
	"strings"
	"sync"
)

// structPlan copies one struct to another field by field, or whole with its reference fields fixed up.
type structPlan struct {
	tagName     string
	fields      []*fieldPlan
	deepFields  []*fieldPlan
	dstSlices   []sliceField
	srcSlices   []sliceField
	peers       []slicePeers // per dst slice; nil when the guard compares every pair
	srcNeeded   uint16       // src slices some dst slice can share an array with
	dstSize     uintptr
	srcSize     uintptr
	hasArrays   bool // dst has slices in array fields
	holdsArray  bool // dst or src has array fields, whose memory a dst slice can point into
	detachAll   bool // array fields hold too many slices to look for shared ones
	assignWhole bool
	freshOK     bool // a whole Set plus deep fix-up is exact when dst owns no reusable arrays
	pure        bool // every by-value field plan overwrites its dst fully, so stale dst content cannot leak
	dynFresh    bool // freshOK, and dst may be judged fresh at run time from its slice capacities
	finished    bool // finish has run
}

func (p *structPlan) Copy(dst, src reflect.Value, ctx *copyCtx) error {
	if ctx.guard.active || len(p.dstSlices) == 0 {
		return p.copy(dst, src, ctx)
	}
	// The outermost struct checks once which dst arrays are shared; nested copies inherit that.
	live := ctx.guardSlices(p, dst, src)
	var err error
	if live == 0 && p.dynFresh && !sameAddr(dst, src) {
		err = p.wholeFixup(dst, src, ctx) // no dst array to reuse or guard
	} else {
		err = p.copy(dst, src, ctx)
	}
	ctx.unguardSlices()
	return err
}

// freshCopier is implemented by plans that can exploit a dst known to own no reusable storage.
type freshCopier interface {
	copyFresh(dst, src reflect.Value, ctx *copyCtx) error
}

// copyFresh copies into a dst the caller just zero-allocated, skipping the overlap guard.
func (p *structPlan) copyFresh(dst, src reflect.Value, ctx *copyCtx) error {
	if !p.freshOK {
		return p.Copy(dst, src, ctx)
	}
	return p.wholeFixup(dst, src, ctx)
}

func sameAddr(dst, src reflect.Value) bool {
	return dst.CanAddr() && src.CanAddr() && dst.UnsafeAddr() == src.UnsafeAddr()
}

// wholeFixup sets dst to src, then replaces every aliased reference field with a deep copy.
func (p *structPlan) wholeFixup(dst, src reflect.Value, ctx *copyCtx) error {
	dst.Set(src)
	return p.fixup(dst, src, ctx)
}

// fixup deep-copies the reference fields of a dst that already holds a whole copy of src.
func (p *structPlan) fixup(dst, src reflect.Value, ctx *copyCtx) error {
	for _, fp := range p.deepFields {
		if fp.nested == nil {
			fieldSetZero(dst, fp.dstIndex)
		}
	}
	for _, fp := range p.deepFields {
		var err error
		if fp.nested != nil {
			err = fp.nested.fixup(dst.Field(fp.dstIndex[0]), src.Field(fp.srcIndex[0]), ctx)
		} else {
			err = fp.Copy(dst, src, ctx)
		}
		if err != nil {
			return ctx.atField(err, dst, src, fp)
		}
	}
	return nil
}

func (p *structPlan) copy(dst, src reflect.Value, ctx *copyCtx) error {
	if p.assignWhole {
		// A self-copy is complete; clearing deep fields would clear src too.
		if sameAddr(dst, src) {
			return nil
		}

		dst.Set(src)
		// The Set aliased every reference field: clear them so no plan reuses src storage.
		for _, fp := range p.deepFields {
			fieldSetZero(dst, fp.dstIndex)
		}
		for _, fp := range p.deepFields {
			if err := fp.Copy(dst, src, ctx); err != nil {
				return ctx.atField(err, dst, src, fp)
			}
		}
		return nil
	}

	for _, fp := range p.fields {
		switch fp.op {
		case opSet:
			setPlain(dst.Field(fp.dstIndex[0]), src.Field(fp.srcIndex[0]))
			continue
		case opTyped:
			fp.typed(dst.Field(fp.dstIndex[0]), src.Field(fp.srcIndex[0]), fp.dstNilOnZero)
			continue
		}
		if err := fp.Copy(dst, src, ctx); err != nil {
			return ctx.atField(err, dst, src, fp)
		}
	}
	return nil
}

func (p *structPlan) init(ctx *copyCtx, dstType, srcType reflect.Type) error {
	p.tagName = ctx.effectiveTagName()
	dst := parseStructFields(dstType, p.tagName, false, ctx.virtualTags(dstType, srcType))
	src := parseStructFields(srcType, p.tagName, false, nil)

	p.fields = make([]*fieldPlan, 0, len(dst.list))
	whole := canAssignWholeStruct(ctx, dstType, srcType, p.tagName)
	p.initSlices(dstType, srcType, whole)
	p.assignWhole = whole && (len(p.dstSlices) == 0 || hasUnexported(dstType))
	// Tagged types and slices in arrays stay field by field: key shadowing and array-element reuse are not modelled.
	p.freshOK = p.assignWhole || (whole &&
		!typeHasTag(dstType, p.tagName) && !p.hasArrays)

	// The mask selects this struct's fields only, so their plans are built without it.
	mask, restore := ctx.suspendMask()
	defer restore()
	if mask != nil {
		if err := checkMask(mask, dstType, srcType, src, dst); err != nil {
			return err
		}
	}
	for _, sm := range src.list {
		if err := p.initField(ctx, &dst, &src, sm.key, mask); err != nil {
			return err
		}
	}

	if whole && dst.hidden {
		if err := p.addHiddenFields(ctx, dstType, nil); err != nil {
			return err
		}
	}

	for _, dm := range dst.list {
		if dm.required && !dm.isCopied() {
			return newRequiredFieldError(dstType, dm.field.Name)
		}
	}
	for _, dm := range dst.lost {
		if !whole && !dm.isCopied() {
			return newRequiredFieldError(dstType, dm.field.Name)
		}
	}
	return nil
}

// initSlices lists the slices the guard compares and which pairs of them can share an array.
func (p *structPlan) initSlices(dstType, srcType reflect.Type, whole bool) {
	p.dstSize, p.srcSize = dstType.Size(), srcType.Size()
	p.dstSlices = collectSlices(dstType, nil, false, nil, &p.holdsArray)
	p.srcSlices = collectSlices(srcType, nil, false, nil, &p.holdsArray)
	inArray, outside := func(f sliceField) bool { return f.inArray }, func(f sliceField) bool { return !f.inArray }
	p.hasArrays = slices.ContainsFunc(p.dstSlices, inArray)
	p.detachAll = p.hasArrays && len(p.dstSlices) > arraySlicesMax ||
		len(p.srcSlices) > arraySlicesMax && slices.ContainsFunc(p.srcSlices, inArray)
	// Slice fields copied field by field keep dst's arrays for reuse; a whole Set would replace them.
	if whole && !slices.ContainsFunc(p.dstSlices, outside) {
		p.dstSlices = nil // slices in arrays alone are not worth losing the whole Set, after which none is reused
	}
	if n := len(p.dstSlices); n > 0 && n <= guardSlicesMax && len(p.srcSlices) <= guardSlicesMax {
		p.peers, p.srcNeeded = peersOf(p.dstSlices, p.srcSlices)
	}
}

// initField plans the copy of one src field key, skipping masked, unexported or already planned pairs.
func (p *structPlan) initField(ctx *copyCtx, dst, src *structFields, key string, mask map[string]struct{}) error {
	if !selected(mask, key) {
		return nil
	}

	sm, dm := src.byKey[key], dst.byKey[key]
	if sm == nil || !sm.field.IsExported() {
		return nil
	}
	if dm != nil && dm.parent != nil {
		// Copied whole, the embedded struct would overwrite its promoted fields, so it goes first.
		if err := p.initField(ctx, dst, src, dm.parent.key, mask); err != nil {
			return err
		}
	}
	if dm == nil || dm.isMatched() || !dm.field.IsExported() {
		if sm.required && !sm.isCopied() {
			return newRequiredFieldError(src.typ, sm.field.Name)
		}
		return nil
	}

	fp, err := p.buildFieldPlan(ctx, dst.typ, src.typ, dm, sm)
	if err != nil {
		return err
	}
	fp.op = directOp(ctx, fp)
	p.fields = append(p.fields, fp)
	if p.freshOK && fp.elem != nil {
		p.deepFields = append(p.deepFields, fp)
	}
	dm.setCopied(sm.field.Type, p.tagName, nil)
	virtual := ctx.virtualTags(derefType(dm.field.Type), derefType(sm.field.Type))
	sm.setCopied(dm.field.Type, p.tagName, virtual)
	dm.keepOwnKeys(virtual, p.tagName)
	return nil
}

// addHiddenFields plans the exported fields no key reaches (shadowed, ambiguous); a whole Set already copied the flat ones.
func (p *structPlan) addHiddenFields(ctx *copyCtx, t reflect.Type, parent []int) error {
	for i := range t.NumField() {
		sf, index := t.Field(i), append(slices.Clone(parent), i)
		planned := func(fp *fieldPlan) bool { return slices.Equal(fp.dstIndex, index) }
		switch {
		case p.assignWhole && ctx.plainFlat(sf.Type) || slices.ContainsFunc(p.fields, planned):
		case sf.IsExported():
			m := &fieldMeta{field: &sf, index: index}
			applyTag(m, p.tagName, nil)
			fp, err := p.buildFieldPlan(ctx, t, t, m, m)
			if err != nil {
				return err
			}
			if p.assignWhole {
				p.deepFields = append(p.deepFields, fp)
			} else {
				p.fields = append(p.fields, fp)
			}
		case sf.Anonymous && sf.Type.Kind() == reflect.Struct:
			if err := p.addHiddenFields(ctx, sf.Type, index); err != nil {
				return err
			}
		}
	}
	return nil
}

// finish notes which reference fields may be fixed up in place and whether any sees stale dst.
// It runs once the whole build is done, as init can meet the stand-in of a plan that is not.
func (p *structPlan) finish() {
	if p.finished {
		return
	}
	p.finished, p.pure = true, true
	for _, fp := range p.deepFields {
		elem := realPlan(fp.elem)
		if sp, ok := elem.(*structPlan); ok {
			sp.finish()
			if sp.freshOK && len(fp.dstIndex) == 1 && len(fp.srcIndex) == 1 {
				fp.nested = sp
			}
		}
		p.pure = p.pure && staleSafe(elem)
	}
	p.pure = p.pure || p.assignWhole
	p.dynFresh = p.freshOK && p.pure
}

// staleSafe reports whether p overwrites a by-value field regardless of what dst held before.
func staleSafe(p plan) bool {
	switch q := p.(type) {
	case assignPlan, opaquePlan, *ptrPlan, *mapPlan, *ifaceDstPlan:
		return true
	case *slicePlan:
		return q.empty.IsValid() || q.bulkCopy // only a slice dst has an empty value
	case *structPlan:
		return q.pure
	}
	return false
}

// canAssignWholeStruct reports whether one whole-struct Set plus deep copies of heap fields is correct.
// Only the Set carries unexported fields over; renaming tags match a type to itself, but skip tags must be honoured.
func canAssignWholeStruct(ctx *copyCtx, dstType, srcType reflect.Type, tagName string) bool {
	if dstType != srcType ||
		ctx.skipZeroFields ||
		ctx.fieldMask != nil {
		return false
	}
	return !typeHasSkipTag(srcType, tagName)
}

// hasUnexported reports whether t has an unexported field, which only a whole-struct Set copies.
func hasUnexported(t reflect.Type) bool {
	for field := range t.Fields() {
		if !field.IsExported() {
			return true
		}
	}
	return false
}

// isOpaqueStruct reports whether t is a struct with fields, none of them exported or promoted from an embedded struct.
func isOpaqueStruct(t reflect.Type) bool { return t.NumField() > 0 && !hasSettableField(t) }

func hasSettableField(t reflect.Type) bool {
	for field := range t.Fields() {
		if field.IsExported() || field.Anonymous && field.Type.Kind() == reflect.Struct && hasSettableField(field.Type) {
			return true
		}
	}
	return false
}

// typeHasTag reports whether t, looking through pointers and arrays, has a struct field carrying tagName.
func typeHasTag(t reflect.Type, tagName string) bool {
	return cachedFindTag(tagQuery{t, tagName, false})
}

// typeHasSkipTag reports whether t, looking through pointers and arrays, has a field tagged to be skipped.
func typeHasSkipTag(t reflect.Type, tagName string) bool {
	return cachedFindTag(tagQuery{t, tagName, true})
}

type tagQuery struct {
	t        reflect.Type
	tagName  string
	skipOnly bool
}

var tagCache sync.Map // tagQuery -> bool

func cachedFindTag(q tagQuery) bool {
	if v, ok := tagCache.Load(q); ok {
		return v.(bool)
	}
	found := findTag(q.t, q.tagName, q.skipOnly, make(map[reflect.Type]bool))
	tagCache.Store(q, found)
	return found
}

// findTag searches each type once: seen keeps finished types too, as paths between types can be exponentially many.
func findTag(t reflect.Type, tagName string, skipOnly bool, seen map[reflect.Type]bool) bool {
	isStruct := t.Kind() == reflect.Struct
	if !isStruct && t.Kind() != reflect.Pointer && t.Kind() != reflect.Array || seen[t] {
		return false
	}
	seen[t] = true
	if !isStruct {
		return findTag(t.Elem(), tagName, skipOnly, seen)
	}

	for field := range t.Fields() {
		if v, ok := field.Tag.Lookup(tagName); ok {
			if name, _, _ := strings.Cut(v, ","); !skipOnly || name == "-" {
				return true
			}
		}
		if findTag(field.Type, tagName, skipOnly, seen) {
			return true
		}
	}
	return false
}

func (p *structPlan) buildFieldPlan(ctx *copyCtx, dstStructType, srcStructType reflect.Type, dm, sm *fieldMeta) (*fieldPlan, error) {
	df, sf := dm.field, sm.field

	// Same type and plain: a direct Set is a correct deep copy, no inner plan needed.
	if sf.Type == df.Type && ctx.plainCopy(sf.Type, p.tagName) {
		return ctx.makeFieldPlan(dm, sm, nil), nil
	}

	cp, err := resolvePlan(ctx, df.Type, sf.Type)
	if err != nil {
		return nil, fieldError(err, stepOf(srcStructType, *sf), stepOf(dstStructType, *df))
	}
	if ctx.ignoreNonCopyableTypes && (sm.required || dm.required) {
		if _, isSkip := cp.(skipPlan); isSkip {
			if dm.required {
				return nil, newRequiredFieldError(dstStructType, dm.field.Name)
			}
			return nil, newRequiredFieldError(srcStructType, sm.field.Name)
		}
	}
	fp := ctx.makeFieldPlan(dm, sm, cp)
	if ap, ok := cp.(*addrPlan); ok {
		fp.typed = ap.typed
	}
	// Merge writes a zero through an old pointer and keeps the entries of an old map.
	fp.early = fp.typed != nil || fp.dstNilOnZero && !ctx.skipZeroFields && emptyGivesNil(cp, df.Type, sf.Type)
	fp.byValue = df.Type.Kind() == reflect.Struct || df.Type.Kind() == reflect.Array
	return fp, nil
}

// mayCallCopier reports whether p may pass its dst struct, or one in its dst array, to a registered copier.
func mayCallCopier(p plan) bool {
	switch q := realPlan(p).(type) {
	case *derefPlan:
		return !q.endless && mayCallCopier(q.elem)
	case *slicePlan:
		return !q.empty.IsValid() && mayCallCopier(q.elem) // only a slice dst has an empty value
	case *structPlan, opaquePlan, skipPlan:
		return false
	}
	return true
}

// makeFieldPlan builds the copy step for one field pair; callers have already applied the skip and required tags.
func (ctx *copyCtx) makeFieldPlan(dm, sm *fieldMeta, cp plan) *fieldPlan {
	nils, keepStructs := ctx.nilsOnZero(dm)
	return &fieldPlan{
		elem:           cp,
		dstIndex:       dm.index,
		dstNilOnZero:   nils,
		dstKeepStructs: keepStructs,
		srcIndex:       sm.index,
	}
}

// nilsOnZero reports whether dm's field can become nil when its copied value is zero or empty.
// keepStructs is set where only the option asks for it, as that spares pointers to structs.
func (ctx *copyCtx) nilsOnZero(dm *fieldMeta) (nils, keepStructs bool) {
	if dm.nilOnZero {
		return true, false
	}
	t := dm.field.Type
	if !ctx.nilOnZero || dm.keepZero || nillableKinds&(1<<t.Kind()) == 0 {
		return false, false
	}
	// A pointer straight to a struct is never nil'ed, so it needs no check during the copy.
	return t.Kind() != reflect.Pointer || !hasSettableFields(t.Elem()), true
}

// hasSettableFields reports whether t is a struct that is more than one opaque value.
func hasSettableFields(t reflect.Type) bool { return t.Kind() == reflect.Struct && hasSettableField(t) }

// fieldOp names the simple copies that structPlan.copy makes itself, without a call to fieldPlan.Copy.
type fieldOp uint8

const (
	opPlan  fieldOp = iota // fieldPlan.Copy
	opSet                  // setPlain
	opTyped                // fieldPlan.typed
)

// directOp returns the op for fp; Merge must look at src first, and a promoted field can lie behind a nil pointer.
func directOp(ctx *copyCtx, fp *fieldPlan) fieldOp {
	switch {
	case ctx.skipZeroFields || len(fp.dstIndex) > 1 || len(fp.srcIndex) > 1:
		return opPlan
	case fp.typed != nil:
		return opTyped
	case fp.elem == nil && !fp.dstNilOnZero:
		return opSet
	}
	return opPlan
}

// fieldPlan copies a single src field to a dst field within their parent structs.
type fieldPlan struct {
	op             fieldOp
	elem           plan
	nested         *structPlan // by-value struct field a whole Set already copied; only its references need fixing
	dstIndex       []int
	dstNilOnZero   bool
	dstKeepStructs bool
	byValue        bool       // dst is a struct or array field
	early          bool       // typed is set, or an empty src makes dst nil without a copy
	typed          typedPtrFn // elem's native copier, called without going through elem
	srcIndex       []int
}

func (p *fieldPlan) Copy(dst, src reflect.Value, ctx *copyCtx) (err error) {
	if len(p.srcIndex) == 1 {
		src = src.Field(p.srcIndex[0])
	} else {
		src, err = src.FieldByIndexErr(p.srcIndex)
		if err != nil {
			if !ctx.skipZeroFields { // Merge keeps dst when the src side is absent
				fieldSetZero(dst, p.dstIndex)
			}
			return nil //nolint:nilerr
		}
	}

	return p.store(dst, src, ctx)
}

// store copies the field value src into its field of the struct dst.
func (p *fieldPlan) store(dst, src reflect.Value, ctx *copyCtx) error {
	if ctx.skipZeroFields && src.IsZero() {
		return nil
	}

	if len(p.dstIndex) == 1 {
		dst = dst.Field(p.dstIndex[0])
	} else {
		dst = fieldByIndexInit(dst, p.dstIndex)
	}

	if p.early {
		if p.typed != nil {
			p.typed(dst, src, p.dstNilOnZero)
			return nil
		}
		if isEmpty(src) {
			dst.SetZero()
			return nil
		}
	}

	if p.elem != nil {
		if p.byValue && ctx.guard.n > 0 && !sameAddr(dst, src) && mayCallCopier(p.elem) {
			ctx.detachShared(dst, nil) // a copier cannot see which dst arrays are shared
		}
		if err := p.elem.Copy(dst, src, ctx); err != nil {
			return err
		}
	} else {
		setPlain(dst, src)
	}

	if p.dstNilOnZero {
		nilOnZeroValue(dst, p.dstKeepStructs)
	}
	return nil
}

// emptyGivesNil reports whether p copies every empty src, see isEmpty, to a zero or empty dst without an error.
func emptyGivesNil(p plan, dstType, srcType reflect.Type) bool {
	switch q := p.(type) {
	case *addrPlan:
		return keepsKind(q.elem, dstType.Elem(), srcType)
	case *ptrPlan:
		return !q.share && keepsKind(q.elem, dstType.Elem(), srcType.Elem()) // a shared copy must go into the memo
	case *mapPlan:
		return true
	case *slicePlan:
		return srcType.Kind() == reflect.Slice
	}
	return false
}

// isEmpty reports whether src is zero, points to a zero value or has no elements.
func isEmpty(src reflect.Value) bool {
	switch src.Kind() { //nolint:exhaustive
	case reflect.Pointer:
		return src.IsNil() || src.Elem().IsZero()
	case reflect.Slice, reflect.Map:
		return src.Len() == 0
	}
	return src.IsZero()
}
