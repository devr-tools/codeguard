package quality

import (
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
)

// scriptFSProbe answers the filesystem questions the hallucinated-import check
// asks (does this module candidate exist, is this node_modules package
// installed) for one pass over one target, without one stat syscall per
// candidate per import.
//
// A candidate inside the target that the corpus listing holds exists as a
// regular file (the walk lists only regular files and symlinks to them), so
// it is answered from memory. Anything else (a file the walk excludes or
// .gitignore hides, a path outside the target, node_modules) is still asked of
// the filesystem, exactly as before, and the answer is remembered for the rest
// of the pass, since many files ask about the same paths. The probe lives for
// one pass only, so it never serves a previous scan's answers.
type scriptFSProbe struct {
	listed map[string]struct{}
	stats  sync.Map // absolute path -> scriptStat
	dirs   sync.Map // absolute path -> scriptDirListing
}

type scriptStat struct {
	exists bool
	isDir  bool
}

type scriptDirListing struct {
	names []string
	ok    bool
}

func newScriptFSProbe(listing []string) *scriptFSProbe {
	listed := make(map[string]struct{}, len(listing))
	for _, rel := range listing {
		listed[filepath.ToSlash(rel)] = struct{}{}
	}
	return &scriptFSProbe{listed: listed}
}

// stat is os.Stat reduced to existence and kind, memoized for the pass. A nil
// probe stats directly.
func (probe *scriptFSProbe) stat(name string) scriptStat {
	if probe != nil {
		if cached, ok := probe.stats.Load(name); ok {
			return cached.(scriptStat)
		}
	}
	var result scriptStat
	if info, err := os.Stat(name); err == nil { //nolint:gosec // stat-only existence check; name is joined under the scan root
		result = scriptStat{exists: true, isDir: info.IsDir()}
	}
	if probe != nil {
		probe.stats.Store(name, result)
	}
	return result
}

// readDirNames is os.ReadDir reduced to entry names, memoized for the pass.
func (probe *scriptFSProbe) readDirNames(dir string) ([]string, bool) {
	if probe != nil {
		if cached, ok := probe.dirs.Load(dir); ok {
			listing := cached.(scriptDirListing)
			return listing.names, listing.ok
		}
	}
	var listing scriptDirListing
	if entries, err := os.ReadDir(dir); err == nil { //nolint:gosec // path is constructed under scan target
		listing.ok = true
		listing.names = make([]string, len(entries))
		for i, entry := range entries {
			listing.names[i] = entry.Name()
		}
	}
	if probe != nil {
		probe.dirs.Store(dir, listing)
	}
	return listing.names, listing.ok
}

// scriptModuleCandidateSuffixes are the suffixes tried, in order, after each
// module base path: the literal path, a source extension, or a directory
// index file.
var scriptModuleCandidateSuffixes = []string{
	"", ".ts", ".tsx", ".js", ".jsx", ".mts", ".cts", ".mjs", ".cjs",
	"/index.ts", "/index.tsx", "/index.js", "/index.jsx",
}

// resolveRelative reports whether specifier, resolved from target-relative
// dir under root, names an existing non-directory module file.
func (probe *scriptFSProbe) resolveRelative(root string, dir string, specifier string) bool {
	// TypeScript's NodeNext/Bundler resolution accepts runtime .js specifiers
	// for TypeScript source (for example, ./config.js resolving to config.ts).
	// Try the extensionless source path as well as the literal path.
	if probe != nil && probe.listedModule(dir, specifier) {
		return true
	}
	base := filepath.Join(root, dir, filepath.FromSlash(specifier))
	for _, base := range scriptModuleBases(base) {
		for _, suffix := range scriptModuleCandidateSuffixes {
			candidate := base + filepath.FromSlash(suffix)
			if strings.HasPrefix(suffix, "/") {
				candidate = filepath.Join(base, suffix[1:])
			}
			if stat := probe.stat(candidate); stat.exists && !stat.isDir {
				return true
			}
		}
	}
	return false
}

// listedModule reports whether any module candidate lies inside the target
// and is in the corpus listing. It is only a fast path: false means "ask the
// filesystem", never "missing".
func (probe *scriptFSProbe) listedModule(dir string, specifier string) bool {
	rel := path.Join(filepath.ToSlash(dir), filepath.ToSlash(specifier))
	// The root itself ("." + ".ts" names a sibling of the root, not a file in
	// it) and paths that climb out of the target are never listed.
	if rel == "." || rel == ".." || strings.HasPrefix(rel, "../") || strings.HasPrefix(rel, "/") {
		return false
	}
	for _, base := range scriptModuleBases(rel) {
		for _, suffix := range scriptModuleCandidateSuffixes {
			if _, ok := probe.listed[base+suffix]; ok {
				return true
			}
		}
	}
	return false
}

// scriptModuleBases is base plus, for a runtime .js/.mjs/.cjs specifier, the
// extensionless path TypeScript source resolution also tries.
func scriptModuleBases(base string) []string {
	if ext := filepath.Ext(base); ext == ".js" || ext == ".mjs" || ext == ".cjs" {
		return []string{base, strings.TrimSuffix(base, ext)}
	}
	return []string{base}
}
