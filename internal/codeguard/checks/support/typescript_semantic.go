package support

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os/exec"
	"strings"

	"github.com/devr-tools/codeguard/internal/codeguard/core"
	"github.com/devr-tools/codeguard/internal/codeguard/scantiming"
)

//go:embed typescript_semantic_runner_core.js
var typeScriptSemanticRunnerCore string

//go:embed typescript_semantic_runner_dead_code_reports.js
var typeScriptSemanticRunnerDeadCodeReports string

//go:embed typescript_semantic_runner_security.js
var typeScriptSemanticRunnerSecurity string

//go:embed typescript_semantic_runner_taint.js
var typeScriptSemanticRunnerTaint string

//go:embed typescript_semantic_runner_inputs.js
var typeScriptSemanticRunnerInputs string

//go:embed typescript_semantic_runner_bootstrap.js
var typeScriptSemanticRunnerBootstrap string

var typeScriptSemanticRunner = strings.Join([]string{
	typeScriptSemanticRunnerCore,
	typeScriptSemanticRunnerDeadCodeReports,
	typeScriptSemanticRunnerSecurity,
	typeScriptSemanticRunnerTaint,
	typeScriptSemanticRunnerInputs,
	typeScriptSemanticRunnerBootstrap,
}, "\n")

var typeScriptSemanticRunnerDigest = func() string {
	sum := sha256.Sum256([]byte(typeScriptSemanticRunner))
	return hex.EncodeToString(sum[:])
}()

// AnalyzeTypeScriptTarget runs the semantic analyzer outside a scan, with no
// memo and no persistent cache: every call spawns the runner.
func AnalyzeTypeScriptTarget(ctx context.Context, target core.TargetConfig, cfg core.Config) (TypeScriptSemanticResults, bool, error) {
	return analyzeTypeScriptTarget(ctx, nil, target, cfg, nil)
}

func analyzeTypeScriptTarget(ctx context.Context, session *TypeScriptSemanticSession, target core.TargetConfig, cfg core.Config, sourceFiles []string) (TypeScriptSemanticResults, bool, error) {
	libPath := discoverTypeScriptLibPath(target.Path)
	if libPath == "" {
		return TypeScriptSemanticResults{}, false, nil
	}
	if session == nil {
		session = NewTypeScriptSemanticSession(nil)
	}
	results, err := session.resolve(ctx, newTypeScriptSemanticInput(target, cfg, libPath, sourceFiles))
	return results, true, err
}

// typeScriptSemanticCacheKey identifies one runner invocation: the runner
// script itself plus every input field. File contents are deliberately not
// part of it; a cached entry also records the content of every file the
// runner read, and is reused only while all of them are unchanged.
func typeScriptSemanticCacheKey(input typeScriptSemanticInput) (string, error) {
	data, err := json.Marshal(input)
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	_, _ = hash.Write([]byte(typeScriptSemanticRunnerDigest))
	_, _ = hash.Write([]byte{0})
	_, _ = hash.Write(data)
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func runTypeScriptSemanticRunner(ctx context.Context, input typeScriptSemanticInput) (typeScriptSemanticRunnerOutput, error) {
	payload, err := json.Marshal(input)
	if err != nil {
		return typeScriptSemanticRunnerOutput{}, err
	}
	defer scantiming.Start(ctx, scantiming.KindExternal, "node typescript-semantic")()
	cmd := exec.CommandContext(ctx, "node", "-e", typeScriptSemanticRunner) //nolint:gosec // fixed node binary running an embedded constant script; input passed via stdin
	cmd.Stdin = strings.NewReader(string(payload))
	output, err := cmd.CombinedOutput()
	if err != nil {
		message := strings.TrimSpace(string(output))
		if message == "" {
			message = err.Error()
		}
		return typeScriptSemanticRunnerOutput{}, errors.New(message)
	}
	var results typeScriptSemanticRunnerOutput
	if err := json.Unmarshal(output, &results); err != nil {
		return typeScriptSemanticRunnerOutput{}, err
	}
	return results, nil
}
