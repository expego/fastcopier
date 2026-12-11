module github.com/expego/fastcopier/cmd/fastcopier-gen

go 1.27

// The generator uses golang.org/x/tools/go/packages for type-aware package
// loading, plus the Go standard library (go/parser, go/types, etc.).

require golang.org/x/tools v0.54.0

require (
	golang.org/x/mod v0.44.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
)
