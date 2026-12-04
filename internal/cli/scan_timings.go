package cli

import (
	"fmt"
	"io"
	"os"
	"runtime/pprof"
	"text/tabwriter"
	"time"

	service "github.com/devr-tools/codeguard/pkg/codeguard"
)

// startCPUProfile starts a Go CPU profile written to path and returns the
// function that stops it and closes the file. An empty path profiles nothing.
// Subprocesses (the node TypeScript runner, govulncheck, toolchain builds)
// run outside this process, so their time never appears in the profile; use
// -timings to see it.
func startCPUProfile(path string) (func() error, error) {
	if path == "" {
		return func() error { return nil }, nil
	}
	file, err := os.Create(path) //nolint:gosec // operator-supplied profile output path from the CLI
	if err != nil {
		return nil, fmt.Errorf("create CPU profile: %w", err)
	}
	if err := pprof.StartCPUProfile(file); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("start CPU profile: %w", err)
	}
	return func() error {
		pprof.StopCPUProfile()
		if err := file.Close(); err != nil {
			return fmt.Errorf("write CPU profile: %w", err)
		}
		return nil
	}, nil
}

// writeScanTimings prints the report's scan_timings artifact as a table,
// longest first. Totals of entries that ran concurrently overlap, so they
// add up to more than the wall time.
func writeScanTimings(w io.Writer, report service.Report) {
	timings := scanTimingsArtifact(report)
	if timings == nil {
		return
	}
	_, _ = fmt.Fprintf(w, "\nscan timings: wall %s (sections and passes run concurrently, so totals overlap)\n", formatTimingMS(timings.WallMS))
	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(table, "  KIND\tTOTAL\tCALLS\tMAX\tCACHE HIT/MISS\tNAME")
	for _, entry := range timings.Entries {
		cache := ""
		if entry.Kind == "file_pass" {
			cache = fmt.Sprintf("%d/%d", entry.CacheHits, entry.CacheMisses)
		}
		_, _ = fmt.Fprintf(table, "  %s\t%s\t%d\t%s\t%s\t%s\n", entry.Kind, formatTimingMS(entry.TotalMS),
			entry.Calls, formatTimingMS(entry.MaxMS), cache, entry.Name)
	}
	_ = table.Flush()
}

func scanTimingsArtifact(report service.Report) *service.ScanTimingsArtifact {
	for _, artifact := range report.Artifacts {
		if artifact.Kind == service.ReportArtifactKindScanTimings && artifact.ScanTimings != nil {
			return artifact.ScanTimings
		}
	}
	return nil
}

func formatTimingMS(ms float64) string {
	d := time.Duration(ms * float64(time.Millisecond))
	switch {
	case d >= time.Second:
		return d.Round(10 * time.Millisecond).String()
	case d >= time.Millisecond:
		return d.Round(100 * time.Microsecond).String()
	default:
		return d.Round(time.Microsecond).String()
	}
}
