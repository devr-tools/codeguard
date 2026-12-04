// Package scantiming records opt-in wall-clock timings for one scan: per
// section, per file-scan pass (with cache hit/miss counts), per whole-target
// pass, per target walk, and per external subprocess.
//
// It is a stdlib-only leaf package so the runner, the check sections and
// leaf helpers such as execlimit can all record into it without importing
// each other (or core). A scan that did not ask for timings carries a nil
// *Recorder, and every method is a no-op on nil, so call sites stay
// unconditional and cost one nil check when timings are off.
package scantiming

import (
	"context"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// Kind groups timing entries in the summary.
type Kind string

const (
	// KindPhase is a runner-level phase: setup, sections, post-processing.
	KindPhase Kind = "phase"
	// KindSection is one check section, start to finish.
	KindSection Kind = "section"
	// KindFilePass is a per-file scan pass, keyed by its cache section id.
	KindFilePass Kind = "file_pass"
	// KindTargetPass is a whole-target visit pass, keyed by the check
	// function that started it.
	KindTargetPass Kind = "target_pass"
	// KindWalk is a target file listing (the walk runs once per target).
	KindWalk Kind = "walk"
	// KindExternal is a subprocess: the TypeScript node runner, govulncheck,
	// go/cargo toolchain builds, clang tools, config command checks.
	KindExternal Kind = "external"
)

// Entry is one aggregated timing row. Total sums every call, so entries that
// ran concurrently (sections, parallel passes) add up to more than the scan's
// wall time.
type Entry struct {
	Kind  Kind
	Name  string
	Calls int
	Total time.Duration
	Max   time.Duration
	// CacheHits and CacheMisses count files of a KindFilePass entry served
	// from the scan cache versus evaluated. With the cache disabled every
	// evaluated file counts as a miss.
	CacheHits   int64
	CacheMisses int64
}

type entryKey struct {
	kind Kind
	name string
}

// Recorder aggregates timings for one scan. It is safe for concurrent use.
type Recorder struct {
	started time.Time
	mu      sync.Mutex
	entries map[entryKey]*Entry
}

// New returns a Recorder whose wall clock starts now.
func New() *Recorder {
	return &Recorder{started: time.Now(), entries: map[entryKey]*Entry{}}
}

func noop() {}

// Start begins timing one call of (kind, name) and returns the function that
// ends it. On a nil Recorder it returns a shared no-op.
func (r *Recorder) Start(kind Kind, name string) func() {
	if r == nil {
		return noop
	}
	began := time.Now()
	return func() { r.Add(kind, name, time.Since(began)) }
}

// Add records one call of (kind, name) that took d.
func (r *Recorder) Add(kind Kind, name string, d time.Duration) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.entryLocked(kind, name)
	entry.Calls++
	entry.Total += d
	if d > entry.Max {
		entry.Max = d
	}
}

func (r *Recorder) entryLocked(kind Kind, name string) *Entry {
	key := entryKey{kind: kind, name: name}
	entry, ok := r.entries[key]
	if !ok {
		entry = &Entry{Kind: kind, Name: name}
		r.entries[key] = entry
	}
	return entry
}

// Wall returns the time elapsed since New.
func (r *Recorder) Wall() time.Duration {
	if r == nil {
		return 0
	}
	return time.Since(r.started)
}

// Snapshot returns every entry, sorted by total time (longest first), then
// by kind and name so ties render deterministically.
func (r *Recorder) Snapshot() []Entry {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	out := make([]Entry, 0, len(r.entries))
	for _, entry := range r.entries {
		out = append(out, *entry)
	}
	r.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Total != out[j].Total {
			return out[i].Total > out[j].Total
		}
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// FilePass times one per-file scan pass and counts its cache hits and misses.
// Count is called once per file, possibly from several workers.
type FilePass struct {
	recorder *Recorder
	name     string
	began    time.Time
	hits     atomic.Int64
	misses   atomic.Int64
}

// StartFilePass begins a per-file pass keyed by its cache section id. On a
// nil Recorder it returns nil, whose methods are no-ops.
func (r *Recorder) StartFilePass(name string) *FilePass {
	if r == nil {
		return nil
	}
	return &FilePass{recorder: r, name: name, began: time.Now()}
}

// Count records one file: evaluated is true when the evaluator ran (a cache
// miss, or no cache), false when the result was replayed from the cache.
func (pass *FilePass) Count(evaluated bool) {
	if pass == nil {
		return
	}
	if evaluated {
		pass.misses.Add(1)
		return
	}
	pass.hits.Add(1)
}

// Done ends the pass and folds it into the recorder.
func (pass *FilePass) Done() {
	if pass == nil {
		return
	}
	d := time.Since(pass.began)
	r := pass.recorder
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.entryLocked(KindFilePass, pass.name)
	entry.Calls++
	entry.Total += d
	if d > entry.Max {
		entry.Max = d
	}
	entry.CacheHits += pass.hits.Load()
	entry.CacheMisses += pass.misses.Load()
}

type contextKey struct{}

// WithRecorder returns ctx carrying r. A nil r returns ctx unchanged.
func WithRecorder(ctx context.Context, r *Recorder) context.Context {
	if r == nil {
		return ctx
	}
	return context.WithValue(ctx, contextKey{}, r)
}

// FromContext returns the Recorder ctx carries, or nil.
func FromContext(ctx context.Context) *Recorder {
	if ctx == nil {
		return nil
	}
	r, _ := ctx.Value(contextKey{}).(*Recorder)
	return r
}

// Start is FromContext(ctx).Start(kind, name), for code that only has a
// context.
func Start(ctx context.Context, kind Kind, name string) func() {
	return FromContext(ctx).Start(kind, name)
}
