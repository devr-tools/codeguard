package quality

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/devr-tools/codeguard/internal/codeguard/checks/support"
	"github.com/devr-tools/codeguard/internal/codeguard/core"
)

var (
	domainKnowledgeLiteralPattern = regexp.MustCompile(`"([^"]{2,80})"|'([^']{2,80})'|\b\d+(?:\.\d+)?\b`)
	enumOrTypeLiteralLinePattern  = regexp.MustCompile(`^\s*["'][A-Za-z0-9_-]+["']\s*,?\s*$`)
)

// domainKnowledgeLiteralGateBytes are the bytes at least one of which every
// domainKnowledgeLiteralPattern match contains.
const domainKnowledgeLiteralGateBytes = `"'0123456789`

func parsedDuplicatedKnowledgeFindings(env support.Context, file string, parsed *support.ParsedFile) []core.Finding {
	return sourceDuplicatedKnowledgeFindings(env, file, parsed.Source)
}

func sourceDuplicatedKnowledgeFindings(env support.Context, file string, source string) []core.Finding {
	if isQualityFixturePath(file) {
		return nil
	}
	if strings.HasPrefix(strings.ToLower(file), ".buildkite/") || isSeedOrScriptSourcePath(file) {
		return nil
	}
	seen := map[string]int{}
	lowerFile := strings.ToLower(file)
	pythonSource := strings.HasSuffix(lowerFile, ".py") || strings.HasSuffix(lowerFile, ".pyi")
	enumOrTypeBlock := false
	for idx, line := range strings.Split(strings.ReplaceAll(source, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		pythonComment := pythonSource && strings.HasPrefix(trimmed, "#")
		if trimmed == "" || strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "/*") || pythonComment {
			continue
		}
		if duplicatedKnowledgeLineStartsEnumOrTypeBlock(trimmed) {
			enumOrTypeBlock = true
		}
		if enumOrTypeBlock || duplicatedKnowledgeLineIsEnumOrTypeLiteral(trimmed) {
			if duplicatedKnowledgeLineEndsEnumOrTypeBlock(trimmed) {
				enumOrTypeBlock = false
			}
			continue
		}
		for _, literal := range domainKnowledgeLiterals(line) {
			if first, exists := seen[literal]; exists {
				return []core.Finding{precisionWarnFinding(env, qualityDuplicatedKnowledgeRuleID, file, idx+1,
					fmt.Sprintf("business literal %s is duplicated near line %d; centralize shared domain knowledge", literal, first), core.ConfidenceLow)}
			}
			seen[literal] = idx + 1
		}
	}
	return nil
}

func duplicatedKnowledgeLineStartsEnumOrTypeBlock(line string) bool {
	lowered := strings.ToLower(line)
	return strings.Contains(lowered, "z.enum(") ||
		strings.Contains(lowered, "enum ") && strings.Contains(line, "{") ||
		strings.HasPrefix(lowered, "export type ") && strings.Contains(line, "=") && !strings.Contains(line, ";") ||
		strings.HasPrefix(lowered, "type ") && strings.Contains(line, "=") && !strings.Contains(line, ";")
}

func duplicatedKnowledgeLineEndsEnumOrTypeBlock(line string) bool {
	trimmed := strings.TrimSpace(line)
	return strings.Contains(trimmed, "]);") ||
		strings.Contains(trimmed, "];") ||
		strings.Contains(trimmed, "};") ||
		strings.HasSuffix(trimmed, ";")
}

func duplicatedKnowledgeLineIsEnumOrTypeLiteral(line string) bool {
	lowered := strings.ToLower(line)
	if strings.Contains(lowered, "z.enum(") || strings.Contains(lowered, " as const") {
		return true
	}
	if strings.Contains(line, "|") && containsAny(lowered, []string{"type ", "=", `"`, `'`}) {
		return true
	}
	return enumOrTypeLiteralLinePattern.MatchString(line)
}

func domainKnowledgeLiterals(line string) []string {
	// Every branch of the pattern needs a quote or an ASCII digit (\d is ASCII
	// in RE2), so a line with neither has no literal to report.
	if !strings.ContainsAny(line, domainKnowledgeLiteralGateBytes) {
		return nil
	}
	if duplicatedKnowledgeLineIsDisplayOnly(line) || duplicatedKnowledgeLineIsStructural(line) {
		return nil
	}
	matches := domainKnowledgeLiteralPattern.FindAllString(line, -1)
	out := make([]string, 0, len(matches))
	for _, match := range matches {
		if domainKnowledgeLiteralInLine(match, line) {
			out = append(out, match)
		}
	}
	return out
}

func duplicatedKnowledgeLineIsDisplayOnly(line string) bool {
	lowered := strings.ToLower(line)
	if strings.Contains(lowered, "classname") || strings.Contains(lowered, "clasname") || strings.Contains(lowered, "class:") {
		return true
	}
	if strings.Contains(lowered, "class") && strings.Contains(line, "-") {
		return true
	}
	for _, marker := range []string{"css", "style", "styles", "variant", "variants", "tailwind", "stylesheet"} {
		if strings.Contains(lowered, marker) {
			return true
		}
	}
	if strings.Contains(line, "<") && strings.Contains(line, ">") {
		return true
	}
	if strings.Contains(lowered, "label:") || strings.Contains(lowered, "placeholder:") || strings.Contains(lowered, "title:") ||
		strings.Contains(lowered, "aria-label") {
		return true
	}
	return false
}

func duplicatedKnowledgeLineIsStructural(line string) bool {
	trimmed := strings.TrimSpace(line)
	lowered := strings.ToLower(trimmed)
	if strings.HasPrefix(trimmed, "import ") || strings.HasPrefix(trimmed, "export {") ||
		strings.HasPrefix(trimmed, "export *") || strings.Contains(lowered, " from ") ||
		strings.Contains(lowered, "require(") {
		return true
	}
	if strings.Contains(lowered, "content-type") || strings.Contains(lowered, "authorization") ||
		strings.Contains(lowered, "accept:") || strings.Contains(lowered, "headers") {
		return true
	}
	if containsAny(lowered, []string{".from(", ".select(", ".order(", ".gte(", ".lte(", ".eq(", ".in(", ".rpc("}) {
		return true
	}
	if containsAny(lowered, []string{"key:", "keys:", "field:", "fields:", "column:", "columns:"}) {
		return true
	}
	return false
}

func domainKnowledgeLiteral(value string) bool {
	return domainKnowledgeLiteralInLine(value, "")
}

func domainKnowledgeLiteralInLine(value string, line string) bool {
	trimmed := strings.Trim(value, `"'`)
	if !domainKnowledgeLiteralShape(trimmed) || nonDomainKnowledgeLiteral(trimmed, line) {
		return false
	}
	return domainPrimitiveNamePattern.MatchString(trimmed) || strings.Contains(trimmed, "_")
}

// domainKnowledgeLiteralShape reports whether a literal is short, identifier-
// like text: no hyphens, prose punctuation, templates, or placeholder runs.
func domainKnowledgeLiteralShape(trimmed string) bool {
	if trimmed == "" || len(trimmed) > 48 {
		return false
	}
	if containsAny(trimmed, []string{"-", "${", "________________", "__test-stubs__", "'", ". ", ", "}) {
		return false
	}
	return len(trimmed) >= 4 || strings.ContainsAny(trimmed, "0123456789")
}

// nonDomainKnowledgeLiteral reports literals that are numbers, styling,
// sentinels, table/enum members, status values, or display labels.
func nonDomainKnowledgeLiteral(trimmed string, line string) bool {
	if _, ok := duplicatedKnowledgeNumber(trimmed); ok {
		return true
	}
	return duplicatedKnowledgeStyleLiteral(trimmed) ||
		duplicatedKnowledgeSentinelLiteral(trimmed) ||
		duplicatedKnowledgeTableOrEnumLiteral(trimmed, line) ||
		duplicatedKnowledgeEnumStatusLiteral(trimmed, line) ||
		likelyDisplayLabel(trimmed)
}

func duplicatedKnowledgeStyleLiteral(value string) bool {
	lowered := strings.ToLower(strings.TrimSpace(value))
	return strings.Contains(lowered, "var(--") ||
		strings.Contains(lowered, "bg-") ||
		strings.Contains(lowered, "text-") ||
		strings.Contains(lowered, "border-") ||
		lowered == "_blank" ||
		lowered == "content-type" ||
		lowered == "authorization" ||
		lowered == "application/json"
}

func duplicatedKnowledgeEnumStatusLiteral(value string, line string) bool {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return false
	}
	enumLike := strings.Contains(trimmed, "_") || strings.ToUpper(trimmed) == trimmed
	if !enumLike {
		return false
	}
	if looksLikeAllCapsEnumLiteral(trimmed) {
		return true
	}
	if line == "" {
		return false
	}
	loweredLine := strings.ToLower(line)
	for _, marker := range []string{"enum", "status", "type:", "kind:", "value:", "option", "label", "as const", "satisfies"} {
		if strings.Contains(loweredLine, marker) {
			return true
		}
	}
	return false
}

func duplicatedKnowledgeSentinelLiteral(value string) bool {
	trimmed := strings.TrimSpace(value)
	if strings.HasPrefix(trimmed, "__") && len(trimmed) <= 40 {
		return true
	}
	lowered := strings.ToLower(trimmed)
	return containsAny(lowered, []string{
		"agent_stop", "customer_user", "invalid_response", "invalid_shape", "last_week", "max_tokens", "missing_body",
		"no_email", "no_json", "no_token", "not_in_workspace", "response_too_large", "score_risk",
		"regulatory_category", "this_month", "this_week", "this_year", "last_30_days", "last_90_days",
	})
}

func duplicatedKnowledgeTableOrEnumLiteral(value string, line string) bool {
	if !strings.Contains(value, "_") {
		return false
	}
	if len(value) > 48 {
		return false
	}
	parts := strings.Split(value, "_")
	if len(parts) > 4 {
		return false
	}
	for _, part := range parts {
		if part == "" {
			return false
		}
	}
	loweredLine := strings.ToLower(line)
	return containsAny(loweredLine, []string{"table", "tablename", "table_name", "enum", "status", "type", "kind", "key:", "value:", "option"})
}

func looksLikeAllCapsEnumLiteral(value string) bool {
	hasLetter := false
	for _, r := range value {
		switch {
		case r >= 'A' && r <= 'Z':
			hasLetter = true
		case r >= '0' && r <= '9':
			continue
		case r == '_' || r == '-' || r == ':':
			continue
		default:
			return false
		}
	}
	return hasLetter && strings.ToUpper(value) == value
}

func duplicatedKnowledgeNumber(value string) (int, bool) {
	number, err := strconv.Atoi(value)
	if err != nil {
		return 0, false
	}
	if number < 0 {
		number = -number
	}
	return number, true
}

func likelyDisplayLabel(value string) bool {
	if strings.Contains(value, "_") {
		return false
	}
	if strings.ContainsAny(value, "-:.") {
		return false
	}
	words := strings.Fields(value)
	return len(words) > 0 && len(words) <= 6
}
