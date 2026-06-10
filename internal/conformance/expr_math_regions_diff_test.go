//go:build conformance

package conformance

import (
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// genMathNumericDoc seeds the "int/long/double" success regions (exact/transcendental): $n and $m are both
// drawn from the genMathNum SOURCE via regionFieldDoc — so the doc cannot emit a kind the source does not (the
// generator⊆Domain enforcement, docs/design/domain-algebra.md §5). $m is the binary ops' second operand.
func genMathNumericDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genMathNum, "n", "m")
}

// genTrigNumericDoc seeds the trig "int/long/double" region from the genTrigNum source (curated operands —
// arbitrary doubles diverge under trig argument reduction, so trig has its own source).
func genTrigNumericDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genTrigNum, "n", "m")
}

// genMathNullDoc seeds the "null" region from the genMathNullishV source: $n is null or missing (a Missing draw
// is dropped by regionFieldDoc, so $n resolves missing), so every math op returns null (byte-exact).
func genMathNullDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genMathNullishV, "n")
}

// genMathErrorDoc seeds the "non-numeric error" region from the genNonNumeric source ({other} kind), so every
// math op raises an eval-time type error and both backends reject with the same code (aggBothFailProbe).
func genMathErrorDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genNonNumeric, "n")
}

// genMathSpecAny applies a random math atom to $n — unary ($op: $n), or [$n, <numeric literal>] for the binary
// ops ($log/$pow/$atan2) so the outcome is driven entirely by $n. The null and error region runs use it because
// their guarantee (null result / eval error) is identical across every math atom.
func genMathSpecAny(t *rapid.T) bson.D {
	switch op := rapid.SampledFrom(exprAllMathOps).Draw(t, "anyop"); op {
	case "$log", "$pow", "$atan2":
		return bD(bE("r", bD(bE(op, bson.A{"$n", int32(2)}))))
	default:
		return bD(bE("r", bD(bE(op, "$n"))))
	}
}

// genDecMathDoc seeds the math "decimal" byteExact region from the genDecMathNum source.
func genDecMathDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genDecMathNum, "n")
}
