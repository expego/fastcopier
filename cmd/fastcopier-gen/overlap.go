package main

import (
	"fmt"
	"go/types"
	"strings"
)

// maxOverlapChecks bounds the pairwise checks emitted per copier; beyond it dst slices are never reused.
const maxOverlapChecks = 64

// overlapPlan names the dst slice fields whose reuse depends on an overlap check, like the engine's slice guard.
type overlapPlan struct {
	vars   map[string]string // dst path -> variable name
	checks map[string]string // dst path -> boolean expression
	order  []string          // dst paths in declaration order
	used   map[string]bool
	never  bool // too many checks: never reuse
}

// slicePaths lists every slice field reachable from t through struct values, as selector paths.
func slicePaths(t types.Type, prefix string) []string {
	st, ok := t.Underlying().(*types.Struct)
	if !ok {
		return nil
	}
	var out []string
	for i := 0; i < st.NumFields(); i++ {
		f := st.Field(i)
		if f.Name() == "_" {
			continue
		}
		path := f.Name()
		if prefix != "" {
			path = prefix + "." + path
		}
		switch f.Type().Underlying().(type) {
		case *types.Slice:
			out = append(out, path)
		case *types.Struct:
			out = append(out, slicePaths(f.Type(), path)...)
		}
	}
	return out
}

func newOverlapPlan(dst, src types.Type) *overlapPlan {
	dp, sp := slicePaths(dst, ""), slicePaths(src, "")
	p := &overlapPlan{vars: map[string]string{}, checks: map[string]string{}, used: map[string]bool{}}
	if len(dp)*(len(dp)+len(sp)) > maxOverlapChecks {
		p.never = true
		return p
	}
	for i, d := range dp {
		var parts []string
		for _, s := range sp {
			parts = append(parts, fmt.Sprintf("fastcopier.SlicesOverlap(dst.%s, src.%s)", d, s))
		}
		for j, o := range dp {
			if j != i {
				parts = append(parts, fmt.Sprintf("fastcopier.SlicesOverlap(dst.%s, dst.%s)", d, o))
			}
		}
		if len(parts) == 0 {
			continue
		}
		p.order = append(p.order, d)
		p.vars[d] = fmt.Sprintf("ov%d", i)
		p.checks[d] = fmt.Sprintf("cap(dst.%s) > 0 && (%s)", d, strings.Join(parts, " || "))
	}
	return p
}

// expr returns the overlap condition for a dst slice path, marking its variable used.
func (p *overlapPlan) expr(dstPath string) string {
	if p.never {
		return "true"
	}
	v, ok := p.vars[dstPath]
	if !ok {
		return "false" // reached through a pointer: that copier guards its own struct
	}
	p.used[dstPath] = true
	return v
}

// prelude declares the variables the copy lines used, computed before any dst slice is rewritten.
func (p *overlapPlan) prelude() []string {
	var out []string
	for _, d := range p.order {
		if p.used[d] {
			out = append(out, fmt.Sprintf("%s := %s", p.vars[d], p.checks[d]))
		}
	}
	return out
}
