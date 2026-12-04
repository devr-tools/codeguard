package quality

import (
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/devr-tools/codeguard/internal/codeguard/checks/support"
	"github.com/devr-tools/codeguard/internal/codeguard/core"
)

// cachedGoAIQualityFindings is goAITargetFindings with each file's analysis
// served from the per-file findings cache. A file's cached result holds its
// file-local findings, its share of the package-level unused-function
// findings (which read every file of its directory, declared as a
// dependency), and its import list. The import list is resolved afresh on
// every scan against the go.mod files that govern the file, so a manifest
// edit needs no cache key. The findings come back in exactly the order of the
// uncached pass: every file's import and local findings in file order, then
// the unused-function findings package by package in sorted directory order.
func cachedGoAIQualityFindings(env support.Context, target core.TargetConfig, include func(string) bool, files []string, resolver *goModuleResolver, profile goRepoStyle) []core.Finding {
	checks := env.Config.Checks.QualityRules.AIChecks
	imports := aiCheckEnabled(checks.HallucinatedImport)
	deadCode := aiCheckEnabled(checks.DeadCode)
	input := goFileScanInput{dominant: profile.testFramework, errorStyle: profile.errorStyle, naming: profile.naming}
	usage := newGoPackageUsage(env, target, files)
	evaluate := func(rel string, data []byte) support.CachedFileResult {
		local, parsed := goFileLocalAIQualityFindings(env, rel, data, input)
		ownCount := len(local)
		findings := local
		var refs []goImportRef
		if parsed != nil {
			if deadCode {
				findings = append(findings, goUnusedPrivateFunctionFindingsInFile(env, *parsed, usage.identifiers(filepath.Dir(rel)))...)
			}
			if imports {
				refs = goImportRefs(parsed.fset, parsed.parsed)
			}
		}
		return support.CachedFileResult{Findings: findings, Value: encodeGoAIFileValue(ownCount, refs)}
	}
	deps := support.FileScanDependencies{Key: input.styleKey()}
	if deadCode {
		deps.PackageFiles = include
	}
	results := support.ScanCachedFiles(env, target, support.CachedFileScan{
		SectionID:       support.CacheSectionQualityGoAITarget,
		Include:         include,
		Deps:            deps,
		QuietReadErrors: true,
		Evaluate:        evaluate,
	})

	type fileOutput struct {
		rel    string
		own    []core.Finding
		unused []core.Finding
	}
	outputs := make([]fileOutput, len(results))
	support.ParallelFor(len(results), func(i int) {
		result := results[i]
		ownCount, refs, ok := decodeGoAIFileValue(result.Value, len(result.Findings))
		if !ok {
			// Only a hand-edited cache entry fails to decode; recompute
			// from the source rather than trust it.
			data, err := readAITargetFile(env, target, result.Rel)
			if err != nil {
				return
			}
			result = evaluate(result.Rel, data)
			ownCount, refs, _ = decodeGoAIFileValue(result.Value, len(result.Findings))
		}
		own := make([]core.Finding, 0, ownCount)
		if imports && len(refs) > 0 {
			own = append(own, goImportRefFindings(env, result.Rel, refs, resolver.metadataForFile(result.Rel))...)
		}
		own = append(own, result.Findings[:ownCount]...)
		outputs[i] = fileOutput{rel: result.Rel, own: own, unused: result.Findings[ownCount:]}
	})

	findings := make([]core.Finding, 0)
	unusedByDir := map[string][]core.Finding{}
	for _, output := range outputs {
		findings = append(findings, output.own...)
		if len(output.unused) > 0 {
			dir := filepath.Dir(output.rel)
			unusedByDir[dir] = append(unusedByDir[dir], output.unused...)
		}
	}
	dirs := make([]string, 0, len(unusedByDir))
	for dir := range unusedByDir {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)
	for _, dir := range dirs {
		findings = append(findings, unusedByDir[dir]...)
	}
	return findings
}

// styleKey fingerprints the target-wide inputs of the per-file Go AI checks.
func (input goFileScanInput) styleKey() string {
	return "go-ai-v1\x00dominant=" + input.dominant + "\x00error-style=" + input.errorStyle + "\x00naming=" + input.naming
}

// goPackageUsage computes, at most once per directory and only when a file of
// that directory is actually evaluated, the identifiers its package
// references: the input of the unused-private-function check.
type goPackageUsage struct {
	env    support.Context
	target core.TargetConfig
	byDir  map[string][]string
	mu     sync.Mutex
	usages map[string]*goDirUsage
}

type goDirUsage struct {
	once sync.Once
	used map[string]struct{}
}

func newGoPackageUsage(env support.Context, target core.TargetConfig, files []string) *goPackageUsage {
	byDir := map[string][]string{}
	for _, rel := range files {
		dir := filepath.Dir(rel)
		byDir[dir] = append(byDir[dir], rel)
	}
	return &goPackageUsage{env: env, target: target, byDir: byDir, usages: map[string]*goDirUsage{}}
}

func (usage *goPackageUsage) identifiers(dir string) map[string]struct{} {
	usage.mu.Lock()
	entry := usage.usages[dir]
	if entry == nil {
		entry = &goDirUsage{}
		usage.usages[dir] = entry
	}
	usage.mu.Unlock()
	entry.once.Do(func() {
		var packageFiles []goParsedFile
		for _, rel := range usage.byDir[dir] {
			data, err := readAITargetFile(usage.env, usage.target, rel)
			if err != nil {
				continue
			}
			if fset, parsed, err := support.ParseGoSource(usage.env, rel, data); err == nil {
				packageFiles = append(packageFiles, goParsedFile{rel: rel, fset: fset, parsed: parsed})
			}
		}
		entry.used = goPackageUsedIdentifiers(packageFiles)
	})
	return entry.used
}

// encodeGoAIFileValue records how many of a file's cached findings are its
// own (the rest are its unused-function findings) and its imports. The first
// record's line is that count; each import is "<column> <path>" at its line.
func encodeGoAIFileValue(ownCount int, refs []goImportRef) []byte {
	items := make([]support.LineText, 0, len(refs)+1)
	items = append(items, support.LineText{Line: ownCount})
	for _, ref := range refs {
		items = append(items, support.LineText{Line: ref.line, Text: strconv.Itoa(ref.column) + " " + ref.path})
	}
	return support.EncodeLineTexts(items)
}

func decodeGoAIFileValue(value []byte, findings int) (int, []goImportRef, bool) {
	items, ok := support.DecodeLineTexts(value)
	if !ok || len(items) == 0 || items[0].Line < 0 || items[0].Line > findings {
		return 0, nil, false
	}
	refs := make([]goImportRef, 0, len(items)-1)
	for _, item := range items[1:] {
		columnText, path, ok := strings.Cut(item.Text, " ")
		column, err := strconv.Atoi(columnText)
		if !ok || err != nil {
			return 0, nil, false
		}
		refs = append(refs, goImportRef{path: path, line: item.Line, column: column})
	}
	return items[0].Line, refs, true
}
