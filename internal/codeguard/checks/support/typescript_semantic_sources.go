package support

import (
	"context"

	"github.com/devr-tools/codeguard/internal/codeguard/core"
)

// AnalyzeTypeScriptTargetForContext uses the runner's already-filtered corpus
// as the TypeScript program roots. Calling TypeScript's recursive discovery
// directly would bypass Codeguard's target exclusions. Results are shared
// through env.TypeScriptSemantic (per scan, optionally backed by the scan
// cache); a context without a session analyzes the target on every call.
func AnalyzeTypeScriptTargetForContext(ctx context.Context, env Context, target core.TargetConfig) (TypeScriptSemanticResults, bool, error) {
	return analyzeTypeScriptTarget(ctx, env.TypeScriptSemantic, target, env.Config, TypeScriptTargetSourceFiles(env, target))
}

// TypeScriptTargetSourceFiles filters the shared corpus list for semantic
// analysis. A nil result retains the direct-call fallback for unit consumers
// that do not construct a runner Context.
func TypeScriptTargetSourceFiles(env Context, target core.TargetConfig) []string {
	if env.ListTargetFiles == nil {
		return nil
	}
	files, err := env.ListTargetFiles(target)
	if err != nil {
		return nil
	}
	sourceFiles := make([]string, 0, len(files))
	for _, file := range files {
		if IsTypeScriptLikeFile(file) {
			sourceFiles = append(sourceFiles, file)
		}
	}
	return sourceFiles
}
