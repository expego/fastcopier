package genrt

import (
	"maps"

	"github.com/expego/fastcopier"
)

// CopyFlat copies src, whose elements hold no references, into dst's array if reuse is set and it fits, else into a new one.
func CopyFlat[S ~[]E, E any](dst *S, src S, reuse bool) {
	switch {
	case src == nil:
		*dst = nil
	case reuse && *dst != nil && cap(*dst) >= len(src):
		*dst = (*dst)[:len(src)]
		copy(*dst, src)
	default:
		to := make(S, len(src))
		copy(to, src)
		*dst = to
	}
}

// MakeSlice returns s resized to n elements if reuse is set and its array fits, else a new slice.
func MakeSlice[S ~[]E, E any](s S, n int, reuse bool) S {
	if reuse && s != nil && cap(s) >= n {
		return s[:n]
	}
	return make(S, n)
}

// CloneMap returns a copy of m, whose keys and values hold no references.
func CloneMap[M ~map[K]V, K comparable, V any](m M) M { return maps.Clone(m) }

// ClonePtr returns a pointer to a copy of *p, which holds no references.
func ClonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// CopyMap fills a new dst map from src, whose keys hold no references; track adds the cycle handling of EnterMap.
func CopyMap[M ~map[K]V, K comparable, V any](c *fastcopier.Context, dst *M, src M, track bool) error {
	var skip bool
	var err error
	if track {
		skip, err = EnterMap(c, src)
	}
	if err != nil {
		return err
	}
	if skip || src == nil {
		*dst = nil
		return nil
	}
	to := make(M, len(src))
	for k, v := range src {
		var val V
		if err := copyInto(c, &val, &v); err != nil {
			return err
		}
		to[k] = val
	}
	*dst = to
	if track {
		LeaveMap(c, src)
	}
	return nil
}
