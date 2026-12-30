package fastcopier

import (
	"math"
	"reflect"
	"slices"
)

const (
	watchSteps = 1 << 18 // values a Merge enters before its first look at src
	watchDepth = 1 << 16 // values entered inside each other before a full look; the stack ends at several times that
	lookShare  = 128     // a look visits this fraction of the values entered so far, to cost little
	keepMade   = 1 << 10 // new pointees remembered one by one; later ones are sampled
)

// mergeWatch ends a Merge that adds values to its own src without end, as it writes through dst pointers that src may reach.
type mergeWatch struct {
	src                       reflect.Value
	steps, maxSteps, maxDepth int
	copies                    int       // pointees made by this call
	made                      []pathKey // a sample of them; its array survives reset
	endless                   bool
}

// note remembers a pointee made by a Merge, which src can only reach by growing.
func (w *mergeWatch) note(v reflect.Value) {
	if v.Type().Elem().Size() == 0 {
		return // all zero-size values share one address, also those in src
	}
	if w.copies < keepMade || w.copies%64 == 0 {
		w.made = append(w.made, pointerKey(v))
	}
	w.copies++
}

// runaway counts one value entered by a Merge and reports whether src grows without end.
func (ctx *copyCtx) runaway() bool {
	w := &ctx.watch
	w.steps++
	if depth := ctx.depth + len(ctx.deepPath); w.steps >= w.maxSteps || depth >= w.maxDepth {
		w.look(depth)
	}
	return w.endless
}

// look searches src for what this call made. Only a growing src holds any, or nests deeper than it has values.
func (w *mergeWatch) look(depth int) {
	visits, deep := w.steps/lookShare, depth >= w.maxDepth
	if deep { // missing a loop here risks the stack
		visits = math.MaxInt
		w.maxDepth *= 2
	}
	w.maxSteps = max(w.maxSteps, 4*w.steps)
	graph := graphOf(w.src, visits)
	w.endless = deep && depth > len(graph) || slices.ContainsFunc(w.made, func(k pathKey) bool { return graph[k] })
}

// graphOf returns the pointers, maps and slices that v leads to, nearest first, found in at most the given visits.
func graphOf(v reflect.Value, visits int) map[pathKey]bool {
	graph := make(map[pathKey]bool)
	isNew := func(key pathKey) bool {
		n := len(graph)
		graph[key] = true
		return len(graph) > n
	}
	// Lists of two types can share an array, and only one of them may export what it holds.
	list := func(v reflect.Value) pathKey { return pathKey{v.Pointer(), typePtr(v.Type()), v.Len()} }
	for todo := []reflect.Value{v}; len(todo) > 0 && visits > 0; visits-- {
		v, todo = todo[0], todo[1:]
		switch v.Kind() { //nolint:exhaustive
		case reflect.Pointer, reflect.Interface:
			if !v.IsNil() && (v.Kind() == reflect.Interface || isNew(pointerKey(v))) {
				todo = append(todo, v.Elem())
			}
		case reflect.Struct:
			for i := range v.NumField() {
				// Copies do not enter unexported fields, but embedded structs can promote exported ones.
				if f := v.Field(i); scalarKinds&(1<<f.Kind()) == 0 && (f.CanInterface() || f.Kind() == reflect.Struct) {
					todo = append(todo, f)
				}
			}
		case reflect.Slice, reflect.Array:
			if isFlatType(v.Type().Elem()) || v.Kind() == reflect.Slice && !isNew(list(v)) {
				continue
			}
			for i := range min(v.Len(), visits) {
				todo = append(todo, v.Index(i))
			}
		case reflect.Map:
			for it, n := v.MapRange(), 0; n < visits && it.Next() && (n > 0 || isNew(list(v))); n++ {
				todo = append(todo, it.Key(), it.Value())
			}
		}
	}
	return graph
}
