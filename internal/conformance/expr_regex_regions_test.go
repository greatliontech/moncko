package conformance

import (
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// regexExprOps are the regular-expression operators the "regex" region family drives through its two honest
// runs (string-or-nullish success / non-string error). Each op's success result differs (a match document /
// an array / a bool) yet all are logicalOrdered-comparable; the input-operand Domain claim is shared.
var regexExprOps = []string{"$regexFind", "$regexFindAll", "$regexMatch"}

// genRegexDefinedV draws the regex success region's input operand — a string (the match subject) OR a nullish
// value (the defined "no-match" result: null/[]/false per atom, NOT an error). Both satisfy the ClassifierToken
// "stringOrNullish" Domain the generator⊆Domain honesty meta-test asserts; the prod input check
// (validateRegexInput, internal/expr/regex.go) treats exactly these as non-erroring.
func genRegexDefinedV(t *rapid.T) value.Value {
	if rapid.IntRange(0, 3).Draw(t, "rdef") == 0 {
		return genStrNullishV(t) // null or a missing field → the no-match result
	}
	return genStringV(t)
}
