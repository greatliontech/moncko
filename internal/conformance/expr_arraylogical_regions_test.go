package conformance

import (
	"pgregory.net/rapid"

	"github.com/greatliontech/moncko/internal/value"
)

// The array-input logical operators, two null-handling groups (the $concat/$strLen asymmetry with isArray): the
// null-PROPAGATING accessors/concat ($arrayElemAt/$first/$last/$concatArrays) and the null-ERRORING
// size/membership/truthiness ($size/$in/$any/$all). Both share the isArray success + genArrayV/genStrNullishV/
// genNonArrayV sources (from the arrayOp slice); the strict group adds a non-array-INCLUDING-nullish error source.
var arrayLogicalNullPropExprOps = []string{"$arrayElemAt", "$first", "$last", "$concatArrays"}
var arrayLogicalStrictExprOps = []string{"$size", "$in", "$anyElementTrue", "$allElementsTrue"}

// genNonArrayInclNullishV draws the null-erroring group's "non-array error" operand — ANY non-array value,
// INCLUDING nullish (null/missing), since $size/$in/$any/$all error on every non-array (unlike $arrayElemAt).
func genNonArrayInclNullishV(t *rapid.T) value.Value {
	if rapid.IntRange(0, 3).Draw(t, "nain") == 0 {
		return genStrNullishV(t) // null or a missing field
	}
	return genNonArrayV(t)
}
