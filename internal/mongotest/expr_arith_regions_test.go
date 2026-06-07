package mongotest

import (
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// genArithByteOperand roams the decimal-arithmetic byte-exact region's claimed operand domain
// (decimal/int/long) — the "arith" family's coverage generator (regionFamilies). It stays within the
// byte-exact concern's domain on purpose: a double has no clean byte-fidelity contract (its value+error parity
// is owned by TestDiffArithmeticRapid, not this partition), so it is not a claimed kind — widening this
// generator to one would (correctly) fail the §3.1 coverage proof.
func genArithByteOperand(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 2).Draw(t, "ak") {
	case 0:
		return rapid.SampledFrom(decimalSamples).Draw(t, "adec")
	case 1:
		return value.Int32(int32(rapid.IntRange(-1000, 1000).Draw(t, "ai")))
	default:
		return value.Int64(int64(rapid.IntRange(-100000, 100000).Draw(t, "al")))
	}
}
