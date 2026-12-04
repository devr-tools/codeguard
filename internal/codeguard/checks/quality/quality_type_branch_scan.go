package quality

import "strings"

// PERF: switchOnTypeFindings counted typeBranchPattern matches with
// FindAllStringIndex over every masked source file. The pattern has no
// literal prefix (each branch starts with \b or "."), so the regexp engine
// stepped through the whole file, and it was the largest single
// FindAllStringIndex caller in a full-scan profile. countTypeBranches is a
// hand-written scanner for the same language. It reproduces the regexp's
// leftmost-first, non-overlapping match sequence, so the count is identical;
// tests/checks/quality_regex_gates_test.go checks it against the regex.

// countTypeBranches returns len(typeBranchPattern.FindAllStringIndex(s, -1)).
func countTypeBranches(s string) int {
	count := 0
	for i := 0; i < len(s); {
		// Every branch starts with '.', 't', 'd' or 'i'.
		next := strings.IndexAny(s[i:], ".tdi")
		if next < 0 {
			break
		}
		i += next
		if end := typeBranchMatchEnd(s, i); end > 0 {
			count++
			i = end
			continue
		}
		i++
	}
	return count
}

// typeBranchMatchEnd returns the end of the typeBranchPattern match starting
// at i, or -1. The branches are tried in the pattern's order:
//
//	\.\(type\) | \btypeid\s*\( | \bdynamic_cast\s*< | \binstanceof\b |
//	\btypeof\b | \bisinstance\s*\( | \btype\s*\(
func typeBranchMatchEnd(s string, i int) int {
	rest := s[i:]
	if strings.HasPrefix(rest, ".(type)") {
		return i + len(".(type)")
	}
	// The remaining branches start with a word byte, so \b needs a non-word
	// byte (or the start of text) before i.
	if i > 0 && isRegexpWordByte(s[i-1]) {
		return -1
	}
	if strings.HasPrefix(rest, "typeid") {
		if end := skipRegexpSpaceThen(s, i+len("typeid"), '('); end > 0 {
			return end
		}
	}
	if strings.HasPrefix(rest, "dynamic_cast") {
		if end := skipRegexpSpaceThen(s, i+len("dynamic_cast"), '<'); end > 0 {
			return end
		}
	}
	if strings.HasPrefix(rest, "instanceof") && wordBoundaryAfter(s, i+len("instanceof")) {
		return i + len("instanceof")
	}
	if strings.HasPrefix(rest, "typeof") && wordBoundaryAfter(s, i+len("typeof")) {
		return i + len("typeof")
	}
	if strings.HasPrefix(rest, "isinstance") {
		if end := skipRegexpSpaceThen(s, i+len("isinstance"), '('); end > 0 {
			return end
		}
	}
	if strings.HasPrefix(rest, "type") {
		if end := skipRegexpSpaceThen(s, i+len("type"), '('); end > 0 {
			return end
		}
	}
	return -1
}

// skipRegexpSpaceThen matches `\s*` then want at pos, returning the offset
// after want, or -1. \s is RE2's Perl class [\t\n\f\r ].
func skipRegexpSpaceThen(s string, pos int, want byte) int {
	for pos < len(s) && isRegexpSpaceByte(s[pos]) {
		pos++
	}
	if pos < len(s) && s[pos] == want {
		return pos + 1
	}
	return -1
}

// wordBoundaryAfter reports \b at pos when the byte before pos is a word byte.
func wordBoundaryAfter(s string, pos int) bool {
	return pos == len(s) || !isRegexpWordByte(s[pos])
}

func isRegexpSpaceByte(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\f' || c == '\r'
}
