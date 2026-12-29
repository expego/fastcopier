package fastcopier

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
)

func TestCopy_EmbeddedPromotion(t *testing.T) {
	type Base struct{ ID, N int }
	type Other struct{ ID, Extra int }
	type Mid struct {
		Base
		ID int
	}
	type Mid2 struct{ Base }
	type Renamed struct {
		Num int `fastcopier:"ID"`
	}
	type skipped struct {
		Base
		ID int `fastcopier:"-"`
	}
	type partBase struct {
		Other `fastcopier:"Base"`
		N     int
	}
	type X struct{ X int }
	type flat struct{ ID, N, Extra int }
	type whole struct {
		N    int
		Base Base
	}
	base, mid := Base{1, 2}, Mid{Base{1, 2}, 3}
	for _, tc := range []struct {
		name           string
		src, dst, want any
	}{
		{"direct beats promoted", &mid, &flat{}, &flat{ID: 3, N: 2}},
		{"shallowest wins", &struct{ Mid }{mid}, &flat{}, &flat{ID: 3, N: 2}},
		{"shallowest wins in dst", &flat{ID: 7}, &struct{ Mid }{}, &struct{ Mid }{Mid{ID: 7}}},
		{"shallowest wins from a map", map[string]int{"ID": 7}, &struct{ Mid }{}, &struct{ Mid }{Mid{ID: 7}}},
		{"shallowest wins to a map", &struct{ Mid }{mid}, &map[string]int{}, &map[string]int{"ID": 3, "N": 2}},
		{"embedded name is no map key", &struct{ X }{X{5}}, &map[string]int{}, &map[string]int{"X": 5}},
		{"same depth is ambiguous", &struct {
			Base
			Other
		}{base, Other{3, 4}}, &flat{}, &flat{N: 2, Extra: 4}},
		{"one type twice at one depth", &struct {
			Mid
			Mid2
		}{mid, Mid2{base}}, &flat{}, &flat{ID: 3}},
		{"tag beats name at one depth", &struct {
			Base
			Renamed
		}{base, Renamed{3}}, &flat{}, &flat{ID: 3, N: 2}},
		{"direct beats promoted, same type", &mid, &Mid{Base{9, 9}, 9}, &Mid{base, 3}},
		{"tag beats name in one struct", &struct {
			A int
			B int `fastcopier:"A"`
		}{1, 2}, &struct{ A int }{}, &struct{ A int }{2}},
		{"skipped field hides nothing", &skipped{base, 3}, &flat{}, &flat{ID: 1, N: 2}},
		{"whole embedded struct and its field", &struct{ Mid }{mid}, &whole{}, &whole{2, base}},
		{"field the whole embedded struct lacks", &partBase{Other{1, 4}, 5}, &struct{ Base }{}, &struct{ Base }{Base{1, 5}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mustCopy(t, tc.dst, tc.src)
			if !reflect.DeepEqual(tc.dst, tc.want) {
				t.Errorf("got %+v, want %+v", tc.dst, tc.want)
			}
		})
	}

	type Req struct {
		ID int `fastcopier:",required"`
	}
	var dst struct {
		Base
		Req
	}
	for _, src := range []any{flat{ID: 1}, map[string]int{"ID": 1}} {
		if err := Copy(&dst, src); !errors.Is(err, ErrFieldRequireCopying) {
			t.Errorf("%T to an ambiguous required field: %v", src, err)
		}
	}
	if p, err := Inspect(&whole{}, partBase{}); err != nil || fmt.Sprint(p.Skipped) != "[Other.Extra]" {
		t.Errorf("Inspect: %+v, %v; ID is copied inside Base, Extra is not", p, err)
	}
}
