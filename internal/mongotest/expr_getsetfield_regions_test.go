package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
)

// The field-access operators ($getField/$setField/$unsetField) on a single byteExact "object" region
// (anyTypeKinds — the input corpus spans every BSON kind via genValue). All three share the spine partition,
// coverage generator (genAnyTypeOperand), and one differential driver (TestDiffGetSetFieldRegions).
var getSetFieldRegionBindings = []regionBinding{{label: "object", ops: []string{"$getField", "$setField", "$unsetField"}, region: "object"}}

func addGetSetFieldRegionEvidence(m map[string][]string) {
	addRegionEvidence(m, getSetFieldRegionBindings, "TestDiffGetSetFieldRegions")
}

func TestGetSetFieldPartitionConsistency(t *testing.T) {
	checkPartitionConsistency(t, catalogue.GetSetFieldPartitions())
}
func TestGetSetFieldPartitionCoverage(t *testing.T) {
	checkPartitionCoverage(t, catalogue.GetSetFieldPartitions(), genAnyTypeOperand)
}
func TestGetSetFieldRegionsCoverDeclaredParityRows(t *testing.T) {
	checkRegionsCoverDeclaredParityRows(t, getSetFieldRegionBindings, catalogue.GetSetFieldPartitions())
}
