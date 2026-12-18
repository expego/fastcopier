# Security Policy

## Supported Versions

FastCopier is pre-1.0. Security fixes go into the latest release (v0.2.x) and the `master` branch.

| Version | Supported |
|---------|-----------|
| 0.2.x (latest) | ✅ |
| master | ✅ |
| 0.1.x and older | ❌ |

## Reporting a Vulnerability

If you discover a security issue in FastCopier, **please do not open a public GitHub issue**. Instead, open the repository's [Security tab](https://github.com/expego/fastcopier/security) and choose "Report a vulnerability".

Please include:
- A description of the vulnerability and its potential impact.
- Steps to reproduce or a minimal proof-of-concept.
- The Go version and OS you tested on.

You will receive a response within **7 business days**. If the report is accepted, a fix will be published and a CVE requested where appropriate.

## Scope

FastCopier is a pure Go library with no network access, no file system access, and no external runtime dependencies. Realistic security concerns include:

- **Unsafe pointer operations** — `plan_table.go` uses `unsafe.Pointer` to read the data pointer of a `reflect.Type` interface value, which identifies the type in the plan cache. This is a read-only operation and does not expose memory to callers.
- **`register.go` and `genrt/register.go` cast `reflect.Value.UnsafePointer()`** — `registeredFuncPlan.Copy` uses it to convert `reflect.Value.Addr()` to a typed pointer. This is sound when `dst` is addressable (guaranteed by the calling convention in `Copy`) and `src` is addressable (the common case). The rare non-addressable path falls back to a safe `Interface()` call.
- **Reflection panics** — all `reflect` operations are guarded; one panic path is known for well-formed inputs: a map key copied from behind a pointer (`map[*K]V` to `map[K]V`) whose interface field holds a zero-length array of unhashable structs. Recursive types always get new slice arrays, so copying a value from an element of its own slices (`Copy(&q, q.Kids[0])`) does not panic in the reflection engine.
- **Infinite loops / stack overflows** — cycles in `src` are detected: in-progress pointers, maps and slices are tracked per call, so they return `ErrCircularReference` or are cut by policy. Rare `Merge` calls where `dst` and `src` share memory and `dst` contains cycles can still recurse without end and overflow the stack, which a Go program cannot recover from. Do not merge between overlapping cyclic graphs, or untrusted ones of that kind.

## Out of Scope

- Issues in the `benchmarks/` sub-module (competitor libraries).
- Issues in the `cmd/fastcopier-gen/` code generator that only affect generated code quality (not security).
