package support_test

import (
	"context"
	"testing"
	"time"

	checksupport "github.com/devr-tools/codeguard/internal/codeguard/checks/support"
	"github.com/devr-tools/codeguard/internal/codeguard/execlimit"
	"github.com/devr-tools/codeguard/internal/codeguard/scantiming"
)

func TestScanTimingNilRecorderIsANoOp(t *testing.T) {
	var recorder *scantiming.Recorder
	recorder.Start(scantiming.KindSection, "quality")()
	recorder.Add(scantiming.KindPhase, "setup", time.Second)
	pass := recorder.StartFilePass("quality-go")
	pass.Count(true)
	pass.Done()
	if got := recorder.Snapshot(); got != nil {
		t.Fatalf("nil recorder snapshot = %+v, want nil", got)
	}
	if recorder.Wall() != 0 {
		t.Fatal("nil recorder reports wall time")
	}
	if scantiming.FromContext(context.Background()) != nil {
		t.Fatal("plain context carries a recorder")
	}
	if ctx := scantiming.WithRecorder(context.Background(), nil); scantiming.FromContext(ctx) != nil {
		t.Fatal("WithRecorder(nil) attached a recorder")
	}
	scantiming.Start(context.Background(), scantiming.KindExternal, "node")()
}

func TestScanTimingAggregatesAndSortsEntries(t *testing.T) {
	recorder := scantiming.New()
	recorder.Add(scantiming.KindSection, "design", 2*time.Millisecond)
	recorder.Add(scantiming.KindSection, "quality", 5*time.Millisecond)
	recorder.Add(scantiming.KindSection, "quality", 3*time.Millisecond)
	recorder.Add(scantiming.KindExternal, "node typescript-semantic", 4*time.Millisecond)

	got := recorder.Snapshot()
	if len(got) != 3 {
		t.Fatalf("snapshot has %d entries, want 3: %+v", len(got), got)
	}
	quality := got[0]
	if quality.Name != "quality" || quality.Calls != 2 || quality.Total != 8*time.Millisecond || quality.Max != 5*time.Millisecond {
		t.Fatalf("first entry = %+v, want quality with 2 calls, 8ms total, 5ms max", quality)
	}
	if got[1].Name != "node typescript-semantic" || got[2].Name != "design" {
		t.Fatalf("entries not sorted by total, longest first: %+v", got)
	}
}

func TestScanTimingFilePassCountsHitsAndMissesConcurrently(t *testing.T) {
	recorder := scantiming.New()
	for range 2 {
		pass := recorder.StartFilePass("security-secrets")
		checksupport.ParallelIndexed(40, 4, func(i int) struct{} {
			pass.Count(i%4 == 0)
			return struct{}{}
		})
		pass.Done()
	}
	got := recorder.Snapshot()
	if len(got) != 1 {
		t.Fatalf("snapshot = %+v, want one file_pass entry", got)
	}
	entry := got[0]
	if entry.Kind != scantiming.KindFilePass || entry.Calls != 2 || entry.CacheMisses != 20 || entry.CacheHits != 60 {
		t.Fatalf("entry = %+v, want file_pass with 2 calls, 60 hits, 20 misses", entry)
	}
}

func TestScanTimingContextCarriesRecorder(t *testing.T) {
	recorder := scantiming.New()
	ctx := scantiming.WithRecorder(context.Background(), recorder)
	if scantiming.FromContext(ctx) != recorder {
		t.Fatal("FromContext did not return the attached recorder")
	}
	scantiming.Start(ctx, scantiming.KindExternal, "govulncheck")()
	execlimit.StartTiming(ctx, "/usr/local/go/bin/go", []string{"build", "-o", "x"})()
	names := map[string]bool{}
	for _, entry := range recorder.Snapshot() {
		names[entry.Name] = true
	}
	if !names["govulncheck"] || !names["go build"] {
		t.Fatalf("recorded names = %v, want govulncheck and go build", names)
	}
}

func TestExeclimitCommandLabel(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"/usr/bin/go", []string{"build", "-o", "out"}, "go build"},
		{"cargo", []string{"check", "--message-format=json"}, "cargo check"},
		{"govulncheck", []string{"./..."}, "govulncheck"},
		{"clang-format", []string{"--dry-run", "--Werror", "--", "src/a.cc"}, "clang-format"},
		{"clang-tidy", []string{"src/a.cc"}, "clang-tidy"},
		{"node", nil, "node"},
	} {
		if got := execlimit.CommandLabel(tc.name, tc.args); got != tc.want {
			t.Errorf("CommandLabel(%q, %q) = %q, want %q", tc.name, tc.args, got, tc.want)
		}
	}
}
