package support

import (
	checkSupport "github.com/devr-tools/codeguard/internal/codeguard/checks/support"
	"github.com/devr-tools/codeguard/internal/codeguard/core"
)

// ScanCachedFiles runs a checks CachedFileScan: each included file is read
// through the shared corpus and evaluated on the bounded worker pool, with the
// result served from the per-file findings cache when the file, the section
// config and the declared dependencies are unchanged. Results come back in
// listing order, one per readable file.
//
// It deliberately differs from scanTargetFiles in two ways, because it stands
// in for VisitTargetFilesOrdered-style passes whose output must not change:
// binary-looking files are evaluated like any other, and findings are not
// stamped with their target.
func ScanCachedFiles(sc Context, target core.TargetConfig, scan checkSupport.CachedFileScan) []checkSupport.CachedFileResult {
	selected := selectedTargetFiles(sc, target, scan.Include)
	dependencies := dependencyDigests(sc, target, scan.Deps)
	type slot struct {
		result checkSupport.CachedFileResult
		ok     bool
	}
	scanOne := func(i int) slot {
		file := selected[i]
		data, err := sc.corpusRead(target.Path, file)
		if err != nil {
			if !scan.QuietReadErrors {
				sc.corpus.recordReadError(target.Path, file, err)
			}
			return slot{}
		}
		input := fileScanInput{sectionID: scan.SectionID, target: target, rel: file, data: data}
		if dependencies != nil {
			input.depsHash = dependencies(file)
		}
		result, hit := cachedFileResultWithHit(sc, input, func() fileScanResult {
			evaluated := scan.Evaluate(file, data)
			return fileScanResult{findings: evaluated.Findings, value: evaluated.Value}
		})
		if hit {
			refreshUnboundFingerprints(sc, result.findings)
		}
		return slot{result: checkSupport.CachedFileResult{Rel: file, Findings: result.findings, Value: result.value}, ok: true}
	}
	slots := checkSupport.ParallelIndexed(len(selected), fileScanWorkers(len(selected)), scanOne)
	results := make([]checkSupport.CachedFileResult, 0, len(slots))
	for _, s := range slots {
		if s.ok {
			results = append(results, s.result)
		}
	}
	return results
}

// refreshUnboundFingerprints recomputes, on a cache replay, the fingerprints
// of findings that are not bound to a target. NewFinding derives those from
// the first configured target that holds the path, which in a multi-target
// config can be another target's file than the one the entry is keyed on; an
// edit to that file must still reach the replayed fingerprints. When every
// target shares one root the source is the scanned file itself, which the
// entry already keys.
func refreshUnboundFingerprints(sc Context, findings []core.Finding) {
	if !hasDistinctTargetRoots(sc) {
		return
	}
	for i := range findings {
		finding := &findings[i]
		if finding.Path == "" || finding.TargetPath != "" {
			continue
		}
		finding.Fingerprint, finding.ContextFingerprint, finding.ContentFingerprint =
			findingIdentity(sc, "", finding.RuleID, finding.Path, finding.Line)
	}
}
