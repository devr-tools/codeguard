package codeguard_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/devr-tools/codeguard/pkg/codeguard"
)

func scanTimingsFixtureConfig(t *testing.T) codeguard.Config {
	t.Helper()
	root := t.TempDir()
	writeArtifactFile(t, filepath.Join(root, "go.mod"), "module example.com/timings\n\ngo 1.23\n")
	writeArtifactFile(t, filepath.Join(root, "main.go"), "package main\n\nfunc main() {}\n")
	writeArtifactFile(t, filepath.Join(root, "util.go"), "package main\n\nfunc helper() int { return 1 }\n")
	cacheEnabled := true
	contextDisabled := false
	return codeguard.Config{
		Name:    "timings",
		Targets: []codeguard.TargetConfig{{Name: "repo", Path: root, Language: "go"}},
		Checks: codeguard.CheckConfig{
			Quality:  true,
			Security: true,
			Context:  &contextDisabled,
			SecurityRules: codeguard.SecurityRulesConfig{
				GovulncheckMode: "off",
			},
		},
		Cache:  codeguard.CacheConfig{Enabled: &cacheEnabled, Path: filepath.Join(t.TempDir(), "cache.json")},
		Output: codeguard.OutputConfig{Format: "json"},
	}
}

func scanTimings(report codeguard.Report) *codeguard.ScanTimingsArtifact {
	for _, artifact := range report.Artifacts {
		if artifact.Kind == codeguard.ReportArtifactKindScanTimings {
			return artifact.ScanTimings
		}
	}
	return nil
}

func TestScanWithoutTimingsHasNoTimingsArtifact(t *testing.T) {
	report, err := codeguard.RunWithOptions(context.Background(), scanTimingsFixtureConfig(t), codeguard.ScanOptions{Mode: codeguard.ScanModeFull})
	if err != nil {
		t.Fatalf("RunWithOptions: %v", err)
	}
	if timings := scanTimings(report); timings != nil {
		t.Fatalf("scan without Timings published a scan_timings artifact: %+v", timings)
	}
	data, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("marshal report: %v", err)
	}
	if strings.Contains(string(data), "scan_timings") {
		t.Fatal("JSON report mentions scan_timings although timings were off")
	}
}

// runTimedScan runs a full scan with timings on and returns the report and
// its scan_timings artifact.
func runTimedScan(t *testing.T, cfg codeguard.Config) (codeguard.Report, *codeguard.ScanTimingsArtifact) {
	t.Helper()
	report, err := codeguard.RunWithOptions(context.Background(), cfg, codeguard.ScanOptions{Mode: codeguard.ScanModeFull, Timings: true})
	if err != nil {
		t.Fatalf("RunWithOptions: %v", err)
	}
	timings := scanTimings(report)
	if timings == nil {
		t.Fatal("scan with Timings has no scan_timings artifact")
	}
	return report, timings
}

func TestScanTimingsRecordPhasesSectionsAndWalks(t *testing.T) {
	cfg := scanTimingsFixtureConfig(t)
	_, timings := runTimedScan(t, cfg)
	if timings.WallMS <= 0 {
		t.Fatalf("wall_ms = %v, want > 0", timings.WallMS)
	}
	for _, want := range []struct{ kind, name string }{
		{"phase", "setup"},
		{"phase", "sections"},
		{"section", "quality"},
		{"section", "security"},
		{"walk", filepath.Base(cfg.Targets[0].Path)},
	} {
		if findTimingEntry(timings, want.kind, want.name) == nil {
			t.Errorf("missing %s %q timing entry; entries: %+v", want.kind, want.name, timings.Entries)
		}
	}
	for i := 1; i < len(timings.Entries); i++ {
		if timings.Entries[i].TotalMS > timings.Entries[i-1].TotalMS {
			t.Fatalf("entries are not sorted by total_ms, longest first: %+v", timings.Entries)
		}
	}
}

func TestScanTimingsCountFilePassCacheHitsAndMisses(t *testing.T) {
	cfg := scanTimingsFixtureConfig(t)
	_, cold := runTimedScan(t, cfg)
	if len(filePassEntries(cold)) == 0 {
		t.Fatalf("no file_pass entries; entries: %+v", cold.Entries)
	}
	coldHits, coldMisses := filePassCacheCounts(cold)
	if coldHits != 0 || coldMisses == 0 {
		t.Fatalf("cold scan hits/misses = %d/%d, want 0 hits and some misses on an empty cache", coldHits, coldMisses)
	}

	warm, warmTimings := runTimedScan(t, cfg)
	warmHits, warmMisses := filePassCacheCounts(warmTimings)
	if warmHits != coldMisses || warmMisses != 0 {
		t.Fatalf("warm scan hits/misses = %d/%d, want %d/0 (every cold miss replayed from cache)", warmHits, warmMisses, coldMisses)
	}

	data, err := json.Marshal(warm)
	if err != nil {
		t.Fatalf("marshal report: %v", err)
	}
	for _, want := range []string{`"kind":"scan_timings"`, `"wall_ms":`, `"cache_hits":`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("JSON report lacks %s", want)
		}
	}
}

func filePassCacheCounts(timings *codeguard.ScanTimingsArtifact) (hits, misses int64) {
	for _, pass := range filePassEntries(timings) {
		hits += pass.CacheHits
		misses += pass.CacheMisses
	}
	return hits, misses
}

func findTimingEntry(timings *codeguard.ScanTimingsArtifact, kind, name string) *codeguard.ScanTimingEntry {
	for i := range timings.Entries {
		if timings.Entries[i].Kind == kind && timings.Entries[i].Name == name {
			return &timings.Entries[i]
		}
	}
	return nil
}

func filePassEntries(timings *codeguard.ScanTimingsArtifact) []codeguard.ScanTimingEntry {
	var out []codeguard.ScanTimingEntry
	for _, entry := range timings.Entries {
		if entry.Kind == "file_pass" {
			out = append(out, entry)
		}
	}
	return out
}
