# Contributing to FastCopier

Thank you for considering a contribution! This document describes how to set up the project locally, run tests, and submit changes.

---

## Project Structure

```
fastcopier/
├── fastcopier.go         # Public API: Copy, Clone, Map, Merge, Inspect, MustRegister
├── engine.go             # Plan resolution, isFlatType, plan-cache keys
├── plan_table.go         # Lock-free copy-on-write plan table
├── plans.go              # Leaf plans, cycle tracking (path stack + map)
├── plan_typed.go         # Typed plans for flat slices and maps
├── slice_guard.go        # Overlap guard for dst slice reuse
├── plan_struct.go        # structPlan — struct→struct field-by-field copy
├── plan_slice.go         # slicePlan — slice/array copy with bulk-copy fast path
├── plan_map.go           # mapPlan — map→map copy
├── plan_struct_to_map.go # structToMapPlan — struct→map[string]V
├── plan_map_to_struct.go # mapToStructPlan — map[string]V→struct
├── fields.go             # Struct field parsing, tag application, embedded struct support
├── inspect.go            # Inspect / InspectPlan — audit copy plans without executing
├── register.go           # RegisterCopier — zero-reflection custom copy registration
├── bridge.go             # Hooks that hand the unexported engine to genrt
├── errors.go             # Sentinel errors and CopyError
├── genrt/                # Runtime for generated code (context, cycle tracking, overlap checks)
├── cmd/fastcopier-gen/   # Optional CLI code generator (separate Go module)
├── benchmarks/           # Competitor benchmarks (separate Go module)
├── internal/genbridge/   # Hook variables linking package fastcopier to genrt
├── internal/gentest/     # Generated-code fixtures and parity tests
└── internal/fuzzref/     # Reference deep copy for differential fuzzing
```

---

## Requirements

- Go 1.27 or later (all three modules; older toolchains are not supported)
- No external dependencies in the root module (pure stdlib)

---

## Getting Started

```bash
git clone https://github.com/expego/fastcopier.git
cd fastcopier
go test ./...
```

---

## Running Tests

```bash
# All tests
go test ./...

# Verbose output
go test -v ./...

# With coverage
go test -cover ./...

# Race detector
go test -race ./...

# Reflection engine only (generated copiers excluded)
go test -tags fastcopier_no_gen ./...

# Code generator (separate module)
cd cmd/fastcopier-gen && go test ./...
```

Tests under `internal/gentest` that call generated functions carry `//go:build !fastcopier_no_gen`;
keep new engine-only tests buildable under the tag.

## Running Benchmarks

The root module has one registered-copier benchmark:

```bash
go test -bench=. -benchmem -benchtime=3s -run='^$'
```

For the competitor comparison suite (separate module; also run with `-tags fastcopier_no_gen`
to measure the pure reflection engine):

```bash
cd benchmarks
go test -bench=. -benchmem -benchtime=3s -count=1
```

README tables are regenerated from this output by CI (`scripts/update-readme.py`); do not edit
them by hand. `docs/BENCHMARKS.md` is a dated snapshot.

## Running go vet

```bash
go vet ./...
```

---

## Guidelines

### Code style

- Match the style of the surrounding code (no helper libraries beyond what's already imported).
- Zero-allocation hot paths are a first-class concern — avoid adding `interface{}` boxing or extra maps in the execution path.
- No comments should be added or removed unless the change specifically justifies it.

### Tests

- Every new feature or bug fix must be accompanied by a test.
- Keep tests next to code under test (`*_test.go` in same package directory).
- Do not move unit tests into top-level `./test` or `./tests`; that breaks Go package-local test workflow and makes package boundaries less clear.
- Tests that exercise the public API live in `*_test.go` files with `package fastcopier_test`.
- Internal/white-box tests live in files with `package fastcopier`.
- Example tests (`Example*`) serve as both documentation and correctness checks.
- Core logic keeps at least 80% statement coverage (`go test -cover ./...`).
- Behaviour that generated copiers share with the engine needs a parity test in `internal/gentest`.

### Plans and the plan interface

When adding support for a new type pair:

1. Implement the unexported `plan` interface (`Copy(dst, src reflect.Value, ctx *Context) error`).
2. Add an `init(ctx *Context, dstType, srcType reflect.Type) error` method to build the plan.
3. Register the new plan in `resolvePlan` inside `engine.go`.
4. Add the plan to `inspectPlan` in `inspect.go` so `Inspect` produces correct output.

### Performance

If your change touches a hot path (struct or slice copy, plan lookup, cycle checks), run the
benchmarks before and after, with and without `-tags fastcopier_no_gen`, and include both in your PR
description.

```bash
cd benchmarks
go test -run='^$' -bench='BenchmarkFastCopier|BenchmarkClone' -benchmem -benchtime=1s -count=5
```

---

## Submitting a Pull Request

1. Fork the repository and create a branch from `master`.
2. Make your changes.
3. Run `go vet ./...`, `go test ./...`, `go test -tags fastcopier_no_gen ./...` and, if you touched the generator, `cd cmd/fastcopier-gen && go test ./...` — all must pass.
4. Open a pull request with a clear description of what the change does and why.

---

## Reporting Bugs

Open an issue with:
- Go version (`go version`)
- A minimal reproducer (a failing test is ideal)
- Expected vs. actual behavior

---

## Code of Conduct

Be respectful and constructive. Contributions of all kinds are welcome.
