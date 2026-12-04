package support_test

import (
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"

	checkSupport "github.com/devr-tools/codeguard/internal/codeguard/checks/support"
	"github.com/devr-tools/codeguard/internal/codeguard/core"
	runnersupport "github.com/devr-tools/codeguard/internal/codeguard/runner/support"
)

// cachedScanRecorder is a CachedFileScan evaluator that records which files it
// evaluated, so a test can tell a cache replay from a recomputation.
type cachedScanRecorder struct {
	mu        sync.Mutex
	evaluated []string
}

func (r *cachedScanRecorder) evaluate(rel string, data []byte) checkSupport.CachedFileResult {
	r.mu.Lock()
	r.evaluated = append(r.evaluated, rel)
	r.mu.Unlock()
	return checkSupport.CachedFileResult{
		Findings: []core.Finding{{RuleID: "test.rule", Path: rel, Line: 1, Message: string(data)}},
		Value:    []byte("value of " + rel),
	}
}

func (r *cachedScanRecorder) take() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := append([]string(nil), r.evaluated...)
	r.evaluated = nil
	return out
}

func cachedScanContext(t *testing.T, dir string) runnersupport.Context {
	t.Helper()
	return runnersupport.Context{
		Cfg:   core.Config{Targets: []core.TargetConfig{{Name: "repo", Path: dir}}},
		Cache: runnersupport.LoadScanCache(filepath.Join(t.TempDir(), "cache.json")),
	}
}

func sortedStrings(values []string) []string {
	out := append([]string(nil), values...)
	sort.Strings(out)
	return out
}

// TestScanCachedFilesReplaysUnchangedFilesAndRecomputesDependents pins the
// contract the whole-target passes rely on: a warm run replays every
// unchanged file without calling the evaluator, returns the same results in
// listing order, and recomputes every file whose own content or declared
// dependency (here: a sibling in the same directory) changed.
func TestScanCachedFilesReplaysUnchangedFilesAndRecomputesDependents(t *testing.T) {
	dir := t.TempDir()
	writeScanFile(t, dir, "pkg/a.src", "alpha")
	writeScanFile(t, dir, "pkg/b.src", "beta")
	writeScanFile(t, dir, "other/c.src", "gamma")
	writeScanFile(t, dir, "notes.txt", "ignored")

	sc := cachedScanContext(t, dir)
	target := sc.Cfg.Targets[0]
	recorder := &cachedScanRecorder{}
	scan := checkSupport.CachedFileScan{
		SectionID: "quality-test-cached",
		Include:   func(rel string) bool { return strings.HasSuffix(rel, ".src") },
		Deps:      checkSupport.FileScanDependencies{PackageFiles: func(rel string) bool { return strings.HasSuffix(rel, ".src") }},
		Evaluate:  recorder.evaluate,
	}

	cold := runnersupport.ScanCachedFiles(sc, target, scan)
	if got := sortedStrings(recorder.take()); !reflect.DeepEqual(got, []string{"other/c.src", "pkg/a.src", "pkg/b.src"}) {
		t.Fatalf("cold run evaluated %v, want every included file", got)
	}
	var rels []string
	for _, result := range cold {
		rels = append(rels, result.Rel)
		for _, finding := range result.Findings {
			if finding.TargetPath != "" {
				t.Fatalf("finding %+v is stamped with a target; CachedFileScan must leave findings unbound", finding)
			}
		}
	}
	if !reflect.DeepEqual(rels, []string{"other/c.src", "pkg/a.src", "pkg/b.src"}) {
		t.Fatalf("results in order %v, want listing order", rels)
	}

	warm := runnersupport.ScanCachedFiles(sc, target, scan)
	if got := recorder.take(); len(got) != 0 {
		t.Fatalf("warm run evaluated %v, want every file replayed from the cache", got)
	}
	if !reflect.DeepEqual(warm, cold) {
		t.Fatalf("warm results differ from cold:\nwarm: %+v\ncold: %+v", warm, cold)
	}

	// Only b.src changes, so a.src (same directory, depends on it) must be
	// recomputed as well, while other/c.src is still replayed.
	writeScanFile(t, dir, "pkg/b.src", "beta, edited")
	edited := runnersupport.ScanCachedFiles(sc, target, scan)
	if got := sortedStrings(recorder.take()); !reflect.DeepEqual(got, []string{"pkg/a.src", "pkg/b.src"}) {
		t.Fatalf("after a sibling edit the scan evaluated %v, want both files of the edited directory", got)
	}
	if edited[2].Findings[0].Message != "beta, edited" {
		t.Fatalf("edited file result = %+v, want the new content", edited[2])
	}
}

// TestScanCachedFilesWithoutCacheAlwaysEvaluates covers cache.enabled=false:
// a Context without a findings cache evaluates every file on every run.
func TestScanCachedFilesWithoutCacheAlwaysEvaluates(t *testing.T) {
	dir := t.TempDir()
	writeScanFile(t, dir, "a.src", "alpha")
	sc := runnersupport.Context{Cfg: core.Config{Targets: []core.TargetConfig{{Name: "repo", Path: dir}}}}
	recorder := &cachedScanRecorder{}
	scan := checkSupport.CachedFileScan{SectionID: "quality-test-cached", Include: func(string) bool { return true }, Evaluate: recorder.evaluate}
	for run := 0; run < 2; run++ {
		runnersupport.ScanCachedFiles(sc, sc.Cfg.Targets[0], scan)
		if got := recorder.take(); !reflect.DeepEqual(got, []string{"a.src"}) {
			t.Fatalf("run %d evaluated %v, want a.src", run, got)
		}
	}
}

// TestScanCachedFilesEvaluatesBinaryLookingFiles: unlike ScanTargetFiles, the
// pass stands in for VisitTargetFiles-style loops, which never skipped
// binary-looking content, so it must not either.
func TestScanCachedFilesEvaluatesBinaryLookingFiles(t *testing.T) {
	dir := t.TempDir()
	writeScanFile(t, dir, "blob.src", "head\x00\x01\x02tail")
	sc := runnersupport.Context{Cfg: core.Config{Targets: []core.TargetConfig{{Name: "repo", Path: dir}}}}
	recorder := &cachedScanRecorder{}
	results := runnersupport.ScanCachedFiles(sc, sc.Cfg.Targets[0], checkSupport.CachedFileScan{
		SectionID: "quality-test-cached",
		Include:   func(string) bool { return true },
		Evaluate:  recorder.evaluate,
	})
	if len(results) != 1 || len(recorder.take()) != 1 {
		t.Fatalf("binary-looking file results = %+v, want it evaluated", results)
	}
}

// TestScanCachedFilesRefreshesFingerprintsFromAnotherTarget: an unbound
// finding's fingerprints come from the first target holding its path. When a
// second target's file is the one scanned, editing the first target's copy
// must still change the replayed fingerprints, though the scanned file and
// its cache key are unchanged.
func TestScanCachedFilesRefreshesFingerprintsFromAnotherTarget(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	writeScanFile(t, first, "shared.src", "first copy\n")
	writeScanFile(t, second, "shared.src", "second copy\n")
	cfg := core.Config{Targets: []core.TargetConfig{{Name: "one", Path: first}, {Name: "two", Path: second}}}
	newContext := func(cache *runnersupport.ScanCache) runnersupport.Context {
		return runnersupport.Context{Cfg: cfg, Cache: cache}
	}
	evaluate := func(sc runnersupport.Context) func(string, []byte) checkSupport.CachedFileResult {
		return func(rel string, _ []byte) checkSupport.CachedFileResult {
			return checkSupport.CachedFileResult{Findings: []core.Finding{runnersupport.NewFinding(sc, runnersupport.FindingInput{RuleID: "test.rule", Path: rel, Line: 1, Message: "m"})}}
		}
	}
	scanSecond := func(sc runnersupport.Context) core.Finding {
		results := runnersupport.ScanCachedFiles(sc, cfg.Targets[1], checkSupport.CachedFileScan{
			SectionID: "quality-test-cached",
			Include:   func(string) bool { return true },
			Evaluate:  evaluate(sc),
		})
		if len(results) != 1 || len(results[0].Findings) != 1 {
			t.Fatalf("results = %+v, want one finding", results)
		}
		return results[0].Findings[0]
	}

	cached := newContext(runnersupport.LoadScanCache(filepath.Join(t.TempDir(), "cache.json")))
	scanSecond(cached)
	writeScanFile(t, first, "shared.src", "first copy, edited\n")
	replayed := scanSecond(cached)
	fresh := scanSecond(newContext(nil))
	if replayed.Fingerprint != fresh.Fingerprint || replayed.ContextFingerprint != fresh.ContextFingerprint || replayed.ContentFingerprint != fresh.ContentFingerprint {
		t.Fatalf("replayed fingerprints %q/%q/%q, want the uncached %q/%q/%q",
			replayed.Fingerprint, replayed.ContextFingerprint, replayed.ContentFingerprint,
			fresh.Fingerprint, fresh.ContextFingerprint, fresh.ContentFingerprint)
	}
}

func TestLineTextsRoundTripArbitraryBytes(t *testing.T) {
	items := []checkSupport.LineText{
		{Line: 1, Text: "./plain"},
		{Line: 12, Text: "with\nnewline and : colon"},
		{Line: 3, Text: "invalid \xff utf-8"},
		{Line: 4, Text: ""},
	}
	got, ok := checkSupport.DecodeLineTexts(checkSupport.EncodeLineTexts(items))
	if !ok || !reflect.DeepEqual(got, items) {
		t.Fatalf("round trip = %#v (ok=%t), want %#v", got, ok, items)
	}
	if got, ok := checkSupport.DecodeLineTexts(nil); !ok || len(got) != 0 {
		t.Fatalf("empty value decodes to %#v (ok=%t), want no items", got, ok)
	}
	for _, malformed := range []string{"x", "1 ", "1 9:short", "a 1:b"} {
		if _, ok := checkSupport.DecodeLineTexts([]byte(malformed)); ok {
			t.Fatalf("malformed value %q decoded", malformed)
		}
	}
}
