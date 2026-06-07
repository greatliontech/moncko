package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
)

// $sortArray and $zip — array-valued operators on the shared byteExact "array" region (numericKinds).

var sortArrayRegionBindings = []regionBinding{{label: "array", ops: []string{"$sortArray"}, region: "array"}}
var zipRegionBindings = []regionBinding{{label: "array", ops: []string{"$zip"}, region: "array"}}

func addSortArrayRegionEvidence(m map[string][]string) {
	addRegionEvidence(m, sortArrayRegionBindings, "TestDiffSortArrayRegions")
}
func addZipRegionEvidence(m map[string][]string) {
	addRegionEvidence(m, zipRegionBindings, "TestDiffZipRegions")
}

func TestSortArrayPartitionConsistency(t *testing.T) {
	checkPartitionConsistency(t, catalogue.SortArrayPartitions())
}
func TestSortArrayPartitionCoverage(t *testing.T) {
	checkPartitionCoverage(t, catalogue.SortArrayPartitions(), genNumericKindsOperand)
}
func TestSortArrayRegionsCoverDeclaredParityRows(t *testing.T) {
	checkRegionsCoverDeclaredParityRows(t, sortArrayRegionBindings, catalogue.SortArrayPartitions())
}

func TestZipPartitionConsistency(t *testing.T) {
	checkPartitionConsistency(t, catalogue.ZipPartitions())
}
func TestZipPartitionCoverage(t *testing.T) {
	checkPartitionCoverage(t, catalogue.ZipPartitions(), genNumericKindsOperand)
}
func TestZipRegionsCoverDeclaredParityRows(t *testing.T) {
	checkRegionsCoverDeclaredParityRows(t, zipRegionBindings, catalogue.ZipPartitions())
}
