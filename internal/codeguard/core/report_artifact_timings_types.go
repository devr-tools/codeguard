package core

// ReportArtifactKindScanTimings is the kind of the opt-in scan timings
// artifact (ScanOptions.Timings, `codeguard scan -timings`).
const ReportArtifactKindScanTimings = "scan_timings"

// ScanTimingsArtifact is the wall-clock cost breakdown of one scan. It is only
// present when timings were requested, because its values differ on every run
// and would otherwise make reports non-reproducible.
type ScanTimingsArtifact struct {
	// WallMS is the scan's end-to-end wall time in milliseconds.
	WallMS float64 `json:"wall_ms"`
	// Entries are sorted by TotalMS, longest first. Entries that ran
	// concurrently (sections, parallel passes) sum to more than WallMS.
	Entries []ScanTimingEntry `json:"entries"`
}

// ScanTimingEntry aggregates every call of one timed unit. Kind is one of
// phase, section, file_pass (Name is the cache section id), target_pass (Name
// is the check function), walk (Name is the target directory) or external
// (Name is the subprocess).
type ScanTimingEntry struct {
	Kind    string  `json:"kind"`
	Name    string  `json:"name"`
	Calls   int     `json:"calls"`
	TotalMS float64 `json:"total_ms"`
	MaxMS   float64 `json:"max_ms"`
	// CacheHits and CacheMisses are set on file_pass entries: files replayed
	// from the scan cache versus evaluated. With the cache disabled every
	// evaluated file is a miss.
	CacheHits   int64 `json:"cache_hits,omitempty"`
	CacheMisses int64 `json:"cache_misses,omitempty"`
}

// NewScanTimingsArtifact wraps a timings breakdown as a report artifact.
func NewScanTimingsArtifact(timings ScanTimingsArtifact) Artifact {
	return Artifact{
		ID:          ReportArtifactKindScanTimings,
		Kind:        ReportArtifactKindScanTimings,
		ScanTimings: &timings,
	}
}
