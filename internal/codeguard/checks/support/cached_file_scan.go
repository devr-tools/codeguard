package support

import (
	"strconv"
	"strings"

	"github.com/devr-tools/codeguard/internal/codeguard/core"
)

// CachedFileScan is a per-file pass whose result is served from the per-file
// findings cache on a warm run. Use it for a whole-target pass that is a fold
// over independent per-file results (evidence counts, import specifiers, the
// per-file part of a target-wide check), so a warm run skips the per-file work
// (and any parse it needs) for every unchanged file.
//
// Unlike ScanTargetFiles it neither skips binary-looking files nor stamps the
// findings with their target: it is a drop-in replacement for a
// VisitTargetFilesOrdered or read-and-evaluate loop, whose results it must
// reproduce exactly.
type CachedFileScan struct {
	// SectionID is the cache section id; it must be one of the CacheSection*
	// constants, used by this pass only (see cache_sections.go).
	SectionID string
	// Include selects the files, in corpus listing order.
	Include func(rel string) bool
	// Deps declares every input beyond the file's own content that Evaluate
	// reads; see FileScanDependencies.
	Deps FileScanDependencies
	// QuietReadErrors skips an unreadable file without recording a
	// scan.file-read diagnostic, for passes that historically read through
	// ReadTargetFile and dropped the error.
	QuietReadErrors bool
	// Evaluate computes one file's result. It may run concurrently and must be
	// pure: on a cache hit it is not called at all.
	Evaluate func(rel string, data []byte) CachedFileResult
}

// CachedFileResult is one file's cached result: findings, plus an opaque value
// the pass encodes and decodes itself (kept small, since it is persisted).
type CachedFileResult struct {
	// Rel is the target-relative path; the scan sets it.
	Rel      string
	Findings []core.Finding
	Value    []byte
}

// LineText is a piece of source text and the line it starts on, such as an
// import specifier: a common CachedFileResult.Value payload.
type LineText struct {
	Line int
	Text string
}

// EncodeLineTexts encodes items as "<line> <length>:<text>" records. The text
// is copied byte for byte, so it may hold any byte (a newline, invalid UTF-8)
// and still decode to the identical string, which a JSON round trip does not
// guarantee. No items encode as nil.
func EncodeLineTexts(items []LineText) []byte {
	var out []byte
	for _, item := range items {
		out = strconv.AppendInt(out, int64(item.Line), 10)
		out = append(out, ' ')
		out = strconv.AppendInt(out, int64(len(item.Text)), 10)
		out = append(out, ':')
		out = append(out, item.Text...)
	}
	return out
}

// DecodeLineTexts reverses EncodeLineTexts. An empty value decodes to no
// items; a malformed one (only a hand-edited cache holds one) reports false,
// and the caller recomputes.
func DecodeLineTexts(value []byte) ([]LineText, bool) {
	var items []LineText
	for rest := string(value); rest != ""; {
		lineText, after, ok := strings.Cut(rest, " ")
		if !ok {
			return nil, false
		}
		lengthText, after, ok := strings.Cut(after, ":")
		if !ok {
			return nil, false
		}
		line, lineErr := strconv.Atoi(lineText)
		length, lengthErr := strconv.Atoi(lengthText)
		if lineErr != nil || lengthErr != nil || length < 0 || length > len(after) {
			return nil, false
		}
		items = append(items, LineText{Line: line, Text: after[:length]})
		rest = after[length:]
	}
	return items, true
}

// ScanCachedFiles runs scan over the target's included files and returns one
// result per readable file, in listing order. Contexts without the runner hook
// (unit-test contexts, which have no findings cache) evaluate every file.
func ScanCachedFiles(env Context, target core.TargetConfig, scan CachedFileScan) []CachedFileResult {
	if env.ScanCachedFiles != nil {
		return env.ScanCachedFiles(target, scan)
	}
	var results []CachedFileResult
	VisitTargetFilesOrdered(env, target, scan.Include, func(rel string, data []byte) func() {
		result := scan.Evaluate(rel, data)
		result.Rel = rel
		return func() { results = append(results, result) }
	})
	return results
}
