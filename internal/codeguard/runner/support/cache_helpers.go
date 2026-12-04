package support

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/devr-tools/codeguard/internal/codeguard/core"
)

func cacheKey(sectionID string, targetPath string, rel string) string {
	return strings.Join([]string{sectionID, filepath.Clean(targetPath), filepath.ToSlash(rel)}, "|")
}

func hashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func ConfigFingerprint(cfg core.Config, extras ...string) string {
	data, err := json.Marshal(cfg)
	if err != nil {
		return ""
	}
	// version 9: findings gained ContentFingerprint, so entries cached by
	// earlier scanners must be recomputed rather than replayed without it.
	// version 10: an unset quality_rules.cyclomatic_counting now means legacy
	// Go counting rather than gocyclo counting.
	prefix := "scanner-version-10|" + strings.Join(extras, "|") + "|"
	return hashBytes(append([]byte(prefix), data...))
}

// SectionConfigHashes builds a fingerprint per config family, hashing only the
// settings that can change that family's per-file findings. This lets an edit to
// one section's rules (or to a finding-irrelevant field such as the output
// format, target names, or the exclude list) reuse cached findings for every
// unaffected section. The rule catalog is included in every family because a
// rule-metadata override can change any finding's level or title through
// NewFinding. The "" key is the conservative all-checks fallback used for any
// section id that sectionConfigFamily does not recognize, so a newly added
// section can never silently serve stale cache entries.
func SectionConfigHashes(cfg core.Config, catalog map[string]core.RuleMetadata, extras ...string) map[string]string {
	// v4: findings gained ContentFingerprint, so cached per-file findings need
	// to be regenerated with the path-insensitive fingerprint.
	// v5: an unset quality_rules.cyclomatic_counting now means legacy Go
	// counting, so entries a gocyclo-only scanner cached under the same config
	// must not be replayed.
	prefix := "section-config-v5|" + strings.Join(extras, "|") + "|"
	checks := findingRelevantChecks(cfg.Checks)
	return map[string]string{
		// quality reads both QualityRules and DesignRules, and its AI-quality
		// findings depend on the AI config. quality, performance, and security
		// include cfg.Parsers because toggling parsers.treesitter changes
		// their per-file script findings.
		"quality":     sectionFingerprint(prefix, "quality", catalog, cfg.AI, checks.QualityRules, checks.DesignRules, cfg.Parsers),
		"performance": sectionFingerprint(prefix, "performance", catalog, checks.PerformanceRules, cfg.Parsers),
		"design":      sectionFingerprint(prefix, "design", catalog, checks.DesignRules),
		"security":    sectionFingerprint(prefix, "security", catalog, checks.SecurityRules, cfg.Parsers),
		"prompts":     sectionFingerprint(prefix, "prompts", catalog, checks.PromptRules),
		"ci":          sectionFingerprint(prefix, "ci", catalog, checks.CIRules),
		"contracts":   sectionFingerprint(prefix, "contracts", catalog, checks.ContractRules),
		"":            sectionFingerprint(prefix, "all", catalog, cfg.AI, checks, cfg.Parsers),
	}
}

// findingRelevantChecks strips settings that cannot change any per-file
// finding, so they never invalidate cached findings. The minimum-confidence
// policy and confidence demotion are applied when a section is finalized —
// after the cache — so a threshold change re-renders a scan rather than
// re-running one, including for sections that fall back to the all-checks
// fingerprint.
func findingRelevantChecks(checks core.CheckConfig) core.CheckConfig {
	checks.MinConfidence = core.ConfidencePolicyConfig{}
	checks.ConfidenceDemotion = false
	checks.InlineSuppressions = core.InlineSuppressionsConfig{}
	return checks
}

// sectionConfigFamily maps a per-file cache section id to the config family
// whose settings can change that section's findings. Compound ids share the
// family of their prefix (e.g. "quality-clone" and "security-secrets"); any
// unrecognized id maps to "" so it falls back to the all-checks fingerprint.
func sectionConfigFamily(sectionID string) string {
	if i := strings.IndexByte(sectionID, '-'); i >= 0 {
		sectionID = sectionID[:i]
	}
	switch sectionID {
	case "quality", "performance", "design", "security", "prompts", "ci", "contracts":
		return sectionID
	default:
		return ""
	}
}

// sectionConfigHash resolves the fingerprint for a section id, preferring the
// scoped per-family hash and falling back to the all-checks hash, then to the
// legacy ConfigHash for Contexts assembled without SectionConfigHash.
func (sc Context) sectionConfigHash(sectionID string) string {
	if sc.SectionConfigHash != nil {
		if hash, ok := sc.SectionConfigHash[sectionConfigFamily(sectionID)]; ok {
			return hash
		}
		if hash, ok := sc.SectionConfigHash[""]; ok {
			return hash
		}
	}
	return sc.ConfigHash
}

func sectionFingerprint(prefix string, family string, components ...any) string {
	data, err := json.Marshal(components)
	if err != nil {
		return ""
	}
	return hashBytes(append([]byte(prefix+family+"|"), data...))
}

func cloneFindings(findings []core.Finding) []core.Finding {
	out := make([]core.Finding, len(findings))
	copy(out, findings)
	return out
}

func cloneDiagnostics(diagnostics []core.Diagnostic) []core.Diagnostic {
	if len(diagnostics) == 0 {
		return nil
	}
	out := make([]core.Diagnostic, len(diagnostics))
	copy(out, diagnostics)
	return out
}

func cloneBytes(data []byte) []byte {
	if len(data) == 0 {
		return nil
	}
	return append([]byte(nil), data...)
}
