package support

import (
	checkSupport "github.com/devr-tools/codeguard/internal/codeguard/checks/support"
)

// TypeScriptSemanticStoreFor returns the scan cache as the TypeScript
// semantic store, or nil when caching is disabled (cache.enabled=false, or a
// patch scan, which never loads the cache). Returning a nil interface rather
// than a typed nil keeps the session's "no store" check honest.
func TypeScriptSemanticStoreFor(sc Context) checkSupport.TypeScriptSemanticStore {
	if sc.Cache == nil {
		return nil
	}
	return sc.Cache
}

// LoadTypeScriptSemantic returns the target slot's last stored result. The
// caller validates it; the cache only stores and returns it.
func (cache *ScanCache) LoadTypeScriptSemantic(key string) (checkSupport.TypeScriptSemanticCacheEntry, bool) {
	if cache == nil {
		return checkSupport.TypeScriptSemanticCacheEntry{}, false
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	cache.typeScriptSemantic.touch(key)
	entry, ok := cache.typeScriptSemantic.entries[key]
	return entry, ok
}

// StoreTypeScriptSemantic replaces the target slot's result.
func (cache *ScanCache) StoreTypeScriptSemantic(key string, entry checkSupport.TypeScriptSemanticCacheEntry) {
	if cache == nil || key == "" {
		return
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.typeScriptSemantic.entries == nil {
		cache.typeScriptSemantic.entries = map[string]checkSupport.TypeScriptSemanticCacheEntry{}
	}
	cache.typeScriptSemantic.touch(key)
	cache.typeScriptSemantic.entries[key] = entry
	cache.dirty = true
}

func (slots *typeScriptSemanticSlots) touch(key string) {
	if slots.touched == nil {
		slots.touched = map[string]bool{}
	}
	slots.touched[key] = true
}

// pruneUntouched drops slots this scan never consulted. A scan that ran no
// TypeScript analysis at all keeps every slot, so disabling the TypeScript
// sections for one run does not discard the cached results. Only a save that
// already has other changes to write persists the pruning.
func (slots *typeScriptSemanticSlots) pruneUntouched() {
	if len(slots.touched) == 0 {
		return
	}
	for key := range slots.entries {
		if !slots.touched[key] {
			delete(slots.entries, key)
		}
	}
}
