package fastcopier

import (
	"fmt"
	"reflect"
	"testing"
	"time"
)

var unexpWhen = time.Date(2020, 1, 2, 3, 4, 5, 6, time.UTC)

type unexpEvent struct {
	When time.Time
	At   *time.Time
	P    *int
	Log  []time.Time
	ByID map[string]time.Time
}

type unexpEventTagged struct {
	When time.Time `fastcopier:"when"`
	Name string
}

func TestCopy_TimeTimeIsCopied(t *testing.T) {
	at, n := unexpWhen.Add(time.Hour), 1
	src := unexpEvent{When: unexpWhen, At: &at, P: &n, Log: []time.Time{unexpWhen}, ByID: map[string]time.Time{"a": unexpWhen}}

	var dst unexpEvent
	mustCopy(t, &dst, &src)
	if !dst.When.Equal(unexpWhen) || dst.At == nil || !dst.At.Equal(at) || dst.At == src.At ||
		len(dst.Log) != 1 || !dst.Log[0].Equal(unexpWhen) || !dst.ByID["a"].Equal(unexpWhen) {
		t.Errorf("dst = %+v", dst)
	}

	var root time.Time
	mustCopy(t, &root, &unexpWhen)
	if !root.Equal(unexpWhen) {
		t.Errorf("root time = %v", root)
	}

	var tagged unexpEventTagged
	mustCopy(t, &tagged, &unexpEventTagged{When: unexpWhen, Name: "x"})
	if !tagged.When.Equal(unexpWhen) {
		t.Errorf("tagged.When = %v", tagged.When)
	}

	clone, err := Clone(src)
	if err != nil || !clone.When.Equal(unexpWhen) {
		t.Errorf("Clone: %v %v", clone.When, err)
	}
}

func TestMerge_TimeTime(t *testing.T) {
	later := unexpWhen.Add(time.Hour)
	dst := unexpEvent{When: unexpWhen}
	if err := Merge(&dst, &unexpEvent{When: later}); err != nil || !dst.When.Equal(later) {
		t.Errorf("non-zero src: When = %v, err %v", dst.When, err)
	}
	if err := Merge(&dst, &unexpEvent{}); err != nil || !dst.When.Equal(later) {
		t.Errorf("zero src must keep dst: When = %v, err %v", dst.When, err)
	}
	root := unexpWhen
	if err := Merge(&root, &time.Time{}); err != nil || !root.Equal(unexpWhen) {
		t.Errorf("zero root src must keep dst: %v, err %v", root, err)
	}
}

type unexpMixed struct {
	Name   string
	Tags   []string
	secret int
	ref    []int
}

type unexpMixedRenamed struct {
	Name   string `fastcopier:"name"`
	Tags   []string
	secret int
	ref    []int
}

type unexpMixedSkip struct {
	Name   string
	Skip   int `fastcopier:"-"`
	secret int
}

type unexpOther struct {
	Name   string
	secret int
}

func TestCopy_UnexportedFieldsSameTypeCarriedOver(t *testing.T) {
	ref := []int{1}
	t.Run("untagged", func(t *testing.T) {
		src := unexpMixed{Name: "n", Tags: []string{"a"}, secret: 7, ref: ref}
		var dst unexpMixed
		mustCopy(t, &dst, &src)
		if dst.secret != 7 || len(dst.ref) != 1 || &dst.ref[0] != &ref[0] {
			t.Errorf("unexported not carried over (refs shared by design): %+v", dst)
		}
		if &dst.Tags[0] == &src.Tags[0] {
			t.Error("exported slice must still be deep-copied")
		}
	})
	t.Run("renaming tag does not change the result", func(t *testing.T) {
		src := unexpMixedRenamed{Name: "n", Tags: []string{"a"}, secret: 7, ref: ref}
		var dst unexpMixedRenamed
		mustCopy(t, &dst, &src)
		if dst.Name != "n" || dst.secret != 7 || len(dst.ref) != 1 {
			t.Errorf("dst = %+v", dst)
		}
		if &dst.Tags[0] == &src.Tags[0] {
			t.Error("exported slice must still be deep-copied")
		}
	})
	t.Run("slice and nested elements", func(t *testing.T) {
		src := []unexpMixed{{Name: "n", secret: 7}}
		var dst []unexpMixed
		mustCopy(t, &dst, &src)
		if dst[0].secret != 7 {
			t.Errorf("dst = %+v", dst)
		}
	})
}

type unexpTags struct{ Tags []string }
type unexpTags2 struct{ Tags []string }

// An exported field is copied deeply even when no key or selector reaches it.
func TestCopy_HiddenExportedFieldsAreNotShared(t *testing.T) {
	type embed struct{ unexpTags }
	type ambiguous struct {
		unexpTags
		unexpTags2
	}
	type sameKey struct {
		A, B   []string `fastcopier:"x"`
		secret int
	}
	a, b := []string{"a"}, []string{"b"}
	for _, src := range []any{&embed{unexpTags{a}}, &ambiguous{unexpTags{a}, unexpTags2{b}}, &sameKey{a, b, 1}} {
		a[0], b[0] = "a", "b"
		dst, want := reflect.New(reflect.TypeOf(src).Elem()).Interface(), fmt.Sprint(src)
		mustCopy(t, dst, src)
		if a[0], b[0] = "X", "X"; fmt.Sprint(dst) != want {
			t.Errorf("%T: dst = %v, want %v", src, dst, want)
		}
	}
	dst := embed{unexpTags{b}}
	if err := Merge(&dst, &embed{}); err != nil || len(dst.Tags) != 1 {
		t.Errorf("Merge of a zero src: %+v, %v", dst, err)
	}
}

func TestCopy_UnexportedFieldsLeftUntouched(t *testing.T) {
	t.Run("Merge", func(t *testing.T) {
		dst := unexpMixed{secret: 1}
		if err := Merge(&dst, &unexpMixed{Name: "n", secret: 7}); err != nil {
			t.Fatal(err)
		}
		if dst.Name != "n" || dst.secret != 1 {
			t.Errorf("dst = %+v", dst)
		}
	})
	t.Run("WithFields", func(t *testing.T) {
		dst := unexpMixed{secret: 1}
		if err := Copy(&dst, &unexpMixed{Name: "n", secret: 7}, WithFields("Name")); err != nil {
			t.Fatal(err)
		}
		if dst.Name != "n" || dst.secret != 1 {
			t.Errorf("dst = %+v", dst)
		}
	})
	t.Run("different types", func(t *testing.T) {
		dst := unexpOther{secret: 1}
		mustCopy(t, &dst, &unexpMixed{Name: "n", secret: 7})
		if dst.Name != "n" || dst.secret != 1 {
			t.Errorf("dst = %+v", dst)
		}
	})
	t.Run("skip tag still honoured", func(t *testing.T) {
		dst := unexpMixedSkip{Skip: 5}
		mustCopy(t, &dst, &unexpMixedSkip{Name: "n", Skip: 9, secret: 7})
		if dst.Name != "n" || dst.Skip != 5 {
			t.Errorf("dst = %+v", dst)
		}
	})
}
