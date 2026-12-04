package runner

import (
	"context"
	"time"

	aitriage "github.com/devr-tools/codeguard/internal/codeguard/ai/triage"
	"github.com/devr-tools/codeguard/internal/codeguard/config"
	"github.com/devr-tools/codeguard/internal/codeguard/core"
	"github.com/devr-tools/codeguard/internal/codeguard/externalreports"
	runnerchecks "github.com/devr-tools/codeguard/internal/codeguard/runner/checks"
	runnersupport "github.com/devr-tools/codeguard/internal/codeguard/runner/support"
	"github.com/devr-tools/codeguard/internal/codeguard/scantiming"
)

type Runner struct {
	cfg core.Config
}

func New(cfg core.Config) *Runner {
	config.ApplyDefaults(&cfg)
	return &Runner{cfg: cfg}
}

func (r *Runner) Run(ctx context.Context) (core.Report, error) {
	return Run(ctx, r.cfg)
}

func Run(ctx context.Context, cfg core.Config) (core.Report, error) {
	return RunWithOptions(ctx, cfg, core.ScanOptions{Mode: core.ScanModeFull})
}

func RunWithOptions(ctx context.Context, cfg core.Config, opts core.ScanOptions) (core.Report, error) {
	config.ApplyDefaults(&cfg)
	opts = runnersupport.NormalizeScanOptions(opts)
	if err := runnersupport.ApplyTargetPath(&cfg, opts.TargetPath); err != nil {
		return core.Report{}, err
	}
	if err := config.Validate(cfg); err != nil {
		return core.Report{}, err
	}
	// A missing target would otherwise walk as empty, and an empty walk reports
	// every file-driven section as a clean pass.
	if err := config.ValidateTargetPaths(cfg); err != nil {
		return core.Report{}, err
	}

	timings := newScanTimings(opts)
	ctx = scantiming.WithRecorder(ctx, timings)
	stopPhase := timings.Start(scantiming.KindPhase, "setup")
	sc, err := runnersupport.NewContext(ctx, cfg, opts)
	stopPhase()
	if err != nil {
		return core.Report{}, err
	}
	defer sc.Close()

	stopPhase = timings.Start(scantiming.KindPhase, "sections")
	sections := runnerchecks.Build(ctx, sc)
	stopPhase()
	stopPhase = timings.Start(scantiming.KindPhase, "finalize")
	// Score histories are recorded here, after every section has finalized,
	// so the checks that compute the scores stay free of side effects.
	scoreHistoryDiagnostics := runnersupport.RecordScoreHistories(sc)
	stopTriage := timings.Start(scantiming.KindPhase, "ai-triage")
	sections, triageArtifact := aitriage.Apply(ctx, sc.Cfg, sc.Opts, sections, sc.Cache)
	stopTriage()
	// External reports can contain scanner-provided evidence. Keep them out of
	// optional AI triage and import them only after CodeGuard's native checks.
	externalSections, err := externalreports.Import(sc.Cfg.ExternalReports)
	if err != nil {
		return core.Report{}, err
	}
	sections = append(sections, runnersupport.DropDisabledRuleFindings(externalSections, sc.Cfg.Checks.DisabledRules)...)

	report := core.Report{
		Name:        sc.Cfg.Name,
		Profile:     sc.Cfg.Profile,
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		Sections:    sections,
	}
	if triageArtifact != nil {
		sc.Artifacts.Put(*triageArtifact)
	}
	addRiskArtifacts(sc, sections)
	addPRSummaryArtifact(sc, sections)
	// A waiver whose rule selector matches nothing is reported once per run,
	// on the first section like the other run-level diagnostics.
	historyDiagnostics := runnersupport.InvalidWaiverPatternDiagnostics(sc.Cfg.Waivers)
	if ruleStats := sc.RuleStats.Snapshot(); len(ruleStats) > 0 {
		sc.Artifacts.Put(core.NewRuleStatsArtifact(ruleStats))
		historyDiagnostics = append(historyDiagnostics, runnersupport.RecordRuleStatsHistory(sc, ruleStats)...)
	}
	if waiverAudit := sc.WaiverAudit.Snapshot(sc.RuleCatalog, sc.Today); len(waiverAudit) > 0 {
		var diagnostics []core.Diagnostic
		waiverAudit, diagnostics = runnersupport.RecordWaiverAuditHistory(sc, waiverAudit)
		historyDiagnostics = append(historyDiagnostics, diagnostics...)
		sc.Artifacts.Put(core.NewWaiverAuditArtifact(waiverAudit))
	}
	attachScoreHistoryDiagnostics(report.Sections, scoreHistoryDiagnostics)
	// Whether a directive covered any finding is known only once every
	// section has finalized, so these are attached here, to the section that
	// owns the directive's rule, and are absent from OnSectionComplete streams.
	attachScoreHistoryDiagnostics(report.Sections, runnersupport.InlineSuppressionHygieneDiagnostics(sc))
	attachRunDiagnostics(report.Sections, historyDiagnostics)
	report.Artifacts = sc.Artifacts.List()
	report.Summary = runnersupport.SummarizeSections(report.Sections)
	if opts.IncludeSuppressed {
		report.SuppressedFindings = sc.Suppressed.Snapshot()
	}
	stopPhase()
	if sc.Cache != nil {
		stopSave := timings.Start(scantiming.KindPhase, "cache-save")
		_ = sc.Cache.Save()
		stopSave()
	}
	if timings != nil {
		sc.Artifacts.Put(scanTimingsArtifact(timings))
		report.Artifacts = sc.Artifacts.List()
	}
	return report, nil
}
