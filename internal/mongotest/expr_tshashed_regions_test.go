package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
)

// $toHashedIndexKey on a byteExact "any type" region (anyTypeKinds — the hash corpus roams every BSON kind).
// It keeps a bespoke dual-engine driver (TestDiffToHashedIndexKeyRegions) rather than folding into the generic
// registry, so its binding + meta-tests stay here. ($tsSecond/$tsIncrement migrated to the region registry.)
var hashedRegionBindings = []regionBinding{{label: "any type", ops: []string{"$toHashedIndexKey"}, region: "any type"}}

func addHashedRegionEvidence(m map[string][]string) {
	addRegionEvidence(m, hashedRegionBindings, "TestDiffToHashedIndexKeyRegions")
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
