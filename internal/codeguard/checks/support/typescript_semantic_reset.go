package support

// ResetTypeScriptSemanticCacheForTest drops the process-global memo of
// TypeScript semantic runner results, so the next scan of a target runs the
// node pass again, as a fresh `codeguard scan` process would. In-process
// benchmarks call it before every iteration; without it every iteration after
// the first silently skips the node pass. Production code must not call it.
func ResetTypeScriptSemanticCacheForTest() {
	typeScriptSemanticCacheMu.Lock()
	defer typeScriptSemanticCacheMu.Unlock()
	typeScriptSemanticCache = make(map[string]TypeScriptSemanticResults)
}
