package checks_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/devr-tools/codeguard/pkg/codeguard"
)

// fakeTypeScriptLib writes a stand-in for typescript.js that counts how often
// the semantic runner loads it (one load per runner process) and makes the
// same file-system observations a real compiler would: it reads every root and
// probes a dependency that does not exist yet. It yields an empty program, so
// the runner succeeds with no findings.
func fakeTypeScriptLib(t *testing.T) (libPath string, runs func() int) {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is required for the embedded semantic runner")
	}
	dir := t.TempDir()
	counter := filepath.Join(dir, "runs.log")
	libPath = filepath.Join(dir, "typescript.js")
	source := `
const fs = require("fs");
const path = require("path");
fs.appendFileSync(` + strconv.Quote(counter) + `, "run\n");
const sys = {
  readFile(name) { try { return fs.readFileSync(name, "utf8"); } catch (error) { return undefined; } },
  fileExists(name) { try { return fs.statSync(name).isFile(); } catch (error) { return false; } },
  directoryExists(name) { try { return fs.statSync(name).isDirectory(); } catch (error) { return false; } },
  getDirectories() { return []; },
  readDirectory() { return []; },
};
module.exports = {
  ScriptTarget: { Latest: 99 }, ModuleKind: { ESNext: 99 }, JsxEmit: { Preserve: 99 },
  sys,
  findConfigFile() { return undefined; },
  createProgram({ rootNames }) {
    for (const name of rootNames) {
      module.exports.sys.readFile(name);
      const dependency = path.join(path.dirname(name), "node_modules", "dep", "index.d.ts");
      module.exports.sys.fileExists(dependency);
    }
    return { getTypeChecker() { return {}; }, getSourceFiles() { return []; }, getSemanticDiagnostics() { return []; } };
  },
  flattenDiagnosticMessageText(value) { return String(value); },
};`
	if err := os.WriteFile(libPath, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	return libPath, func() int {
		data, err := os.ReadFile(counter) //nolint:gosec // test-owned temp file
		if err != nil {
			return 0
		}
		return strings.Count(string(data), "run\n")
	}
}

func typeScriptSemanticCacheConfig(t *testing.T, dir string, cacheEnabled bool) codeguard.Config {
	t.Helper()
	cfg := typeScriptDesignConfig(dir, "typescript")
	// Design, quality, and security all consume the semantic results.
	cfg.Checks.Quality = true
	cfg.Checks.Security = true
	cfg.Cache.Enabled = &cacheEnabled
	cfg.Cache.Path = filepath.Join(t.TempDir(), "cache.json")
	return cfg
}

func runTypeScriptSemanticCacheScan(t *testing.T, cfg codeguard.Config) codeguard.Report {
	t.Helper()
	report, err := codeguard.Run(context.Background(), cfg)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	return report
}

func TestTypeScriptSemanticWarmCacheSkipsRunnerUntilAnInputChanges(t *testing.T) {
	libPath, runs := fakeTypeScriptLib(t)
	t.Setenv("CODEGUARD_TYPESCRIPT_LIB_PATH", libPath)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "src", "app.ts"), "export const answer = 42;\n")
	cfg := typeScriptSemanticCacheConfig(t, dir, true)

	runTypeScriptSemanticCacheScan(t, cfg)
	if got := runs(); got != 1 {
		t.Fatalf("cold scan ran the semantic runner %d times, want once shared by every section", got)
	}

	runTypeScriptSemanticCacheScan(t, cfg)
	if got := runs(); got != 1 {
		t.Fatalf("warm scan ran the semantic runner (total %d runs), want the cached result", got)
	}

	writeFile(t, filepath.Join(dir, "src", "app.ts"), "export const answer = 43;\n")
	runTypeScriptSemanticCacheScan(t, cfg)
	if got := runs(); got != 2 {
		t.Fatalf("scan after editing a source ran the runner %d times in total, want a rerun", got)
	}

	runTypeScriptSemanticCacheScan(t, cfg)
	if got := runs(); got != 2 {
		t.Fatalf("second scan after the edit ran the runner %d times in total, want the refreshed cache", got)
	}

	// A file the compiler probed and did not find (a not-yet-installed
	// dependency) changes module resolution once it appears, even though it
	// is outside the scanned corpus.
	writeFile(t, filepath.Join(dir, "src", "node_modules", "dep", "index.d.ts"), "export declare const dep: number;\n")
	runTypeScriptSemanticCacheScan(t, cfg)
	if got := runs(); got != 3 {
		t.Fatalf("scan after a probed dependency appeared ran the runner %d times in total, want a rerun", got)
	}
}

func TestTypeScriptSemanticCacheDisabledRunsOncePerScan(t *testing.T) {
	libPath, runs := fakeTypeScriptLib(t)
	t.Setenv("CODEGUARD_TYPESCRIPT_LIB_PATH", libPath)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "src", "app.ts"), "export const answer = 42;\n")
	cfg := typeScriptSemanticCacheConfig(t, dir, false)

	runTypeScriptSemanticCacheScan(t, cfg)
	runTypeScriptSemanticCacheScan(t, cfg)
	if got := runs(); got != 2 {
		t.Fatalf("two uncached scans ran the semantic runner %d times, want exactly once per scan", got)
	}
	if _, err := os.Stat(cfg.Cache.Path); err == nil {
		t.Fatalf("cache.enabled=false scan wrote %s", cfg.Cache.Path)
	}
}

// The long-lived MCP server calls the runner repeatedly in one process. An
// edit between scans must be visible to the next scan whether or not the
// on-disk cache is enabled.
func TestTypeScriptSemanticResultsFollowEditsInOneProcess(t *testing.T) {
	requireTypeScriptSemanticRuntime(t)

	for _, cacheEnabled := range []bool{true, false} {
		t.Run("cache="+strconv.FormatBool(cacheEnabled), func(t *testing.T) {
			dir := t.TempDir()
			writeFile(t, filepath.Join(dir, "src", "service.ts"), "export class Service {\n  one() {}\n}\n")
			cfg := typeScriptSemanticCacheConfig(t, dir, cacheEnabled)
			cfg.Checks.Quality = false
			cfg.Checks.Security = false
			cfg.Checks.DesignRules.MaxMethodsPerType = 2

			const rule = "design.typescript.max-methods-per-type"
			assertRuleCount(t, runTypeScriptSemanticCacheScan(t, cfg), rule, 0)

			var methods strings.Builder
			methods.WriteString("export class Service {\n")
			for i := range 5 {
				methods.WriteString("  method" + strconv.Itoa(i) + "() {}\n")
			}
			methods.WriteString("}\n")
			writeFile(t, filepath.Join(dir, "src", "service.ts"), methods.String())
			assertRuleCount(t, runTypeScriptSemanticCacheScan(t, cfg), rule, 1)

			writeFile(t, filepath.Join(dir, "src", "service.ts"), "export class Service {\n  one() {}\n}\n")
			assertRuleCount(t, runTypeScriptSemanticCacheScan(t, cfg), rule, 0)
		})
	}
}
