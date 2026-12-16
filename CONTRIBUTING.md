# Contributing to FastCopier

## Project Structure

```
fastcopier/
├── fastcopier.go         # Public API: Copy, Clone, Map, Merge, MustRegister, options
├── engine.go             # Plan resolution and building, isFlatType
├── plan_table.go         # Plan table with lock-free reads, plan keys
├── plans.go              # Leaf plans, cycle tracking (path stack + map)
├── plan_typed.go         # Typed plans for flat slices and maps
├── slice_guard.go        # Overlap guard for dst slice reuse
├── plan_struct.go        # structPlan: struct to struct, field by field or whole
├── plan_slice.go         # slicePlan: slice/array copy with bulk-copy fast path
├── plan_map.go           # mapPlan: map to map
├── plan_struct_to_map.go # structToMapPlan: struct to map[string]V
├── plan_map_to_struct.go # mapToStructPlan: map[string]V to struct
├── fields.go             # Struct field parsing, tags, embedded structs
├── inspect.go            # Inspect / InspectPlan
├── register.go           # RegisterCopier and RegisterTaggedCopier
├── bridge.go             # Hooks that hand the unexported engine to genrt
├── errors.go             # Sentinel errors and CopyError
├── genrt/                # Runtime for generated code (context, cycle tracking, overlap checks, copy helpers)
├── cmd/fastcopier-gen/   # Optional CLI code generator (separate Go module)
├── benchmarks/           # Competitor benchmarks (separate Go module)
├── internal/genbridge/   # Hook variables linking package fastcopier to genrt
├── internal/gentest/     # Generated-code fixtures and parity tests
└── internal/fuzzref/     # Reference deep copy for differential fuzzing
```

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

The benchmarks against other libraries are also a separate module. Add `-tags fastcopier_no_gen` to measure the
reflection engine alone:

```bash
cd benchmarks
go test -run='^$' -bench=. -benchmem -benchtime=3s
```

CI regenerates the README tables from this output (`scripts/update-readme.py`), so do not edit them by hand.
`docs/BENCHMARKS.md` is a dated snapshot.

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
3. Return the plan from `newPlan` in `engine.go`. Plans for scalars, funcs, channels and interfaces are chosen before
   that, in `resolvePlanSlow`.
4. Add the plan to `inspectPlan` in `inspect.go`, so that `Inspect` shows it.

### Performance

If your change touches a hot path (struct or slice copy, plan lookup, cycle checks), run the benchmarks before and
after, with and without `-tags fastcopier_no_gen`, and put both results in the pull request:

```bash
cd benchmarks
go test -run='^$' -bench='BenchmarkFastCopier|BenchmarkClone' -benchmem -benchtime=1s -count=5
```

## Pull Requests

Branch from `master`. Before you open the pull request, run `go vet`, the tests with and without
`-tags fastcopier_no_gen`, and the generator's tests if you changed it. Say what the change does and why.

## Reporting Bugs

Open an issue with the output of `go version`, a minimal reproducer (best as a failing test), and the expected and
actual behaviour. Report security issues as described in [SECURITY.md](SECURITY.md).
