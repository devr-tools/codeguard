package support

import (
	"context"
	"sync"
)

// TypeScriptSemanticSession deduplicates semantic-runner work within one scan.
// The design, quality, and security sections all ask for the same target's
// results; the first request runs (or loads) them and the rest share that
// flight. A finished flight is kept for the rest of the session, so the
// session must not outlive one scan: a long-lived process (the MCP server)
// gets a new session per scan and never serves results computed before a
// file was edited. Results that persist across scans come only from store,
// and only after their recorded inputs are proven unchanged.
type TypeScriptSemanticSession struct {
	store   TypeScriptSemanticStore
	mu      sync.Mutex
	flights map[string]*typeScriptSemanticFlight
}

type typeScriptSemanticFlight struct {
	done    chan struct{}
	results TypeScriptSemanticResults
	err     error
}

// NewTypeScriptSemanticSession returns a per-scan session. store may be nil,
// in which case every target is analyzed by the runner once per session.
func NewTypeScriptSemanticSession(store TypeScriptSemanticStore) *TypeScriptSemanticSession {
	return &TypeScriptSemanticSession{store: store, flights: map[string]*typeScriptSemanticFlight{}}
}

func (s *TypeScriptSemanticSession) resolve(ctx context.Context, input typeScriptSemanticInput) (TypeScriptSemanticResults, error) {
	inputKey, err := typeScriptSemanticCacheKey(input)
	if err != nil {
		return TypeScriptSemanticResults{}, err
	}
	flight, leader := s.flightFor(inputKey)
	if !leader {
		select {
		case <-flight.done:
			return flight.results, flight.err
		case <-ctx.Done():
			return TypeScriptSemanticResults{}, ctx.Err()
		}
	}
	flight.results, flight.err = s.compute(ctx, input, inputKey)
	s.finishFlight(inputKey, flight)
	return flight.results, flight.err
}

func (s *TypeScriptSemanticSession) compute(ctx context.Context, input typeScriptSemanticInput, inputKey string) (TypeScriptSemanticResults, error) {
	storeKey := typeScriptSemanticStoreKey(input)
	if s.store != nil {
		if entry, ok := s.store.LoadTypeScriptSemantic(storeKey); ok && entry.InputKey == inputKey && typeScriptSemanticDependenciesCurrent(entry.Dependencies) {
			return entry.Results, nil
		}
	}
	output, err := runTypeScriptSemanticRunner(ctx, input)
	if err != nil {
		return TypeScriptSemanticResults{}, err
	}
	if s.store != nil && output.Cacheable && len(output.Dependencies) > 0 {
		s.store.StoreTypeScriptSemantic(storeKey, TypeScriptSemanticCacheEntry{
			InputKey:     inputKey,
			Dependencies: output.Dependencies,
			Results:      output.TypeScriptSemanticResults,
		})
	}
	return output.TypeScriptSemanticResults, nil
}

func (s *TypeScriptSemanticSession) flightFor(inputKey string) (*typeScriptSemanticFlight, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if flight, ok := s.flights[inputKey]; ok {
		return flight, false
	}
	flight := &typeScriptSemanticFlight{done: make(chan struct{})}
	s.flights[inputKey] = flight
	return flight, true
}

// finishFlight publishes a flight's outcome. A failed flight is forgotten so a
// later request retries instead of replaying a transient error (for example a
// cancelled context) for the rest of the scan.
func (s *TypeScriptSemanticSession) finishFlight(inputKey string, flight *typeScriptSemanticFlight) {
	s.mu.Lock()
	if flight.err != nil {
		delete(s.flights, inputKey)
	}
	close(flight.done)
	s.mu.Unlock()
}
