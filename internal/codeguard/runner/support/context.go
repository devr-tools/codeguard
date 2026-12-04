package support

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/devr-tools/codeguard/internal/codeguard/ai/nlrule"
	"github.com/devr-tools/codeguard/internal/codeguard/config"
	"github.com/devr-tools/codeguard/internal/codeguard/core"
	"github.com/devr-tools/codeguard/internal/codeguard/scantiming"
)

type Context struct {
	Cfg      core.Config
	Opts     core.ScanOptions
	Baseline map[string]core.BaselineEntry
	Diff     map[string]LineRanges
	// DiffByTarget is the diff scope of each target, keyed by target path.
	// Diff merges them by target-relative path, which conflates two targets
	// that both hold the same relative file; matchesDiff uses the finding's
	// own target when it is known.
	DiffByTarget map[string]map[string]LineRanges
	Artifacts    *ArtifactStore
	RuleStats    *RuleStatsCollector
	Suppressed   *SuppressedFindingCollector
	WaiverAudit  *WaiverAuditCollector
	Today        time.Time
	RuleCatalog  map[string]core.RuleMetadata
	CustomRules  []CompiledCustomRule
	NLRuntime    nlrule.Runtime
	Cache        *ScanCache
	// ConfigHash is the conservative all-checks fingerprint used as a fallback
	// when a section has no scoped entry in SectionConfigHash.
	ConfigHash string
	// SectionConfigHash maps a config "family" (see sectionConfigFamily) to a
	// fingerprint of only the settings that can change that family's per-file
	// findings, so editing one section's rules no longer invalidates cached
	// findings for unrelated sections. The "" key holds the all-checks fallback.
	SectionConfigHash map[string]string
	DiffCommand       map[string]diffCommandEnv
	// Timings is the scan's opt-in timing recorder (from the scan ctx, see
	// scantiming.WithRecorder); nil when timings are off, and every
	// Recorder method is a no-op on nil.
	Timings *scantiming.Recorder
	// section tags the check section this copy of the Context runs for (see
	// ForSection). The corpus records it as a consumer of each target listing
	// the section asks for, so a failed walk is reported by exactly the
	// sections that used its partial listing.
	section string
	corpus  *fileCorpus
	git     *scanGitMemo
	cleanup func()
}

func NormalizeScanOptions(opts core.ScanOptions) core.ScanOptions {
	if opts.Mode == "" {
		opts.Mode = core.ScanModeFull
	}
	if opts.BaseRef == "" {
		opts.BaseRef = "main"
	}
	return opts
}

func NewContext(ctx context.Context, cfg core.Config, opts core.ScanOptions) (Context, error) {
	customRules, err := compileCustomRules(cfg)
	if err != nil {
		return Context{}, err
	}

	ruleCatalog := config.RuleCatalogForConfig(cfg)
	ensureRuntimeRuleMetadata(ruleCatalog)
	runtime := nlrule.NewRuntime(cfg.AI)

	sc := Context{
		Cfg:               cfg,
		Opts:              opts,
		Artifacts:         NewArtifactStore(),
		RuleStats:         NewRuleStatsCollector(),
		Suppressed:        &SuppressedFindingCollector{},
		Today:             time.Now(),
		RuleCatalog:       ruleCatalog,
		CustomRules:       customRules,
		NLRuntime:         runtime,
		ConfigHash:        ConfigFingerprint(cfg, runtime.Fingerprint()),
		SectionConfigHash: SectionConfigHashes(cfg, ruleCatalog, runtime.Fingerprint()),
		DiffCommand:       map[string]diffCommandEnv{},
		Timings:           scantiming.FromContext(ctx),
		corpus:            newFileCorpus(),
		git:               newScanGitMemo(),
		cleanup:           func() {},
	}
	sc.corpus.timings = sc.Timings
	if opts.EnableWaiverAudit {
		sc.WaiverAudit = NewWaiverAuditCollector(cfg.Waivers)
	}
	// The patch's diff scope must be resolved against the original targets:
	// the patched config points them at temporary copies outside any git
	// repository, where DiffPrefixForTarget finds no prefix, so the diff
	// would never be rebased and no finding of a target below the repository
	// root would match it.
	sourceTargets := cfg.Targets
	if strings.TrimSpace(opts.DiffText) != "" {
		patchedCfg, diffCommand, cleanup, err := MaterializePatchedTargets(ctx, cfg, opts.DiffText)
		if err != nil {
			return Context{}, err
		}
		cfg = patchedCfg
		sc.Cfg = patchedCfg
		sc.DiffCommand = diffCommand
		sc.cleanup = cleanup
		sc.ConfigHash = ConfigFingerprint(patchedCfg, runtime.Fingerprint())
		sc.SectionConfigHash = SectionConfigHashes(patchedCfg, ruleCatalog, runtime.Fingerprint())
	}
	if cfg.Baseline.Path != "" {
		baseline, err := loadBaselineFile(cfg.Baseline.Path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return Context{}, err
		}
		sc.Baseline = baseline
	}
	if strings.TrimSpace(opts.DiffText) == "" && CacheEnabled(cfg.Cache) {
		sc.Cache = LoadScanCache(cfg.Cache.Path)
	}
	if opts.Mode == core.ScanModeDiff {
		var (
			perTarget []map[string]LineRanges
			err       error
		)
		if strings.TrimSpace(opts.DiffText) != "" {
			perTarget = loadTargetDiffScopesFromUnifiedDiff(ctx, sourceTargets, opts.DiffText)
		} else {
			perTarget, err = loadTargetDiffScopes(ctx, sc.git, cfg.Targets, opts.BaseRef)
		}
		if err != nil {
			sc.cleanup()
			return Context{}, err
		}
		sc.Diff, sc.DiffByTarget = indexDiffScopes(cfg.Targets, perTarget)
	}
	return sc, nil
}

type SuppressedFindingCollector struct {
	mu       sync.Mutex
	findings []core.Finding
}

func (collector *SuppressedFindingCollector) Add(finding core.Finding) {
	collector.mu.Lock()
	defer collector.mu.Unlock()
	collector.findings = append(collector.findings, finding)
}

func (collector *SuppressedFindingCollector) Snapshot() []core.Finding {
	collector.mu.Lock()
	defer collector.mu.Unlock()
	out := append([]core.Finding(nil), collector.findings...)
	// Sections finalize concurrently, so Add order varies between runs; the
	// sort key must therefore break every tie a report could show, or two
	// findings on the same line (say, two boolean parameters of one function)
	// swap places from run to run.
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		if a.RuleID != b.RuleID {
			return a.RuleID < b.RuleID
		}
		if a.Column != b.Column {
			return a.Column < b.Column
		}
		if a.Message != b.Message {
			return a.Message < b.Message
		}
		return a.Fingerprint < b.Fingerprint
	})
	return out
}

// ForSection returns a copy of sc tagged with the check section it runs for.
// The copy shares every per-scan cache with sc.
func (sc Context) ForSection(section string) Context {
	sc.section = section
	return sc
}

func (sc Context) Close() {
	sc.cleanup()
}

func ensureRuntimeRuleMetadata(catalog map[string]core.RuleMetadata) {
	if _, ok := catalog["design.command-check"]; ok {
		return
	}
	catalog["design.command-check"] = core.NormalizeRuleMetadata(core.RuleMetadata{
		ID:               "design.command-check",
		Section:          "Design Patterns",
		DefaultLevel:     "fail",
		ExecutionModel:   core.RuleExecutionModelCommandDriven,
		LanguageCoverage: core.ConfigurableRuleLanguageCoverage(),
		Title:            "Language design command",
		Description:      "Fails when a configured language-specific design command exits non-zero.",
		HowToFix:         "Fix the reported issue from the command output or adjust the configured command if it does not fit the target.",
	})
}

func WriteBaselineFile(path string, entries []core.BaselineEntry) error {
	file := core.BaselineFile{
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		Entries:     entries,
	}
	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o600)
}

func BaselineEntriesFromReport(report core.Report) []core.BaselineEntry {
	var entries []core.BaselineEntry
	seen := map[string]struct{}{}
	for _, section := range report.Sections {
		for _, finding := range section.Findings {
			if _, ok := seen[finding.Fingerprint]; ok {
				continue
			}
			seen[finding.Fingerprint] = struct{}{}
			// When no source context was available the finding's context
			// fingerprint fell back to the legacy value; drop the duplicate so
			// the entry reads as legacy-only.
			contextFP := finding.ContextFingerprint
			if contextFP == finding.Fingerprint {
				contextFP = ""
			}
			entries = append(entries, core.BaselineEntry{
				Fingerprint:        finding.Fingerprint,
				ContextFingerprint: contextFP,
				ContentFingerprint: finding.ContentFingerprint,
				RuleID:             finding.RuleID,
				Path:               finding.Path,
				Message:            finding.Message,
			})
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Fingerprint < entries[j].Fingerprint })
	return entries
}

func loadBaselineFile(path string) (map[string]core.BaselineEntry, error) {
	data, err := os.ReadFile(path) //nolint:gosec // operator-supplied baseline file path from config
	if err != nil {
		return nil, err
	}
	var file core.BaselineFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, err
	}
	// Index entries by both fingerprints so IsSuppressed can match either with
	// a single lookup. Legacy-only entries (baseline files written before
	// context fingerprints existed) simply contribute one key.
	out := make(map[string]core.BaselineEntry, len(file.Entries))
	for _, entry := range file.Entries {
		if entry.Fingerprint != "" {
			out[entry.Fingerprint] = entry
		}
		if entry.ContextFingerprint != "" {
			out[entry.ContextFingerprint] = entry
		}
		if entry.ContentFingerprint != "" {
			out[entry.ContentFingerprint] = entry
		}
	}
	return out, nil
}
