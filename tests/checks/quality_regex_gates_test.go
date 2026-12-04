package checks_test

import (
	"fmt"
	"io/fs"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"regexp/syntax"
	"strings"
	"testing"

	"github.com/devr-tools/codeguard/internal/codeguard/checks/ci"
	"github.com/devr-tools/codeguard/internal/codeguard/checks/design"
	"github.com/devr-tools/codeguard/internal/codeguard/checks/quality"
)

// The literal gates in checks/quality/quality_regex_gates.go skip a regex
// when the text lacks every literal the pattern requires, and a few hot
// regexes were replaced by hand-written scanners. A gate that is not a
// superset of its pattern, or a scanner that drifts from its regex, silently
// drops findings, so these tests check each against the production regex
// (compiled from the production expression, never a copy):
//
//   - over samples generated from each pattern's own syntax tree, so a new
//     alternation branch without a gate literal fails here automatically;
//   - with the two non-ASCII runes Go's (?i) folds onto ASCII letters
//     (U+017F onto s, U+212A onto k) substituted in;
//   - over every line and every whole file of this repository's sources.

const (
	longS      = "\u017f" // LATIN SMALL LETTER LONG S, folds to s under (?i)
	kelvinSign = "\u212a" // KELVIN SIGN, folds to k under (?i)
)

func TestQualityRegexGatesAreSupersetsOnGeneratedSamples(t *testing.T) {
	gates := quality.RegexGatesForTest()
	if len(gates) < 20 {
		t.Fatalf("only %d registered gates; registration is broken", len(gates))
	}
	seen := map[string]bool{}
	for _, gate := range gates {
		if seen[gate.Name] {
			t.Fatalf("duplicate gate name %q", gate.Name)
		}
		seen[gate.Name] = true
		t.Run(gate.Name, func(t *testing.T) {
			re := regexp.MustCompile(gate.Expr)
			for idx, samples := range gateSampleBranches(t, gate.Expr) {
				matched := 0
				for _, sample := range samples {
					for _, variant := range foldVariants(sample) {
						if !re.MatchString(variant) {
							continue
						}
						matched++
						if !gate.Admits(variant) {
							t.Fatalf("gate rejects %q, which %s matches", variant, gate.Expr)
						}
					}
				}
				if matched == 0 {
					t.Fatalf("branch %d of %s produced no matching sample, so its gate is unverified", idx, gate.Expr)
				}
			}
		})
	}
}

func TestQualityRegexGatesAreSupersetsOnRepoSources(t *testing.T) {
	// Every line, plus each pair of adjacent lines so matches whose \s runs
	// span a newline are exercised too. (No gate literal holds a newline, so
	// longer windows add run time, not coverage.)
	var texts []string
	for _, source := range repoSourcesBySuffix(t, ".go", ".ts", ".tsx", ".js", ".mjs", ".py") {
		lines := strings.Split(source, "\n")
		texts = append(texts, lines...)
		for i := 0; i+1 < len(lines); i++ {
			texts = append(texts, lines[i]+"\n"+lines[i+1])
		}
	}
	for _, gate := range quality.RegexGatesForTest() {
		t.Run(gate.Name, func(t *testing.T) {
			t.Parallel()
			re := regexp.MustCompile(gate.Expr)
			for _, text := range texts {
				// The gate is the cheap side, so it is asked first; only a
				// rejected text needs the regex to confirm it cannot match.
				if !gate.Admits(text) && re.MatchString(text) {
					t.Fatalf("gate rejects text %s matches:\n%q", gate.Expr, truncateForMessage(text))
				}
			}
		})
	}
}

func TestQualityRegexGatesEdgeCases(t *testing.T) {
	gates := map[string]quality.RegexGateForTest{}
	for _, gate := range quality.RegexGatesForTest() {
		gates[gate.Name] = gate
	}
	cases := []struct {
		gate string
		text string
	}{
		// Match at the very start and end of the text.
		{"externalCallPattern", "fetch("},
		{"externalCallPattern", "x := HTTP.GET"},
		{"jsonDecodePattern", "JSON.parse"},
		{"jsonDecodePattern", "j" + longS + "on.loads"},
		{"resourceReadPattern", "r.Body"},
		{"resourceReadPattern", "io.ReadAll"},
		{"resourceReadPattern", "MULTER"},
		{"ormCollectionReadPattern", "findMany("},
		{"unsafeEnvDefaultPattern", `process.env.flag || "true"`},
		{"unsafeEnvDefaultPattern", "o" + longS + ".environ.get('x', 'false') " + longS + "kip"},
		{"unsafeConfigDefaultPattern", "cfg.x ?? true"},
		{"unsafeConfigDefaultPattern", "SETTINGS[x] || ALLOW"},
		{"switchLikePattern", "switch (x.kind"},
		{"switchLikePattern", "match v.STATUS"},
		{"switchLikePattern", "switch x." + kelvinSign + "ind"},
		{"stateAssignmentPattern", `status = "paid"`},
		{"stateAssignmentPattern", "STATE => 'APPROVED'"},
		{"stateAssignmentPattern", "state=" + longS + "hipped"},
		{"internalErrorLeakPattern", "sql"},
		{"internalErrorLeakPattern", "dial tcp: CONNECTION REFUSED"},
		{"internalErrorLeakPattern", "db.x"},
		{"internalErrorLeakPattern", "redi" + longS + "x"},
		{"internalErrorLeakPattern", "x" + kelvinSign + "afka"},
		{"wrappedErrorPattern", "%w"},
		{"wrappedErrorPattern", "raise X from e"},
		{"wrappedErrorPattern", "CAUSE:"},
		{"cleanupIgnoredPattern", "_ = f.Close()"},
		{"cleanupIgnoredPattern", "catch (e) {}"},
		{"cleanupIgnoredPattern", "defer x.clo" + longS + "e()"},
		{"genericErrorConstructorPattern", `errors.New("failed")`},
		{"genericErrorConstructorPattern", `throw('x')`},
		{"genericErrorConstructorPattern", `new Error("bad")`},
		{"genericErrorConstructorPattern", `raise Value` + "Exception('x')"},
		{"overflowSizeTermPattern", "len"},
		{"overflowSizeTermPattern", "n * byte" + longS + "x"},
		{"throwRaisePattern", "THROW"},
		{"throwRaisePattern", "rai" + longS + "e"},
		{"partialReturnPattern", "return x, err"},
		{"partialReturnPattern", "RETURN { data: x, ERROR: e }"},
		{"durationNamePattern", "requesttimeout"},
		{"durationNamePattern", "ttl"},
		{"sizeNamePattern", "maxbytes"},
		{"sizeNamePattern", "max" + kelvinSign + "b"},
		{"moneyNamePattern", "subtotal"},
		{"moneyNamePattern", "co" + longS + "t"},
		{"unitSuffixPattern", "timeouts"},
		{"unitSuffixPattern", "delayms"},
		{"unitSuffixPattern", "sizekb"},
		{"unitSuffixPattern", "retry" + longS},
		{"unitSuffixPattern", "s"},
		{"unitPluralExclusionPattern", "timeoutNanos"},
		{"unitPluralExclusionPattern", "BYTES"},
		{"unitPluralExclusionPattern", "basisPoints"},
		{"unitPluralExclusionPattern", "delay" + longS + "ecs"},
		{"unitPluralExclusionPattern", "size" + kelvinSign + "b"},
	}
	for _, tc := range cases {
		gate, ok := gates[tc.gate]
		if !ok {
			t.Fatalf("no registered gate %q", tc.gate)
		}
		re := regexp.MustCompile(gate.Expr)
		if !re.MatchString(tc.text) {
			t.Fatalf("%s: edge case %q does not match the pattern; fix the case", tc.gate, tc.text)
		}
		if !gate.Admits(tc.text) {
			t.Fatalf("%s: gate rejects edge case %q", tc.gate, tc.text)
		}
	}

	// Near misses: the gate may admit them (a wasted regex run is allowed),
	// but these hold none of the literals, so a working gate rejects them.
	rejects := []struct {
		gate string
		text string
	}{
		{"externalCallPattern", "const total = items.length"},
		{"jsonDecodePattern", "parse(input)"},
		{"internalErrorLeakPattern", "return fmt.Errorf(\"load %s: %w\", name, err)"},
		{"genericErrorConstructorPattern", "return errors.New"},
		{"unitSuffixPattern", "timeout"},
		{"unitPluralExclusionPattern", "values"},
	}
	for _, tc := range rejects {
		if gates[tc.gate].Admits(tc.text) {
			t.Fatalf("%s: gate admits near miss %q, so it no longer filters", tc.gate, tc.text)
		}
	}
}

func TestCountTypeBranchesMatchesRegex(t *testing.T) {
	re := regexp.MustCompile(quality.TypeBranchExprForTest())
	check := func(label string, source string) {
		t.Helper()
		want := len(re.FindAllStringIndex(source, -1))
		if got := quality.CountTypeBranchesForTest(source); got != want {
			t.Fatalf("%s: countTypeBranches = %d, regex = %d\n%q", label, got, want, truncateForMessage(source))
		}
	}
	for _, source := range []string{
		"", ".(type)", "x.(type)", "switch v := x.(type) {",
		"typeid(x)", "typeid  \n(x)", "typeidx(x)", "_typeid(x)", "atypeid(x)",
		"dynamic_cast<T>(p)", "dynamic_cast \t<T>", "dynamic_castx<T>",
		"instanceof", "x instanceof Y", "instanceofx", "x instanceof_y",
		"typeof", "typeof x", "typeof(x)", "typeofx", "typeof_x",
		"isinstance(x, int)", "isinstance (x)", "isinstancex(x)",
		"type(x)", "type (x)", "type\n(x)", "type", "type x", "types(x)",
		"é.(type)", "étype(x)", "xtype(x)", "$type(x)", "1type(x)",
		"typeof typeof typeid(type(x))", ".(type).(type)", "..(type)", ".(typ",
		"typetypeid(", "instanceofinstanceof", "type(type(", "d", "t", "i", ".",
		"\xfftype(x)", "type\x00(x)",
	} {
		check("edge", source)
	}
	for path, source := range repoSourcesBySuffix(t, ".go", ".ts", ".tsx", ".js", ".py", ".cpp", ".h") {
		check(path, source)
	}
	tokens := []string{
		"type", "typeid", "typeof", "instanceof", "isinstance", "dynamic_cast", ".(type)", "(", ")", "<", ".",
		" ", "\t", "\n", "_", "x", "é", "id", "of", "_cast", "\f", "\r",
	}
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 20000; i++ {
		var b strings.Builder
		for n := rng.Intn(12); n >= 0; n-- {
			b.WriteString(tokens[rng.Intn(len(tokens))])
		}
		check(fmt.Sprintf("random %d", i), b.String())
	}
}

func TestMayAssignNameIsSupersetOfStorePattern(t *testing.T) {
	storePattern := func(name string) *regexp.Regexp {
		// localsStoredInSharedState's store pattern.
		return regexp.MustCompile(`\b([A-Za-z_$][\w$]*)(?:\.[A-Za-z_$][\w$]*)?\s*=\s*` + regexp.QuoteMeta(name) + `\b`)
	}
	check := func(label string, body string, name string) {
		t.Helper()
		if storePattern(name).MatchString(body) && !quality.MayAssignNameForTest(body, name) {
			t.Fatalf("%s: mayAssignName(%q) rejects a body the store pattern matches:\n%q", label, name, truncateForMessage(body))
		}
	}
	for _, tc := range []struct{ body, name string }{
		{"a = b", "b"}, {"a.b = b", "b"}, {"a=\n\tb", "b"}, {"x.y =  $b", "$b"}, {"a = b$", "b$"},
		{"a == b", "b"}, {"a = bb", "b"}, {"b = a", "b"}, {"", "b"}, {"a = b", ""},
	} {
		check("edge", tc.body, tc.name)
	}
	if quality.MayAssignNameForTest("const b = 1; use(b)", "b") {
		t.Fatal("mayAssignName admits a body that never assigns b; the pre-check no longer filters")
	}
	identifier := regexp.MustCompile(`[A-Za-z_$][\w$]*`)
	for path, source := range repoSourcesBySuffix(t, ".ts", ".tsx", ".js") {
		names := uniqueFirst(identifier.FindAllString(source, -1), 40)
		for _, name := range names {
			check(path, source, name)
		}
	}
}

func TestMayAccessNameIsSupersetOfAccessPattern(t *testing.T) {
	check := func(label string, body string, name string) {
		t.Helper()
		// accessCount's pattern.
		re := regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\s*(?:\.|->)`)
		if re.MatchString(body) && !quality.MayAccessNameForTest(body, name) {
			t.Fatalf("%s: mayAccessName(%q) rejects a body the access pattern matches:\n%q", label, name, truncateForMessage(body))
		}
	}
	for _, tc := range []struct{ body, name string }{
		{"a.b", "a"}, {"a ->b", "a"}, {"a\n\t.b", "a"}, {"x a.", "a"}, {"aa a.b", "a"}, {"$a.x", "$a"},
		{"a", "a"}, {"a-", "a"}, {"", "a"}, {"a.", ""},
	} {
		check("edge", tc.body, tc.name)
	}
	if quality.MayAccessNameForTest("use(a) + a", "a") {
		t.Fatal("mayAccessName admits a body with no access to a; the pre-check no longer filters")
	}
	identifier := regexp.MustCompile(`[A-Za-z_$][\w$]*`)
	for path, source := range repoSourcesBySuffix(t, ".ts", ".tsx", ".js", ".py") {
		for _, name := range uniqueFirst(identifier.FindAllString(source, -1), 40) {
			check(path, source, name)
		}
	}
}

func TestAliasGatesAreSupersets(t *testing.T) {
	gates := quality.AliasGatesForTest()
	if len(gates) != 2 {
		t.Fatalf("got %d alias gates, want 2", len(gates))
	}
	sources := repoSourcesBySuffix(t, ".go", ".ts", ".cpp", ".h")
	for _, gate := range gates {
		re := regexp.MustCompile(gate.Expr)
		for _, text := range []string{"a := b", "a := &b", "int & a = b", "T<x, y> &a=b", "a:=b"} {
			if re.MatchString(text) && !gate.Admits(text) {
				t.Fatalf("alias gate for %s rejects %q", gate.Expr, text)
			}
		}
		for path, source := range sources {
			if re.MatchString(source) && !gate.Admits(source) {
				t.Fatalf("alias gate for %s rejects %s", gate.Expr, path)
			}
		}
	}
}

func TestDomainKnowledgeLiteralGateIsSuperset(t *testing.T) {
	expr, gateBytes := quality.DomainKnowledgeLiteralGateForTest()
	re := regexp.MustCompile(expr)
	check := func(line string) {
		t.Helper()
		if re.MatchString(line) && !strings.ContainsAny(line, gateBytes) {
			t.Fatalf("domain-literal gate rejects %q", line)
		}
	}
	for _, line := range []string{`"ab"`, `'ab'`, "7", "x = 3.5", "٣", "x_1"} {
		check(line)
	}
	for _, source := range repoSourcesBySuffix(t, ".go", ".ts", ".py") {
		for _, line := range strings.Split(source, "\n") {
			check(line)
		}
	}
}

// The python and script name extractors try only candidate positions with the
// AtStart forms of their patterns. Pin each form to the original expression,
// then compare the extractors with the original whole-file regexes.
func TestPositionalNameExtractorsMatchOriginalPatterns(t *testing.T) {
	exprs := quality.StyleRegexExprsForTest()
	for _, tc := range []struct{ original, atStart, prefix string }{
		{"pythonDefNamePattern", "pythonDefNameAtStartPattern", "(?m)"},
		{"scriptBindingNamePattern", "scriptBindingNameAtStartPattern", "(?m)"},
	} {
		if got := tc.prefix + exprs[tc.atStart]; got != exprs[tc.original] {
			t.Fatalf("%s under %s = %s, want the original %s", tc.atStart, tc.prefix, got, exprs[tc.original])
		}
	}
	if got := `(?m)\b` + strings.TrimPrefix(exprs["scriptFuncNameAtStartPattern"], "^"); got != exprs["scriptFuncNamePattern"] {
		t.Fatalf("scriptFuncNameAtStartPattern rebuilt = %s, want the original %s", got, exprs["scriptFuncNamePattern"])
	}

	oracle := newStyleOracle(t)
	check := func(label string, source string) {
		t.Helper()
		for _, tc := range []struct {
			language string
			want     []quality.DeclaredNameForTest
		}{
			{"python", oracleNames(source, oracle.pythonDef)},
			{"script", oracleNames(source, oracle.scriptFunc, oracle.scriptBinding)},
		} {
			if got := quality.DeclaredNamesForTest(tc.language, source); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("%s: %s declared names = %v, original regex = %v", label, tc.language, got, tc.want)
			}
		}
	}
	for _, source := range []string{
		"", "def f(", "  def f(x):\n\tdef g ():", "def\nf(", "xdef f(", "#def f(", "def f", "\ndef f(\ndef g(",
		"function f(", "xfunction f(", "_function f(", "$function f(", " function $f (", "function\n\tf(",
		"function function(", "functionf(", "function f", "afunction f() { function g() {} }",
		"const a = 1", "  export const a = 1", "export  let $a=", "\tvar a\n=", "const a", "x const a = 1",
		"export\nconst a = 1", "constant a = 1", "let a = 1; let b = 2\nlet c = 3", "é\nconst a = 1",
		"function f() {}\nconst g = () => 1\nfunction h(",
	} {
		check("edge", source)
	}
	for path, source := range repoSourcesBySuffix(t, ".ts", ".tsx", ".js", ".mjs", ".py", ".go") {
		check(path, source)
	}
}

func TestCountWordOccurrencesMatchesRegex(t *testing.T) {
	check := func(label string, source string, word string) {
		t.Helper()
		want := len(regexp.MustCompile(`\b`+regexp.QuoteMeta(word)+`\b`).FindAllStringIndex(source, -1))
		if got := quality.CountWordOccurrencesForTest(source, word); got != want {
			t.Fatalf("%s: countWordOccurrences(%q) = %d, regex = %d\n%q", label, word, got, want, truncateForMessage(source))
		}
	}
	for _, tc := range []struct{ source, word string }{
		{"a", "a"}, {"a a", "a"}, {"aa a", "a"}, {"a_a", "a"}, {"a.a", "a"}, {"a1 a", "a"},
		{"$a $a", "$a"}, {"x$a", "$a"}, {"$a$", "$a"}, {"a$ a$", "a$"}, {"a$b", "a$"},
		{"$ $$ $", "$"}, {"aaa", "aa"}, {"aa aa", "aa"}, {"é a é", "a"}, {"éa aé", "a"},
		{"f() f()", "f"}, {"", "a"}, {"a", "abc"}, {"日本 日本", "日本"}, {"x\xffa\xff", "a"},
		{"..", "."}, {". .", "."}, {"a.b", "."},
	} {
		check("edge", tc.source, tc.word)
	}
	identifier := regexp.MustCompile(`[A-Za-z_$][\w$]*`)
	for path, source := range repoSourcesBySuffix(t, ".ts", ".tsx", ".js", ".py") {
		for _, word := range uniqueFirst(identifier.FindAllString(source, -1), 25) {
			check(path, source, word)
		}
	}
}

// The ci conventional-assertion gate and the design import-specifier gates
// follow the same superset contract as the quality gates.
func TestCIAndDesignRegexGatesAreSupersets(t *testing.T) {
	type gate struct {
		name   string
		expr   string
		admits func(string) bool
	}
	expr, admits := ci.ConventionalAssertionGateForTest()
	gates := []gate{{"ci.conventionalAssertionPattern", expr, admits}}
	for i, specifier := range design.TypeScriptImportSpecifierGatesForTest() {
		gates = append(gates, gate{fmt.Sprintf("design.typeScriptImportSpecifierPatterns[%d]", i), specifier.Expr, specifier.Admits})
	}
	var lines []string
	for _, source := range repoSourcesBySuffix(t, ".go", ".ts", ".tsx", ".js", ".py") {
		lines = append(lines, strings.Split(source, "\n")...)
	}
	for _, g := range gates {
		t.Run(g.name, func(t *testing.T) {
			re := regexp.MustCompile(g.expr)
			for idx, samples := range gateSampleBranches(t, g.expr) {
				matched := 0
				for _, sample := range samples {
					for _, variant := range foldVariants(sample) {
						if re.MatchString(variant) {
							matched++
							if !g.admits(variant) {
								t.Fatalf("gate rejects %q, which %s matches", variant, g.expr)
							}
						}
					}
				}
				if matched == 0 {
					t.Fatalf("branch %d of %s produced no matching sample", idx, g.expr)
				}
			}
			for _, line := range lines {
				if !g.admits(line) && re.MatchString(line) {
					t.Fatalf("gate rejects line %s matches: %q", g.expr, truncateForMessage(line))
				}
			}
		})
	}
	if admits("assertEqual x") || admits("x := compute(y)") {
		t.Fatal("conventional-assertion gate admits a near miss, so it no longer filters")
	}
	for _, line := range []string{"Assert(x)", "checkThing (y)", "MUST(", "ver" + "ify_all(", "ch" + "e" + "c" + kelvinSign + "(", "mu" + longS + "t("} {
		if regexp.MustCompile(expr).MatchString(line) && !admits(line) {
			t.Fatalf("conventional-assertion gate rejects %q", line)
		}
	}
}

// foldVariants returns sample in the spellings a (?i) pattern treats alike:
// as generated, lowered, uppered, and with each s or k replaced by the
// non-ASCII rune that folds onto it.
func foldVariants(sample string) []string {
	return []string{
		sample,
		strings.ToLower(sample),
		strings.ToUpper(sample),
		strings.ReplaceAll(strings.ToLower(sample), "s", longS),
		strings.ReplaceAll(strings.ToLower(sample), "k", kelvinSign),
	}
}

func uniqueFirst(values []string, limit int) []string {
	seen := map[string]bool{}
	var out []string
	for _, value := range values {
		if seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
		if len(out) == limit {
			break
		}
	}
	return out
}

func truncateForMessage(text string) string {
	if len(text) > 400 {
		return text[:400] + "..."
	}
	return text
}

// repoSourcesBySuffix returns every file under the repository root whose name
// ends in one of suffixes, skipping VCS metadata, nested worktrees and build
// output.
func repoSourcesBySuffix(t testing.TB, suffixes ...string) map[string]string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	root := filepath.Dir(filepath.Dir(wd))
	sources := map[string]string{}
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			// Dot directories hold VCS metadata, worktrees and the module and
			// build caches make points into the tree, none of it ours.
			if path != root && strings.HasPrefix(entry.Name(), ".") {
				return filepath.SkipDir
			}
			switch entry.Name() {
			case "worktrees", "node_modules", "dist":
				return filepath.SkipDir
			}
			return nil
		}
		for _, suffix := range suffixes {
			if strings.HasSuffix(path, suffix) {
				data, readErr := os.ReadFile(path)
				if readErr != nil {
					return readErr
				}
				sources[path] = string(data)
				return nil
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	if len(sources) == 0 {
		t.Fatalf("found no %v files under %s; corpus walk is broken", suffixes, root)
	}
	return sources
}

// gateSampleBranches returns, per top-level alternation branch of expr, the
// concrete strings that branch accepts. It mirrors the generator behind the
// security package's gate test (security_owasp_extra_test.go).
func gateSampleBranches(t *testing.T, expr string) [][]string {
	t.Helper()
	parsed, err := syntax.Parse(expr, syntax.Perl)
	if err != nil {
		t.Fatalf("parse %s: %v", expr, err)
	}
	for parsed.Op == syntax.OpCapture {
		parsed = parsed.Sub[0]
	}
	branches := []*syntax.Regexp{parsed}
	if parsed.Op == syntax.OpAlternate {
		branches = parsed.Sub
	}
	out := make([][]string, 0, len(branches))
	for _, branch := range branches {
		samples, err := expandGateSamples(branch)
		if err != nil {
			t.Fatalf("expand %s: %v", expr, err)
		}
		out = append(out, samples)
	}
	return out
}

const maxGateSamples = 50000

func expandGateSamples(re *syntax.Regexp) ([]string, error) {
	switch re.Op {
	case syntax.OpEmptyMatch, syntax.OpBeginLine, syntax.OpEndLine,
		syntax.OpBeginText, syntax.OpEndText, syntax.OpWordBoundary, syntax.OpNoWordBoundary:
		return []string{""}, nil
	case syntax.OpNoMatch:
		return nil, nil
	case syntax.OpLiteral:
		return []string{string(re.Rune)}, nil
	case syntax.OpCharClass:
		return expandGateCharClass(re)
	case syntax.OpAnyChar, syntax.OpAnyCharNotNL:
		return []string{"x"}, nil
	case syntax.OpCapture:
		return expandGateSamples(re.Sub[0])
	case syntax.OpConcat:
		return expandGateConcat(re)
	case syntax.OpAlternate:
		return expandGateAlternate(re)
	case syntax.OpStar, syntax.OpQuest, syntax.OpPlus, syntax.OpRepeat:
		return expandGateRepetition(re)
	default:
		return nil, fmt.Errorf("unsupported regexp op %v", re.Op)
	}
}

func expandGateCharClass(re *syntax.Regexp) ([]string, error) {
	runes := gateClassSampleRunes(re.Rune)
	if len(runes) == 0 {
		return nil, fmt.Errorf("character class with no runes")
	}
	samples := make([]string, 0, len(runes))
	for _, r := range runes {
		samples = append(samples, string(r))
	}
	return samples, nil
}

func expandGateConcat(re *syntax.Regexp) ([]string, error) {
	out := []string{""}
	for _, sub := range re.Sub {
		parts, err := expandGateSamples(sub)
		if err != nil {
			return nil, err
		}
		if len(parts) == 0 {
			parts = []string{""}
		}
		next := make([]string, 0, len(out)*len(parts))
		for _, prefix := range out {
			for _, part := range parts {
				next = append(next, prefix+part)
			}
		}
		if len(next) > maxGateSamples {
			return nil, fmt.Errorf("expands to more than %d samples", maxGateSamples)
		}
		out = next
	}
	return out, nil
}

func expandGateAlternate(re *syntax.Regexp) ([]string, error) {
	var out []string
	for _, sub := range re.Sub {
		samples, err := expandGateSamples(sub)
		if err != nil {
			return nil, err
		}
		out = append(out, samples...)
	}
	return out, nil
}

func expandGateRepetition(re *syntax.Regexp) ([]string, error) {
	switch re.Op {
	case syntax.OpPlus:
		return expandGateRepeat(re.Sub[0], 1, 2)
	case syntax.OpRepeat:
		high := re.Min + 1
		if re.Max >= 0 && high > re.Max {
			high = re.Max
		}
		return expandGateRepeat(re.Sub[0], re.Min, high)
	default: // OpStar, OpQuest
		return expandGateRepeat(re.Sub[0], 0, 1)
	}
}

func expandGateRepeat(sub *syntax.Regexp, low int, high int) ([]string, error) {
	samples, err := expandGateSamples(sub)
	if err != nil {
		return nil, err
	}
	if len(samples) == 0 {
		return []string{""}, nil
	}
	var out []string
	for count := low; count <= high; count++ {
		switch count {
		case 0:
			out = append(out, "")
		case 1:
			out = append(out, samples...)
		default:
			out = append(out, strings.Repeat(samples[0], count))
		}
	}
	return out, nil
}

// gateClassSampleRunes expands small identifier-shaped classes in full (the
// parser factors alternations such as (?:ms|mb) into m[bs]) and picks one
// representative rune, preferring a word character, from anything else.
func gateClassSampleRunes(ranges []rune) []rune {
	var all []rune
	for i := 0; i+1 < len(ranges); i += 2 {
		for r := ranges[i]; r <= ranges[i+1]; r++ {
			all = append(all, r)
			if len(all) > 8 {
				return gateRepresentativeRunes(ranges)
			}
		}
	}
	for _, r := range all {
		if !isGateSampleIdentifierRune(r) {
			return gateRepresentativeRunes(ranges)
		}
	}
	return all
}

// isGateSampleIdentifierRune accepts identifier bytes plus the two runes (?i)
// folds onto s and k, which the parser puts in a letter's class.
func isGateSampleIdentifierRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' || r == 0x17f || r == 0x212a
}

func gateRepresentativeRunes(ranges []rune) []rune {
	for _, preferred := range []rune{'a', 'A', '0', ' '} {
		for i := 0; i+1 < len(ranges); i += 2 {
			if preferred >= ranges[i] && preferred <= ranges[i+1] {
				return []rune{preferred}
			}
		}
	}
	for i := 0; i+1 < len(ranges); i += 2 {
		lo, hi := ranges[i], ranges[i+1]
		if r := max(lo, '!'); hi >= '!' && lo <= '~' && r <= hi {
			return []rune{r}
		}
	}
	if len(ranges) >= 2 {
		return []rune{ranges[0]}
	}
	return nil
}
