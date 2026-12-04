package security

import (
	"regexp"
	"strings"

	"github.com/devr-tools/codeguard/internal/codeguard/core"
)

const (
	hardcodedCredentialRule = "security.hardcoded-credential"
	hardcodedSecretRule     = "security.hardcoded-secret"
	privateKeyRule          = "security.private-key"
	highEntropyRule         = "security.high-entropy-string"
)

// secretPattern is the lower-confidence name-based heuristic: an assignment
// whose identifier looks secret-bearing next to a quoted value. It reports at
// warn. The value must close with the quote that opened it and may not cross
// a backtick, so a credential name whose quote opens inside a Go raw string
// (`secret = "` + f() + `"`) cannot capture the code up to the next quote.
// privateKeyPattern detects PEM key material and reports at fail.
var (
	secretPattern = newGatedPattern("secret.name-based",
		"(?i)[\"']?((?:test|fake|mock|fixture)?(?:secret|token|api[_-]?key|password|db[_-]?pass))[\"']?\\s*(?::=|[:=])\\s*(?:\"([^\"`]{8,})\"|'([^'`]{8,})')",
		foldGate("secret", "token", "apikey", "api_key", "api-key", "password", "dbpass", "db_pass", "db-pass"))
	// concatenationInValuePattern spots a quote meeting a + operator inside a
	// captured value: the quote-matched capture in 'token = "' + f() + '"'
	// is code between two string literals, not a literal.
	concatenationInValuePattern = regexp.MustCompile("[\"'`]\\s*\\+|\\+\\s*[\"'`]")
	privateKeyPattern           = regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`)

	// quotedLiteralPattern captures whitespace-free quoted literals for the
	// entropy pass (secrets are contiguous, so requiring no whitespace skips prose).
	quotedLiteralPattern = regexp.MustCompile("[\"'`]([^\"'`\\s]{12,})[\"'`]")
)

type credentialPattern struct {
	pattern *gatedPattern
	msg     string
}

// credentialPatterns are high-confidence, provider-specific credential formats.
// They are matched against the raw line because the token lives inside a string
// literal that source masking would blank. Patterns with a capture group have
// their captured value placeholder-checked; the rest match a self-contained token.
//
// INVARIANT: every pattern's required literal must appear in gateLiterals or
// gateFoldLiterals below, or the pattern is silently skipped on most lines.
//
// PERF: builtinGatePasses admits a line holding any marker of any pattern
// ("token", "SK", "://", ...), which is most lines of credential-handling
// code, and matchCredential then ran every regex below on it. Each pattern
// now also carries its own marker gate, so only the patterns whose marker is
// on the line run. newGatedPattern registers each one, which puts every gate
// under TestSecurityGatedPatternsAreSupersets.
var credentialPatterns = []credentialPattern{
	{newCredentialPattern("aws-access-key-id", `\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`, exactGate("AKIA", "ASIA")), "AWS access key id"},
	{newCredentialPattern("github-access-token", `\b(?:ghp|gho|ghu|ghs|ghr)_[0-9A-Za-z]{36}\b`, exactGate("ghp_", "gho_", "ghu_", "ghs_", "ghr_")), "GitHub access token"},
	{newCredentialPattern("github-fine-grained-token", `\bgithub_pat_[0-9A-Za-z_]{22,}\b`, exactGate("github_pat_")), "GitHub fine-grained token"},
	{newCredentialPattern("gitlab-personal-access-token", `\bglpat-[0-9A-Za-z_-]{20}\b`, exactGate("glpat-")), "GitLab personal access token"},
	{newCredentialPattern("slack-token", `\bxox[baprs]-[0-9A-Za-z-]{10,}\b`, exactGate("xox")), "Slack token"},
	// Bounded with start/non-host-char on both sides so an arbitrary host cannot
	// precede or follow the match (satisfies CodeQL go/regex/missing-regexp-anchor);
	// the captured group is the webhook URL itself.
	{newCredentialPattern("slack-webhook-url", `(?:^|[^A-Za-z0-9_])(https://hooks\.slack\.com/services/T[A-Z0-9]+/B[A-Z0-9]+/[A-Za-z0-9]{16,})(?:$|[^A-Za-z0-9_])`, exactGate("hooks.slack.com")), "Slack webhook URL"},
	// Stripe documents underscores; the hyphenated spelling is accepted too
	// because "sk-live-"/"rk-live-" is unmistakably a live key either way.
	{newCredentialPattern("stripe-live-secret-key", `\b(?:sk|rk)(?:_live_|-live-)[0-9A-Za-z]{20,}\b`, exactGate("_live_", "-live-")), "Stripe live secret key"},
	{newCredentialPattern("openai-project-key", `\bsk-(?:proj|svcacct|admin)-[A-Za-z0-9_-]{20,}`, exactGate("sk-proj-", "sk-svcacct-", "sk-admin-")), "OpenAI API key"},
	{newCredentialPattern("openai-legacy-key", `\bsk-[A-Za-z0-9]{20}T3BlbkFJ[A-Za-z0-9]{20}\b`, exactGate("T3BlbkFJ")), "OpenAI API key"},
	{newCredentialPattern("anthropic-api-key", `\bsk-ant-(?:api|admin)[0-9]{2}-[A-Za-z0-9_-]{32,}`, exactGate("sk-ant-")), "Anthropic API key"},
	{newCredentialPattern("hugging-face-token", `\bhf_[A-Za-z]{34}\b`, exactGate("hf_")), "Hugging Face access token"},
	{newCredentialPattern("google-api-key", `\bAIza[0-9A-Za-z_-]{35}\b`, exactGate("AIza")), "Google API key"},
	{newCredentialPattern("npm-access-token", `\bnpm_[0-9A-Za-z]{36}\b`, exactGate("npm_")), "npm access token"},
	{newCredentialPattern("sendgrid-api-key", `\bSG\.[0-9A-Za-z_-]{22}\.[0-9A-Za-z_-]{43}\b`, exactGate("SG.")), "SendGrid API key"},
	{newCredentialPattern("twilio-api-key", `\bSK[0-9a-f]{32}\b`, exactGate("SK")), "Twilio API key"},
	{newCredentialPattern("pypi-api-token", `\bpypi-[A-Za-z0-9_-]{16,}\b`, exactGate("pypi-")), "PyPI API token"},
	{newCredentialPattern("docker-hub-token", `\bdckr_pat_[A-Za-z0-9_-]{20,}\b`, exactGate("dckr_pat_")), "Docker Hub access token"},
	{newCredentialPattern("azure-storage-account-key", `(?i)AccountKey=([A-Za-z0-9+/=]{40,})`, foldGate("accountkey=")), "Azure storage account key"},
	// (?i) cannot fold "://", so the exact marker admits every spelling.
	{newCredentialPattern("database-connection-string", `(?i)\b(?:postgres|postgresql|mysql|mongodb(?:\+srv)?|redis|amqp|amqps)://[^:@/\s]+:([^@/\s]+)@`, exactGate("://")), "database connection string with embedded credentials"},
	{newCredentialPattern("bearer-token", `(?i)\bauthorization["']?\s*(?::=|[:=]|,\s*)\s*["']?bearer\s+([A-Za-z0-9._\-]{16,})`, foldGate("bearer")), "hardcoded bearer token"},
	{newCredentialPattern("credential-assignment", `(?i)(?:aws_secret_access_key|client_secret|private_token)\s*[:=]\s*["']([^"']{16,})["']`, foldGate("aws_secret_access_key", "client_secret", "private_token")), "hardcoded credential assignment"},
}

// newCredentialPattern namespaces a credential pattern's registry name so it
// cannot collide with the OWASP line patterns sharing gatedPatterns.
func newCredentialPattern(name string, expr string, gate patternGate) *gatedPattern {
	return newGatedPattern("secret."+name, expr, gate)
}

// placeholderPattern recognizes obvious non-secret filler so fixtures and
// templates do not fail a scan: redacted/changeme/placeholder/dummy/fake/example
// words, your-... hints, all-filler runs, and interpolation/env references.
var placeholderPattern = regexp.MustCompile(`(?i)^(?:[x*.\-_0]+|redacted|changeme|placeholder|dummy|fake|example|your[-_].*|<.*>|\$\{.*\}|\$\(.*\)?|\{\{.*\}\}|process\.env\..*|os\.environ.*)$`)

// gateLiterals are case-sensitive substrings that every built-in credential,
// private-key, or connection-string pattern requires. gateFoldLiterals are the
// case-insensitive markers for identifier-based patterns (always lowercase
// here). A line that contains none of these cannot match any built-in pattern,
// so the expensive per-pattern regexes are skipped. The gate is a cheap
// substring scan — `strings.Contains` is ~85x faster than the equivalent regex
// alternation, which dominated profiling.
var (
	gateLiterals = []string{
		"AKIA", "ASIA", "ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_",
		"glpat-", "xox", "hooks.slack.com", "_live_", "-live-", "sk-", "hf_", "AIza",
		"npm_", "SG.", "SK", "pypi-", "dckr_pat_", "PRIVATE KEY", "://",
	}
	gateFoldLiterals = []string{
		"secret", "token", "password", "dbpass", "db_pass", "db-pass", "apikey", "api_key", "api-key", "bearer", "accountkey",
	}
)

// matchPrivateKey, matchCredential, and matchNameBased are the built-in tiers,
// kept beside the patterns they apply. Each returns a position-agnostic *Match
// (scanLine stamps the line via located). Exact key/credential formats carry
// high confidence; the name-based heuristic is the noisiest tier and carries
// low confidence.
func matchPrivateKey(line string) *Match {
	if sourceCommentLine(line) {
		return nil
	}
	if privateKeyPattern.MatchString(line) {
		return &Match{RuleID: privateKeyRule, Level: "fail", Message: "private key material detected", SecretType: "private_key", Confidence: core.ConfidenceHigh}
	}
	return nil
}

func matchCredential(line string) *Match {
	ascii := asciiOnly(line)
	for _, pattern := range credentialPatterns {
		match := pattern.pattern.findStringSubmatch(line, ascii)
		if match == nil {
			continue
		}
		if len(match) > 1 && match[len(match)-1] != "" && isPlaceholderSecret(match[len(match)-1]) {
			continue
		}
		return &Match{RuleID: hardcodedCredentialRule, Level: "fail", Message: "possible hardcoded credential detected (" + pattern.msg + "): " + maskSecret(credentialMatchValue(match)), SecretType: credentialSecretType(pattern.msg), Confidence: core.ConfidenceHigh}
	}
	return nil
}

func matchNameBased(line string) *Match {
	for _, match := range secretPattern.findAllStringSubmatch(line, asciiOnly(line)) {
		value := match[2]
		if value == "" {
			value = match[3]
		}
		if concatenationInValuePattern.MatchString(value) || isPlaceholderSecret(value) {
			continue
		}
		return &Match{RuleID: hardcodedSecretRule, Level: "warn", Message: "possible hardcoded secret detected: " + maskSecret(value), SecretType: namedSecretType(match[1]), Confidence: core.ConfidenceLow}
	}
	return nil
}

func credentialSecretType(description string) string {
	lower := strings.ToLower(description)
	switch {
	case strings.Contains(lower, "private key"):
		return "private_key"
	case strings.Contains(lower, "webhook"):
		return "webhook"
	case strings.Contains(lower, "connection string"):
		return "connection_string"
	case strings.Contains(lower, "access key"), strings.Contains(lower, "api key"):
		return "api_key"
	case strings.Contains(lower, "token"):
		return "token"
	default:
		return "credential"
	}
}

func namedSecretType(identifier string) string {
	lower := strings.ToLower(identifier)
	switch {
	case strings.Contains(lower, "password"):
		return "password"
	case strings.Contains(lower, "pass"), strings.Contains(lower, "pwd"):
		return "password"
	case strings.Contains(lower, "token"):
		return "token"
	case strings.Contains(lower, "api") && strings.Contains(lower, "key"):
		return "api_key"
	default:
		return "secret"
	}
}

// builtinGatePasses reports whether a line could match any built-in pattern.
// False positives only cost a wasted regex run, never correctness.
func builtinGatePasses(line string) bool {
	for _, marker := range gateLiterals {
		if strings.Contains(line, marker) {
			return true
		}
	}
	for _, marker := range gateFoldLiterals {
		if asciiContainsFold(line, marker) {
			return true
		}
	}
	return false
}

func sourceCommentLine(line string) bool {
	trimmed := strings.TrimSpace(line)
	return strings.HasPrefix(trimmed, "//") ||
		strings.HasPrefix(trimmed, "#") ||
		strings.HasPrefix(trimmed, "/*") ||
		strings.HasPrefix(trimmed, "*")
}

// asciiContainsFold reports whether s contains sub, case-insensitively for ASCII
// letters, without allocating (unlike strings.Contains(strings.ToLower(s), sub)).
// sub must be lowercase ASCII.
func asciiContainsFold(s string, sub string) bool {
	n, m := len(s), len(sub)
	if m == 0 {
		return true
	}
	if m > n {
		return false
	}
	for i := 0; i <= n-m; i++ {
		j := 0
		for ; j < m; j++ {
			c := s[i+j]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			if c != sub[j] {
				break
			}
		}
		if j == m {
			return true
		}
	}
	return false
}
