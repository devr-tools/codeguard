package quality

import (
	"regexp"
	"strings"

	"github.com/devr-tools/codeguard/internal/codeguard/checks/support"
	"github.com/devr-tools/codeguard/internal/codeguard/core"
)

// PERF: constant patterns that used to be compiled inside per-function and
// per-line detectors. See quality_pattern_cache.go.
var (
	parserLookupContractCall  = regexp.MustCompile(`(?i)\b(parse|assert|guard|ensure|decode)[A-Z_][A-Za-z0-9_]*(?:Input|Payload|Body|Params|Query|Record|Request|Event|Config)?\s*\(`)
	nullableArraySuffixUnion  = regexp.MustCompile(`\]\s*\|\s*(null|undefined|none)\b`)
	nullableTypeUnionPattern  = regexp.MustCompile(`(^|\|)\s*(null|undefined|none)\b|\b(null|undefined|none)\s*\|`)
	overflowSizeTermPattern   = regexp.MustCompile(`(?i)\b(count|size|length|len|capacity|offset|total|bytes)\b`)
	overflowArithmeticPattern = regexp.MustCompile(`[A-Za-z_][\w$]*\s*(\*|\+|<<)\s*[A-Za-z0-9_]`)
	numericKeyOnlyPattern     = regexp.MustCompile(`^\d+$`)
)

const (
	defensiveUnvalidatedBoundaryInputRuleID  = "defensive.unvalidated-boundary-input"
	defensiveInvalidStateRepresentableRuleID = "defensive.invalid-state-representable"
	defensiveNullAssumptionRuleID            = "defensive.null-assumption"
	defensiveIntegerOverflowRuleID           = "defensive.integer-overflow"
	defensiveSequenceCollisionRiskRuleID     = "defensive.sequence-collision-risk"
	defensiveBoundsAssumptionRuleID          = "defensive.bounds-assumption"
	defensiveUnsafeDefaultRuleID             = "defensive.unsafe-default"
	defensiveNonExhaustiveBranchRuleID       = "defensive.non-exhaustive-branch"
	defensiveUncheckedExternalResponseRuleID = "defensive.unchecked-external-response"
	defensiveMissingSchemaValidationRuleID   = "defensive.missing-schema-validation"
	defensiveMissingResourceLimitRuleID      = "defensive.missing-resource-limit"
	defensiveInvalidStateTransitionRuleID    = "defensive.invalid-state-transition"
	defensiveFailOpenAuthorizationRuleID     = "defensive.fail-open-authorization"
)

var (
	indexAccessPattern       = regexp.MustCompile(`\b([A-Za-z_][\w$]*(?:\.[A-Za-z_][\w$]*)?)\s*\[\s*([^\]\n]+)\s*\]`)
	jsonDecodePattern        = regexp.MustCompile(`(?i)(json\.Unmarshal|json\.NewDecoder|JSON\.parse|json\.loads|nlohmann::json::parse|decode_json|parseJson)`)
	externalCallPattern      = regexp.MustCompile(`(?i)(http\.Get|client\.Do|fetch\s*\(|axios\.|requests\.(get|post|put|delete)|curl_easy_perform|httplib::|http_client)`)
	resourceReadPattern      = regexp.MustCompile(`(?i)(io\.ReadAll|ReadAll|read_to_string|read_to_end|\.read\s*\(|\.text\s*\(|arrayBuffer\s*\(|bodyParser|multer|formData\s*\(|request\.body|r\.Body)`)
	ormCollectionReadPattern = regexp.MustCompile(`(?i)\bfindMany\s*\(`)
	// An environment read's trailing string/literal argument IS its default
	// ("os.environ.get('AUTHZ_DISABLED', 'true')"), and a comparison against a
	// literal selects one ("os.Getenv(\"AUTHZ_DISABLED\") != \"false\"" is an
	// inverted default), so both count as defaulting syntax for an env read.
	unsafeEnvDefaultPattern = regexp.MustCompile(`(?i)(getenv|process\.env|os\.environ|std::getenv).*?(\bdefault\b|\bfallback\b|\|\||\?\?|!=|={2,3}|,\s*['"]).*?\b(true|false|allow|disable|skip|insecure)\b`)
	// NOTE: for a plain config read, three deliberate tightenings, each of
	// which removed a measured false-positive class:
	//   - the seed must be a config READ ("cfg.", "config[", "settings("),
	//     not the bare substring "config", which matched any line naming a
	//     Config type, a ConfigFields key, or the word "configs" inside an
	//     error string;
	//   - the middle group must be real defaulting syntax. It used to admit
	//     ",\s*['\"]" and "!=", i.e. any call taking a string argument, so
	//     "collectPolicyRules(cfg.Rules, \"tool\", \"allow\")" and
	//     "fs.BoolVar(&opts.x, \"apply-patches\", true, ...)" matched. A
	//     config read carries no positional-default convention, so unlike an
	//     env read it does not get the comma-literal alternative;
	//   - the safety token must be a whole word, so "Skippable" no longer
	//     supplies "skip" and "allowed_write_paths" no longer supplies
	//     "allow".
	unsafeConfigDefaultPattern = regexp.MustCompile(`(?i)\b(config|cfg|conf|settings|options|opts)\s*[.\[(].*?(\bdefault\b|\bfallback\b|\|\||\?\?).*?\b(true|false|allow|disable|skip|insecure)\b`)
	switchLikePattern          = regexp.MustCompile(`(?i)\b(switch|match)\b[^{:\n]*(status|state|kind|type)`)
	stateAssignmentPattern     = regexp.MustCompile(`(?i)(status|state)\s*(?:=|:=|=>)\s*["']?(paid|active|complete|completed|shipped|deleted|approved)["']?`)
	authFailOpenPattern        = regexp.MustCompile(`(?is)(except|catch)\b[^{:\n]*(?:\{|:)[^}\n]*return\s+(?:true|allow|nil|none)\s*(?:$|[;}\n])`)
	authorizeFailOpenPattern   = regexp.MustCompile(`(?is)(?:if\s+)?(?:\w+\s*:=\s*)?authorize\([^)]*\)\s*;\s*err\s*!=\s*nil\s*\{[^}]*return\s+(?:true|nil)\s*(?:$|[;}\n])`)
	// NOTE: the returned nil or true must be the SOLE return value. In Go,
	// "if err != nil { return nil, err }" is the fail-CLOSED idiom - the nil
	// is the absent result and the error is what the caller acts on. Matching
	// "return nil" without that restriction made this rule fire on every
	// function that both handles an error and mentions "auth" or "policy"
	// anywhere in its body; all 14 measured findings were of that shape.
	errorFailOpenPattern    = regexp.MustCompile(`(?is)err\s*!=\s*nil\s*\{[^}]*return\s+(?:true|nil)\s*(?:$|[;}\n])`)
	structStartPattern      = regexp.MustCompile(`(?i)\b(type\s+\w+\s+struct|interface\s+\w+|class\s+\w+|struct\s+\w+)`)
	boolFieldPattern        = regexp.MustCompile(`(?i)\b(bool|boolean)\b`)
	stringStateFieldPattern = regexp.MustCompile(`(?i)\b(status|state|kind)\b.*\b(string|str|std::string|String)\b|\b(string|str|std::string|String)\b.*\b(status|state|kind)\b`)
	resourceCountGuard      = regexp.MustCompile(`(?i)\b(?:count|size|length|len|bytes)\s*(?:<=|<|>|>=)\s*(?:max|limit|quota|cap|[0-9])`)
	resourceNamedCountLimit = regexp.MustCompile(`(?i)\b(?:max|limit|quota|cap)[A-Za-z0-9_]*(?:count|size|length|len|bytes)\b`)
	sequenceAllocationLine  = regexp.MustCompile(`(?i)\b(?:external[_]?id|next[_]?id|sequence|slug|number)\b.*(?:count|max)\s*\+\s*1|(?:count|max)\s*\+\s*1.*\b(?:external[_]?id|next[_]?id|sequence|slug|number)\b`)
	jsonReaderSchemaCall    = regexp.MustCompile(`(?i)\b(?:read|parse|decode)Json[A-Za-z0-9_]*\s*\([^)\n,]+,\s*[A-Za-z_$][\w$]*(?:Schema|Validator|Codec|Parser)\b`)
	prismaTakePattern       = regexp.MustCompile(`(?is)\b(?:findMany|findFirst|findUnique|query|search)\s*\([^)]*\btake\s*:`)
	sequenceIndexKeyPattern = regexp.MustCompile(`(?i)^(?:i|j|n|idx|index|offset|position|pos|[A-Za-z_$][\w$]*(?:Index|Idx|Offset|Position|Pos))$`)
	dataTransferPartPattern = regexp.MustCompile(`part\d+$`)
	blockExitKeywordPattern = regexp.MustCompile(`\b(?:return|throw|continue|break)\b`)
)

func defensiveBoundaryFindings(env support.Context, file string, fn precisionFunction) []core.Finding {
	if isQualityFixturePath(file) {
		return nil
	}
	body := functionRawBody(fn)
	loweredBody := strings.ToLower(body)
	findings := make([]core.Finding, 0)

	if line, ok := unvalidatedBoundaryInputLine(file, fn, loweredBody); ok {
		findings = append(findings, precisionWarnFinding(env, defensiveUnvalidatedBoundaryInputRuleID, file, line,
			"boundary input is consumed without validation or schema checks", core.ConfidenceMedium))
	}
	if line, ok := nullAssumptionLine(file, fn, loweredBody); ok {
		findings = append(findings, precisionWarnFinding(env, defensiveNullAssumptionRuleID, file, line,
			"value declared nullable is dereferenced without a nil/null guard", core.ConfidenceLow))
	}
	if line, message, confidence, ok := sequenceCollisionRiskLine(file, fn, loweredBody); ok {
		findings = append(findings, precisionWarnFinding(env, defensiveSequenceCollisionRiskRuleID, file, line,
			message, confidence))
	}
	if line, ok := integerOverflowLine(file, fn, loweredBody); ok {
		findings = append(findings, precisionWarnFinding(env, defensiveIntegerOverflowRuleID, file, line,
			"arithmetic on count, size, or length input lacks an overflow bound check", core.ConfidenceMedium))
	}
	if line, ok := boundsAssumptionLine(file, fn, loweredBody); ok {
		findings = append(findings, precisionWarnFinding(env, defensiveBoundsAssumptionRuleID, file, line,
			"indexed access assumes collection bounds without a nearby length check", core.ConfidenceMedium))
	}
	if line, ok := unsafeDefaultLine(fn.Statements, loweredBody); ok {
		findings = append(findings, precisionWarnFinding(env, defensiveUnsafeDefaultRuleID, file, line,
			"configuration default can fail open or disable a safety control", core.ConfidenceLow))
	}
	if !isUIHelperOrMappingContext(file, fn) && !isSeedOrScriptSourcePath(file) {
		if line, ok := nonExhaustiveBranchLine(fn, loweredBody); ok {
			findings = append(findings, precisionWarnFinding(env, defensiveNonExhaustiveBranchRuleID, file, line,
				"enum-like branch over state, status, kind, or type lacks default/exhaustive handling", core.ConfidenceMedium))
		}
	}
	if line, ok := uncheckedExternalResponseLine(fn, loweredBody); ok {
		findings = append(findings, precisionWarnFinding(env, defensiveUncheckedExternalResponseRuleID, file, line,
			"external response is consumed without checking status, ok, or transport error", core.ConfidenceMedium))
	}
	findings = append(findings, defensivePayloadAndStateFindings(env, file, fn, loweredBody)...)
	return findings
}

// defensivePayloadAndStateFindings covers decoded payloads, resource limits,
// state transitions, and authorization failure paths.
func defensivePayloadAndStateFindings(env support.Context, file string, fn precisionFunction, loweredBody string) []core.Finding {
	findings := make([]core.Finding, 0)
	if !isUIHelperOrMappingContext(file, fn) && !isReactComponentOrHookBoundary(file, fn) {
		if line, ok := missingSchemaValidationLine(fn, loweredBody); ok {
			findings = append(findings, precisionWarnFinding(env, defensiveMissingSchemaValidationRuleID, file, line,
				"decoded JSON or event payload is used without schema or invariant validation", core.ConfidenceMedium))
		}
		if line, ok := missingResourceLimitLine(fn, loweredBody); ok {
			findings = append(findings, precisionWarnFinding(env, defensiveMissingResourceLimitRuleID, file, line,
				"boundary read or upload lacks an explicit size/count/time resource limit", core.ConfidenceMedium))
		}
	}
	if line, ok := invalidStateTransitionLine(fn, loweredBody); ok {
		findings = append(findings, precisionWarnFinding(env, defensiveInvalidStateTransitionRuleID, file, line,
			"state transition writes a terminal state without checking the allowed prior state", core.ConfidenceMedium))
	}
	if line, ok := failOpenAuthorizationLine(fn, loweredBody); ok {
		findings = append(findings, precisionWarnFinding(env, defensiveFailOpenAuthorizationRuleID, file, line,
			"authorization failure path defaults to allow/success", core.ConfidenceMedium))
	}
	return findings
}

func sourceDefensiveInvariantFindings(env support.Context, file string, source string) []core.Finding {
	if isQualityFixturePath(file) {
		return nil
	}
	if isScriptLikeSourcePath(file) && isLikelyUIFile(file) {
		return nil
	}
	lines := strings.Split(strings.ReplaceAll(source, "\r\n", "\n"), "\n")
	for idx := 0; idx < len(lines); idx++ {
		// Both tests must pass; the substring test runs first so most lines
		// never reach the regex.
		if !structuralStateContainerLine(lines[idx]) || !structStartPattern.MatchString(lines[idx]) {
			continue
		}
		if structuralDataTransferContainerLine(lines[idx]) {
			continue
		}
		boolFields := 0
		hasStringState := false
		for lookahead := idx; lookahead < len(lines) && lookahead <= idx+12; lookahead++ {
			line := lines[lookahead]
			boolFields += len(boolFieldPattern.FindAllString(line, -1))
			if stringStateFieldPattern.MatchString(line) {
				hasStringState = true
			}
			if strings.Contains(line, "}") {
				break
			}
		}
		if structuralPendingResultContainer(lines, idx) {
			continue
		}
		if boolFields >= 2 || hasStringState {
			return []core.Finding{precisionWarnFinding(env, defensiveInvalidStateRepresentableRuleID, file, idx+1,
				"state shape uses booleans or raw status strings that can represent impossible combinations", core.ConfidenceMedium)}
		}
	}
	return nil
}

func structuralStateContainerLine(line string) bool {
	lowered := strings.ToLower(line)
	return strings.Contains(lowered, "struct") || strings.Contains(lowered, "interface") || strings.Contains(lowered, "class")
}

func structuralDataTransferContainerLine(line string) bool {
	fields := strings.Fields(strings.NewReplacer("{", " ", "<", " ", "(", " ").Replace(line))
	for idx, field := range fields {
		lowered := strings.ToLower(strings.Trim(field, "_$"))
		if lowered != "interface" && lowered != "type" && lowered != "class" && lowered != "struct" {
			continue
		}
		if idx+1 >= len(fields) {
			return false
		}
		return dataTransferTypeName(strings.ToLower(strings.Trim(fields[idx+1], "_$")))
	}
	return false
}

var (
	dataTransferNameSuffixes  = []string{"args", "base", "data", "response", "responses", "input", "options", "opts", "row", "part", "ctx"}
	dataTransferNameFragments = []string{"context", "rowpart", "dto", "schema", "payload", "record", "seed"}
)

// dataTransferTypeName reports whether a lower-cased type name reads as a
// data-transfer, options, context, or row shape.
func dataTransferTypeName(name string) bool {
	return hasAnySuffix(name, dataTransferNameSuffixes) ||
		containsAny(name, dataTransferNameFragments) ||
		dataTransferPartPattern.MatchString(name)
}

func structuralPendingResultContainer(lines []string, start int) bool {
	header := strings.ToLower(lines[start])
	if !strings.Contains(header, "result") {
		return false
	}
	blockEnd := start + 12
	if blockEnd > len(lines) {
		blockEnd = len(lines)
	}
	block := strings.ToLower(strings.Join(lines[start:blockEnd], "\n"))
	return strings.Contains(block, "pending") &&
		!containsAny(block, []string{"disabled", "deleted", "inactive", "archived"})
}

func unvalidatedBoundaryInputLine(file string, fn precisionFunction, loweredBody string) (int, bool) {
	if isUIHelperOrMappingContext(file, fn) || isReactComponentOrHookBoundary(file, fn) || isLikelyUIFile(file) || isFrontendLibraryPath(file) {
		return 0, false
	}
	if !boundaryFunctionName(fn.Name) && !hasBoundaryParam(fn.Params) {
		return 0, false
	}
	if isValidationOrExtractionHelperName(fn.Name) {
		return 0, false
	}
	if containsAny(strings.ToLower(fn.Name), []string{"oauth", "origin", "url"}) {
		return 0, false
	}
	if validatedBoundaryInputPattern(fn, loweredBody) {
		return 0, false
	}
	if formDataHasContentLengthPreflight(loweredBody) {
		return 0, false
	}
	if containsAny(loweredBody, []string{"request", "req.", "event", "payload", "body", "json", "params", "query"}) {
		return fn.StartLine, true
	}
	return 0, false
}

func formDataHasContentLengthPreflight(loweredBody string) bool {
	return strings.Contains(loweredBody, "formdata") &&
		containsAny(loweredBody, []string{"content-length", "contentlength"}) &&
		containsAny(loweredBody, []string{"> max", "> limit", "max_upload", "upload too large"})
}

func validatedBoundaryInputPattern(fn precisionFunction, loweredBody string) bool {
	if containsAny(loweredBody, []string{"validate", "schema", "sanitize", "bind", "decodevalid", "safeparse", "z.safeparse", "zod.", "yup.", "pydantic", "jsonschema", "runadminaction", "runsupportaction", "validaterequest"}) {
		return true
	}
	if jsonReaderSchemaCall.MatchString(functionRawBody(fn)) {
		return true
	}
	if strings.Contains(loweredBody, "nextresponse.") && containsAny(loweredBody, []string{"return nextresponse", ".json(", "redirect("}) && containsAny(loweredBody, []string{"if (!", "if (!", "if(", "if "}) {
		return true
	}
	if parserLookupContractCall.MatchString(functionRawBody(fn)) {
		return true
	}
	return false
}

func isValidationOrExtractionHelperName(name string) bool {
	lowered := strings.ToLower(strings.Trim(name, "_$"))
	if strings.HasPrefix(lowered, "parse") || strings.HasPrefix(lowered, "assert") ||
		strings.HasPrefix(lowered, "guard") || strings.HasPrefix(lowered, "ensure") ||
		strings.HasPrefix(lowered, "decode") || strings.HasPrefix(lowered, "validate") ||
		strings.HasPrefix(lowered, "normalize") || strings.HasPrefix(lowered, "map") ||
		strings.HasPrefix(lowered, "pick") || strings.HasPrefix(lowered, "resolve") {
		return true
	}
	return containsAny(lowered, []string{"bearertokenfrom", "tokenfrom", "headerfrom", "requestbodyfrom"})
}

func hasBoundaryParam(params []support.ParsedParam) bool {
	for _, param := range params {
		name := strings.ToLower(strings.Trim(param.Name, "_$"))
		typ := strings.ToLower(param.Type)
		switch name {
		case "req", "event", "payload", "body", "params", "query":
			return true
		case "request":
			if typ == "" || isTransportRequestType(typ) {
				return true
			}
		case "input":
			if typ == "" || containsAny(typ, []string{"unknown", "any", "record", "json", "request", "payload", "body", "params", "query"}) {
				return true
			}
		default:
			if strings.HasSuffix(name, "payload") || strings.HasSuffix(name, "body") || strings.HasSuffix(name, "params") || strings.HasSuffix(name, "query") {
				return true
			}
		}
	}
	return false
}

func isTransportRequestType(typ string) bool {
	typ = strings.TrimSpace(strings.ToLower(typ))
	return typ == "request" ||
		strings.Contains(typ, "nextrequest") ||
		strings.Contains(typ, "httprequest") ||
		strings.Contains(typ, "express.request") ||
		strings.Contains(typ, "incomingmessage")
}

// nullAssumptionLine reports a parameter whose declared type says the value
// may be absent and which is then dereferenced with no guard.
//
// NOTE: this used to treat any pointer-typed parameter as nullable, which in
// Go, C, C++, and Rust is simply the pass-by-reference idiom - those languages
// have no separate optional-pointer type, so a bare "*T" carries no
// nullability information at all. Measured over four Go repositories the rule
// produced 420 findings and every hand-checked sample was an internal
// out-parameter, accumulator, builder, options struct, or receiver-adjacent
// value that the caller is contractually required to supply: "out
// *strings.Builder", "errs *ValidationErrors", "cfg *core.Config",
// "target *core.TargetConfig", and protobuf request pointers whose Get*()
// accessors are nil-safe by construction. Nullability is now taken only from
// an explicit declaration ("?", "| null", "| undefined", "| None",
// "Optional[...]", "Maybe<...>", "std::optional<...>"), which is a claim the
// declaration itself supports in every language that has the syntax.
func nullAssumptionLine(file string, fn precisionFunction, loweredBody string) (int, bool) {
	if isUIHelperOrMappingContext(file, fn) || isReactComponentOrHookBoundary(file, fn) {
		return 0, false
	}
	for _, param := range fn.Params {
		name := strings.ToLower(strings.Trim(param.Name, "*& "))
		if name == "" || !nullableParam(param) {
			continue
		}
		if nullableParamGuarded(loweredBody, name) {
			continue
		}
		if nullableUseLine(fn, name) > 0 {
			return firstUseLine(fn, name), true
		}
	}
	return 0, false
}

// nullableParam reports whether a parameter's declared type says the value may
// be absent. A bare pointer does not: see the note on nullAssumptionLine.
func nullableParam(param support.ParsedParam) bool {
	typ := strings.ToLower(strings.TrimSpace(param.Type))
	if typ == "" {
		return false
	}
	if strings.Contains(typ, "optional") || strings.Contains(typ, "maybe") {
		return true
	}
	if strings.Contains(typ, "{") && strings.Contains(typ, "}") &&
		!containsAny(typ, []string{"} | null", "}|null", "} | undefined", "}|undefined", "} | none", "}|none"}) {
		return false
	}
	if strings.HasSuffix(strings.TrimSpace(typ), "[]") &&
		!nullableArraySuffixUnion.MatchString(typ) {
		return false
	}
	return nullableTypeUnionPattern.MatchString(typ) ||
		strings.Contains(typ, "?")
}

func nullableParamGuarded(loweredBody string, name string) bool {
	guards := []string{
		name + " == nil",
		name + " != nil",
		name + " is none",
		name + " is not none",
		name + " === null",
		name + " !== null",
		name + " == null",
		name + " != null",
		name + " == nullptr",
		name + " != nullptr",
	}
	if containsAny(loweredBody, guards) {
		return true
	}
	quotedName := regexp.QuoteMeta(name)
	return cachedPattern(`if\s*\(\s*!\s*`+quotedName+`\s*\)\s*(?:return|throw|continue|break)\b`).MatchString(loweredBody) ||
		nullableParamHasBlockExitGuard(loweredBody, quotedName)
}

func nullableParamHasBlockExitGuard(loweredBody string, quotedName string) bool {
	guardStart := cachedPattern(`if\s*\(\s*!\s*` + quotedName + `\s*\)\s*\{`).FindStringIndex(loweredBody)
	if guardStart == nil {
		return false
	}
	blockStart := guardStart[1] - 1
	depth := 1
	for blockEnd := blockStart + 1; blockEnd < len(loweredBody); blockEnd++ {
		switch loweredBody[blockEnd] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return blockExitKeywordPattern.MatchString(loweredBody[blockStart+1 : blockEnd])
			}
		}
	}
	return false
}

func nullableUseLine(fn precisionFunction, name string) int {
	for _, statement := range fn.Statements {
		lowered := strings.ToLower(firstNonEmptyString(statement.Raw, statement.Text))
		if nullableStatementUsesOnlyNullSafeOperators(lowered, name) {
			continue
		}
		if containsAny(lowered, []string{name + ".", name + "->", name + "[", "*" + name}) {
			return statement.Line
		}
	}
	return 0
}

func nullableStatementUsesOnlyNullSafeOperators(statement string, name string) bool {
	if containsAny(statement, []string{name + "?.", name + "?.[", name + " ??"}) {
		return true
	}
	// A typeof check only narrows the value on the branch controlled by that
	// check. Do not treat an arbitrary typeof occurrence elsewhere in the
	// function as a null guard.
	quotedName := regexp.QuoteMeta(name)
	return cachedPattern(`typeof\s+` + quotedName + `\s*={2,3}\s*['"](?:string|number|boolean|bigint|symbol|function)['"]\s*\?[^:]*\b` + quotedName + `(?:\.|\[)`).MatchString(statement)
}

func firstUseLine(fn precisionFunction, name string) int {
	if line := nullableUseLine(fn, name); line > 0 {
		return line
	}
	return fn.StartLine
}

func integerOverflowLine(file string, fn precisionFunction, loweredBody string) (int, bool) {
	if isUIRenderArithmeticContext(file, fn, loweredBody) || isSeedOrScriptSourcePath(file) {
		return 0, false
	}
	if sequenceAllocationArithmetic(loweredBody) || metricStatArithmeticContext(fn, loweredBody) || dateCountFormattingContext(fn, loweredBody) {
		return 0, false
	}
	if containsAny(loweredBody, []string{"maxint", "math.max", "checked", "saturating", "overflow", "limits<", "safeint"}) {
		return 0, false
	}
	// Both tests must pass; the substring ones run before the regex.
	if !resourceAllocationArithmeticContext(loweredBody) || !overflowSizeTermGate(loweredBody) ||
		!overflowSizeTermPattern.MatchString(loweredBody) {
		return 0, false
	}
	arithmetic := overflowArithmeticPattern
	for _, statement := range fn.Statements {
		if arithmetic.MatchString(firstNonEmptyString(statement.Raw, statement.Text)) {
			return statement.Line, true
		}
	}
	return 0, false
}

func resourceAllocationArithmeticContext(loweredBody string) bool {
	return containsAny(loweredBody, []string{
		"buffer.alloc", "allocunsafe", "new uint8array", "new arraybuffer", "new array(",
		"make([]", "bytearray(", "vector<", "reserve(", "resize(", "setlength(", "content-length", "contentlength",
		"readall", "read_all", "readtoend", "read_to_end",
	})
}

func sequenceCollisionRiskLine(file string, fn precisionFunction, loweredBody string) (int, string, string, bool) {
	if isSeedOrScriptSourcePath(file) || isLikelyUIFile(file) || !sequenceAllocationArithmetic(loweredBody) {
		return 0, "", core.ConfidenceLow, false
	}
	line := firstSequenceAllocationLine(fn)
	if guardedSequenceCollisionRetry(loweredBody) {
		return line,
			"external ID allocation is protected by bounded unique-collision retry, but count-derived IDs remain architectural debt; prefer a database sequence or transactional allocator",
			core.ConfidenceLow,
			true
	}
	return line,
		"external ID allocation derives the next value from current count; use a database sequence, UUID, or transactional allocator instead of count-based generation",
		core.ConfidenceMedium,
		true
}

func sequenceAllocationArithmetic(loweredBody string) bool {
	if !containsAny(loweredBody, []string{"count + 1", "count+1", "max + 1", "max+1"}) {
		return false
	}
	return containsAny(loweredBody, []string{"externalid", "external_id", "nextid", "next_id", "sequence", "slug", "number"})
}

func firstSequenceAllocationLine(fn precisionFunction) int {
	for _, statement := range fn.Statements {
		raw := firstNonEmptyString(statement.Raw, statement.Text)
		if sequenceAllocationLine.MatchString(raw) {
			return statement.Line
		}
	}
	return fn.StartLine
}

func guardedSequenceCollisionRetry(loweredBody string) bool {
	if containsAny(loweredBody, []string{"withexternalidretry", "with_external_id_retry", "externalidretry", "external_id_retry"}) &&
		containsAny(loweredBody, []string{"p2002", "unique", "collision", "externalid", "external_id"}) {
		return true
	}
	if !containsAny(loweredBody, []string{"p2002", "unique", "collision", "prisma"}) {
		return false
	}
	if !containsAny(loweredBody, []string{"retry", "attempt", "for "}) {
		return false
	}
	return containsAny(loweredBody, []string{"count + 1", "count+1", "externalid", "external_id", "nextid", "next_id"})
}

func metricStatArithmeticContext(fn precisionFunction, loweredBody string) bool {
	loweredName := strings.ToLower(fn.Name)
	if containsAny(loweredName, []string{"metric", "metrics", "stat", "stats", "counter", "histogram", "telemetry"}) {
		return true
	}
	return containsAny(loweredBody, []string{"metric.", "metrics.", "counter.", "histogram", "stat.", "stats.", "telemetry", "prometheus", "datadog"})
}

func dateCountFormattingContext(fn precisionFunction, loweredBody string) bool {
	loweredName := strings.ToLower(fn.Name)
	if !containsAny(loweredName, []string{"format", "display", "label", "render", "summary", "calendar", "date", "time", "bucket", "group"}) {
		return false
	}
	return containsAny(loweredBody, []string{
		"date", "time", "calendar", "duration", "intl.", "datetimeformat", "formatdistance",
		"formatrelative", "plural", "label", "title", "subtitle", "bucket", "startof", "endof",
		"adddays", "subdays", "dayjs", "date-fns", "`${", " + \"", " + '",
	})
}

func isUIRenderArithmeticContext(file string, fn precisionFunction, loweredBody string) bool {
	if isUIHelperOrMappingContext(file, fn) {
		return true
	}
	if !isScriptLikeSourcePath(file) || !isLikelyUIFile(file) {
		return false
	}
	if isUIRenderHelperName(fn.Name) || isUIRenderMappingBody(fn.Body) {
		return true
	}
	return containsAny(loweredBody, []string{
		"stylesheet.", "dimensions.", "pixelratio.", "fontscale", "spacing",
		"padding", "margin", "width", "height", "opacity", "zindex",
	})
}

func isSeedOrScriptSourcePath(file string) bool {
	normalized := strings.ToLower(strings.ReplaceAll(file, "\\", "/"))
	base := normalized
	if slash := strings.LastIndex(base, "/"); slash >= 0 {
		base = base[slash+1:]
	}
	return strings.Contains(normalized, "/scripts/") ||
		strings.Contains(normalized, "/script/") ||
		strings.Contains(normalized, "/prisma/") && strings.HasSuffix(normalized, ".ts") ||
		strings.Contains(normalized, "/seed") ||
		strings.Contains(normalized, "/seeds/") ||
		strings.Contains(normalized, "/backfill") ||
		strings.Contains(normalized, "/import") ||
		strings.HasPrefix(base, "seed") ||
		strings.Contains(base, "seed") ||
		strings.HasPrefix(base, "backfill") ||
		strings.Contains(base, "backfill") ||
		strings.HasPrefix(base, "import") ||
		strings.Contains(base, "import") ||
		strings.HasPrefix(base, "cleanup")
}

func boundsAssumptionLine(file string, fn precisionFunction, loweredBody string) (int, bool) {
	if isUIHelperOrMappingContext(file, fn) || isReactComponentOrHookBoundary(file, fn) {
		return 0, false
	}
	if containsAny(loweredBody, []string{"len(", ".length", ".size()", "empty()", "bounds", "range", "count >"}) {
		return 0, false
	}
	for idx, statement := range fn.Statements {
		raw := firstNonEmptyString(statement.Raw, statement.Text)
		if strings.Contains(raw, "map[") {
			continue
		}
		match := indexAccessPattern.FindStringSubmatch(raw)
		if match == nil {
			continue
		}
		if !indexExpressionLooksSequenceAccess(match[1], match[2], raw) {
			continue
		}
		if nearbyBoundsGuard(fn.Statements, idx, match[1]) {
			continue
		}
		return statement.Line, true
	}
	return 0, false
}

func indexExpressionLooksSequenceAccess(target string, key string, raw string) bool {
	loweredTarget := strings.ToLower(strings.TrimSpace(target))
	loweredKey := strings.ToLower(strings.TrimSpace(strings.Trim(key, `"'`)))
	loweredRaw := strings.ToLower(raw)
	if strings.Contains(loweredTarget, "process.env") || strings.Contains(loweredTarget, "env") ||
		strings.Contains(loweredTarget, "map") || strings.Contains(loweredTarget, "dict") || strings.Contains(loweredTarget, "lookup") {
		return false
	}
	if containsAny(loweredRaw, []string{"record<", "map<", "dictionary", "dict", "object.", "hasown", " in ", ".has("}) {
		return false
	}
	if numericKeyOnlyPattern.MatchString(loweredKey) {
		return true
	}
	if sequenceIndexKeyPattern.MatchString(strings.TrimSpace(strings.Trim(key, `"'`))) {
		return true
	}
	return containsAny(loweredTarget, []string{"array", "list", "slice", "items", "rows", "columns", "chars", "parts", "tokens", "segments", "lines", "values"}) &&
		!containsAny(loweredKey, []string{"name", "key", "id", "type", "status", "field"})
}

func nearbyBoundsGuard(statements []support.ParsedStatement, idx int, target string) bool {
	target = strings.ToLower(strings.TrimSpace(strings.Split(target, ".")[0]))
	if target == "" {
		return false
	}
	start := idx - 3
	if start < 0 {
		start = 0
	}
	for lookback := start; lookback <= idx && lookback < len(statements); lookback++ {
		line := strings.ToLower(firstNonEmptyString(statements[lookback].Raw, statements[lookback].Text))
		if strings.Contains(line, "len("+target+")") ||
			strings.Contains(line, target+".length") ||
			strings.Contains(line, target+".size()") ||
			strings.Contains(line, target+".empty()") {
			return true
		}
	}
	return false
}

func unsafeDefaultLine(statements []support.ParsedStatement, loweredBody string) (int, bool) {
	// loweredBody lowers the statements joined by newlines, so a body the gate
	// rejects holds no statement either pattern could match.
	if !unsafeDefaultGate(loweredBody) {
		return 0, false
	}
	for _, statement := range statements {
		raw := strings.ToLower(firstNonEmptyString(statement.Raw, statement.Text))
		if unsafeDefaultCandidate(raw) && unsafeDefaultIsSafetySensitive(raw, loweredBody) {
			return statement.Line, true
		}
	}
	return 0, false
}

// unsafeDefaultCandidate takes the lowered statement, which is also a valid
// input for the shared literal gate.
func unsafeDefaultCandidate(raw string) bool {
	return unsafeDefaultGate(raw) && (unsafeEnvDefaultPattern.MatchString(raw) || unsafeConfigDefaultPattern.MatchString(raw))
}

func unsafeDefaultIsSafetySensitive(line string, loweredBody string) bool {
	evidence := line + "\n" + loweredBody
	return containsAny(evidence, []string{
		"auth", "authorize", "permission", "policy", "admin", "security", "secure",
		"csrf", "cors", "token", "secret", "allow", "deny", "disabled", "disable",
		"skip", "insecure", "unsafe",
	})
}

func nonExhaustiveBranchLine(fn precisionFunction, loweredBody string) (int, bool) {
	if containsAny(loweredBody, []string{"default", "else", "unreachable", "assert_never", "exhaustive"}) ||
		!switchLikeGate(loweredBody) || !switchLikePattern.MatchString(functionRawBody(fn)) {
		return 0, false
	}
	return fn.StartLine, true
}

// uncheckedExternalResponseLine evaluates the cheap substring conditions before
// the external-call regex; all of them must hold for a finding, so the order
// does not change the result.
func uncheckedExternalResponseLine(fn precisionFunction, loweredBody string) (int, bool) {
	if !externalCallGate(loweredBody) || urlProtocolAllowlistPattern(loweredBody) {
		return 0, false
	}
	if containsAny(loweredBody, []string{"status", ".ok", "err != nil", "if err", "error", "catch", "raise_for_status", "response_code"}) {
		return 0, false
	}
	if !containsAny(loweredBody, []string{".json", "readall", ".text", ".body", "json()"}) {
		return 0, false
	}
	if !externalCallPattern.MatchString(functionRawBody(fn)) {
		return 0, false
	}
	return firstPatternLine(fn, externalCallPattern), true
}

func urlProtocolAllowlistPattern(loweredBody string) bool {
	if !containsAny(loweredBody, []string{"new url(", ".protocol"}) {
		return false
	}
	return containsAny(loweredBody, []string{"https:", "http:", "allowedprotocol", "allowed_protocol", "protocols.includes", "includes(url.protocol)", "protocol !==", "protocol !="})
}

func missingSchemaValidationLine(fn precisionFunction, loweredBody string) (int, bool) {
	if !jsonDecodeGate(loweredBody) || !jsonDecodePattern.MatchString(functionRawBody(fn)) {
		return 0, false
	}
	if genericJSONParserWrapper(fn) {
		return 0, false
	}
	if validatedBoundaryInputPattern(fn, loweredBody) || jsonReaderSchemaCall.MatchString(functionRawBody(fn)) || containsAny(loweredBody, []string{"jsonschema", "isvalid", "required"}) {
		return 0, false
	}
	return firstPatternLine(fn, jsonDecodePattern), true
}

func genericJSONParserWrapper(fn precisionFunction) bool {
	loweredName := strings.ToLower(strings.Trim(fn.Name, "_$"))
	if !containsAny(loweredName, []string{"jsonparse", "parsejson", "safejson", "safeparse"}) {
		return false
	}
	loweredBody := strings.ToLower(fn.Body)
	return strings.Contains(loweredBody, "json.parse") &&
		containsAny(loweredBody, []string{"ok: true", "ok: false", "return null", "return undefined"})
}

func missingResourceLimitLine(fn precisionFunction, loweredBody string) (int, bool) {
	if !resourceReadGate(loweredBody) || !resourceReadPattern.MatchString(functionRawBody(fn)) {
		if line, ok := missingORMCollectionLimitLine(fn, loweredBody); ok {
			return line, true
		}
		return 0, false
	}
	if uploadValidationHelperPattern(loweredBody) {
		return 0, false
	}
	if resourceLimitProofPattern(loweredBody) {
		return 0, false
	}
	if boundedReadByteLengthCheck(loweredBody) {
		return 0, false
	}
	if preFormDataContentLengthHelperGuard(loweredBody) {
		return 0, false
	}
	return firstPatternLine(fn, resourceReadPattern), true
}

func missingORMCollectionLimitLine(fn precisionFunction, loweredBody string) (int, bool) {
	if !ormCollectionReadGate(loweredBody) || !ormCollectionReadPattern.MatchString(functionRawBody(fn)) {
		return 0, false
	}
	if resourceLimitProofPattern(loweredBody) {
		return 0, false
	}
	if !ormCollectionReadRequiresExplicitLimit(fn, loweredBody) {
		return 0, false
	}
	return firstPatternLine(fn, ormCollectionReadPattern), true
}

func ormCollectionReadRequiresExplicitLimit(fn precisionFunction, loweredBody string) bool {
	loweredName := strings.ToLower(strings.Trim(fn.Name, "_$"))
	if containsAny(loweredName, []string{"search", "list", "page", "feed", "autocomplete"}) {
		return true
	}
	if boundaryFunctionName(fn.Name) && containsAny(loweredBody, []string{"request", "query", "params", "cursor", "page", "search"}) {
		return true
	}
	return containsAny(loweredBody, []string{"cursor", "skip:", "offset:", "searchparams", "query."})
}

func resourceLimitProofPattern(loweredBody string) bool {
	if containsAny(loweredBody, []string{
		"limitreader", "maxbytes", "max_bytes", "content-length", "contentlength",
		"limit(", "take(", "take:", ".take", "slice(", ".slice(", "buffer_size", "quota",
		"maxresults", "max_results", "page_size", "pagesize",
	}) {
		return true
	}
	return resourceCountGuard.MatchString(loweredBody) || resourceNamedCountLimit.MatchString(loweredBody) || prismaTakePattern.MatchString(loweredBody)
}

func uploadValidationHelperPattern(loweredBody string) bool {
	return containsAny(loweredBody, []string{"validateinternaluploadfile", "validateuploadfile", "validatefileupload", "validateupload"}) ||
		containsAny(loweredBody, []string{"internal_upload_max_bytes", "upload_max_bytes", "max_upload_bytes", "max_file_bytes"})
}

func boundedReadByteLengthCheck(loweredBody string) bool {
	if !containsAny(loweredBody, []string{"arraybuffer", ".text", "readall", ".read"}) {
		return false
	}
	return containsAny(loweredBody, []string{"bytelength", "byte_length", ".length > max", ".length > limit", "buffer.length", "bytes.length"})
}

func preFormDataContentLengthHelperGuard(loweredBody string) bool {
	if !strings.Contains(loweredBody, "formdata") {
		return false
	}
	return containsAny(loweredBody, []string{
		"assertcontentlength", "ensurecontentlength", "validatecontentlength", "guardcontentlength",
		"assertrequestsize", "ensurerequestsize", "validaterequestsize", "guardrequestsize",
		"assertuploadsize", "ensureuploadsize", "validateuploadsize", "guarduploadsize",
	})
}

func invalidStateTransitionLine(fn precisionFunction, loweredBody string) (int, bool) {
	if containsAny(loweredBody, []string{"cantransition", "allowed", "from", "previous", "current", "validtransition", "state machine"}) {
		return 0, false
	}
	if !stateAssignmentGate(loweredBody) || !stateAssignmentPattern.MatchString(functionRawBody(fn)) {
		return 0, false
	}
	return firstPatternLine(fn, stateAssignmentPattern), true
}

func failOpenAuthorizationLine(fn precisionFunction, loweredBody string) (int, bool) {
	if !containsAny(strings.ToLower(fn.Name), []string{"auth", "allow", "permission", "policy"}) && !containsAny(loweredBody, []string{"authorize", "permission", "authz", "policy"}) {
		return 0, false
	}
	if authFailOpenPattern.MatchString(loweredBody) ||
		authorizeFailOpenPattern.MatchString(loweredBody) ||
		errorFailOpenPattern.MatchString(loweredBody) {
		return fn.StartLine, true
	}
	return 0, false
}

func firstPatternLine(fn precisionFunction, pattern *regexp.Regexp) int {
	for _, statement := range fn.Statements {
		if pattern.MatchString(firstNonEmptyString(statement.Raw, statement.Text)) {
			return statement.Line
		}
	}
	return fn.StartLine
}
