package quality

import (
	"fmt"
	"go/ast"
	"go/token"
	"path/filepath"
	"sort"
	"strings"

	"github.com/devr-tools/codeguard/internal/codeguard/checks/support"
	"github.com/devr-tools/codeguard/internal/codeguard/core"
)

func goAITargetFindings(env support.Context, target core.TargetConfig) []core.Finding {
	include := aiTargetSourceSuffixes(".go")
	files := listAITargetFiles(env, target, include)
	if len(files) == 0 {
		return nil
	}
	resolver := newGoModuleResolver(target.Path)
	profile := goRepoStyleProfile(env, target, files)
	if env.ScanCachedFiles != nil {
		return cachedGoAIQualityFindings(env, target, include, files, &resolver, profile)
	}
	// Each file's analysis reads only its own source, the shared read-only
	// profile and the mutex-guarded resolver, so the files are analysed on a
	// bounded pool. Results land in a slot per file and are merged in file
	// order, which keeps the findings order identical to a sequential loop.
	type fileResult struct {
		findings []core.Finding
		parsed   *goParsedFile
	}
	results := make([]fileResult, len(files))
	support.ParallelFor(len(files), func(i int) {
		rel := files[i]
		fileFindings, parsedFile := goFileAIQualityFindings(env, target, rel, goFileScanInput{
			metadata:   resolver.metadataForFile(rel),
			dominant:   profile.testFramework,
			errorStyle: profile.errorStyle,
			naming:     profile.naming,
		})
		results[i] = fileResult{findings: fileFindings, parsed: parsedFile}
	})
	packageFiles := map[string][]goParsedFile{}
	findings := make([]core.Finding, 0)
	for i, result := range results {
		findings = append(findings, result.findings...)
		if result.parsed != nil {
			dir := filepath.Dir(files[i])
			packageFiles[dir] = append(packageFiles[dir], *result.parsed)
		}
	}
	if aiCheckEnabled(env.Config.Checks.QualityRules.AIChecks.DeadCode) {
		// Visit packages in sorted order: ranging over the map directly made
		// the order of unused-function findings vary between runs.
		dirs := make([]string, 0, len(packageFiles))
		for dir := range packageFiles {
			dirs = append(dirs, dir)
		}
		sort.Strings(dirs)
		for _, dir := range dirs {
			findings = append(findings, goUnusedPrivateFunctionFindings(env, packageFiles[dir])...)
		}
	}
	return findings
}

type goFileScanInput struct {
	metadata   goModuleMetadata
	dominant   string
	errorStyle string
	naming     string
}

type goRepoStyle struct {
	testFramework string
	errorStyle    string
	naming        string
}

// goRepoStyleProfile computes the three repository-dominant style signals
// (test framework, error style, naming convention) in a single pass over the
// corpus instead of one read of every file per signal. Each signal is an
// independent per-file sum, so folding them into one loop is
// behavior-identical to the previous three passes.
func goRepoStyleProfile(env support.Context, target core.TargetConfig, files []string) goRepoStyle {
	// Every signal is a per-file count summed across the corpus, so files are
	// counted on a bounded pool into per-file totals and folded together
	// afterwards; addition is order-independent, so the profile is identical
	// to a sequential pass.
	perFile := make([]goRepoStyleTotals, len(files))
	support.ParallelFor(len(files), func(i int) {
		data, err := readAITargetFile(env, target, files[i])
		if err != nil {
			return
		}
		totals := newGoRepoStyleTotals()
		totals.add(string(data))
		perFile[i] = totals
	})
	totals := newGoRepoStyleTotals()
	for _, fileTotals := range perFile {
		totals.merge(fileTotals)
	}
	return totals.profile()
}

// goRepoStyleTotals accumulates the per-file style signals goRepoStyleProfile
// sums across the corpus. It is split out so the summation can be exercised
// (and benchmarked) over in-memory sources without a scan context.
type goRepoStyleTotals struct {
	frameworks map[string]int
	styles     map[string]int
	naming     map[string]int
}

func newGoRepoStyleTotals() goRepoStyleTotals {
	return goRepoStyleTotals{frameworks: map[string]int{}, styles: map[string]int{}, naming: map[string]int{}}
}

func (t goRepoStyleTotals) add(source string) {
	if framework := goTestFramework(source); framework != "" {
		t.frameworks[framework]++
	}
	for style, count := range goErrorStyleCounts(source) {
		t.styles[style] += count
	}
	for convention, count := range namingCounts(source, goDeclaredNames) {
		t.naming[convention] += count
	}
}

// merge folds other's counts into t. A zero-value other (an unreadable file)
// contributes nothing.
func (t goRepoStyleTotals) merge(other goRepoStyleTotals) {
	for framework, count := range other.frameworks {
		t.frameworks[framework] += count
	}
	for style, count := range other.styles {
		t.styles[style] += count
	}
	for convention, count := range other.naming {
		t.naming[convention] += count
	}
}

func (t goRepoStyleTotals) profile() goRepoStyle {
	return goRepoStyle{
		testFramework: dominantFrameworkFromCounts(t.frameworks),
		errorStyle:    dominantStyleFromTotals(t.styles),
		naming:        dominantStyleFromTotals(t.naming),
	}
}

func goFileAIQualityFindings(env support.Context, target core.TargetConfig, rel string, input goFileScanInput) ([]core.Finding, *goParsedFile) {
	data, err := readAITargetFile(env, target, rel)
	if err != nil {
		return nil, nil
	}
	findings := make([]core.Finding, 0)
	local, parsedFile := goFileLocalAIQualityFindings(env, rel, data, input)
	if parsedFile != nil && aiCheckEnabled(env.Config.Checks.QualityRules.AIChecks.HallucinatedImport) {
		findings = append(findings, goHallucinatedImportFindings(env, rel, parsedFile.fset, parsedFile.parsed, input.metadata)...)
	}
	return append(findings, local...), parsedFile
}

// goFileLocalAIQualityFindings runs the per-file AI quality checks that read
// only the file and the target-wide styles in input: everything except the
// hallucinated-import check, whose verdict also depends on the go.mod files
// governing the file. It returns the parse (nil when the file does not
// parse) for the import and package-level checks.
func goFileLocalAIQualityFindings(env support.Context, rel string, data []byte, input goFileScanInput) ([]core.Finding, *goParsedFile) {
	source := string(data)
	checks := env.Config.Checks.QualityRules.AIChecks
	var findings []core.Finding
	var parsedFile *goParsedFile
	if fset, parsed, err := support.ParseGoSource(env, rel, data); err == nil {
		parsedFile = &goParsedFile{rel: rel, fset: fset, parsed: parsed}
		if aiCheckEnabled(checks.DeadCode) {
			findings = append(findings, goDeadCodeFindings(env, rel, fset, parsed)...)
			findings = append(findings, goUnreachableCodeFindings(env, rel, fset, parsed)...)
		}
	}
	if aiCheckEnabled(checks.ErrorStyleDrift) {
		findings = append(findings, goErrorStyleDriftFinding(env, rel, source, input.errorStyle)...)
	}
	if aiCheckEnabled(checks.NamingDrift) {
		findings = append(findings, namingDriftFinding(env, rel, source, input.naming, goDeclaredNames)...)
	}
	if strings.HasSuffix(rel, "_test.go") {
		findings = append(findings, goOverMockedTestFinding(env, rel, source)...)
		findings = append(findings, goIdiomDriftFinding(env, rel, source, input.dominant)...)
	}
	return findings, parsedFile
}

func goHallucinatedImportFindings(env support.Context, file string, fset *token.FileSet, parsed *ast.File, metadata goModuleMetadata) []core.Finding {
	return goImportRefFindings(env, file, goImportRefs(fset, parsed), metadata)
}

// goImportRef is one import of a parsed file: its path and position.
type goImportRef struct {
	path   string
	line   int
	column int
}

// goImportRefs lists parsed's imports in source order; it reads nothing but
// the file, so it is cacheable per file.
func goImportRefs(fset *token.FileSet, parsed *ast.File) []goImportRef {
	refs := make([]goImportRef, 0, len(parsed.Imports))
	for _, imp := range parsed.Imports {
		pos := fset.Position(imp.Pos())
		refs = append(refs, goImportRef{path: strings.Trim(imp.Path.Value, `"`), line: pos.Line, column: pos.Column})
	}
	return refs
}

func goImportRefFindings(env support.Context, file string, refs []goImportRef, metadata goModuleMetadata) []core.Finding {
	findings := make([]core.Finding, 0)
	for _, ref := range refs {
		if goImportResolvable(ref.path, metadata) {
			continue
		}
		findings = append(findings, newQualityWarnFinding(env, support.WarnFindingInput{
			RuleID:  "quality.ai.hallucinated-import",
			Path:    file,
			Line:    ref.line,
			Column:  ref.column,
			Message: fmt.Sprintf("import %q does not resolve against go.mod or the local module path", ref.path),
		}))
	}
	return findings
}

func goImportResolvable(importPath string, metadata goModuleMetadata) bool {
	return metadata.resolvesImport(importPath)
}

func goDeadCodeFindings(env support.Context, file string, fset *token.FileSet, parsed *ast.File) []core.Finding {
	findings := make([]core.Finding, 0)
	ast.Inspect(parsed, func(node ast.Node) bool {
		ifStmt, ok := node.(*ast.IfStmt)
		if !ok {
			return true
		}
		ident, ok := ifStmt.Cond.(*ast.Ident)
		if !ok || ident.Name != "false" {
			return true
		}
		pos := fset.Position(ifStmt.Pos())
		findings = append(findings, newQualityWarnFinding(env, support.WarnFindingInput{
			RuleID:  "quality.ai.dead-code",
			Path:    file,
			Line:    pos.Line,
			Column:  pos.Column,
			Message: "constant false branch leaves unreachable placeholder logic in the code path",
		}))
		return true
	})
	return findings
}

func goOverMockedTestFinding(env support.Context, file string, source string) []core.Finding {
	mockMarkers := []string{"gomock.", "mock.", "EXPECT()", "NewMock", "On(", ".Return("}
	assertMarkers := []string{"assert.", "require.", "t.Fatalf(", "t.Errorf(", "t.Helper()", "cmp.Diff("}
	mockCount := countMarkers(source, mockMarkers)
	assertCount := countMarkers(source, assertMarkers)
	if mockCount < 4 || assertCount > 1 {
		return nil
	}
	return []core.Finding{newQualityWarnFinding(env, support.WarnFindingInput{
		RuleID:  "quality.ai.over-mocked-test",
		Path:    file,
		Line:    firstLineContaining(source, mockMarkers),
		Column:  1,
		Message: "test is dominated by mock setup and expectations with very little direct behavior assertion",
	})}
}
