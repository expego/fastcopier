# Contributing to FastCopier

File layout: [ARCHITECTURE.md](ARCHITECTURE.md#files).

## Setup and Commands

You need Go 1.27 or later for all three modules. The root module must stay free of external dependencies.

```bash
git clone https://github.com/expego/fastcopier.git
cd fastcopier

go vet ./...
go test ./...                            # root module
go test -tags fastcopier_no_gen ./...    # reflection engine only, without generated copiers
go test -race ./...                      # when your change can create a data race; CI always runs it
go test -cover ./...

cd cmd/fastcopier-gen && go test ./...   # code generator, a separate module
```

## Guidelines

### Code style

- Match the style of the surrounding code.
- Do not add allocations on hot paths, such as boxing into an interface or an extra map.
- Add or remove comments only where your change needs it.

### Tests

- Every new feature or bug fix needs a test, in a `*_test.go` file next to the code.
- Most root tests, also those of the public API, are in `package fastcopier`. The `Example*` functions and some API
  tests are in `package fastcopier_test`.
- Core logic keeps at least 80% statement coverage.
- Behaviour that generated copiers share with the engine needs a parity test in `internal/gentest`. Tests there that
  call generated functions carry `//go:build !fastcopier_no_gen`; keep engine-only tests buildable under that tag.

### Adding a plan for a new type pair

1. Implement the unexported `plan` interface (`Copy(dst, src reflect.Value, ctx *Context) error`).
2. If the plan has nested plans, build them in an `init(ctx *Context, dstType, srcType reflect.Type) error` method.
3. Return the plan from `newPlan` in `engine.go`, which picks a plan by the kinds of the two types.
4. Add the plan to `inspectPlan` in `inspect.go`, so that `Inspect` shows it.

### Performance

If your change touches a hot path (struct or slice copy, plan lookup, cycle checks), run the benchmarks before and
after, with and without `-tags fastcopier_no_gen`, and put both results in the pull request:

```bash
cd benchmarks
go test -run='^$' -bench='BenchmarkFastCopier|BenchmarkClone' -benchmem -benchtime=1s -count=5
```

Add `-tags fastcopier_no_gen` to measure the reflection engine alone. CI regenerates the README tables
(`scripts/update-readme.py`), so do not edit them by hand; `docs/BENCHMARKS.md` is a dated snapshot.

## Pull Requests

Branch from `master`. Before you open the pull request, run the [commands above](#setup-and-commands). Say what the
change does and why.

## Reporting Bugs

Open an issue with the output of `go version`, a minimal reproducer (best as a failing test), and the expected and
actual behaviour. Report security issues as described in [SECURITY.md](SECURITY.md).
