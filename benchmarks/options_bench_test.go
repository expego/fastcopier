package benchmarks

import (
	"reflect"
	"testing"

	fastcopier "github.com/expego/fastcopier"
	"github.com/jinzhu/copier"
)

// Rows are sub-benchmarks of BenchmarkOptions, whose slashes keep them out of the README tables
// (scripts/update-readme.py reads Benchmark<Lib>_<Scenario> only).

// Differing types, as TagsFor requires.
type (
	optNested  BenchNested
	optComplex BenchComplex
)

// gqlUser is shaped like a gqlgen model: pointer fields, and no struct tags to add.
type (
	gqlUser struct {
		ID                          *string
		Name, Email, Phone, Bio     *string
		City, Country, Status, Role *string
		Age, Logins, Level          *int
		Score                       *float64
		Active, Verified            *bool
		Address                     *gqlAddress
		Items                       []*gqlItem
	}
	gqlAddress struct{ Street, Zip *string }
	gqlItem    struct {
		SKU *string
		Qty *int
	}

	domainUser struct {
		UserID                      string
		Name, Email, Phone, Bio     string
		City, Country, Status, Role string
		Age, Logins, Level          int
		Score                       float64
		Active, Verified            bool
		Address                     domainAddress
		Items                       []domainItem
	}
	domainAddress struct{ Street, Zip string }
	domainItem    struct {
		SKU string
		Qty int
	}
)

// newDomainUser has no zero values, so WithNilOnZero yields the same result as a plain copy.
func newDomainUser() domainUser {
	return domainUser{
		UserID: "u1", Name: "John", Email: "john@example.com", Phone: "555", Bio: "bio",
		City: "Hanoi", Country: "VN", Status: "active", Role: "admin",
		Age: 30, Logins: 7, Level: 2, Score: 95.5, Active: true, Verified: true,
		Address: domainAddress{"Main St", "10000"},
		Items:   []domainItem{{"a", 1}, {"b", 2}, {"c", 3}},
	}
}

func manualGql(dst *gqlUser, src *domainUser) {
	s := *src
	*dst = gqlUser{
		ID: &s.UserID, Name: &s.Name, Email: &s.Email, Phone: &s.Phone, Bio: &s.Bio,
		City: &s.City, Country: &s.Country, Status: &s.Status, Role: &s.Role,
		Age: &s.Age, Logins: &s.Logins, Level: &s.Level, Score: &s.Score, Active: &s.Active, Verified: &s.Verified,
		Address: &gqlAddress{&s.Address.Street, &s.Address.Zip},
		Items:   make([]*gqlItem, len(s.Items)),
	}
	for i, it := range src.Items {
		dst.Items[i] = &gqlItem{&it.SKU, &it.Qty}
	}
}

// benchCopy times one way of filling a zero dst, after checking once that it gives want (nil: not checked).
func benchCopy[D any](b *testing.B, name string, want *D, fill func(dst *D) error) {
	b.Run(name, func(b *testing.B) {
		var dst D
		if err := fill(&dst); err != nil {
			b.Fatal(err)
		}
		if want != nil && !reflect.DeepEqual(dst, *want) {
			b.Fatalf("got %+v, want %+v", dst, *want)
		}
		b.ReportAllocs()
		for b.Loop() {
			var zero D
			dst = zero
			if err := fill(&dst); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// benchOptions runs one (D, S) pair under every option set; plain is what a copy without field tags gives.
func benchOptions[D, S any](b *testing.B, src *S, plain, tagged *D, tags map[string]string, fields ...string) {
	newTags := func() fastcopier.Option { return fastcopier.WithFieldTags(fastcopier.TagsFor[D, S](tags)) }
	reused, nilOnZero := newTags(), fastcopier.WithNilOnZero(true)
	for _, row := range []struct {
		name string
		want *D
		opts []fastcopier.Option
	}{
		{"Plain", plain, nil},
		{"NilOnZero", plain, []fastcopier.Option{nilOnZero}},
		{"FieldTags", tagged, []fastcopier.Option{reused}},
		{"FieldTagsNilOnZero", tagged, []fastcopier.Option{reused, nilOnZero}},
		{"Fields", nil, []fastcopier.Option{fastcopier.WithFields(fields...)}},
	} {
		benchCopy(b, row.name, row.want, func(dst *D) error { return fastcopier.Copy(dst, src, row.opts...) })
	}
	benchCopy(b, "FieldTagsPerCall", tagged, func(dst *D) error { return fastcopier.Copy(dst, src, newTags()) })
}

func BenchmarkOptions(b *testing.B) {
	b.Run("Nested", func(b *testing.B) {
		src := sharedNestedSrc()
		want := optNested(src)
		benchOptions(b, &src, &want, &want, map[string]string{"ID": "ID"}, "ID", "Tags")
	})
	b.Run("Complex", func(b *testing.B) {
		src := sharedComplexSrc()
		want := optComplex(src)
		benchOptions(b, &src, &want, &want, map[string]string{"ID": "ID"}, "ID", "Name", "Nested")
	})
	b.Run("Gql", benchGql)
}

// benchGql's rename needs field tags, so rows without them leave ID nil and copy one field fewer.
func benchGql(b *testing.B) {
	src := newDomainUser()
	var tagged gqlUser
	manualGql(&tagged, &src)
	plain := tagged
	plain.ID = nil
	benchOptions(b, &src, &plain, &tagged, map[string]string{"ID": "UserID"}, "Name", "Email", "Address", "Items")

	benchCopy(b, "Manual", &tagged, func(dst *gqlUser) error {
		manualGql(dst, &src)
		return nil
	})
	jinzhu := copier.Option{DeepCopy: true, FieldNameMapping: []copier.FieldNameMapping{
		{SrcType: domainUser{}, DstType: gqlUser{}, Mapping: map[string]string{"UserID": "ID"}},
	}}
	benchCopy(b, "JinzhuDeepCopy", &tagged, func(dst *gqlUser) error { return copier.CopyWithOption(dst, &src, jinzhu) })
}
