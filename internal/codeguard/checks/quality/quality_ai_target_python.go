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
	pythonImportStmtPattern     = regexp.MustCompile(`^\s*import\s+(.+)$`)
	pythonFromImportStmtPattern = regexp.MustCompile(`^\s*from\s+([A-Za-z_][\w.]*)\s+import\b`)
	pythonModuleNamePattern     = regexp.MustCompile(`^[A-Za-z_][\w.]*$`)
)

func pythonAITargetFindings(env support.Context, target core.TargetConfig) []core.Finding {
	include := aiTargetSourceSuffixes(".py")
	files := listAITargetFiles(env, target, include)
	if len(files) == 0 {
		return nil
	}
	catalog := readPythonDependencyCatalog(target.Path)
	localModules := pythonLocalModuleNames(target.Path, files)
	repoErrorStyle := pythonRepoErrorStyle(env, target, files)
	repoNaming := dominantNamingConvention(env, target, files, pythonDeclaredNames)
	input := pythonFileScanInput{
		catalog:      catalog,
		localModules: localModules,
		errorStyle:   repoErrorStyle,
		naming:       repoNaming,
		probe:        newScriptFSProbe(nil),
	}
	if env.ScanCachedFiles == nil {
		return fileFindingsInParallel(files, func(rel string) []core.Finding {
			return pythonFileAIQualityFindings(env, target, rel, input)
		})
	}
	return cachedPythonAIQualityFindings(env, target, include, input)
}

// cachedPythonAIQualityFindings mirrors cachedScriptAIQualityFindings: the
// checks that read only the file and the target-wide styles are served from
// the per-file cache, and the hallucinated-import check, which also asks the
// filesystem whether a module exists, caches only each line's imported
// modules and resolves them afresh. Its findings come first, as in
// pythonFileAIQualityFindings.
func cachedPythonAIQualityFindings(env support.Context, target core.TargetConfig, include func(string) bool, input pythonFileScanInput) []core.Finding {
	imports := aiCheckEnabled(env.Config.Checks.QualityRules.AIChecks.HallucinatedImport)
	results := support.ScanCachedFiles(env, target, support.CachedFileScan{
		SectionID:       support.CacheSectionQualityPythonAITarget,
		Include:         include,
		Deps:            support.FileScanDependencies{Key: input.styleKey()},
		QuietReadErrors: true,
		Evaluate: func(rel string, data []byte) support.CachedFileResult {
			source := strings.ReplaceAll(string(data), "\r\n", "\n")
			result := support.CachedFileResult{Findings: pythonFileLocalAIQualityFindings(env, rel, source, input)}
			if imports {
				result.Value = support.EncodeLineTexts(pythonImportRefs(source))
			}
			return result
		},
	})
	if !imports {
		return concatCachedFindings(results)
	}
	slots := make([][]core.Finding, len(results))
	support.ParallelFor(len(results), func(i int) {
		refs, ok := support.DecodeLineTexts(results[i].Value)
		if !ok {
			// Only a hand-edited cache entry fails to decode; recompute
			// from the source rather than trust it.
			data, err := readAITargetFile(env, target, results[i].Rel)
			if err != nil {
				return
			}
			refs = pythonImportRefs(strings.ReplaceAll(string(data), "\r\n", "\n"))
		}
		findings := pythonImportRefFindings(env, target.Path, results[i].Rel, refs, input)
		slots[i] = append(findings, results[i].Findings...)
	})
	findings := make([]core.Finding, 0)
	for _, slot := range slots {
		findings = append(findings, slot...)
	}
	return findings
}

type pythonFileScanInput struct {
	catalog      pythonDependencyCatalog
	localModules map[string]struct{}
	errorStyle   pythonErrorStyleSummary
	naming       string
	// probe memoizes the module-on-disk stats for the pass.
	probe *scriptFSProbe
}

// styleKey fingerprints the target-wide inputs of the per-file checks other
// than the import check.
func (input pythonFileScanInput) styleKey() string {
	return fmt.Sprintf("python-ai-v1\x00typed=%d\x00bare=%d\x00naming=%s", input.errorStyle.typedExcepts, input.errorStyle.bareExcepts, input.naming)
}

func pythonFileAIQualityFindings(env support.Context, target core.TargetConfig, rel string, input pythonFileScanInput) []core.Finding {
	data, err := readAITargetFile(env, target, rel)
	if err != nil {
		return nil
	}
	source := strings.ReplaceAll(string(data), "\r\n", "\n")
	findings := make([]core.Finding, 0)
	if aiCheckEnabled(env.Config.Checks.QualityRules.AIChecks.HallucinatedImport) {
		findings = append(findings, pythonImportFindings(env, target.Path, rel, source, input)...)
	}
	return append(findings, pythonFileLocalAIQualityFindings(env, rel, source, input)...)
}

// pythonFileLocalAIQualityFindings runs the per-file AI quality checks that
// read only the file and the target-wide styles in input (everything except
// the hallucinated-import check).
func pythonFileLocalAIQualityFindings(env support.Context, rel string, source string, input pythonFileScanInput) []core.Finding {
	var findings []core.Finding
	if aiCheckEnabled(env.Config.Checks.QualityRules.AIChecks.DeadCode) {
		findings = append(findings, pythonDeadCodeFindings(env, rel, source)...)
		findings = append(findings, pythonUnusedPrivateFunctionFindings(env, rel, source)...)
	}
	if aiCheckEnabled(env.Config.Checks.QualityRules.AIChecks.ErrorStyleDrift) {
		findings = append(findings, pythonErrorStyleDriftFindings(env, rel, source, input.errorStyle)...)
	}
	if aiCheckEnabled(env.Config.Checks.QualityRules.AIChecks.NamingDrift) {
		findings = append(findings, namingDriftFinding(env, rel, source, input.naming, pythonDeclaredNames)...)
	}
	return findings
}

// pythonLocalModuleNames collects top-level module and package names that
// exist on disk so that local imports resolve without manifests.
func pythonLocalModuleNames(_ string, files []string) map[string]struct{} {
	names := map[string]struct{}{}
	for _, rel := range files {
		slash := filepath.ToSlash(rel)
		segments := strings.Split(slash, "/")
		base := strings.TrimSuffix(segments[len(segments)-1], ".py")
		if base != "" && base != "__init__" {
			names[base] = struct{}{}
		}
		// Every ancestor directory of a Python file can act as a package or
		// namespace-package root for imports inside the repository.
		for _, segment := range segments[:len(segments)-1] {
			if segment != "" {
				names[segment] = struct{}{}
			}
		}
	}
	return names
}

func pythonImportFindings(env support.Context, root string, file string, source string, input pythonFileScanInput) []core.Finding {
	return pythonImportRefFindings(env, root, file, pythonImportRefs(source), input)
}

// pythonImportRefs lists every imported module of source with its line, in
// source order. It reads nothing but source, so it is cacheable per file.
func pythonImportRefs(source string) []support.LineText {
	var refs []support.LineText
	for idx, line := range strings.Split(source, "\n") {
		for _, module := range pythonImportedModules(line) {
			refs = append(refs, support.LineText{Line: idx + 1, Text: module})
		}
	}
	return refs
}

func pythonImportRefFindings(env support.Context, root string, file string, refs []support.LineText, input pythonFileScanInput) []core.Finding {
	findings := make([]core.Finding, 0)
	for _, ref := range refs {
		if pythonImportResolvable(root, file, ref.Text, input) {
			continue
		}
		findings = append(findings, newQualityWarnFinding(env, support.WarnFindingInput{
			RuleID:  "quality.ai.hallucinated-import",
			Path:    file,
			Line:    ref.Line,
			Column:  1,
			Message: fmt.Sprintf("import %q does not resolve against the standard library, declared dependencies, or local modules", ref.Text),
		}))
	}
	return findings
}

// pythonImportedModules extracts dotted module paths imported by a single
// source line, handling "import a.b as c, d" and "from x.y import z".
func pythonImportedModules(line string) []string {
	if match := pythonFromImportStmtPattern.FindStringSubmatch(line); match != nil {
		return []string{match[1]}
	}
	match := pythonImportStmtPattern.FindStringSubmatch(line)
	if match == nil {
		return nil
	}
	modules := make([]string, 0, 1)
	for _, clause := range strings.Split(match[1], ",") {
		fields := strings.Fields(strings.TrimSpace(clause))
		if len(fields) == 0 {
			continue
		}
		name := fields[0]
		if !pythonModuleNamePattern.MatchString(name) {
			continue
		}
		modules = append(modules, name)
	}
	return modules
}

func pythonImportResolvable(root string, file string, module string, input pythonFileScanInput) bool {
	catalog := input.catalog
	top := strings.SplitN(module, ".", 2)[0]
	if top == "" || strings.HasPrefix(module, ".") {
		return true
	}
	if _, ok := pythonStdlibModuleSet[top]; ok {
		return true
	}
	if _, ok := input.localModules[top]; ok {
		return true
	}
	if pythonModuleOnDisk(input.probe, root, filepath.Dir(file), top) {
		return true
	}
	if catalog.declares(top) {
		return true
	}
	for _, distribution := range pythonImportAliases[top] {
		if catalog.declares(distribution) {
			return true
		}
	}
	// Without any dependency manifest we cannot distinguish a hallucinated
	// import from an environment-provided package, so stay quiet.
	return !catalog.hasManifest
}

// pythonModuleOnDisk checks common locations for a module relative to the
// importing file, the repository root, and a conventional src/ layout.
// The stats go through probe, which remembers them for the pass (nil stats
// directly).
func pythonModuleOnDisk(probe *scriptFSProbe, root string, dir string, module string) bool {
	bases := []string{filepath.Join(root, dir), root, filepath.Join(root, "src")}
	for _, base := range bases {
		if probe.stat(filepath.Join(base, module+".py")).exists || probe.stat(filepath.Join(base, module)).exists {
			return true
		}
	}
	return false
}
