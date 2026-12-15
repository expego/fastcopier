package fastcopier

import "testing"

type MneEmbP struct{ Name string }
type mneHasEmb struct {
	*MneEmbP
	Age int
}
type mneFlatD struct {
	Name string
	Age  int
}

func TestMerge_NilEmbeddedPointerKeepsDstPromotedField(t *testing.T) {
	dst := mneFlatD{Name: "keep"}
	if err := Merge(&dst, &mneHasEmb{Age: 2}); err != nil {
		t.Fatal(err)
	}
	if dst.Name != "keep" || dst.Age != 2 {
		t.Fatalf("got %+v", dst)
	}
}
