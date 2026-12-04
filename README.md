
<p align="center">
  <img src="./img/cg.png" alt="codeguard placeholder banner" width="420">
</p>
  <a href="https://github.com/devr-tools/codeguard/actions/workflows/ci.yml"><img src="https://github.com/devr-tools/codeguard/actions/workflows/ci.yml/badge.svg" alt="CI status"></a>
  <a href="https://github.com/devr-tools/codeguard/actions/workflows/cd.yml"><img src="https://github.com/devr-tools/codeguard/actions/workflows/cd.yml/badge.svg" alt="CD status"></a>
  <a href="https://goreportcard.com/report/github.com/devr-tools/codeguard">
    <img src="https://goreportcard.com/badge/github.com/devr-tools/codeguard" alt="Go Report Card" />
  </a>
    <a href="https://www.linkedin.com/in/alxjohn">
    <img src="https://img.shields.io/badge/LinkedIn-alxjohn-blue?logo=linkedin" alt="LinkedIn" />
  </a>


`codeguard` is a standalone Go service and CLI for repository checks across code quality, production reliability, data correctness, design boundaries, security, CI/CD hygiene, AI prompt governance, and repo-specific policy rules.

It now supports repository exclusions, baselines, waivers, changed-lines diff scans, SARIF output, GitHub annotations, custom rule packs, natural-language custom rules through an optional AI runtime, policy profiles, per-section minimum-confidence policy, scan caching, doctor checks, rule discovery from the CLI, native TypeScript/Python quality, design, security, reliability, and data-correctness heuristics, and language-specific command checks.

For a user-facing glossary of every check family and subsection, see [docs/checks.md](docs/checks.md).

AI-generated-code quality coverage includes an AI-failure-mode rule pack, `slop_score` artifacts, provenance-aware review policy hooks, local idiom drift checks, optional provider-backed hybrid triage and semantic review passes, natural-language custom rules through an optional AI runtime, and a verified-fix flow that only returns patches after isolated patch validation plus test reruns succeed.

Rule discovery APIs expose per-check metadata, including `execution_model` (`go-native`, `language-agnostic`, or `command-driven`) and `language_coverage` (fixed target languages, `repository-wide`, or `configurable`).

## Installation

```bash
go install github.com/devr-tools/codeguard/cmd/codeguard@latest
```

Or build from source:

```bash
make build
```

Other install paths:

- GitHub Releases: tagged archives for direct download
- Homebrew: `brew install devr-tools/tap/codeguard`
- GitHub Marketplace Action: `Devr Codeguard`

npm (installs a prebuilt binary, no Go toolchain required):

```bash
npm install -g @devr-tools/codeguard
codeguard version
```

pip (installs a prebuilt binary per platform; the project is `devr-codeguard`
because the plain `codeguard` name is taken, but the command is still `codeguard`):

```bash
pip install devr-codeguard
codeguard version
```

```yaml
- name: Devr Codeguard
  uses: devr-tools/codeguard@v1.11.0
```

Set `upload-sarif: true` (with `permissions: security-events: write`) to also send findings to GitHub code scanning; see [docs/integrations.md](docs/integrations.md#github-code-scanning-sarif) for the action inputs.

Or run in Docker:

```bash
docker build -t codeguard .
docker run --rm -v "$PWD:/workspace" -w /workspace codeguard scan
```

For local release automation:

```bash
make commit
make release
make release-check
make deploy
```

For SDK consumers:

```bash
go get github.com/devr-tools/codeguard/pkg/codeguard
```
## Quick Start

```bash
codeguard scan            # no config yet: repository-aware built-in defaults
codeguard init            # detect languages, entrypoints, workflows, manifests; write a small codeguard.yaml
codeguard validate -config codeguard.yaml
codeguard doctor -config codeguard.yaml
codeguard scan -config codeguard.yaml
codeguard scan -config codeguard.yaml -memprofile /tmp/codeguard.heap.pprof
codeguard scan -config codeguard.yaml -timings -cpuprofile /tmp/codeguard.cpu.pprof
codeguard scan -config codeguard.yaml -fail-on warn -min-confidence medium -quiet
codeguard scan -config codeguard.yaml -folder ./internal/codeguard
codeguard scan -folder ./internal/codeguard -profile startup
codeguard scan -folder ./internal/codeguard -profile startup -set checks.quality=true -set output.format=json
codeguard scan-history
codeguard waivers audit -config codeguard.yaml
codeguard rules
codeguard profiles
codeguard explain security.hardcoded-credential
codeguard context init    # generate AGENTS.md from detected commands, layout and entrypoints
codeguard serve --mcp     # MCP server for agent hosts
codeguard baseline -config codeguard.yaml -output codeguard-baseline.json
codeguard baseline audit -config codeguard.yaml -format json
codeguard baseline prune -config codeguard.yaml -check
codeguard baseline policy -config codeguard.yaml -compare-baseline /tmp/base-baseline.json
```

`codeguard init` detects the repository's languages (one target per language), entrypoints (Go `cmd/*/main.go` or `main.go`, `package.json` `bin`/`main`, Python `[project.scripts]` or `__main__.py`), whether `.github/workflows/` exists (enables CI/CD) and which package manifests exist (enables Supply Chain). It writes only those targets and section switches. Every other setting stays at its built-in default, documented in [docs/checks.md](docs/checks.md#generated-config-codeguard-init) and [docs/config-reference.md](docs/config-reference.md). `codeguard init -full` writes every key instead. The defaults enforce none of CodeGuard's own conventions: no required `.goreleaser.yaml`, `Makefile`, workflow files or content markers, and no test layout.

`codeguard rules` prints each rule's level, execution model, language coverage, section, and title; narrow it with `-section`, `-search`, `-level`, or `-enabled`. `codeguard explain <rule-id>` adds examples, the config keys that tune the rule (with your config's values), suppression syntax, and the profiles that enable it. Every rule is also listed in [docs/rule-index.md](docs/rule-index.md).

By default, `codeguard` looks for `codeguard.yaml`, `codeguard.yml`, or `codeguard.json` in the repository root. If those are missing, it also checks for the same file names inside a `.codeguard/` directory.

If you point `-config` at a directory such as `.codeguard`, `codeguard` will look inside it for `codeguard.*` or `config.*` files.

Long-running scans report completed sections and a 30-second heap/GOMEMLIMIT heartbeat on stderr, leaving JSON, SARIF, GitHub, and CycloneDX stdout machine-readable; `-quiet` turns those progress lines off. Pass `-memprofile <path>` to keep a rolling Go heap profile (written at startup, every heartbeat, and completion), then inspect it with `go tool pprof <path>`. `-cpuprofile <path>` writes a Go CPU profile of the scan. It does not include subprocesses such as the node TypeScript runner. `-timings` prints the wall time of each section, scan pass (with cache hit/miss counts) and subprocess to stderr, and adds a `scan_timings` artifact to JSON output; see [docs/checks.md#scan-timings-and-profiling](docs/checks.md#scan-timings-and-profiling). Full scans skip dependency and generated trees named `node_modules`, `vendor`, and `cdk.out` at any depth, and skip paths your `.gitignore` files ignore (`respect_gitignore: false` turns that off); use `exclude` for repository-specific generated paths.

`codeguard scan` exits 1 when the result fails its exit policy: `-fail-on fail` (default; any failed section), `-fail-on warn` (any warned or failed section) or `-fail-on none` (never on findings), also settable as `output.fail_on`. Invalid config, a missing target, a crashed section (`scan.section.panic`) and a failed target walk (`scan.target-walk`) exit 1 under every policy. `-min-confidence low|medium|high` maps onto `checks.min_confidence.default`. The text banner is only printed to an interactive terminal outside CI and without `NO_COLOR`. See [docs/checks.md#output](docs/checks.md#output).

Use `codeguard scan -folder <path>` to scan only one folder. `-path <path>` is accepted as an alias. If no config file exists and you did not pass `-config`, `codeguard scan` and folder scans both use the same repository-aware built-in defaults (what `codeguard init` would write, also available to SDK callers as `codeguard.DefaultScanConfig`), and print a one-line hint to run `codeguard init`; add `-profile startup`, `-profile strict`, `-profile enterprise`, or `-profile ai-safe` to choose a default profile.

Use repeatable `-set key=value` flags to override config values from the terminal without writing a temporary config file. Keys use dotted YAML paths and are validated against the typed CodeGuard config; mistyped fields fail before the scan runs. String lists accept comma-separated values or a JSON string array.

```bash
codeguard scan -folder . \
  -profile startup \
  -set targets[0].language=go \
  -set checks.quality=true \
  -set checks.security=false \
  -set checks.quality_rules.dead_code.enabled=true \
  -set checks.quality_rules.dead_code.mode=toolchain \
  -set checks.quality_rules.dead_code.go.entrypoints=./cmd/codeguard \
  -set output.format=json
```

For agent bootstrap flows, the shortest useful commands are:

```bash
codeguard scan -folder ./internal/codeguard -profile startup
```

Text output includes ANSI color and emoji markers by default. Set `NO_COLOR=1` if you want plain terminal output.

Run `codeguard waivers audit -config codeguard.yaml` after upgrading CodeGuard to find waiver cleanup candidates. The audit scans with waiver instrumentation enabled and reports waivers that still match findings, are unused in the current scan, are expired, or point at unknown rules. When a previous audit snapshot exists from a different CodeGuard version, the output only marks a waiver as stale after upgrade if the same waiver matched findings before and now matches none under a comparable config and scan scope.

If you want a JSON starting point instead, use [examples/codeguard.json](examples/codeguard.json).

## Production Use

For production rollout, start in a narrow mode and expand deliberately:

1. Run `codeguard doctor` and `codeguard validate` in CI first so config and toolchain issues fail early.
2. Start with `codeguard scan -mode diff` on pull requests so only changed lines and diff-aware checks gate merges.
3. Create a baseline for legacy findings with `codeguard baseline` before turning on full-repo enforcement.
4. Enable stricter families such as `security`, `reliability`, `data`, `design`, `contracts`, `performance`, and `supply_chain` incrementally per repository.
5. Use `codeguard rules` and `codeguard explain <rule-id>` to document what a failure means before asking teams to act on it.

When a scan fails:

- `fail` findings should block merge or release until fixed, waived, or baselined intentionally.
- `warn` findings are non-blocking by default and are best used to drive cleanup, ownership, or gradual policy hardening.
- section names such as `Design Patterns`, `Security`, or `Code Quality` tell you what kind of action is expected.
- rule IDs are stable handles for waivers, baselines, dashboards, and agent workflows.

### Baseline governance

Baseline creation accepts all findings visible in that scan; it is not a cleanup
operation. Use `baseline audit` to classify an existing baseline without adding
findings, and `baseline prune -check` in CI to detect stale, invalid, or duplicate
entries. After review, `baseline prune -write` atomically removes stale entries;
`-output <path>` writes a candidate instead of replacing the source.

An entry remains active when its exact fingerprint, line-shift-resilient context
fingerprint, or path-insensitive content fingerprint matches a current finding.
Identical snippets can legitimately collide on context or content fingerprints.
Audits report those collisions and preserve every matching entry; pruning does
not impose one-to-one matching or change scan suppression behavior.

Opt-in governance rejects suppression growth and selected new rule families:

```yaml
baseline:
  path: codeguard-baseline.json
  governance:
    max_entries: 9771
    forbid_growth: true
    require_no_stale_entries: true
    prohibited_new_rule_prefixes: [security., defensive., error.]
    sample_limit: 3
    ownership:
      - pattern: "services/**"
        owner: services
```

`baseline policy -compare-baseline` compares exact entries with a trusted base
branch baseline. Existing prohibited-family debt remains allowed; only additions
violate that policy. Use `scan -include-suppressed -format json` when a consumer
needs individual baseline, waiver, and inline suppression records. Default scan
output remains unchanged.

## SDK

Import the SDK from `github.com/devr-tools/codeguard/pkg/codeguard`.

```go
package main

import (
	"context"
	"log"

	"github.com/devr-tools/codeguard/pkg/codeguard"
)

func main() {
	cfg := codeguard.ExampleConfig()
	report, err := codeguard.Run(context.Background(), cfg)
	if err != nil {
		log.Fatal(err)
	}
	_ = report
}
```

## Contributing: known anti-patterns

### Tests live in `tests/` instead of next to the code

This repository keeps its tests in a top-level `tests/` tree as external
`_test` packages (for example `tests/checks/design_test.go` exercising
`internal/codeguard/checks/design`). That departs from standard Go practice,
where `foo_test.go` sits in the same directory as `foo.go`, and it is a known
anti-pattern here rather than a recommendation:

- Tests can only reach exported identifiers, so internal helpers get exported
  (or wrapped in test-only shims) purely to make them testable.
- The test for a file is not discoverable from the file itself, and moving or
  renaming a package does not move its tests.
- `go test ./internal/...` exercises nothing; coverage for a package has to be
  collected from a different import path with `-coverpkg`.
- Go tooling and editors (jump-to-test, per-package `go test`, `go vet` on test
  files alongside the code) assume colocated tests.

The convention is documented in `CLAUDE.md` and kept by review, not by
tooling: the repo's own `ci.test-file-location` rule allows `internal/**` and
`cmd/**`, where some in-package tests already exist. New work should follow the existing
layout until the project decides to migrate to colocated tests; treat that
migration as open tech debt.

## Docs

- [Getting started](docs/getting-started.md)
- [Production rollout](docs/production.md)
- [Features](docs/features.md)
- [Security & OWASP](docs/security.md)
- [AI-generated code quality](docs/ai-quality.md)
- [Agent-native features](docs/agent-native.md)
- [Integrations](docs/integrations.md)
- [Hook-pack examples](examples/hooks/README.md)
- [SDK guide](docs/sdk.md)
- [Release automation](docs/release-automation.md)
- [Homebrew packaging](docs/homebrew.md)
- [Checks reference](docs/checks.md)
- [Rule index](docs/rule-index.md)
- [Configuration key reference](docs/config-reference.md)
- [Benchmarks](docs/benchmarks.md)
- [Architecture](docs/architecture.md)
- [Tree-sitter design notes](docs/treesitter-spike.md)
