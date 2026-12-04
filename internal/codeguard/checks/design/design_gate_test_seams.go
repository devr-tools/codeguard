package design

// TypeScriptImportSpecifierGateForTest is one import-specifier pattern and its
// literal gate, exported so tests/ can check the gate is a superset.
type TypeScriptImportSpecifierGateForTest struct {
	Expr   string
	Admits func(source string) bool
}

// TypeScriptImportSpecifierGatesForTest returns every import-specifier pattern
// with its gate.
func TypeScriptImportSpecifierGatesForTest() []TypeScriptImportSpecifierGateForTest {
	out := make([]TypeScriptImportSpecifierGateForTest, 0, len(typeScriptImportSpecifierPatterns))
	for i, pattern := range typeScriptImportSpecifierPatterns {
		out = append(out, TypeScriptImportSpecifierGateForTest{
			Expr:   pattern.String(),
			Admits: func(source string) bool { return typeScriptImportSpecifierGatePasses(source, i) },
		})
	}
	return out
}
