package runner

import (
	"time"

	"github.com/devr-tools/codeguard/internal/codeguard/core"
	"github.com/devr-tools/codeguard/internal/codeguard/scantiming"
)

// newScanTimings returns the scan's timing recorder, or nil when the caller
// did not ask for timings; a nil recorder turns every timing hook into a
// no-op.
func newScanTimings(opts core.ScanOptions) *scantiming.Recorder {
	if !opts.Timings {
		return nil
	}
	return scantiming.New()
}

func scanTimingsArtifact(timings *scantiming.Recorder) core.Artifact {
	snapshot := timings.Snapshot()
	entries := make([]core.ScanTimingEntry, 0, len(snapshot))
	for _, entry := range snapshot {
		entries = append(entries, core.ScanTimingEntry{
			Kind:        string(entry.Kind),
			Name:        entry.Name,
			Calls:       entry.Calls,
			TotalMS:     milliseconds(entry.Total),
			MaxMS:       milliseconds(entry.Max),
			CacheHits:   entry.CacheHits,
			CacheMisses: entry.CacheMisses,
		})
	}
	return core.NewScanTimingsArtifact(core.ScanTimingsArtifact{
		WallMS:  milliseconds(timings.Wall()),
		Entries: entries,
	})
}

// milliseconds rounds d to microsecond precision, in milliseconds.
func milliseconds(d time.Duration) float64 {
	return float64(d.Round(time.Microsecond)) / float64(time.Millisecond)
}
