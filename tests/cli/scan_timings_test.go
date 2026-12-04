package cli_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/devr-tools/codeguard/internal/cli"
)

// writeTimingsScanConfig writes a small Go repository and a quality-only scan
// config for it, returning the config path.
func writeTimingsScanConfig(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/timings\n\ngo 1.23.0\n"), 0o600); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o600); err != nil {
		t.Fatalf("write main.go: %v", err)
	}
	configPath := filepath.Join(dir, "codeguard.json")
	config := `{
  "name": "timings-scan",
  "targets": [{"name": "repo", "path": ".", "language": "go"}],
  "checks": {"quality": true, "design": false, "security": false, "prompts": false, "ci": false, "context": false, "performance": false},
  "cache": {"enabled": false},
  "output": {"format": "text"}
}`
	if err := os.WriteFile(configPath, []byte(config), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return configPath
}

func runTimingsScan(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := cli.Run(append([]string{"scan"}, args...), strings.NewReader(""), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestScanTimingsFlagPrintsSummaryToStderr(t *testing.T) {
	configPath := writeTimingsScanConfig(t)
	code, stdout, stderr := runTimingsScan(t, "-config", configPath, "-quiet", "-timings")
	if code != 0 {
		t.Fatalf("scan exit = %d, stderr = %s", code, stderr)
	}
	if !strings.Contains(stderr, "scan timings: wall ") {
		t.Fatalf("stderr lacks the timing summary:\n%s", stderr)
	}
	for _, want := range []string{"KIND", "CACHE HIT/MISS", "section", "quality", "phase", "sections", "file_pass"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("timing summary lacks %q:\n%s", want, stderr)
		}
	}
	if strings.Contains(stdout, "scan timings") {
		t.Fatalf("timing summary leaked into stdout:\n%s", stdout)
	}
}

func TestScanWithoutTimingsFlagPrintsNoSummary(t *testing.T) {
	configPath := writeTimingsScanConfig(t)
	code, stdout, stderr := runTimingsScan(t, "-config", configPath, "-quiet", "-format", "json")
	if code != 0 {
		t.Fatalf("scan exit = %d, stderr = %s", code, stderr)
	}
	if strings.Contains(stderr, "scan timings") {
		t.Fatalf("summary printed without -timings:\n%s", stderr)
	}
	if strings.Contains(stdout, "scan_timings") {
		t.Fatal("JSON report carries scan_timings without -timings")
	}
}

func TestScanTimingsFlagAddsArtifactToJSON(t *testing.T) {
	configPath := writeTimingsScanConfig(t)
	code, stdout, stderr := runTimingsScan(t, "-config", configPath, "-quiet", "-format", "json", "-timings")
	if code != 0 {
		t.Fatalf("scan exit = %d, stderr = %s", code, stderr)
	}
	var report struct {
		Artifacts []struct {
			Kind        string `json:"kind"`
			ScanTimings *struct {
				WallMS  float64 `json:"wall_ms"`
				Entries []struct {
					Kind string `json:"kind"`
					Name string `json:"name"`
				} `json:"entries"`
			} `json:"scan_timings"`
		} `json:"artifacts"`
	}
	if err := json.Unmarshal([]byte(stdout), &report); err != nil {
		t.Fatalf("stdout is not a JSON report: %v\n%s", err, stdout)
	}
	found := false
	for _, artifact := range report.Artifacts {
		if artifact.Kind != "scan_timings" || artifact.ScanTimings == nil {
			continue
		}
		found = true
		if artifact.ScanTimings.WallMS <= 0 || len(artifact.ScanTimings.Entries) == 0 {
			t.Fatalf("empty scan_timings artifact: %+v", artifact.ScanTimings)
		}
	}
	if !found {
		t.Fatalf("JSON report has no scan_timings artifact:\n%s", stdout)
	}
	if !strings.Contains(stderr, "scan timings: wall ") {
		t.Fatalf("stderr lacks the timing summary in JSON mode:\n%s", stderr)
	}
}

func TestScanTimingsFlagRejectsNonBoolValue(t *testing.T) {
	code, _, stderr := runTimingsScan(t, "-timings=sometimes")
	if code == 0 {
		t.Fatal("scan accepted -timings=sometimes")
	}
	if !strings.Contains(stderr, "timings") {
		t.Fatalf("flag error does not name -timings: %s", stderr)
	}
}

func TestScanCPUProfileFlagWritesProfile(t *testing.T) {
	configPath := writeTimingsScanConfig(t)
	profilePath := filepath.Join(t.TempDir(), "scan.cpu.pprof")
	code, _, stderr := runTimingsScan(t, "-config", configPath, "-quiet", "-cpuprofile", profilePath)
	if code != 0 {
		t.Fatalf("scan exit = %d, stderr = %s", code, stderr)
	}
	info, err := os.Stat(profilePath)
	if err != nil {
		t.Fatalf("stat CPU profile: %v", err)
	}
	if info.Size() == 0 {
		t.Fatal("CPU profile is empty")
	}
}

func TestScanCPUProfileFlagFailsBeforeScanningOnBadPath(t *testing.T) {
	configPath := writeTimingsScanConfig(t)
	profilePath := filepath.Join(t.TempDir(), "missing", "scan.cpu.pprof")
	code, stdout, stderr := runTimingsScan(t, "-config", configPath, "-cpuprofile", profilePath)
	if code == 0 {
		t.Fatal("scan with an unwritable -cpuprofile path returned success")
	}
	if !strings.Contains(stderr, "CPU profile") {
		t.Fatalf("CPU profile failure was not diagnosed: %s", stderr)
	}
	if strings.Contains(stderr, "scan started") || stdout != "" {
		t.Fatalf("scan ran despite the bad -cpuprofile path: stdout=%q stderr=%q", stdout, stderr)
	}
}
