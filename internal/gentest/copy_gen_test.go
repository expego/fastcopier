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
