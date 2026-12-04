package design

import (
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/devr-tools/codeguard/internal/codeguard/checks/support"
	"github.com/devr-tools/codeguard/internal/codeguard/core"
)

var typeScriptImportSpecifierPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?m)^[ \t]*import\s+[^'"\n]*?from\s+['"]([^'"]+)['"]`),
	regexp.MustCompile(`(?m)^[ \t]*import\s+['"]([^'"]+)['"]`),
	regexp.MustCompile(`(?m)^[ \t]*export\s+[^'"\n]*?from\s+['"]([^'"]+)['"]`),
	regexp.MustCompile(`\brequire\(\s*['"]([^'"]+)['"]\s*\)`),
	regexp.MustCompile(`\bimport\(\s*['"]([^'"]+)['"]\s*\)`),
}

// typeScriptImportSpecifierGates holds, per pattern above, the case-sensitive
// literals every match contains. PERF: each pattern opens with (?m)^ or \b,
// which gives RE2 no literal prefix, and runs over the whole file; most files
// have no require( or import( at all, so their scans are skipped.
var typeScriptImportSpecifierGates = [][]string{
	{"import"},
	{"import"},
	{"export"},
	{"require("},
	{"import("},
}

func typeScriptImportSpecifierGatePasses(source string, pattern int) bool {
	for _, literal := range typeScriptImportSpecifierGates[pattern] {
		if strings.Contains(source, literal) {
			return true
		}
	}
	return false
}

var typeScriptModuleExtensions = []string{".d.ts", ".tsx", ".ts", ".jsx", ".js", ".mjs", ".cjs", ".mts", ".cts"}

type scriptImport struct {
	specifier string
	line      int
}

type pendingGraphEdge struct {
	from string
	to   string
	file string
	line int
}

func buildTypeScriptImportGraph(env support.Context, target core.TargetConfig) *moduleGraph {
	graph := newModuleGraph("typescript")
	pending := make([]pendingGraphEdge, 0)
	// The specifiers are a pure function of each file's content, so a warm run
	// replays them from the per-file cache instead of re-running every pattern
	// over every file. Resolution reads the whole module set and runs below.
	for _, result := range support.ScanCachedFiles(env, target, support.CachedFileScan{
		SectionID: support.CacheSectionDesignTypeScriptImports,
		Include:   isTypeScriptLikeFile,
		Evaluate: func(_ string, data []byte) support.CachedFileResult {
			return support.CachedFileResult{Value: encodeScriptImports(typeScriptImportSpecifiers(strings.ReplaceAll(string(data), "\r\n", "\n")))}
		},
	}) {
		rel := result.Rel
		module := typeScriptModuleKey(rel)
		graph.addModule(module, rel)
		imports, ok := decodeScriptImports(result.Value)
		if !ok {
			imports = rereadScriptImports(env, target, rel)
		}
		for _, imp := range imports {
			pending = append(pending, pendingGraphEdge{from: module, to: imp.specifier, file: rel, line: imp.line})
		}
	}
	resolver := newTypeScriptImportResolver(graph)
	env.VisitTargetFiles(target, isTypeScriptResolverMetadataFile, func(rel string, data []byte) {
		indexTypeScriptResolverMetadata(resolver, rel, data)
	})
	finalizeTypeScriptResolverConfigs(resolver)
	for _, edge := range pending {
		resolved := resolveTypeScriptImport(resolver, edge.from, edge.to)
		graph.addImport(edge.from, resolved, edge.file, edge.to, edge.line)
	}
	return graph
}

func encodeScriptImports(imports []scriptImport) []byte {
	items := make([]support.LineText, len(imports))
	for i, imp := range imports {
		items[i] = support.LineText{Line: imp.line, Text: imp.specifier}
	}
	return support.EncodeLineTexts(items)
}

func decodeScriptImports(value []byte) ([]scriptImport, bool) {
	items, ok := support.DecodeLineTexts(value)
	if !ok {
		return nil, false
	}
	imports := make([]scriptImport, len(items))
	for i, item := range items {
		imports[i] = scriptImport{specifier: item.Text, line: item.Line}
	}
	return imports, true
}

// rereadScriptImports recomputes a file's specifiers when its cached value
// does not decode (only a hand-edited cache entry fails to).
func rereadScriptImports(env support.Context, target core.TargetConfig, rel string) []scriptImport {
	if env.ReadTargetFile == nil {
		return nil
	}
	data, err := env.ReadTargetFile(target, rel)
	if err != nil {
		return nil
	}
	return typeScriptImportSpecifiers(strings.ReplaceAll(string(data), "\r\n", "\n"))
}

func typeScriptImportSpecifiers(source string) []scriptImport {
	imports := make([]scriptImport, 0)
	seen := make(map[string]struct{})
	for i, pattern := range typeScriptImportSpecifierPatterns {
		if !typeScriptImportSpecifierGatePasses(source, i) {
			continue
		}
		for _, match := range pattern.FindAllStringSubmatchIndex(source, -1) {
			specifier := source[match[2]:match[3]]
			line := support.LineNumberForOffset(source, match[0])
			key := specifier + ":" + strconv.Itoa(line)
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			imports = append(imports, scriptImport{specifier: specifier, line: line})
		}
	}
	return imports
}

func typeScriptModuleKey(rel string) string {
	rel = strings.TrimPrefix(path.Clean(strings.ReplaceAll(rel, "\\", "/")), "./")
	for _, ext := range typeScriptModuleExtensions {
		if strings.HasSuffix(rel, ext) {
			return strings.TrimSuffix(rel, ext)
		}
	}
	return rel
}

// resolveTypeScriptImport resolves a script import specifier to a known local
// module key using relative imports, tsconfig aliases/baseUrl, and local
// workspace package manifests. External package imports return an empty string.
func resolveTypeScriptImport(resolver *typeScriptImportResolver, fromModule string, specifier string) string {
	if resolver == nil {
		return ""
	}
	return resolveTypeScriptModuleImport(resolver, fromModule, specifier)
}
