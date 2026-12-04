package cli

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	service "github.com/devr-tools/codeguard/pkg/codeguard"
)

func promptInitValues(reader *bufio.Reader, stdout io.Writer, output *string, configName *string) error {
	var err error
	*output, err = promptString(reader, stdout, "config output path", *output)
	if err != nil {
		return err
	}
	*configName, err = promptString(reader, stdout, "config name", *configName)
	return err
}

type scanInputs struct {
	configPath *string
	mode       *string
	baseRef    *string
}

func promptScanInputs(interactive bool, stdin io.Reader, stdout io.Writer, inputs *scanInputs) error {
	if !interactive {
		return nil
	}

	reader := bufio.NewReader(stdin)
	var err error
	*inputs.configPath, err = promptString(reader, stdout, "config path", *inputs.configPath)
	if err != nil {
		return err
	}
	*inputs.mode, err = promptString(reader, stdout, "scan mode (full|diff)", *inputs.mode)
	if err != nil {
		return err
	}
	if strings.TrimSpace(*inputs.mode) != string(service.ScanModeDiff) {
		return nil
	}

	*inputs.baseRef, err = promptString(reader, stdout, "base ref", *inputs.baseRef)
	return err
}

func parseScanMode(mode string) (service.ScanMode, error) {
	scanMode := service.ScanMode(strings.TrimSpace(mode))
	if scanMode != service.ScanModeFull && scanMode != service.ScanModeDiff {
		return "", fmt.Errorf("invalid scan mode %q", mode)
	}
	return scanMode, nil
}

// scanRequest carries one CLI scan invocation into executeScan.
type scanRequest struct {
	cfg               service.Config
	mode              service.ScanMode
	baseRef           string
	targetPath        string
	enableAI          bool
	includeSuppressed bool
	heapProfilePath   string
	quiet             bool
	sarifOutputPath   string
	cpuProfilePath    string
	timings           bool
}

func executeScan(stdout io.Writer, stderr io.Writer, req scanRequest) error {
	cfg := req.cfg
	// The CPU profile is opened before anything runs so a bad path fails the
	// scan up front instead of after minutes of work.
	stopCPUProfile, err := startCPUProfile(req.cpuProfilePath)
	if err != nil {
		return err
	}
	monitor := newScanMonitor(stderr, time.Now())
	monitor.quiet = req.quiet
	stopMonitoring := startScanMonitoring(monitor, strings.TrimSpace(req.heapProfilePath), scanHeartbeatInterval)
	report, scanErr := service.RunWithOptions(context.Background(), cfg, service.ScanOptions{
		Mode:              req.mode,
		BaseRef:           req.baseRef,
		TargetPath:        req.targetPath,
		EnableAI:          req.enableAI,
		IncludeSuppressed: req.includeSuppressed,
		Timings:           req.timings,
		OnSectionComplete: monitor.writeSectionComplete,
	})
	monitorErr := errors.Join(stopMonitoring(), stopCPUProfile())
	if scanErr != nil {
		return scanErr
	}
	if err := writeScanMetadata(stdout, cfg.Output.Format, req.mode, req.baseRef); err != nil {
		return err
	}
	writeOpts := service.ReportWriteOptions{OmitBanner: !bannerEnabled(stdout, req.quiet)}
	if err := service.WriteReportWithOptions(stdout, report, cfg.Output.Format, writeOpts); err != nil {
		return fmt.Errorf("write report: %w", err)
	}
	if req.sarifOutputPath != "" {
		if err := writeSARIFFile(req.sarifOutputPath, report); err != nil {
			return err
		}
	}
	if !req.quiet {
		writePerformanceUpgradeHint(stdout, cfg)
	}
	// Printed last, after the report, so it is the final thing on the
	// terminal; it goes to stderr, so machine-readable stdout is untouched.
	if req.timings {
		writeScanTimings(stderr, report)
	}
	return errors.Join(service.ReportGateError(report, cfg.Output.FailOn), monitorErr)
}

func scanTargetPath(folderPath string, pathAlias string) (string, error) {
	folderPath = strings.TrimSpace(folderPath)
	pathAlias = strings.TrimSpace(pathAlias)
	if folderPath != "" && pathAlias != "" && folderPath != pathAlias {
		return "", fmt.Errorf("-folder and -path must refer to the same folder when both are set")
	}
	if folderPath != "" {
		return folderPath, nil
	}
	return pathAlias, nil
}

func flagWasSet(fs *flag.FlagSet, name string) bool {
	wasSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			wasSet = true
		}
	})
	return wasSet
}

func writePerformanceUpgradeHint(stdout io.Writer, cfg service.Config) {
	if cfg.Checks.Performance != nil {
		return
	}
	if format := strings.TrimSpace(cfg.Output.Format); format != "" && format != "text" {
		return
	}
	_, _ = fmt.Fprintln(stdout, "\nnote: this config predates the performance check section (N+1 queries, alloc-heavy loops, blocking I/O in handlers, unbounded concurrency).")
	_, _ = fmt.Fprintln(stdout, "      enable it with `performance: true` under `checks:` in your codeguard config, or silence this note with `performance: false`. See docs/checks.md#performance.")
}

func writeScanMetadata(stdout io.Writer, format string, scanMode service.ScanMode, baseRef string) error {
	trimmedFormat := strings.TrimSpace(format)
	if trimmedFormat != "" && trimmedFormat != "text" {
		return nil
	}
	if scanMode != service.ScanModeDiff {
		return nil
	}
	_, err := fmt.Fprintf(stdout, "Base Ref: %s\n", baseRef)
	return err
}
