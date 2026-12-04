package quality

import (
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/devr-tools/codeguard/internal/codeguard/checks/support"
	"github.com/devr-tools/codeguard/internal/codeguard/core"
)

// unresolvedMutationCounts is the number of retained unresolved mutation
// symbols per language. The quality.structural-unresolved-symbols diagnostics
// report only these counts, so the per-file evidence passes cache a file's
// counts rather than its evidence items.
type unresolvedMutationCounts map[string]int

// encodeUnresolvedMutationCounts encodes one file's evidence as its
// per-language counts ("language\tcount\n" lines in language order), the
// cached value of the per-file unresolved-evidence passes. Evidence without a
// language is never reported, so it is not counted.
func encodeUnresolvedMutationCounts(items []unresolvedMutationEvidence) []byte {
	counts := unresolvedMutationCounts{}
	for _, item := range items {
		if item.Language != "" {
			counts[item.Language]++
		}
	}
	if len(counts) == 0 {
		return nil
	}
	languages := counts.languages()
	var b strings.Builder
	for _, language := range languages {
		b.WriteString(language)
		b.WriteByte('\t')
		b.WriteString(strconv.Itoa(counts[language]))
		b.WriteByte('\n')
	}
	return []byte(b.String())
}

// addEncoded folds one encoded per-file value into counts. A malformed line
// (which only a hand-edited cache can produce) is ignored.
func (counts unresolvedMutationCounts) addEncoded(value []byte) {
	for _, line := range strings.Split(string(value), "\n") {
		language, raw, ok := strings.Cut(line, "\t")
		if !ok || language == "" {
			continue
		}
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			counts[language] += n
		}
	}
}

func (counts unresolvedMutationCounts) addScan(results []support.CachedFileResult) {
	for _, result := range results {
		counts.addEncoded(result.Value)
	}
}

func (counts unresolvedMutationCounts) merge(other unresolvedMutationCounts) {
	for language, n := range other {
		counts[language] += n
	}
}

func (counts unresolvedMutationCounts) languages() []string {
	languages := make([]string, 0, len(counts))
	for language := range counts {
		languages = append(languages, language)
	}
	sort.Strings(languages)
	return languages
}

// lazyGoPackageIndex builds a target's Go package index on first use. The
// index is only read by evaluators, which a warm run skips for every cached
// file, so building it eagerly parsed the whole target for nothing. A nil
// *lazyGoPackageIndex (local precision disabled) yields a nil index.
type lazyGoPackageIndex struct {
	once  sync.Once
	build func() *goPackageIndex
	index *goPackageIndex
}

func newLazyGoPackageIndex(env support.Context, target core.TargetConfig) *lazyGoPackageIndex {
	return &lazyGoPackageIndex{build: func() *goPackageIndex { return buildGoPackageIndex(env, target) }}
}

func (lazy *lazyGoPackageIndex) get() *goPackageIndex {
	if lazy == nil {
		return nil
	}
	lazy.once.Do(func() { lazy.index = lazy.build() })
	return lazy.index
}
