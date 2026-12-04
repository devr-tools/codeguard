package support

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// TypeScriptSemanticStore persists semantic-runner results across scans. The
// runner's scan cache implements it; checks reach it only through a
// TypeScriptSemanticSession, never by importing the runner.
type TypeScriptSemanticStore interface {
	LoadTypeScriptSemantic(key string) (TypeScriptSemanticCacheEntry, bool)
	StoreTypeScriptSemantic(key string, entry TypeScriptSemanticCacheEntry)
}

// TypeScriptSemanticCacheEntry is one target's persisted runner result. It is
// reusable only when InputKey matches the current invocation and every
// recorded dependency still matches the file system.
type TypeScriptSemanticCacheEntry struct {
	InputKey     string                         `json:"input_key"`
	Dependencies []TypeScriptSemanticDependency `json:"dependencies"`
	Results      TypeScriptSemanticResults      `json:"results"`
}

// TypeScriptSemanticDependency is one file-system observation the runner made:
// a file's content (Kind "file", Hash is the SHA-256 of its bytes), a file
// existence probe ("file-present", "file-absent"), a failed directory probe
// ("dir-absent"), or a subdirectory listing ("dirs", Hash digests the sorted
// names). Module resolution depends on the probes as much as on the reads: a
// newly installed package or a new sibling file changes what an import means.
type TypeScriptSemanticDependency struct {
	Path string `json:"path"`
	Kind string `json:"kind"`
	Hash string `json:"hash,omitempty"`
}

const (
	typeScriptDependencyFile        = "file"
	typeScriptDependencyFilePresent = "file-present"
	typeScriptDependencyFileAbsent  = "file-absent"
	typeScriptDependencyDirAbsent   = "dir-absent"
	typeScriptDependencyDirs        = "dirs"
)

// typeScriptSemanticRunnerOutput is the runner's stdout: the results plus the
// input manifest that makes them cacheable.
type typeScriptSemanticRunnerOutput struct {
	TypeScriptSemanticResults
	Cacheable    bool                           `json:"cacheable"`
	Dependencies []TypeScriptSemanticDependency `json:"dependencies"`
}

// typeScriptSemanticStoreKey names a target's slot in the store. One slot per
// target keeps the store bounded: a new result replaces the previous one.
func typeScriptSemanticStoreKey(input typeScriptSemanticInput) string {
	sum := sha256.Sum256([]byte(input.TargetPath + "\x00" + input.TargetLanguage))
	return hex.EncodeToString(sum[:])
}

// typeScriptSemanticDependenciesCurrent reports whether every recorded
// observation still holds. Any doubt (an unreadable file, an unknown kind)
// counts as a change, so a stale result is never served.
func typeScriptSemanticDependenciesCurrent(dependencies []TypeScriptSemanticDependency) bool {
	if len(dependencies) == 0 {
		return false
	}
	for _, dependency := range dependencies {
		if !typeScriptSemanticDependencyCurrent(dependency) {
			return false
		}
	}
	return true
}

func typeScriptSemanticDependencyCurrent(dependency TypeScriptSemanticDependency) bool {
	path := filepath.FromSlash(dependency.Path)
	if !filepath.IsAbs(path) {
		return false
	}
	info, statErr := os.Stat(path) //nolint:gosec // stat of a path the semantic runner itself observed
	switch dependency.Kind {
	case typeScriptDependencyFile:
		return statErr == nil && info.Mode().IsRegular() && dependency.Hash != "" && hashRegularFile(path) == dependency.Hash
	case typeScriptDependencyFilePresent:
		return statErr == nil && info.Mode().IsRegular()
	case typeScriptDependencyFileAbsent:
		return statErr != nil || !info.Mode().IsRegular()
	case typeScriptDependencyDirAbsent:
		return statErr != nil || !info.IsDir()
	case typeScriptDependencyDirs:
		return statErr == nil && info.IsDir() && hashSubdirectoryNames(path) == dependency.Hash
	default:
		return false
	}
}

// hashRegularFile digests a file's bytes. Callers stat first so a FIFO or
// device never reaches the read; an error yields "", which never matches.
func hashRegularFile(path string) string {
	data, err := os.ReadFile(path) //nolint:gosec // re-reading a file the semantic runner itself read, to prove it is unchanged
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// hashSubdirectoryNames mirrors TypeScript's sys.getDirectories: the names of
// entries that are directories, following symlinks, sorted.
func hashSubdirectoryNames(path string) string {
	entries, err := os.ReadDir(path)
	if err != nil {
		return ""
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		isDir := entry.IsDir()
		if entry.Type()&os.ModeSymlink != 0 {
			info, err := os.Stat(filepath.Join(path, entry.Name())) //nolint:gosec // following a symlink inside a directory the runner listed
			isDir = err == nil && info.IsDir()
		}
		if isDir {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	sum := sha256.Sum256([]byte(strings.Join(names, "\n")))
	return hex.EncodeToString(sum[:])
}
