package checks_test

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/devr-tools/codeguard/pkg/codeguard"
)

// The whole-target passes below used to run in full on every scan. They now
// cache per-file results (evidence counts, import specifiers, file-local AI
// checks) and recompute only what an edit can reach. Each test edits a file
// OTHER than the one whose result changes, then requires the warm cached scan
// to equal a fresh uncached scan of the edited tree, and the edit to have
// actually changed that result.

func unresolvedSymbolCount(report codeguard.Report, language string) string {
	for _, section := range report.Sections {
		for _, diagnostic := range section.Diagnostics {
			if diagnostic.ID == "quality.structural-unresolved-symbols" && diagnostic.Metadata["language"] == language {
				return diagnostic.Metadata["count"]
			}
		}
	}
	return ""
}

// ruleFindingKeys lists rule|path|line|message for every finding of ruleID,
// sorted, so a stale replay of any one of them shows up as a difference.
func ruleFindingKeys(report codeguard.Report, ruleID string) []string {
	var keys []string
	for _, section := range report.Sections {
		for _, finding := range section.Findings {
			if finding.RuleID == ruleID {
				keys = append(keys, filepath.ToSlash(finding.Path)+"|"+finding.Message)
			}
		}
	}
	sort.Strings(keys)
	return keys
}

func forceGoTypeScriptPath(t *testing.T) {
	t.Helper()
	// Keep the Node semantic engine out of these tests: a discoverable
	// typescript.js would otherwise take over the TypeScript passes.
	invalid := filepath.Join(t.TempDir(), "typescript.js")
	if err := os.WriteFile(invalid, []byte("not a typescript lib"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEGUARD_TYPESCRIPT_LIB_PATH", invalid)
}

func TestCacheGoUnresolvedEvidenceFollowsSiblingDeclarations(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "touch.go"), "package sample\n\nfunc Touch() {\n\tshared.Count = 1\n}\n")
	writeFile(t, filepath.Join(dir, "other.go"), "package sample\n\nfunc Other() int { return 1 }\n")

	uncachedCfg := qualityPrecisionConfig(dir)
	cfg := cachedScanConfig(t, uncachedCfg)
	before := runQualityPrecisionScan(t, cfg)
	if got, want := unresolvedSymbolCount(before, "go"), unresolvedSymbolCount(runQualityPrecisionScan(t, uncachedCfg), "go"); got != want || got == "" {
		t.Fatalf("first scan unresolved go count = %q, uncached %q; want equal and present", got, want)
	}

	// Declaring the package variable in the sibling resolves touch.go's
	// mutation target, although touch.go itself is unchanged.
	writeFile(t, filepath.Join(dir, "other.go"), "package sample\n\nvar shared struct{ Count int }\n\nfunc Other() int { return 1 }\n")
	after := runQualityPrecisionScan(t, cfg)
	want := unresolvedSymbolCount(runQualityPrecisionScan(t, uncachedCfg), "go")
	if want == unresolvedSymbolCount(before, "go") {
		t.Fatalf("fixture invalid: the sibling declaration did not change the unresolved count (%q)", want)
	}
	if got := unresolvedSymbolCount(after, "go"); got != want {
		t.Fatalf("cached scan unresolved go count = %q, want uncached %q (stale per-file evidence replayed)", got, want)
	}
}

func TestCacheTypeScriptUnresolvedEvidenceMatchesUncached(t *testing.T) {
	forceGoTypeScriptPath(t)
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a.ts"), "export function touch(): void {\n  mystery.value = 1;\n}\n")
	uncachedCfg := qualityPrecisionConfigForLanguage(dir, "typescript")
	cfg := cachedScanConfig(t, uncachedCfg)

	for step, edit := range []func(){
		func() {},
		func() {
			writeFile(t, filepath.Join(dir, "b.ts"), "export function poke(): void {\n  other.value = 2;\n}\n")
		},
		func() { _ = os.Remove(filepath.Join(dir, "a.ts")) },
	} {
		edit()
		got := unresolvedSymbolCount(runQualityPrecisionScan(t, cfg), "typescript")
		want := unresolvedSymbolCount(runQualityPrecisionScan(t, uncachedCfg), "typescript")
		if got != want {
			t.Fatalf("step %d: cached unresolved typescript count = %q, want uncached %q", step, got, want)
		}
	}
}

// The hallucinated-import check resolves relative imports against the
// filesystem. Removing or adding the imported module must change the verdict
// for the unchanged importing file on a warm run.
func TestCacheScriptImportsResolveAgainstCurrentFiles(t *testing.T) {
	forceGoTypeScriptPath(t)
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "package.json"), "{\"name\": \"sample\", \"dependencies\": {}}\n")
	writeFile(t, filepath.Join(dir, "src", "main.ts"), "import { helper } from \"./helper\";\nimport { util } from \"../lib/util.js\";\n\nexport const value = helper + util;\n")
	writeFile(t, filepath.Join(dir, "src", "helper.ts"), "export const helper = 1;\n")
	writeFile(t, filepath.Join(dir, "lib", "util.ts"), "export const util = 2;\n")

	uncachedCfg := qualityPrecisionConfigForLanguage(dir, "typescript")
	cfg := cachedScanConfig(t, uncachedCfg)
	const rule = "quality.ai.hallucinated-import"

	steps := []struct {
		name string
		edit func()
		want int
	}{
		{name: "both resolve", edit: func() {}, want: 0},
		{name: "helper removed", edit: func() { _ = os.Remove(filepath.Join(dir, "src", "helper.ts")) }, want: 1},
		{name: "util moved", edit: func() {
			_ = os.Rename(filepath.Join(dir, "lib", "util.ts"), filepath.Join(dir, "lib", "util2.ts"))
		}, want: 2},
		{name: "helper restored as directory index", edit: func() {
			writeFile(t, filepath.Join(dir, "src", "helper", "index.ts"), "export const helper = 3;\n")
		}, want: 1},
	}
	for _, step := range steps {
		step.edit()
		got := ruleFindingKeys(runQualityPrecisionScan(t, cfg), rule)
		want := ruleFindingKeys(runQualityPrecisionScan(t, uncachedCfg), rule)
		if len(want) != step.want {
			t.Fatalf("%s: fixture invalid: uncached scan reports %v, want %d findings", step.name, want, step.want)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: cached scan reports %v, want uncached %v", step.name, got, want)
		}
	}
}

func TestCachePythonImportsResolveAgainstCurrentFiles(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "requirements.txt"), "requests==2.0\n")
	writeFile(t, filepath.Join(dir, "app.py"), "import requests\nimport helper\n\n\ndef run():\n    return helper.VALUE\n")
	writeFile(t, filepath.Join(dir, "helper.py"), "VALUE = 1\n")

	uncachedCfg := qualityPrecisionConfigForLanguage(dir, "python")
	cfg := cachedScanConfig(t, uncachedCfg)
	const rule = "quality.ai.hallucinated-import"
	for _, step := range []struct {
		name string
		edit func()
		want int
	}{
		{name: "helper present", edit: func() {}, want: 0},
		{name: "helper removed", edit: func() { _ = os.Remove(filepath.Join(dir, "helper.py")) }, want: 1},
	} {
		step.edit()
		got := ruleFindingKeys(runQualityPrecisionScan(t, cfg), rule)
		want := ruleFindingKeys(runQualityPrecisionScan(t, uncachedCfg), rule)
		if len(want) != step.want {
			t.Fatalf("%s: fixture invalid: uncached scan reports %v, want %d findings", step.name, want, step.want)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: cached scan reports %v, want uncached %v", step.name, got, want)
		}
	}
}

// The design import graph caches each file's import specifiers, but resolves
// them against the current module set: moving a module away must break the
// cycle through the unchanged importer.
func TestCacheTypeScriptImportGraphResolvesAgainstCurrentModules(t *testing.T) {
	forceGoTypeScriptPath(t)
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "src", "a.ts"), "import { b } from \"./b\";\nexport const a = () => b;\n")
	writeFile(t, filepath.Join(dir, "src", "b.ts"), "import { a } from \"./a\";\nexport const b = () => a;\n")

	uncachedCfg := qualityPrecisionConfigForLanguage(dir, "typescript")
	uncachedCfg.Checks.Quality = false
	uncachedCfg.Checks.Design = true
	cfg := cachedScanConfig(t, uncachedCfg)
	const rule = "design.typescript.import-cycle"
	for _, step := range []struct {
		name  string
		edit  func()
		cycle bool
	}{
		{name: "cycle", edit: func() {}, cycle: true},
		{name: "b moved", edit: func() {
			_ = os.Rename(filepath.Join(dir, "src", "b.ts"), filepath.Join(dir, "src", "c.ts"))
		}, cycle: false},
	} {
		step.edit()
		got := ruleFindingKeys(runQualityPrecisionScan(t, cfg), rule)
		want := ruleFindingKeys(runQualityPrecisionScan(t, uncachedCfg), rule)
		if (len(want) > 0) != step.cycle {
			t.Fatalf("%s: fixture invalid: uncached scan reports %v, want cycle=%t", step.name, want, step.cycle)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: cached scan reports %v, want uncached %v", step.name, got, want)
		}
	}
}

// The Go AI pass caches each file's results, including its share of the
// package-wide unused-function check and its import list. A reference added
// in a sibling must retire the unused finding for the unchanged declaring
// file, and a go.mod rename must make the unchanged importer's import
// hallucinated.
func TestCacheGoAIChecksFollowSiblingsAndGoMod(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "go.mod"), "module example.com/m\n\ngo 1.22\n")
	writeFile(t, filepath.Join(dir, "lib", "lib.go"), "package lib\n\nfunc helper() int { return 1 }\n\n// Value is exported.\nfunc Value() int { return 2 }\n")
	writeFile(t, filepath.Join(dir, "app", "app.go"), "package app\n\nimport \"example.com/m/lib\"\n\n// Run uses lib.\nfunc Run() int { return lib.Value() }\n")

	uncachedCfg := qualityPrecisionConfig(dir)
	cfg := cachedScanConfig(t, uncachedCfg)
	for _, step := range []struct {
		name   string
		edit   func()
		rule   string
		expect int
	}{
		{name: "helper unused", edit: func() {}, rule: "quality.ai.dead-code", expect: 1},
		{name: "helper referenced from a sibling", edit: func() {
			writeFile(t, filepath.Join(dir, "lib", "use.go"), "package lib\n\nvar used = helper\n")
		}, rule: "quality.ai.dead-code", expect: 0},
		{name: "imports resolve", edit: func() {}, rule: "quality.ai.hallucinated-import", expect: 0},
		{name: "module renamed", edit: func() {
			writeFile(t, filepath.Join(dir, "go.mod"), "module example.com/renamed\n\ngo 1.22\n")
		}, rule: "quality.ai.hallucinated-import", expect: 1},
	} {
		step.edit()
		got := ruleFindingKeys(runQualityPrecisionScan(t, cfg), step.rule)
		want := ruleFindingKeys(runQualityPrecisionScan(t, uncachedCfg), step.rule)
		if len(want) != step.expect {
			t.Fatalf("%s: fixture invalid: uncached scan reports %v, want %d %s findings", step.name, want, step.expect, step.rule)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: cached scan reports %v, want uncached %v", step.name, got, want)
		}
	}
}

// The file-local AI checks are cached against the target-wide dominant naming
// convention: shifting the convention through other files must re-judge the
// unchanged file.
func TestCacheScriptNamingDriftFollowsDominantConvention(t *testing.T) {
	forceGoTypeScriptPath(t)
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "odd.ts"), "export const snake_one = 1;\nexport const snake_two = 2;\nexport const snake_three = 3;\n")
	for _, name := range []string{"a", "b", "c"} {
		writeFile(t, filepath.Join(dir, name+".ts"), "export const camelOne = 1;\nexport const camelTwo = 2;\nexport const camelThree = 3;\n")
	}
	uncachedCfg := qualityPrecisionConfigForLanguage(dir, "typescript")
	cfg := cachedScanConfig(t, uncachedCfg)
	const rule = "quality.ai.naming-drift"

	before := ruleFindingKeys(runQualityPrecisionScan(t, cfg), rule)
	if want := ruleFindingKeys(runQualityPrecisionScan(t, uncachedCfg), rule); !reflect.DeepEqual(before, want) {
		t.Fatalf("first scan: cached %v, want uncached %v", before, want)
	}
	// Turn the majority snake_case; odd.ts itself does not change.
	for _, name := range []string{"a", "b", "c"} {
		writeFile(t, filepath.Join(dir, name+".ts"), "export const snake_a = 1;\nexport const snake_b = 2;\nexport const snake_c = 3;\n")
	}
	got := ruleFindingKeys(runQualityPrecisionScan(t, cfg), rule)
	want := ruleFindingKeys(runQualityPrecisionScan(t, uncachedCfg), rule)
	if reflect.DeepEqual(want, before) {
		t.Fatalf("fixture invalid: the convention shift left the naming-drift findings unchanged (%v)", want)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("after the convention shift: cached %v, want uncached %v", got, want)
	}
}
