package gentest

import (
	"testing"

	fastcopier "github.com/expego/fastcopier"
)

type twinHiddenBase struct{ ID int }

type twinHiddenEmbed struct {
	*twinHiddenBase
	X int
}

// The generator leaves types with unexported fields to the engine, so both copies behave the same.
func TestHiddenEmbedMatchesReflection(t *testing.T) {
	gen := HiddenEmbed{hiddenBase: &hiddenBase{ID: 9}, X: 1}
	if err := fastcopier.Copy(&gen, &HiddenEmbed{hiddenBase: &hiddenBase{ID: 5}, X: 2}); err != nil {
		t.Fatal(err)
	}
	refl := twinHiddenEmbed{twinHiddenBase: &twinHiddenBase{ID: 9}, X: 1}
	if err := fastcopier.Copy(&refl, &twinHiddenEmbed{twinHiddenBase: &twinHiddenBase{ID: 5}, X: 2}); err != nil {
		t.Fatal(err)
	}
	if gen.ID != refl.ID || gen.X != refl.X {
		t.Errorf("generated (ID=%d X=%d) != reflection (ID=%d X=%d)", gen.ID, gen.X, refl.ID, refl.X)
	}
}

// A nil unexported embedded pointer must not panic the generated copier.
func TestHiddenEmbedNilPointer(t *testing.T) {
	var dst HiddenEmbed
	if err := fastcopier.Copy(&dst, &HiddenEmbed{X: 3}); err != nil || dst.X != 3 {
		t.Errorf("err=%v dst.X=%d, want nil/3", err, dst.X)
	}
}
