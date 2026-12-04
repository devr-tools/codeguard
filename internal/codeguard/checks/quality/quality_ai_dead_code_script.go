package quality

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/devr-tools/codeguard/internal/codeguard/checks/support"
	"github.com/devr-tools/codeguard/internal/codeguard/core"
)

// --- TypeScript/JavaScript: lexical unreachable statements ---

var (
	scriptTerminatorPattern    = regexp.MustCompile(`^(?:return\b[^;{}]*;|throw\b[^;{}]*;|break\s*;|continue\s*;|return;?$|break$|continue$)`)
	scriptBlockResumePattern   = regexp.MustCompile(`^(?:\}|case\b|default\s*:|else\b|catch\b|finally\b)`)
	scriptLocalFunctionPattern = regexp.MustCompile(`(?m)^[ \t]*(?:async[ \t]+)?function[ \t]+([A-Za-z_$][\w$]*)[ \t]*\(`)
	scriptLocalConstPattern    = regexp.MustCompile(`(?m)^[ \t]*(?:const|let)[ \t]+([A-Za-z_$][\w$]*)[ \t]*(?::[^=\n]+)?=[ \t]*(?:async[ \t]+)?(?:\([^\n]*\)|[A-Za-z_$][\w$]*)[ \t]*=>`)
	scriptControlHeaderPattern = regexp.MustCompile(`^(?:if|while|for|with)\b.*\)[ \t]*$`)
)

// unreachableStatementFinding builds the shared dead-code finding emitted when
// a statement follows an unconditional block terminator.
func unreachableStatementFinding(env support.Context, file string, line int) core.Finding {
	return newQualityWarnFinding(env, support.WarnFindingInput{
		RuleID:  "quality.ai.dead-code",
		Path:    file,
		Line:    line,
		Column:  1,
		Message: "statement is unreachable because the previous statement unconditionally exits the block",
	})
}

func scriptUnreachableFindings(env support.Context, file string, source string) []core.Finding {
	findings := make([]core.Finding, 0)
	sanitized := sanitizeScriptSource(source)
	depth := 0
	pendingDepth := -1
	previousWasUnbracedControlHeader := false
	for idx, line := range strings.Split(sanitized, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		startDepth := depth
		depth += strings.Count(line, "{") - strings.Count(line, "}")
		if pendingDepth >= 0 {
			if startDepth == pendingDepth && !scriptBlockResumePattern.MatchString(trimmed) {
				findings = append(findings, unreachableStatementFinding(env, file, idx+1))
			}
			pendingDepth = -1
		}
		if scriptTerminatorPattern.MatchString(trimmed) && balancedParens(trimmed) && !previousWasUnbracedControlHeader {
			pendingDepth = depth
		}
		previousWasUnbracedControlHeader = scriptControlHeaderPattern.MatchString(trimmed) && !strings.Contains(trimmed, "{")
	}
	return findings
}

func balancedParens(line string) bool {
	return strings.Count(line, "(") == strings.Count(line, ")")
}

// --- TypeScript/JavaScript: unused file-local function declarations ---

func scriptUnusedFunctionFindings(env support.Context, file string, source string) []core.Finding {
	normalized := strings.ToLower(strings.ReplaceAll(file, "\\", "/"))
	if strings.Contains(normalized, "/integrations/") || strings.Contains(normalized, "/app/api/") {
		return nil
	}
	sanitized := sanitizeScriptSource(source)
	findings := make([]core.Finding, 0)
	for _, match := range scriptLocalDeclarationMatches(sanitized) {
		name := sanitized[match[2]:match[3]]
		lineStart := strings.LastIndexByte(sanitized[:match[0]], '\n') + 1
		declLine := sanitized[lineStart:lineEnd(sanitized, match[0])]
		if strings.Contains(declLine, "export") {
			continue
		}
		if scriptLocalDeclarationIsReferenced(sanitized, name) || scriptLocalDeclarationIsReferenced(source, name) {
			continue
		}
		line := 1 + strings.Count(sanitized[:match[2]], "\n")
		findings = append(findings, newQualityWarnFinding(env, support.WarnFindingInput{
			RuleID:  "quality.ai.dead-code",
			Path:    file,
			Line:    line,
			Column:  1,
			Message: fmt.Sprintf("file-local function %q is declared but never referenced in this file", name),
		}))
	}
	return findings
}

func scriptLocalDeclarationIsReferenced(source string, name string) bool {
	// JSX identifiers are references, not opaque markup. Check them directly
	// before falling back to ordinary expression references.
	// The word count is the cheaper test and settles most names, so it runs
	// before the JSX pattern is fetched; either one proves a reference.
	if countWordOccurrences(source, name) > 1 {
		return true
	}
	jsxReference := cachedPattern(`<\s*` + regexp.QuoteMeta(name) + `(?:\s|/|>)`)
	return jsxReference.MatchString(source)
}

// countWordOccurrences returns len(FindAllStringIndex) of `\bWORD\b`. PERF: it
// ran once per declared local, compiling (or fetching) a pattern per name; an
// ASCII word is counted by countWordBoundaryMatches instead, which applies the
// same \b test without the regexp engine.
func countWordOccurrences(source string, word string) int {
	if count, ok := countWordBoundaryMatches(source, word); ok {
		return count
	}
	pattern := cachedPattern(`\b` + regexp.QuoteMeta(word) + `\b`)
	return len(pattern.FindAllStringIndex(source, -1))
}

func scriptLocalDeclarationMatches(source string) [][]int {
	matches := append(scriptLocalFunctionPattern.FindAllStringSubmatchIndex(source, -1), scriptLocalConstPattern.FindAllStringSubmatchIndex(source, -1)...)
	return matches
}

func lineEnd(source string, from int) int {
	if idx := strings.IndexByte(source[from:], '\n'); idx >= 0 {
		return from + idx
	}
	return len(source)
}
