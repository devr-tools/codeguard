package quality

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/devr-tools/codeguard/internal/codeguard/checks/support"
	"github.com/devr-tools/codeguard/internal/codeguard/core"
)

var (
	scriptImportPattern     = regexp.MustCompile(`(?m)(?:import\s+(?:[^'"]+?\s+from\s+)?|export\s+[^'"]+?\s+from\s+|require\(|import\()\s*['"]([^'"]+)['"]`)
	scriptDeadBranchPattern = regexp.MustCompile(`(?m)\b(if|while)\s*\(\s*(?:false|0)\s*\)`)
)

type scriptImportCatalog struct {
	hasManifest      bool
	deps             map[string]struct{}
	workspacePackage map[string]struct{}
	packageManifests map[string]packageManifest
	tsconfigPathMaps []scriptTSConfigPathMap
	lockPackages     map[string]struct{}
	// probe answers the module-file and node_modules existence questions for
	// one pass; nil asks the filesystem directly every time.
	probe *scriptFSProbe
}

func typeScriptAITargetFindings(env support.Context, target core.TargetConfig) []core.Finding {
	include := aiTargetSourceSuffixes(".ts", ".tsx", ".js", ".jsx")
	files := listAITargetFiles(env, target, include)
	if len(files) == 0 {
		return nil
	}
	manifest, _ := readPackageManifest(target.Path)
	catalog := newScriptImportCatalog(env, target, manifest)
	catalog.probe = newScriptFSProbe(listAITargetFiles(env, target, func(string) bool { return true }))
	dominant := dominantScriptTestFramework(env, target, files, manifest)
	input := scriptFileScanInput{
		catalog:    catalog,
		dominant:   dominant,
		errorStyle: dominantScriptErrorStyle(env, target, files),
		naming:     dominantNamingConvention(env, target, files, scriptDeclaredNames),
	}
	if env.ScanCachedFiles == nil {
		return fileFindingsInParallel(files, func(rel string) []core.Finding {
			return scriptFileAIQualityFindings(env, target, rel, input)
		})
	}
	return cachedScriptAIQualityFindings(env, target, include, input)
}

// cachedScriptAIQualityFindings is the per-file loop of
// typeScriptAITargetFindings with everything but the hallucinated-import check
// served from the per-file findings cache. Those checks read only the file and
// the target-wide dominant styles, which the cache entry is keyed on. The
// import check also asks the filesystem (local module candidates, installed
// node_modules packages) about paths no cache key covers, so only its
// file-local half, the import specifiers, is cached: they are resolved afresh
// on every scan. Its findings come first, as in scriptFileAIQualityFindings.
func cachedScriptAIQualityFindings(env support.Context, target core.TargetConfig, include func(string) bool, input scriptFileScanInput) []core.Finding {
	imports := aiCheckEnabled(env.Config.Checks.QualityRules.AIChecks.HallucinatedImport)
	results := support.ScanCachedFiles(env, target, support.CachedFileScan{
		SectionID:       support.CacheSectionQualityTypeScriptAITarget,
		Include:         include,
		Deps:            support.FileScanDependencies{Key: input.styleKey()},
		QuietReadErrors: true,
		Evaluate: func(rel string, data []byte) support.CachedFileResult {
			source := normalizedScriptSource(data)
			result := support.CachedFileResult{Findings: scriptFileLocalAIQualityFindings(env, rel, source, input)}
			if imports {
				result.Value = encodeScriptImportRefs(scriptImportRefs(source))
			}
			return result
		},
	})
	if !imports {
		return concatCachedFindings(results)
	}
	slots := make([][]core.Finding, len(results))
	support.ParallelFor(len(results), func(i int) {
		refs, ok := decodeScriptImportRefs(results[i].Value)
		if !ok {
			// Only a hand-edited cache entry fails to decode; recompute
			// from the source rather than trust it.
			data, err := readAITargetFile(env, target, results[i].Rel)
			if err != nil {
				return
			}
			refs = scriptImportRefs(normalizedScriptSource(data))
		}
		findings := scriptImportRefFindings(env, target.Path, results[i].Rel, refs, input.catalog)
		slots[i] = append(findings, results[i].Findings...)
	})
	total := 0
	for _, slot := range slots {
		total += len(slot)
	}
	findings := make([]core.Finding, 0, total)
	for _, slot := range slots {
		findings = append(findings, slot...)
	}
	return findings
}

func concatCachedFindings(results []support.CachedFileResult) []core.Finding {
	total := 0
	for _, result := range results {
		total += len(result.Findings)
	}
	findings := make([]core.Finding, 0, total)
	for _, result := range results {
		findings = append(findings, result.Findings...)
	}
	return findings
}

type scriptFileScanInput struct {
	catalog    scriptImportCatalog
	dominant   string
	errorStyle string
	naming     string
}

// styleKey fingerprints the target-wide inputs of the per-file checks other
// than the import check.
func (input scriptFileScanInput) styleKey() string {
	return "script-ai-v1\x00dominant=" + input.dominant + "\x00error-style=" + input.errorStyle + "\x00naming=" + input.naming
}

func normalizedScriptSource(data []byte) string {
	return strings.ReplaceAll(string(data), "\r\n", "\n")
}

func scriptFileAIQualityFindings(env support.Context, target core.TargetConfig, rel string, input scriptFileScanInput) []core.Finding {
	data, err := readAITargetFile(env, target, rel)
	if err != nil {
		return nil
	}
	source := normalizedScriptSource(data)
	findings := make([]core.Finding, 0)
	if aiCheckEnabled(env.Config.Checks.QualityRules.AIChecks.HallucinatedImport) {
		findings = append(findings, scriptImportFindings(env, target.Path, rel, source, input.catalog)...)
	}
	return append(findings, scriptFileLocalAIQualityFindings(env, rel, source, input)...)
}

// scriptFileLocalAIQualityFindings runs the per-file AI quality checks that
// read only the file and the target-wide dominant styles in input (everything
// except the hallucinated-import check).
func scriptFileLocalAIQualityFindings(env support.Context, rel string, source string, input scriptFileScanInput) []core.Finding {
	checks := env.Config.Checks.QualityRules.AIChecks
	var findings []core.Finding
	if aiCheckEnabled(checks.DeadCode) {
		findings = append(findings, scriptDeadCodeFindings(env, rel, source)...)
		findings = append(findings, scriptUnreachableFindings(env, rel, source)...)
		findings = append(findings, scriptUnusedFunctionFindings(env, rel, source)...)
	}
	if aiCheckEnabled(checks.ErrorStyleDrift) {
		findings = append(findings, scriptErrorStyleDriftFinding(env, rel, source, input.errorStyle)...)
	}
	if aiCheckEnabled(checks.NamingDrift) {
		findings = append(findings, namingDriftFinding(env, rel, source, input.naming, scriptDeclaredNames)...)
	}
	if isScriptTestFile(rel) {
		findings = append(findings, scriptOverMockedTestFinding(env, rel, source)...)
		findings = append(findings, scriptIdiomDriftFinding(env, rel, source, input.dominant)...)
	}
	return findings
}

func scriptImportFindings(env support.Context, root string, file string, source string, catalog scriptImportCatalog) []core.Finding {
	return scriptImportRefFindings(env, root, file, scriptImportRefs(source), catalog)
}

// scriptImportRef is one import specifier and the line it starts on.
type scriptImportRef struct {
	Specifier string
	Line      int
}

// scriptImportRefs extracts every import specifier in source, in source order.
// It reads nothing but source, so its result is cacheable per file.
func scriptImportRefs(source string) []scriptImportRef {
	matches := scriptImportPattern.FindAllStringSubmatchIndex(source, -1)
	if len(matches) == 0 {
		return nil
	}
	refs := make([]scriptImportRef, 0, len(matches))
	lastOffset, line := 0, 1
	for _, match := range matches {
		line += strings.Count(source[lastOffset:match[0]], "\n")
		lastOffset = match[0]
		refs = append(refs, scriptImportRef{Specifier: source[match[2]:match[3]], Line: line})
	}
	return refs
}

func encodeScriptImportRefs(refs []scriptImportRef) []byte {
	encoded := make([]support.LineText, len(refs))
	for i, ref := range refs {
		encoded[i] = support.LineText{Line: ref.Line, Text: ref.Specifier}
	}
	return support.EncodeLineTexts(encoded)
}

func decodeScriptImportRefs(value []byte) ([]scriptImportRef, bool) {
	decoded, ok := support.DecodeLineTexts(value)
	if !ok {
		return nil, false
	}
	var refs []scriptImportRef
	for _, item := range decoded {
		refs = append(refs, scriptImportRef{Specifier: item.Text, Line: item.Line})
	}
	return refs, true
}

// scriptImportRefFindings resolves each specifier against the catalog and the
// filesystem and reports the ones that resolve nowhere.
func scriptImportRefFindings(env support.Context, root string, file string, refs []scriptImportRef, catalog scriptImportCatalog) []core.Finding {
	findings := make([]core.Finding, 0)
	for _, ref := range refs {
		if scriptImportResolvable(root, file, ref.Specifier, catalog) {
			continue
		}
		findings = append(findings, newQualityWarnFinding(env, support.WarnFindingInput{
			RuleID:  "quality.ai.hallucinated-import",
			Path:    file,
			Line:    ref.Line,
			Column:  1,
			Message: fmt.Sprintf("import %q does not resolve against package manifests, workspace packages, or local files", ref.Specifier),
		}))
	}
	return findings
}

func scriptImportResolvable(root string, file string, specifier string, catalog scriptImportCatalog) bool {
	switch {
	case specifier == "":
		return true
	case strings.HasPrefix(specifier, "."):
		return catalog.probe.resolveRelative(root, filepath.Dir(file), specifier)
	case strings.HasPrefix(specifier, "/"), strings.HasPrefix(specifier, "@/"), strings.HasPrefix(specifier, "~/"), strings.HasPrefix(specifier, "#/"):
		return true
	}
	rootPackage := packageRoot(specifier)
	if isNodeBuiltinPackage(rootPackage) {
		return true
	}
	if _, ok := catalog.workspacePackage[rootPackage]; ok {
		return true
	}
	if _, ok := catalog.declaredDependenciesFor(file)[rootPackage]; ok {
		return true
	}
	if _, ok := catalog.deps[rootPackage]; ok {
		return true
	}
	if catalog.hasInstalledPackage(root, file, rootPackage) {
		return true
	}
	if _, ok := catalog.lockPackages[rootPackage]; ok {
		return true
	}
	if catalog.matchesTSConfigPath(root, file, specifier) {
		return true
	}
	return !catalog.hasManifest
}

func scriptDeadCodeFindings(env support.Context, file string, source string) []core.Finding {
	lines := regexLineMatches(scriptDeadBranchPattern, source)
	findings := make([]core.Finding, 0, len(lines))
	for _, line := range lines {
		findings = append(findings, newQualityWarnFinding(env, support.WarnFindingInput{
			RuleID:  "quality.ai.dead-code",
			Path:    file,
			Line:    line,
			Column:  1,
			Message: "constant-condition branch leaves unreachable placeholder logic in the code path",
		}))
	}
	return findings
}

func scriptOverMockedTestFinding(env support.Context, file string, source string) []core.Finding {
	mockMarkers := []string{"jest.mock(", "vi.mock(", "sinon.stub(", "mockResolvedValue(", "mockReturnValue(", "mockImplementation("}
	assertMarkers := []string{"expect(", "assert.", "should.", "toEqual(", "toStrictEqual(", "toMatchObject("}
	mockCount := countMarkers(source, mockMarkers)
	assertCount := countMarkers(source, assertMarkers)
	if mockCount < 2 || assertCount > 1 {
		return nil
	}
	return []core.Finding{newQualityWarnFinding(env, support.WarnFindingInput{
		RuleID:  "quality.ai.over-mocked-test",
		Path:    file,
		Line:    firstLineContaining(source, mockMarkers),
		Column:  1,
		Message: "test relies mostly on mocked collaborators with very little direct behavior assertion",
	})}
}
