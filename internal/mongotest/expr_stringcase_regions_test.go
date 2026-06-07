package mongotest

// stringCaseExprOps are the coercing string-case operators driven by the "string-coercible" region. (The
// family's coverage generator is the shared genAnyTypeOperand; its corpus/spec are in the conformance file.)
var stringCaseExprOps = []string{"$toLower", "$toUpper", "$strcasecmp"}
