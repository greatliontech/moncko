package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
)

// $tsSecond/$tsIncrement on a byteExact "timestamp" region (tsKinds {int,nullish,other}); $toHashedIndexKey
// on a byteExact "any type" region (anyTypeKinds — the hash corpus roams every BSON kind). Each keeps its own
// corpus + driver but joins the spine region by name.
var tsRegionBindings = []regionBinding{{label: "timestamp", ops: []string{"$tsSecond", "$tsIncrement"}, region: "timestamp"}}
var hashedRegionBindings = []regionBinding{{label: "any type", ops: []string{"$toHashedIndexKey"}, region: "any type"}}

func addTsHashedRegionEvidence(m map[string][]string) {
	addRegionEvidence(m, tsRegionBindings, "TestDiffTsRegions")
	addRegionEvidence(m, hashedRegionBindings, "TestDiffToHashedIndexKeyRegions")
}

func TestTsPartitionConsistency(t *testing.T) {
	checkPartitionConsistency(t, catalogue.TsPartitions())
}
func TestTsPartitionCoverage(t *testing.T) {
	checkPartitionCoverage(t, catalogue.TsPartitions(), genStringConcatOperand)
}
func TestTsRegionsCoverDeclaredParityRows(t *testing.T) {
	checkRegionsCoverDeclaredParityRows(t, tsRegionBindings, catalogue.TsPartitions())
}

func TestHashedPartitionConsistency(t *testing.T) {
	checkPartitionConsistency(t, catalogue.HashedPartitions())
}
func TestHashedPartitionCoverage(t *testing.T) {
	checkPartitionCoverage(t, catalogue.HashedPartitions(), genAnyTypeOperand)
}
func TestHashedRegionsCoverDeclaredParityRows(t *testing.T) {
	checkRegionsCoverDeclaredParityRows(t, hashedRegionBindings, catalogue.HashedPartitions())
}
