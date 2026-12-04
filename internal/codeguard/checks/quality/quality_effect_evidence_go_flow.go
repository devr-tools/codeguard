package quality

import (
	"strconv"
)

// goFlowState is the path-sensitive binding state of a walk: which local
// symbols have escaped, which struct fields are bound to known symbols, and
// (through table) each symbol's current binding. Branches snapshot it, walk
// independently, and merge the results conservatively.
type goFlowState struct {
	table     *goSymbolTable
	escapedAt map[int]int
	fields    map[string]*goSymbol
}

// snapshot captures the current flow state. Only the table's mutable symbols
// are recorded: package globals are never rebound, so restoring them would
// be a no-op.
func (flow *goFlowState) snapshot() goBranchState {
	return goBranchState{
		escapes: cloneGoEscapeState(flow.escapedAt),
		fields:  cloneGoFieldBindings(flow.fields),
		symbols: snapshotGoSymbolBindings(flow.table.mutable),
	}
}

// restore rewinds the flow state to state, copying its maps so state can be
// restored again.
func (flow *goFlowState) restore(state goBranchState) {
	flow.escapedAt = cloneGoEscapeState(state.escapes)
	flow.fields = cloneGoFieldBindings(state.fields)
	flow.restoreBindings(state)
}

// adopt rewinds the flow state to state and takes ownership of its maps. The
// caller must not use state again.
func (flow *goFlowState) adopt(state goBranchState) {
	flow.escapedAt = state.escapes
	flow.fields = state.fields
	flow.restoreBindings(state)
}

func (flow *goFlowState) restoreBindings(state goBranchState) {
	for position, binding := range state.symbols {
		restoreGoSymbolBinding(flow.table.mutable[position], binding)
	}
}

func (flow *goFlowState) merge(before goBranchState, states ...goBranchState) goBranchState {
	if len(states) == 0 {
		return before
	}
	merged := goBranchState{
		escapes: cloneGoEscapeState(states[0].escapes),
		fields:  cloneGoFieldBindings(states[0].fields),
		symbols: append([]goSymbolBindingState(nil), before.symbols...),
	}
	for _, state := range states[1:] {
		merged.escapes = intersectGoEscapeStates(merged.escapes, state.escapes)
		merged.fields = flow.table.intersectFieldBindings(merged.fields, state.fields)
	}
	for position := range before.symbols {
		if position >= len(states[0].symbols) {
			continue
		}
		candidate := states[0].symbols[position]
		equivalent := true
		for _, state := range states[1:] {
			if position >= len(state.symbols) || !goSymbolBindingStatesEqual(candidate, state.symbols[position]) {
				equivalent = false
				break
			}
		}
		if equivalent {
			merged.symbols[position] = candidate
		}
	}
	return merged
}

// goBranchState is a snapshot of goFlowState. symbols[i] is the binding of
// the table's i-th mutable symbol; the mutable list only grows, so a later
// snapshot's symbols extend an earlier one's.
type goBranchState struct {
	escapes map[int]int
	fields  map[string]*goSymbol
	symbols []goSymbolBindingState
}

type goSymbolBindingState struct {
	shape     goReferenceShape
	origin    string
	target    string
	aliasOf   int
	contentOf int
}

func snapshotGoSymbolBinding(symbol *goSymbol) goSymbolBindingState {
	return goSymbolBindingState{
		shape: symbol.Shape, origin: symbol.Origin, target: symbol.Target,
		aliasOf: symbol.AliasOf, contentOf: symbol.ContentOf,
	}
}

func restoreGoSymbolBinding(symbol *goSymbol, state goSymbolBindingState) {
	symbol.Shape = state.shape
	symbol.Origin = state.origin
	symbol.Target = state.target
	symbol.AliasOf = state.aliasOf
	symbol.ContentOf = state.contentOf
}

func snapshotGoSymbolBindings(symbols []*goSymbol) []goSymbolBindingState {
	bindings := make([]goSymbolBindingState, len(symbols))
	for position, symbol := range symbols {
		bindings[position] = snapshotGoSymbolBinding(symbol)
	}
	return bindings
}

func goSymbolBindingStatesEqual(first goSymbolBindingState, second goSymbolBindingState) bool {
	return goReferenceShapesEqual(first.shape, second.shape) &&
		first.origin == second.origin && first.target == second.target &&
		first.aliasOf == second.aliasOf && first.contentOf == second.contentOf
}

func cloneGoEscapeState(state map[int]int) map[int]int {
	clone := make(map[int]int, len(state))
	for symbolID, escapedAt := range state {
		clone[symbolID] = escapedAt
	}
	return clone
}

func intersectGoEscapeStates(first map[int]int, second map[int]int) map[int]int {
	intersection := make(map[int]int)
	for symbolID, firstEscape := range first {
		secondEscape, exists := second[symbolID]
		if !exists {
			continue
		}
		if secondEscape > firstEscape {
			firstEscape = secondEscape
		}
		intersection[symbolID] = firstEscape
	}
	return intersection
}

func cloneGoFieldBindings(bindings map[string]*goSymbol) map[string]*goSymbol {
	clone := make(map[string]*goSymbol, len(bindings))
	for key, symbol := range bindings {
		clone[key] = symbol
	}
	return clone
}

// goEvidenceRecorder accumulates de-duplicated mutation and unresolved
// evidence for one function.
type goEvidenceRecorder struct {
	analysis mutationAnalysis
	seen     map[string]struct{}
	unseen   map[string]struct{}
}

func (recorder *goEvidenceRecorder) addMutation(target string, effect string, origin string, line int, detail string) {
	key := target + "|" + effect + "|" + origin + "|" + detail
	if _, exists := recorder.seen[key]; exists {
		return
	}
	recorder.seen[key] = struct{}{}
	recorder.analysis.Mutations = append(recorder.analysis.Mutations, mutationEvidence{Target: target, Effect: effect, Origin: origin, Line: line, Detail: detail})
}

func (recorder *goEvidenceRecorder) addUnresolved(line int, operation string, symbol string, reason string) {
	if symbol == "" {
		return
	}
	key := operation + "|" + symbol + "|" + strconv.Itoa(line)
	if _, exists := recorder.unseen[key]; exists {
		return
	}
	recorder.unseen[key] = struct{}{}
	recorder.analysis.Unresolved = append(recorder.analysis.Unresolved, unresolvedMutationEvidence{
		Language: "go", Line: line, Operation: operation, Symbol: symbol, Reason: reason,
	})
}
