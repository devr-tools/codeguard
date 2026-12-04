package ci

// ConventionalAssertionGateForTest returns conventionalAssertionPattern's
// expression and its literal gate, so tests/ can check the gate is a superset.
func ConventionalAssertionGateForTest() (expr string, admits func(line string) bool) {
	return conventionalAssertionPattern.String(), conventionalAssertionGate
}
