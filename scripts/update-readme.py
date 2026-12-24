#!/usr/bin/env python3
"""
Parse Go benchmark output and update the Performance section in README.md.

Usage:
    python3 scripts/update-readme.py <bench_gen.txt> <bench_nogen.txt> <README.md>

    bench_gen.txt    — output of: go test -bench=. -benchmem -benchtime=3s
    bench_nogen.txt  — output of: go test -bench='BenchmarkManual|BenchmarkFastCopier|BenchmarkClone'
                                       -tags fastcopier_no_gen -benchmem -benchtime=3s

Tables are grouped by what the call does, so unlike things are not ranked together:
    - copy into an existing dst (deep)   FastCopier.Copy vs tiendc/go-deepcopy, jinzhu/copier with
                                         DeepCopy, encoding/json, manual
    - clone / new value (deep)           FastCopier.Clone vs huandu/go-clone
    - shallow libraries                  jinzhu/copier (default), ulule/deepcopier, mapstructure share
                                         slices and maps with src, so they are listed apart
    - upstream suite                     same/different-type struct, adds mohae/deepcopy,
                                         barkimedes/go-deepcopy and mitchellh/copystructure

Next to <bench_gen.txt> it reads cycle_probe.json (written by TestCycleProbe) and versions.txt
(`go list -m` output); both are optional, and unprobed libraries show as "not measured".

The script replaces the content between:
    <!-- BENCHMARK_RESULTS_START -->
    ...
    <!-- BENCHMARK_RESULTS_END -->
"""

import json
import re
import sys
from dataclasses import dataclass
from pathlib import Path
from typing import Optional


@dataclass
class BenchResult:
    ns_op: float = 0.0
    b_op: int = 0
    allocs_op: int = 0


# lib key -> (display label, sort order, group).
# Groups: "into" = deep copy into an existing dst, "clone" = deep copy returning a new value,
# "shallow" = shares slices/maps with src (not a deep copy).
BENCH_META = {
    "Manual":                 ("Manual (baseline)",                  0, "into"),
    "FastCopier":             ("**FastCopier.Copy (with gen)**",     1, "into"),
    # "FastCopierReflect" is a synthetic key injected from the no-gen results
    "FastCopierReflect":      ("FastCopier.Copy (pure reflect)",     2, "into"),
    # "FastCopierShared" is a synthetic key injected from BenchmarkFastCopier_DeepShared
    "FastCopierShared":       ("FastCopier.Copy (preserve sharing)", 3, "into"),
    "GoDeepCopy":             ("tiendc/go-deepcopy",                 4, "into"),
    "JinzhuDeepCopy":         ("jinzhu/copier (DeepCopy: true)",     5, "into"),
    "JSONRoundTrip":          ("encoding/json round trip",           6, "into"),
    "Clone":                  ("**FastCopier.Clone**",               7, "clone"),
    "HuanduGoClone":          ("huandu/go-clone",                    8, "clone"),
    "JinzhuCopier":           ("jinzhu/copier (shallow)",            9, "shallow"),
    "Mapstructure":           ("go-viper/mapstructure (shallow)",   10, "shallow"),
    "Deepcopier":             ("ulule/deepcopier (shallow)",        11, "shallow"),
}

GROUPS = [
    ("into", "Copy into an existing dst (deep copy)"),
    ("clone", "Clone / new value (deep copy)"),
    ("shallow", "Shallow libraries (slices and maps shared with src; not comparable)"),
]

# Deep scenario rows, in display order.
DEEP_LIBS = [
    "Manual", "FastCopier", "FastCopierShared", "Clone",
    "HuanduGoClone", "GoDeepCopy", "JinzhuDeepCopy", "JinzhuCopier",
    "Mapstructure", "Deepcopier", "JSONRoundTrip",
]

# Upstream suite sub-benchmark -> (label, mode, depth), in display order.
UPSTREAM_LIBS = {
    "ManualCopy":              ("Manual (baseline)",       "into dst", "deep"),
    "FastCopier":              ("**FastCopier.Copy**",     "into dst", "deep"),
    "Go-DeepCopy":             ("tiendc/go-deepcopy",      "into dst", "deep"),
    "mohae/deepcopy":          ("mohae/deepcopy",          "clone",    "deep"),
    "barkimedes/deepcopy":     ("barkimedes/go-deepcopy",  "clone",    "deep"),
    "mitchellh/copystructure": ("mitchellh/copystructure", "clone",    "deep"),
    "JinzhuDeepCopy":          ("jinzhu/copier (DeepCopy: true)", "into dst", "deep"),
    "JinzhuCopier":            ("jinzhu/copier",           "into dst", "**shallow**"),
    "ulule/deepcopier":        ("ulule/deepcopier",        "into dst", "**shallow**"),
}

# Cycle behaviour of our own rows; every other library's is measured by TestCycleProbe.
OWN_CYCLE_BEHAVIOR = {
    "Manual":                 "✅ (explicit)",
    "FastCopier":             "**✅ detects (error / skip)**",
    "FastCopierShared":       "✅ preserves cycles",
    "Clone":                  "✅ detects (error / skip)",
}

PROBE_OUTCOMES = {
    "error":          "✅ returns an error",
    "stack overflow": "❌ stack overflow",
    "timeout":        "❌ hangs (timed out)",
    "crash":          "❌ crashes",
}

# Module path -> display name, for the version footnote.
COMPETITOR_MODULES = {
    "github.com/tiendc/go-deepcopy":        "tiendc/go-deepcopy",
    "github.com/huandu/go-clone":           "huandu/go-clone",
    "github.com/jinzhu/copier":             "jinzhu/copier",
    "github.com/go-viper/mapstructure/v2":  "go-viper/mapstructure",
    "github.com/ulule/deepcopier":          "ulule/deepcopier",
    "github.com/mohae/deepcopy":            "mohae/deepcopy",
    "github.com/barkimedes/go-deepcopy":    "barkimedes/go-deepcopy",
    "github.com/mitchellh/copystructure":   "mitchellh/copystructure",
}

DEEP_TITLE = "Deep Struct (Organisation: 10 employees, circular references)"
STD_SCENARIOS = [("Simple", "Simple"), ("Nested", "Nested"), ("Complex", "Complex")]


# ── Parsing ───────────────────────────────────────────────────────────────────

def parse_benchmarks(path: str) -> dict[tuple[str, str], BenchResult]:
    """Return {(lib_key, scenario): BenchResult} from go test -benchmem output."""
    pattern = re.compile(
        r"^Benchmark(\w+?)_(\w+?)(?:-\d+)?\s+"
        r"\d+\s+"
        r"([\d.]+)\s+ns/op"
        r"(?:\s+([\d.]+)\s+B/op)?"
        r"(?:\s+(\d+)\s+allocs/op)?",
        re.MULTILINE,
    )
    results: dict[tuple[str, str], BenchResult] = {}
    with open(path) as f:
        text = f.read()
    for m in pattern.finditer(text):
        lib, scenario, ns, b_op, allocs = m.groups()
        results[(lib, scenario)] = BenchResult(
            ns_op=float(ns),
            b_op=int(float(b_op)) if b_op else 0,
            allocs_op=int(allocs) if allocs else 0,
        )
    return results


def extract_env(bench_file: str) -> tuple[str, str]:
    """Return (cpu_string, go_version_string) from benchmark output header."""
    cpu, go_ver = "unknown CPU", "Go unknown"
    with open(bench_file) as f:
        for line in f:
            line = line.strip()
            if line.startswith("cpu:"):
                cpu = line[4:].strip()
            elif line.startswith("go version "):
                parts = line.split()
                if len(parts) >= 3:
                    go_ver = parts[2]
    return cpu, go_ver


def load_probe(path: Path) -> dict[str, dict]:
    """Return {lib_key: probe result}, empty when the probe did not run."""
    if not path.is_file():
        print(f"WARNING: {path} not found; cycle behaviour shows as not measured", file=sys.stderr)
        return {}
    return json.loads(path.read_text())


def load_versions(path: Path) -> list[str]:
    """Return "name version" for each competitor in `go list -m` output, if present."""
    if not path.is_file():
        return []
    found = dict(line.split()[:2] for line in path.read_text().splitlines() if len(line.split()) >= 2)
    return [f"{name} {found[mod]}" for mod, name in COMPETITOR_MODULES.items() if mod in found]


# ── Formatting helpers ────────────────────────────────────────────────────────

def fmt_ns(ns: float) -> str:
    if ns < 1:
        return f"{ns:.3g}"
    if ns >= 1000:
        return f"{ns:,.0f}"
    return f"{ns:.3g}"


def fmt_int(n: int) -> str:
    return f"{n:,}" if n >= 1000 else str(n)


def vs_label(competitor_ns: float, baseline_ns: float) -> str:
    """Human-readable ratio of competitor vs baseline."""
    if baseline_ns <= 0:
        return "—"
    ratio = competitor_ns / baseline_ns
    if ratio < 0.91:
        return f"{1/ratio:.1f}× faster"
    if ratio <= 1.10:
        return "on-par"
    bold = ratio >= 5
    text = f"{ratio:.1f}× slower"
    return f"**{text}**" if bold else text


# ── Table builders ────────────────────────────────────────────────────────────

def cell(r: Optional[BenchResult]) -> str:
    if r is None:
        return "—"
    return f"{fmt_ns(r.ns_op)} ns · {fmt_int(r.b_op)} B · {fmt_int(r.allocs_op)} allocs"


def build_group_table(group: str, results: dict[tuple[str, str], BenchResult]) -> str:
    """One row per library of the group, one column per Simple/Nested/Complex scenario."""
    names = [title for _, title in STD_SCENARIOS]
    header = (
        "| Library | " + " | ".join(names) + " |\n"
        "|---------|" + "|".join(["------:"] * len(names)) + "|"
    )
    rows = []
    for lib_key, (label, _, grp) in sorted(BENCH_META.items(), key=lambda x: x[1][1]):
        if grp != group:
            continue
        cells = [results.get((lib_key, key)) for key, _ in STD_SCENARIOS]
        if any(cells):
            rows.append(f"| {label} | " + " | ".join(cell(c) for c in cells) + " |")
    return header + "\n" + "\n".join(rows) if rows else ""


def cycle_label(lib_key: str, probe: dict[str, dict]) -> str:
    if lib_key in OWN_CYCLE_BEHAVIOR:
        return OWN_CYCLE_BEHAVIOR[lib_key]
    res = probe.get(lib_key)
    if not res:
        return "not measured"
    if res["outcome"] == "ok":
        return "⚠️ shares memory with src" if res.get("shared") else "✅ completes"
    return PROBE_OUTCOMES.get(res["outcome"], "not measured")


def build_deep_table(results: dict[tuple[str, str], BenchResult], probe: dict[str, dict]) -> str:
    """Deep table: ns/op only + Handles cycles? column."""
    header = (
        "| Library | ns/op | Handles cycles? |\n"
        "|---------|------:|:---------------:|"
    )
    rows = []
    for lib_key in DEEP_LIBS:
        label = BENCH_META[lib_key][0]
        result = results.get((lib_key, "Deep"))
        if result or lib_key not in OWN_CYCLE_BEHAVIOR:
            ns = fmt_ns(result.ns_op) if result else "—"
            rows.append(f"| {label} | {ns} | {cycle_label(lib_key, probe)} |")
    return header + "\n" + "\n".join(rows)


def parse_upstream(path: str) -> dict[tuple[str, str], BenchResult]:
    """Return {(variant, sub-benchmark): BenchResult} for BenchmarkUpstream{SameType,DifferentTypes}/*."""
    pattern = re.compile(
        r"^BenchmarkUpstream(SameType|DifferentTypes)/(\S+?)(?:-\d+)?\s+"
        r"\d+\s+([\d.]+)\s+ns/op"
        r"(?:\s+([\d.]+)\s+B/op)?"
        r"(?:\s+(\d+)\s+allocs/op)?",
        re.MULTILINE,
    )
    with open(path) as f:
        text = f.read()
    out: dict[tuple[str, str], BenchResult] = {}
    for m in pattern.finditer(text):
        variant, name, ns, b_op, allocs = m.groups()
        out[(variant, name)] = BenchResult(
            ns_op=float(ns),
            b_op=int(float(b_op)) if b_op else 0,
            allocs_op=int(allocs) if allocs else 0,
        )
    return out


def build_upstream_table(upstream: dict[tuple[str, str], BenchResult]) -> str:
    header = (
        "| Library | Mode | Copy depth | Same type | Different types |\n"
        "|---------|------|:----------:|----------:|----------------:|"
    )
    rows = []
    for name, (label, mode, depth) in UPSTREAM_LIBS.items():
        same = upstream.get(("SameType", name))
        diff = upstream.get(("DifferentTypes", name))
        if same or diff:
            rows.append(f"| {label} | {mode} | {depth} | {cell(same)} | {cell(diff)} |")
    return header + "\n" + "\n".join(rows) if rows else ""


SHALLOW_NOTE = (
    "> `jinzhu/copier` (default options), `ulule/deepcopier` and `go-viper/mapstructure` return a `dst` whose slices and maps "
    "share memory with `src`, so on Nested and Complex they skip work the deep copiers do. "
    "Their numbers say nothing about deep-copy speed."
)

MANUAL_REUSE_NOTE = (
    "> On Nested and Complex, FastCopier with generated code reuses the slices already in `dst`, while "
    "`Manual` allocates new ones on each iteration, so those two rows do not do the same work."
)

UPSTREAM_NOTE = (
    "> The `clone` libraries take no `dst`, so on *Different types* they clone the source type without converting it; "
    "FastCopier and go-deepcopy convert into a fresh destination struct."
)


# ── Section builder ───────────────────────────────────────────────────────────

def build_performance_section(
    results: dict[tuple[str, str], BenchResult],
    upstream: dict[tuple[str, str], BenchResult],
    probe: dict[str, dict],
    versions: list[str],
    cpu: str,
    go_ver: str,
) -> str:
    parts = [
        "Libraries are grouped by what the call does: *copy into an existing dst* and *clone / new value* are "
        "compared within their own group, and shallow libraries are listed apart because they share slices and "
        "maps with `src`.  ",
        f"Benchmarks run on {cpu}, {go_ver}, `-benchtime=3s`.\n",
        "### Simple, Nested and Complex structs\n",
        "Simple: 5 primitive fields. Nested: struct + slices. Complex: nested struct + slice of structs + map. "
        "Each cell is ns/op · B/op · allocs/op.\n",
    ]

    for group, title in GROUPS:
        table = build_group_table(group, results)
        if not table:
            continue
        parts += [f"#### {title}\n", table, ""]
        if group == "shallow":
            parts += [SHALLOW_NOTE, ""]

    if ("FastCopier", "Complex") in results:
        parts += [MANUAL_REUSE_NOTE, ""]

    parts += [f"### {DEEP_TITLE}\n", build_deep_table(results, probe), ""]
    parts += [
        "> FastCopier **detects** pointer cycles: by default `Copy` returns `ErrCircularReference`; with `CircularRefSkip` it completes the copy and sets back-references to nil.  ",
        "> The `FastCopier.Copy` and `Clone` Deep rows use `CircularRefSkip` and copy every reference separately, so shared pointers become independent copies.  ",
        "> `FastCopier.Copy (preserve sharing)` uses `WithPreserveSharing(true)`: shared pointers stay shared and cycles are rebuilt, so `dst` has the same shape as `src`.  ",
        "> That row is the one comparable to `Manual`, which also copies the shared manager once (but each `Department` reference separately).  ",
        "> For the other libraries the last column is measured on every run by copying the same cyclic struct in a child process "
        "(`huandu/go-clone` with `Clone`, not `Slowly`). A `—` means there is no timing for that library.  ",
        "> `⚠️ shares memory with src` = the copy completes, but `dst` still points into `src`.",
        "",
    ]

    table = build_upstream_table(upstream)
    if table:
        parts += [
            "### Upstream go-deepcopy suite (small struct with a slice and a nested struct)\n",
            table,
            "",
            UPSTREAM_NOTE,
            "",
        ]

    if versions:
        parts += ["Library versions: " + ", ".join(versions) + ".", ""]

    parts += [
        "**Allocation notes:**",
        "- **Structs and slices:** zero allocations on repeated calls into a reused `dst` when they hold no pointers, maps or interfaces; pointer fields get a fresh pointee on every call",
        "- **Maps:** unavoidable allocation per call (new map required every time)",
        "- **First call:** builds the copy plan; later calls reuse it from the plan cache",
        "",
        "See [docs/BENCHMARKS.md](docs/BENCHMARKS.md) for the full comparison including the "
        "code-generation tier and safety matrix.",
    ]

    return "\n".join(parts)


# ── README update ─────────────────────────────────────────────────────────────

def update_readme(readme_path: str, new_section: str) -> None:
    with open(readme_path) as f:
        content = f.read()

    start_marker = "<!-- BENCHMARK_RESULTS_START -->"
    end_marker = "<!-- BENCHMARK_RESULTS_END -->"

    start_idx = content.find(start_marker)
    end_idx = content.find(end_marker)

    if start_idx == -1 or end_idx == -1:
        print("ERROR: anchor comments not found in README.md", file=sys.stderr)
        sys.exit(1)

    after_start = start_idx + len(start_marker)
    new_content = (
        content[:after_start]
        + "\n\n"
        + new_section
        + "\n\n"
        + content[end_idx:]
    )

    with open(readme_path, "w") as f:
        f.write(new_content)

    print(f"Updated {readme_path}")


# ── Entry point ───────────────────────────────────────────────────────────────

def main() -> None:
    if len(sys.argv) not in (3, 4):
        print(
            f"Usage: {sys.argv[0]} <bench_gen.txt> <bench_nogen.txt> <README.md>\n"
            f"       {sys.argv[0]} <bench_gen.txt> <README.md>  (no-gen pass omitted)",
            file=sys.stderr,
        )
        sys.exit(1)

    if len(sys.argv) == 4:
        bench_gen, bench_nogen, readme = sys.argv[1], sys.argv[2], sys.argv[3]
    else:
        bench_gen, bench_nogen, readme = sys.argv[1], None, sys.argv[2]

    results = parse_benchmarks(bench_gen)

    # The preserve-sharing Deep run is shown as its own row in the Deep table.
    shared = results.get(("FastCopier", "DeepShared"))
    if shared:
        results[("FastCopierShared", "Deep")] = shared

    # Inject pure-reflection FastCopier rows from the no-gen pass (if provided).
    # The no-gen file contains BenchmarkFastCopier_* without codegen registered,
    # so those numbers reflect the pure reflection engine.
    if bench_nogen:
        nogen = parse_benchmarks(bench_nogen)
        for scenario_key in ("Simple", "Nested", "Complex", "Deep"):
            key = ("FastCopier", scenario_key)
            if key in nogen:
                results[("FastCopierReflect", scenario_key)] = nogen[key]

    cpu, go_ver = extract_env(bench_gen)
    run_dir = Path(bench_gen).parent
    section = build_performance_section(
        results,
        parse_upstream(bench_gen),
        load_probe(run_dir / "cycle_probe.json"),
        load_versions(run_dir / "versions.txt"),
        cpu,
        go_ver,
    )
    update_readme(readme, section)


if __name__ == "__main__":
    main()
