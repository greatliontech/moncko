package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
)

// The object operators ($mergeObjects/$objectToArray/$arrayToObject) on a single logicalOrdered "object"
// region (mapFilterKinds {int,nullish,other}). All three share the spine partition, coverage generator
// (genStringConcatOperand — kind-level: a document success rides the "other" arm), and one differential
// driver (TestDiffObjectRegions).
var objectRegionBindings = []regionBinding{{label: "object", ops: []string{"$mergeObjects", "$objectToArray", "$arrayToObject"}, region: "object"}}

func addObjectRegionEvidence(m map[string][]string) {
	addRegionEvidence(m, objectRegionBindings, "TestDiffObjectRegions")
}

func TestObjectPartitionConsistency(t *testing.T) {
	checkPartitionConsistency(t, catalogue.ObjectPartitions())
}
func TestObjectPartitionCoverage(t *testing.T) {
	checkPartitionCoverage(t, catalogue.ObjectPartitions(), genStringConcatOperand)
}
func TestObjectRegionsCoverDeclaredParityRows(t *testing.T) {
	checkRegionsCoverDeclaredParityRows(t, objectRegionBindings, catalogue.ObjectPartitions())
}
