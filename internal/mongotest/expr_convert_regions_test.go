package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// The convert operators on a byteExact "convertible" region. $convert + the eight $to* whose corpus roams
// every BSON kind (genConvInput) claim anyTypeKinds (driven by TestDiffConvertRegions); $toUUID is fed only
// strings, so it claims {other} (driven by TestDiffConvertBinRegions, which also supplementarily exercises
// $convert's BinData cells). The deferred (input,target) cells are excluded by convDeferred — the byteExact
// region's widening edge, not a weaker region.
var convertRegionBindings = []regionBinding{{label: "convertible", ops: []string{"$convert", "$toString", "$toBool", "$toInt", "$toLong", "$toDouble", "$toDecimal", "$toDate", "$toObjectId"}, region: "convertible"}}
var convertUUIDRegionBindings = []regionBinding{{label: "convertible", ops: []string{"$toUUID"}, region: "convertible"}}

// genConvertUUIDOperand roams $toUUID's claimed operand domain — only OperandOther (a string; valid → a
// byteExact UUID BinData, invalid → 241, both riding free). One kind, so the §8 coverage proof has teeth on
// it; the valid/invalid value-level boundary is the conformance generator's widening job.
func genConvertUUIDOperand(t *rapid.T) value.Value {
	return value.Str(rapid.SampledFrom([]string{"01234567-89ab-cdef-0123-456789abcdef", "not-a-uuid", ""}).Draw(t, "uuid"))
}

func addConvertRegionEvidence(m map[string][]string) {
	addRegionEvidence(m, convertRegionBindings, "TestDiffConvertRegions")
	addRegionEvidence(m, convertUUIDRegionBindings, "TestDiffConvertBinRegions")
}

func TestConvertPartitionConsistency(t *testing.T) {
	checkPartitionConsistency(t, catalogue.ConvertPartitions())
}
func TestConvertPartitionCoverage(t *testing.T) {
	checkPartitionCoverage(t, catalogue.ConvertPartitions(), genAnyTypeOperand)
}
func TestConvertRegionsCoverDeclaredParityRows(t *testing.T) {
	checkRegionsCoverDeclaredParityRows(t, convertRegionBindings, catalogue.ConvertPartitions())
}

func TestConvertUUIDPartitionConsistency(t *testing.T) {
	checkPartitionConsistency(t, catalogue.ConvertUUIDPartitions())
}
func TestConvertUUIDPartitionCoverage(t *testing.T) {
	checkPartitionCoverage(t, catalogue.ConvertUUIDPartitions(), genConvertUUIDOperand)
}
func TestConvertUUIDRegionsCoverDeclaredParityRows(t *testing.T) {
	checkRegionsCoverDeclaredParityRows(t, convertUUIDRegionBindings, catalogue.ConvertUUIDPartitions())
}
