// Package fuzzref is test support for the differential fuzz tests: a slow reference deep copy,
// a canonical value dump and a mutator. It must never import fastcopier.
package fuzzref

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
)

// Ref returns a deep copy of v with fastcopier's documented same-type Copy semantics:
// exported fields are deep-copied; unexported fields travel with the whole struct and stay shared.
func Ref(v any) any {
	rv := reflect.ValueOf(v)
	out := reflect.New(rv.Type()).Elem()
	ref(out, rv)
	return out.Interface()
}

func ref(dst, src reflect.Value) {
	switch src.Kind() {
	case reflect.Pointer:
		if src.IsNil() {
			return
		}
		n := reflect.New(src.Type().Elem())
		ref(n.Elem(), src.Elem())
		dst.Set(n)
	case reflect.Slice:
		if src.IsNil() {
			return
		}
		s := reflect.MakeSlice(src.Type(), src.Len(), src.Len())
		for i := 0; i < src.Len(); i++ {
			ref(s.Index(i), src.Index(i))
		}
		dst.Set(s)
	case reflect.Array:
		for i := 0; i < src.Len(); i++ {
			ref(dst.Index(i), src.Index(i))
		}
	case reflect.Map:
		if src.IsNil() {
			return
		}
		m := reflect.MakeMapWithSize(src.Type(), src.Len())
		for it := src.MapRange(); it.Next(); {
			k := reflect.New(src.Type().Key()).Elem()
			ref(k, it.Key())
			e := reflect.New(src.Type().Elem()).Elem()
			ref(e, it.Value())
			m.SetMapIndex(k, e)
		}
		dst.Set(m)
	case reflect.Interface:
		if src.IsNil() {
			return
		}
		in := src.Elem()
		n := reflect.New(in.Type()).Elem()
		ref(n, in)
		dst.Set(n)
	case reflect.Struct:
		dst.Set(src)
		for i := 0; i < src.NumField(); i++ {
			if src.Type().Field(i).IsExported() {
				ref(dst.Field(i), src.Field(i))
			}
		}
	default:
		dst.Set(src)
	}
}

// Opts selects the Dump flavour.
type Opts struct {
	Cap   bool // also dump slice capacity beyond len
	Graph bool // label pointers by first visit and skip unexported fields
}

type ptrKey struct {
	p uintptr
	t reflect.Type
	n int // length of a slice or map, 0 for a pointer
}

type dumper struct {
	o      Opts
	sb     strings.Builder
	labels map[ptrKey]int
	path   map[ptrKey]bool
}

// Dump renders v canonically, reading unexported fields too (except in Graph mode).
func Dump(v any, o Opts) string {
	d := &dumper{o: o, labels: map[ptrKey]int{}, path: map[ptrKey]bool{}}
	d.val(reflect.ValueOf(v))
	return d.sb.String()
}

func (d *dumper) val(v reflect.Value) {
	switch v.Kind() {
	case reflect.Bool:
		fmt.Fprintf(&d.sb, "%t", v.Bool())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		fmt.Fprintf(&d.sb, "%d", v.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		fmt.Fprintf(&d.sb, "u%d", v.Uint())
	case reflect.Float32, reflect.Float64:
		fmt.Fprintf(&d.sb, "%g", v.Float())
	case reflect.String:
		fmt.Fprintf(&d.sb, "%q", v.String())
	case reflect.Pointer:
		d.ptr(v)
	case reflect.Interface:
		if v.IsNil() {
			d.sb.WriteString("nil")
			return
		}
		fmt.Fprintf(&d.sb, "<%s>", v.Elem().Type())
		d.val(v.Elem())
	case reflect.Slice, reflect.Map:
		d.aggregate(v)
	case reflect.Array:
		d.elems(v, v.Len())
	case reflect.Struct:
		d.structv(v)
	case reflect.Chan, reflect.Func, reflect.UnsafePointer:
		fmt.Fprintf(&d.sb, "%s(nil=%t)", v.Kind(), v.IsNil())
	default:
		fmt.Fprintf(&d.sb, "?%s", v.Kind())
	}
}

func (d *dumper) ptr(v reflect.Value) {
	if v.IsNil() {
		d.sb.WriteString("nil")
		return
	}
	k := ptrKey{p: v.Pointer(), t: v.Type()}
	if d.o.Graph {
		if i, ok := d.labels[k]; ok {
			fmt.Fprintf(&d.sb, "@%d", i)
			return
		}
		i := len(d.labels)
		d.labels[k] = i
		fmt.Fprintf(&d.sb, "&%d:", i)
		d.val(v.Elem())
		return
	}
	if d.path[k] {
		d.sb.WriteString("@cycle")
		return
	}
	d.path[k] = true
	d.sb.WriteString("&")
	d.val(v.Elem())
	delete(d.path, k)
}

// aggregate marks a slice or map that holds itself, which needs no pointer.
func (d *dumper) aggregate(v reflect.Value) {
	if !v.IsNil() {
		k := ptrKey{v.Pointer(), v.Type(), v.Len()}
		if d.path[k] {
			d.sb.WriteString("@cycle")
			return
		}
		d.path[k] = true
		defer delete(d.path, k)
	}
	if v.Kind() == reflect.Map {
		d.mapv(v)
		return
	}
	d.slice(v)
}

func (d *dumper) slice(v reflect.Value) {
	if v.IsNil() {
		d.sb.WriteString("nil")
		return
	}
	d.elems(v, v.Len())
	if d.o.Cap && v.Cap() > v.Len() {
		d.sb.WriteString("|")
		d.elems(v.Slice(0, v.Cap()).Slice(v.Len(), v.Cap()), v.Cap()-v.Len())
	}
}

func (d *dumper) elems(v reflect.Value, n int) {
	d.sb.WriteString("[")
	for i := range n {
		if i > 0 {
			d.sb.WriteString(" ")
		}
		d.val(v.Index(i))
	}
	d.sb.WriteString("]")
}

func (d *dumper) mapv(v reflect.Value) {
	if v.IsNil() {
		d.sb.WriteString("nil")
		return
	}
	d.sb.WriteString("map{")
	keys := v.MapKeys()
	sort.Slice(keys, func(i, j int) bool { return keyStr(keys[i]) < keyStr(keys[j]) })
	for _, k := range keys {
		d.sb.WriteString(keyStr(k))
		d.sb.WriteString(":")
		d.val(v.MapIndex(k))
		d.sb.WriteString(" ")
	}
	d.sb.WriteString("}")
}

func keyStr(k reflect.Value) string {
	d := &dumper{labels: map[ptrKey]int{}, path: map[ptrKey]bool{}}
	d.val(k)
	return d.sb.String()
}

func (d *dumper) structv(v reflect.Value) {
	d.sb.WriteString("{")
	for i := 0; i < v.NumField(); i++ {
		f := v.Type().Field(i)
		if d.o.Graph && !f.IsExported() {
			continue
		}
		d.sb.WriteString(f.Name)
		d.sb.WriteString("=")
		d.val(v.Field(i))
		d.sb.WriteString(" ")
	}
	d.sb.WriteString("}")
}

// Pointers lists every pointer reachable from v through exported paths.
func Pointers(v any) map[uintptr]struct{} {
	out := map[uintptr]struct{}{}
	walkPtrs(reflect.ValueOf(v), out, map[ptrKey]bool{})
	return out
}

func walkPtrs(v reflect.Value, out map[uintptr]struct{}, seen map[ptrKey]bool) {
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			return
		}
		k := ptrKey{p: v.Pointer(), t: v.Type()}
		if seen[k] {
			return
		}
		seen[k] = true
		out[v.Pointer()] = struct{}{}
		walkPtrs(v.Elem(), out, seen)
	case reflect.Interface:
		if !v.IsNil() {
			walkPtrs(v.Elem(), out, seen)
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			walkPtrs(v.Index(i), out, seen)
		}
	case reflect.Map:
		for it := v.MapRange(); it.Next(); {
			walkPtrs(it.Value(), out, seen)
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				walkPtrs(v.Field(i), out, seen)
			}
		}
	}
}

// Scribble mutates every exported, deep-copied location reachable from the pointer v.
func Scribble(v any) {
	scribble(reflect.ValueOf(v), map[ptrKey]bool{})
}

func scribble(v reflect.Value, seen map[ptrKey]bool) {
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			return
		}
		k := ptrKey{p: v.Pointer(), t: v.Type()}
		if seen[k] {
			return
		}
		seen[k] = true
		scribble(v.Elem(), seen)
	case reflect.Interface:
		if v.IsNil() {
			return
		}
		switch e := v.Elem(); e.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Map:
			scribble(e, seen)
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				scribble(v.Field(i), seen)
			}
		}
	case reflect.Slice:
		scribbleElems(v, seen)
	case reflect.Array:
		if v.CanAddr() {
			scribbleElems(v, seen)
		}
	case reflect.Map:
		scribbleMap(v, seen)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if v.CanSet() {
			v.SetInt(v.Int() + 7919)
		}
	case reflect.String:
		if v.CanSet() {
			v.SetString(v.String() + "!")
		}
	case reflect.Bool:
		if v.CanSet() {
			v.SetBool(!v.Bool())
		}
	}
}

func scribbleElems(v reflect.Value, seen map[ptrKey]bool) {
	for i := 0; i < v.Len(); i++ {
		scribble(v.Index(i), seen)
	}
}

func scribbleMap(v reflect.Value, seen map[ptrKey]bool) {
	if v.IsNil() {
		return
	}
	for _, k := range v.MapKeys() {
		e := reflect.New(v.Type().Elem()).Elem()
		e.Set(v.MapIndex(k))
		scribble(e, seen)
		v.SetMapIndex(k, e)
	}
	if v.Type().Key().Kind() == reflect.String {
		v.SetMapIndex(reflect.ValueOf("scribbled").Convert(v.Type().Key()), reflect.Zero(v.Type().Elem()))
	}
}
