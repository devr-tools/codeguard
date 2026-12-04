package quality

import (
	"regexp"
	"strings"
)

// PERF: the per-function detectors in quality_defensive.go and
// quality_errors.go each ran a (?i) alternation over the joined function body
// (and some over every statement) for every function in the repository. A
// (?i) or \b prefix defeats RE2's literal-prefix scan, so each of those runs
// walked the whole body in the backtracker or NFA; together they were the
// largest block of regexp time in a full-scan CPU profile. Every one of these
// patterns requires one of a few literals, and the callers already hold the
// lowered body, so a strings.Contains over it decides most functions without
// entering the regexp engine.
//
// INVARIANT: a gate must admit every text its pattern matches; a gate that
// rejects a match silently drops a finding. registerLoweredGate records each
// (pattern, gate) pair, and tests/checks/quality_regex_gates_test.go checks
// every registered gate against its own regex, over samples generated from
// the pattern's syntax tree and over every source line of this repository.

// loweredGate is the literal pre-check for one pattern. It receives the
// lowered form of the text the pattern will run on (see loweredFoldGate for
// the exact precondition) and reports whether the pattern could match.
type loweredGate func(lowered string) bool

type registeredRegexGate struct {
	name string
	re   *regexp.Regexp
	gate func(string) bool
	// lowered marks a gate that takes the lowered text rather than the text
	// the pattern runs on.
	lowered bool
}

// regexGates holds every registered gate, in registration order.
var regexGates []registeredRegexGate

// registerLoweredGate records gate as the pre-check for re and returns it, so
// the pairing is declared once.
func registerLoweredGate(name string, re *regexp.Regexp, gate loweredGate) loweredGate {
	regexGates = append(regexGates, registeredRegexGate{name: name, re: re, gate: gate, lowered: true})
	return gate
}

// registerRawGate is registerLoweredGate for a gate that takes the same text
// the pattern runs on.
func registerRawGate(name string, re *regexp.Regexp, gate func(text string) bool) func(string) bool {
	regexGates = append(regexGates, registeredRegexGate{name: name, re: re, gate: gate})
	return gate
}

// loweredFoldGate reports whether lowered may contain one of literals, as a
// (?i) pattern requiring one of them would see it. literals must be lowercase
// ASCII.
//
// lowered must hold no ASCII upper-case letter and no U+212A KELVIN SIGN;
// strings.ToLower guarantees both (it maps U+212A to 'k'). Go's (?i) folds
// exactly two non-ASCII runes onto ASCII letters: U+212A onto k, and U+017F
// LATIN SMALL LETTER LONG S onto s, which ToLower leaves alone. A lowered text
// holding U+017F is therefore always admitted, keeping the gate a superset of
// the pattern.
func loweredFoldGate(lowered string, literals []string) bool {
	for _, literal := range literals {
		if strings.Contains(lowered, literal) {
			return true
		}
	}
	return strings.Contains(lowered, "ſ")
}

// loweredFoldGateAll reports whether lowered may contain one literal from
// every group, for patterns that require a literal from each group in turn.
func loweredFoldGateAll(lowered string, groups ...[]string) bool {
	for _, group := range groups {
		if !loweredFoldGate(lowered, group) {
			return false
		}
	}
	return true
}

var (
	externalCallLiterals = []string{
		"http.get", "client.do", "fetch", "axios.", "requests.", "curl_easy_perform", "httplib::", "http_client",
	}
	jsonDecodeLiterals   = []string{"json"}
	resourceReadLiterals = []string{
		"readall", "read_to_string", "read_to_end", ".read", ".text", "arraybuffer", "bodyparser", "multer",
		"formdata", "request.body", "r.body",
	}
	ormCollectionReadLiterals = []string{"findmany"}
	unsafeDefaultSourceLits   = []string{
		// unsafeEnvDefaultPattern
		"getenv", "process.env", "os.environ",
		// unsafeConfigDefaultPattern ("conf" covers config)
		"cfg", "conf", "settings", "options", "opts",
	}
	unsafeDefaultValueLits  = []string{"true", "false", "allow", "disable", "skip", "insecure"}
	switchLikeKeywordLits   = []string{"switch", "match"}
	switchLikeSubjectLits   = []string{"stat", "kind", "type"}
	stateAssignmentNameLits = []string{"stat"}
	stateAssignmentValLits  = []string{"paid", "active", "complete", "shipped", "deleted", "approved"}
	internalErrorLeakLits   = []string{
		"sql", "postgres", "redis", "kafka", "grpc", "stack trace", "traceback", "errno", "database", "db.",
		"pq:", "driver:", "dial tcp", "connection refused",
	}
	wrappedErrorLiterals = []string{"%w", "errors.wrap", "fmt.errorf", "raise", "cause"}
	overflowSizeTermLits = []string{"count", "size", "len", "capacity", "offset", "total", "bytes"}
	throwRaiseLits       = []string{"throw", "raise"}
	partialReturnLits    = []string{"err"}
	durationNameLits     = []string{
		"timeout", "duration", "delay", "interval", "ttl", "latency", "elapsed", "expiry", "expiration", "retention",
	}
	sizeNameLits  = []string{"size", "limit", "length", "capacity", "byte", "mb", "kb", "gb"}
	moneyNameLits = []string{"amount", "price", "cost", "fee", "total", "balance", "money"}
	// unitPluralExclusionLits spell out every unit alternative, each optional
	// trailing "s" both ways: a suffix test, unlike a substring test, does not
	// admit "nanos" on the strength of "nano".
	unitPluralExclusionLits = []string{
		"nano", "nanos", "micro", "micros", "milli", "millis", "ms", "second", "seconds", "sec", "secs",
		"minute", "minutes", "min", "mins", "hour", "hours", "hr", "hrs", "day", "days", "byte", "bytes",
		"kb", "mb", "gb", "cent", "cents", "pennies", "minor", "bps", "basispoint", "basispoints",
		"usd", "eur", "gbp", "aud", "cad",
	}
	// unitSuffixLits adds unitSuffixPattern's bare "s" (seconds).
	unitSuffixLits         = append([]string{"s"}, unitPluralExclusionLits...)
	cleanupIgnoredLiterals = []string{"close", "rollback", "remove", "delete", "catch"}
)

// The registered gates. Each takes the lowered text its pattern runs on.
var (
	externalCallGate = registerLoweredGate("externalCallPattern", externalCallPattern, func(lowered string) bool {
		return loweredFoldGate(lowered, externalCallLiterals)
	})
	jsonDecodeGate = registerLoweredGate("jsonDecodePattern", jsonDecodePattern, func(lowered string) bool {
		return loweredFoldGate(lowered, jsonDecodeLiterals)
	})
	resourceReadGate = registerLoweredGate("resourceReadPattern", resourceReadPattern, func(lowered string) bool {
		return loweredFoldGate(lowered, resourceReadLiterals)
	})
	ormCollectionReadGate = registerLoweredGate("ormCollectionReadPattern", ormCollectionReadPattern, func(lowered string) bool {
		return loweredFoldGate(lowered, ormCollectionReadLiterals)
	})
	_              = registerLoweredGate("unsafeEnvDefaultPattern", unsafeEnvDefaultPattern, unsafeDefaultGate)
	_              = registerLoweredGate("unsafeConfigDefaultPattern", unsafeConfigDefaultPattern, unsafeDefaultGate)
	switchLikeGate = registerLoweredGate("switchLikePattern", switchLikePattern, func(lowered string) bool {
		return loweredFoldGateAll(lowered, switchLikeKeywordLits, switchLikeSubjectLits)
	})
	stateAssignmentGate = registerLoweredGate("stateAssignmentPattern", stateAssignmentPattern, func(lowered string) bool {
		return loweredFoldGateAll(lowered, stateAssignmentNameLits, stateAssignmentValLits)
	})
	internalErrorLeakGate = registerLoweredGate("internalErrorLeakPattern", internalErrorLeakPattern, func(lowered string) bool {
		return loweredFoldGate(lowered, internalErrorLeakLits)
	})
	wrappedErrorGate = registerLoweredGate("wrappedErrorPattern", wrappedErrorPattern, func(lowered string) bool {
		return loweredFoldGate(lowered, wrappedErrorLiterals)
	})
	cleanupIgnoredGate = registerLoweredGate("cleanupIgnoredPattern", cleanupIgnoredPattern, func(lowered string) bool {
		return loweredFoldGate(lowered, cleanupIgnoredLiterals)
	})
	overflowSizeTermGate = registerLoweredGate("overflowSizeTermPattern", overflowSizeTermPattern, func(lowered string) bool {
		return loweredFoldGate(lowered, overflowSizeTermLits)
	})
	throwRaiseGate = registerLoweredGate("throwRaisePattern", throwRaisePattern, func(lowered string) bool {
		return loweredFoldGate(lowered, throwRaiseLits)
	})
	// partialReturnGate takes the raw body: both branches need "err", and
	// containsAnyFold admits any non-ASCII body.
	partialReturnGate = registerRawGate("partialReturnPattern", partialReturnPattern, func(text string) bool {
		return containsAnyFold(text, partialReturnLits)
	})
	durationNameGate = registerLoweredGate("durationNamePattern", durationNamePattern, func(lowered string) bool {
		return loweredFoldGate(lowered, durationNameLits)
	})
	sizeNameGate = registerLoweredGate("sizeNamePattern", sizeNamePattern, func(lowered string) bool {
		return loweredFoldGate(lowered, sizeNameLits)
	})
	moneyNameGate = registerLoweredGate("moneyNamePattern", moneyNamePattern, func(lowered string) bool {
		return loweredFoldGate(lowered, moneyNameLits)
	})
	// The unit patterns are anchored at the end, so their gates are suffix
	// tests.
	unitSuffixGate = registerLoweredGate("unitSuffixPattern", unitSuffixPattern, func(lowered string) bool {
		return hasAnySuffix(lowered, unitSuffixLits) || strings.Contains(lowered, "ſ")
	})
	unitPluralExclusionGate = registerRawGate("unitPluralExclusionPattern", unitPluralExclusionPattern, func(text string) bool {
		lowered, ascii := asciiLower(text)
		return !ascii || hasAnySuffix(lowered, unitPluralExclusionLits)
	})
	genericErrorConstructorGate = registerLoweredGate("genericErrorConstructorPattern", genericErrorConstructorPattern, func(lowered string) bool {
		return strings.IndexByte(lowered, '(') >= 0 && strings.ContainsAny(lowered, `"'`) &&
			loweredFoldGate(lowered, genericErrorConstructorLits)
	})
)

// localDeclarationKeywordLiterals are the declaration keywords of
// assignmentDeclaresLocal's (?i) pattern.
var localDeclarationKeywordLiterals = []string{"const", "let", "var", "auto"}

// genericErrorConstructorLits covers errors.New, fmt.Errorf, new Error,
// runtime_error and std::runtime_error through "error".
var genericErrorConstructorLits = []string{"error", "exception", "throw"}

// unsafeDefaultGate is shared by both unsafe-default patterns: each needs an
// environment or config source and then one of the unsafe value words.
func unsafeDefaultGate(lowered string) bool {
	return loweredFoldGateAll(lowered, unsafeDefaultSourceLits, unsafeDefaultValueLits)
}

// mayAssignName reports whether body holds `=`, optional regexp whitespace,
// then name: the suffix every localsStoredInSharedState store pattern
// (`...\s*=\s*NAME\b`) requires. Most locals are only declared and read, so
// this skips fetching and running one regex per local.
func mayAssignName(body string, name string) bool {
	if name == "" {
		return true
	}
	for offset := 0; ; {
		idx := strings.Index(body[offset:], name)
		if idx < 0 {
			return false
		}
		start := offset + idx
		before := start
		for before > 0 && isRegexpSpaceByte(body[before-1]) {
			before--
		}
		if before > 0 && body[before-1] == '=' {
			return true
		}
		offset = start + 1
	}
}

// mayAccessName reports whether body holds name, optional regexp whitespace,
// then "." or "->": what accessCount's `\bNAME\s*(?:\.|->)` requires. When it
// does not, the count is zero without fetching or compiling the pattern.
func mayAccessName(body string, name string) bool {
	if name == "" {
		return true
	}
	for offset := 0; ; {
		idx := strings.Index(body[offset:], name)
		if idx < 0 {
			return false
		}
		after := offset + idx + len(name)
		for after < len(body) && isRegexpSpaceByte(body[after]) {
			after++
		}
		if strings.HasPrefix(body[after:], ".") || strings.HasPrefix(body[after:], "->") {
			return true
		}
		offset += idx + 1
	}
}

// aliasPatternMayMatch is the literal gate for resolvedMutationBindings' two
// alias patterns: goAliasPattern needs ":=", and cppAliasPattern needs "&"
// and "=". Any other pattern always runs.
func aliasPatternMayMatch(pattern *regexp.Regexp, body string) bool {
	switch pattern {
	case goAliasPattern:
		return strings.Contains(body, ":=")
	case cppAliasPattern:
		return strings.IndexByte(body, '&') >= 0 && strings.IndexByte(body, '=') >= 0
	default:
		return true
	}
}
