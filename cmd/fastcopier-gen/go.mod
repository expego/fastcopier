// Deprecated: fastcopier v0.3.0 removed generated copiers; delete *_gen.go files and keep calling fastcopier.Copy, or pin v0.2.1 of both modules.
module github.com/expego/fastcopier/cmd/fastcopier-gen

go 1.27

// The generator uses golang.org/x/tools/go/packages for type-aware package
// loading, plus the Go standard library (go/parser, go/types, etc.).

require (
	github.com/expego/fastcopier v0.2.1
	golang.org/x/tools v0.54.0
)

require (
	golang.org/x/mod v0.44.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
)
