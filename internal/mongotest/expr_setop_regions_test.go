package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
)

// The set expressions ($setUnion/$setIntersection/$setDifference/$setEquals/$setIsSubset) on the shared
// byteExact "array" region (numericKinds).
var setOpExprOps = []string{"$setUnion", "$setIntersection", "$setDifference", "$setEquals", "$setIsSubset"}

var setOpRegionBindings = []regionBinding{{label: "array", ops: setOpExprOps, region: "array"}}

func addSetOpRegionEvidence(m map[string][]string) {
	addRegionEvidence(m, setOpRegionBindings, "TestDiffSetOpRegions")
}

func TestSetOpPartitionConsistency(t *testing.T) {
	checkPartitionConsistency(t, catalogue.SetOpPartitions())
}
func TestSetOpPartitionCoverage(t *testing.T) {
	checkPartitionCoverage(t, catalogue.SetOpPartitions(), genNumericKindsOperand)
}
func TestSetOpRegionsCoverDeclaredParityRows(t *testing.T) {
	checkRegionsCoverDeclaredParityRows(t, setOpRegionBindings, catalogue.SetOpPartitions())
}
