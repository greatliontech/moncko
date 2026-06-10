package conformance

import (
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// $convert + the eight $to* claim a byteExact "convertible" region whose corpus roams every BSON kind
// (genConvInput → anyTypeKinds); $toUUID is fed only strings, so it claims {other}. Both fold into the
// generic region registry (regionFamilies, families "convert"/"convertUUID") and are driven by the generic
// TestDiffRegions via the coupled convertTrial/convertBinTrial (differential-core.md §6 class ii) — so their
// consistency/coverage/cover-declared-rows proofs are the generic TestRegionPartitions{Consistent,Cover} and
// TestRegionsCoverDeclaredParityRows, and their evidence flows through addAllRegionEvidence. The deferred
// (input,target) cells are excluded by convDeferred — the byteExact region's widening edge, not a weaker
// region (chunk 2.3).

// genConvertUUIDOperand roams $toUUID's claimed operand domain — only OperandOther (a string; valid → a
// byteExact UUID BinData, invalid → 241, both riding free). One kind, so the §8 coverage proof has teeth on
// it; the valid/invalid value-level boundary is the conformance generator's widening job. Bound as the
// "convertUUID" family's coverage generator in regionFamilies.
func genConvertUUIDOperand(t *rapid.T) value.Value {
	return value.Str(rapid.SampledFrom([]string{"01234567-89ab-cdef-0123-456789abcdef", "not-a-uuid", ""}).Draw(t, "uuid"))
}
