//go:build !fastcopier_no_gen

package gentest_test

import (
	"testing"

	fastcopier "github.com/expego/fastcopier"

	"github.com/expego/fastcopier/internal/gentest"
)

// Nested and Complex are checked by the differential sweep. Simple and UserDTO never reach
// their generated copiers there.

func TestCopySimpleToSimple(t *testing.T) {
	src := gentest.Simple{Name: "Alice", Age: 30, Email: "alice@example.com", Score: 9.5, Active: true}
	var dst gentest.Simple
	if err := gentest.CopySimpleToSimple(&dst, &src); err != nil || dst != src {
		t.Errorf("got %+v, %v; want %+v", dst, err, src)
	}
}

// A direct call hands In to the engine, which must use the tag key the copier was generated for.
func TestCopyAltTagDirectKeepsTag(t *testing.T) {
	for range 2 { // the second call may get the first one's Context back
		dst := gentest.AltTagDst{In: gentest.AltTagIn{B: 9}}
		if err := gentest.CopyAltTagSrcToAltTagDst(&dst, &gentest.AltTagSrc{In: gentest.AltTagIn{A: 1, B: 2}}); err != nil {
			t.Fatal(err)
		}
		if want := (gentest.AltTagIn{A: 1, B: 9}); dst.In != want {
			t.Errorf("dst.In = %+v, want %+v", dst.In, want)
		}
	}
}

func TestCopyUserEntityToUserDTO(t *testing.T) {
	src := gentest.UserEntity{ID: 99, Name: "Carol", Email: "carol@example.com", Password: "secret"}
	want := gentest.UserDTO{ID: 99, Name: "Carol", Email: "carol@example.com"}
	for name, cp := range map[string]func(d *gentest.UserDTO, s *gentest.UserEntity) error{
		"direct": gentest.CopyUserEntityToUserDTO,
		"Copy":   func(d *gentest.UserDTO, s *gentest.UserEntity) error { return fastcopier.Copy(d, s) },
	} {
		var dst gentest.UserDTO
		if err := cp(&dst, &src); err != nil || dst != want {
			t.Errorf("%s: got %+v, %v; want %+v", name, dst, err, want)
		}
	}
}
