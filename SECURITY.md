# Security Policy

## Supported Versions

FastCopier is pre-1.0. Security fixes go into v0.3.x and `master`. Older versions are retracted and not supported.

## Reporting a Vulnerability

If you discover a security issue in FastCopier, **please do not open a public GitHub issue**. Instead, open the repository's [Security tab](https://github.com/expego/fastcopier/security) and choose "Report a vulnerability".

Please include:
- A description of the vulnerability and its potential impact.
- Steps to reproduce or a minimal proof-of-concept.
- The Go version and OS you tested on.

You will receive a response within **7 business days**. If the report is accepted, a fix will be published and a CVE requested where appropriate.

## Scope

FastCopier is pure Go with no network or file access and no dependencies. Realistic concerns:

- **Unsafe pointer operations** — `plan_table.go` uses `unsafe.Pointer` to read the data pointer of a `reflect.Type` interface value, which identifies the type in the plan cache. This is a read-only operation and does not expose memory to callers.
- **`register.go`** converts `reflect.Value.UnsafePointer()` to typed pointers to call copiers without boxing; copiers write to `dst` through them. `dst` is always addressable, and a non-addressable `src` is first copied through `Interface()`.
- **Reflection panics** — none is known for well-formed input. A map key that holds an unhashable value in an interface returns `ErrTypeNonCopyable`.
- **Infinite loops / stack overflows** — cycles in `src` are detected: in-progress pointers, maps and slices are tracked per call, so they return `ErrCircularReference` or are cut by policy. Rare `Merge` calls where `dst` and `src` share memory and `dst` contains cycles can still recurse without end and overflow the stack, which a Go program cannot recover from. Do not merge between overlapping cyclic graphs, or untrusted ones of that kind.

## Out of Scope

- Issues in the `benchmarks/` sub-module (competitor libraries).
