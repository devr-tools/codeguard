# Local Development Setup

How to set up, run, and work with this project locally. Non-obvious dependencies, environment config, common setup issues.

- **The self-scan cache is at `.codeguard/.codeguard/cache.json`**, because `cache.path` resolves relative to the config dir. Delete it before re-running `make codeguard-ci` after changing rule logic: cache keys don't cover check code, so a fix can look like it did nothing.
- The shell's `GOROOT` is stale. `make` targets unset it (`env -u GOROOT`). Direct `go` commands need `export GOROOT=/opt/homebrew/opt/go/libexec PATH=/opt/homebrew/opt/go/libexec/bin:$PATH` or `env -u GOROOT go ...`.
- **golangci-lint (CI-blocking, v2.12.2) must be pinned to the Go it was built with, or it silently under-reports.** Unpinned, it hits stdlib typecheck errors, which suppress staticcheck findings in your code, and still exits 0. `make lint-strict` is unpinned and fails here. Use:

  ```
  env -u GOROOT GOTOOLCHAIN=go1.26.3 GOCACHE=/private/tmp/codeguard-go-cache \
    GOLANGCI_LINT_CACHE=/private/tmp/golangci-lint-cache /Users/alex/.go/bin/golangci-lint run
  ```

  Set `GOTOOLCHAIN` from `golangci-lint --version`, not from go.mod.
- **golangci-lint takes a global lock** and aborts with `parallel golangci-lint is running` when runs overlap across worktrees or agents. Serialise runs, or give each its own `GOLANGCI_LINT_CACHE`. It is never a code problem.
- **Profile scans with `codeguard scan -timings` first.** It breaks wall time down by phase, section, per-file pass (with cache hit/miss counts), whole-target pass and subprocess. `-cpuprofile` and `make bench-cpu` profiles leave out subprocess time (node TypeScript runner, govulncheck, toolchain builds), which can be most of a TypeScript scan.
- **TypeScript semantic results are cached on disk, keyed on every file the node runner read or probed.** A warm scan skips node only when all of those inputs still match. With `cache.enabled=false`, node runs once per scan. When benchmarking a TS repo cold, disable the cache. Deleting only the in-memory state isn't enough.
