package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
)

// $round/$trunc on the logicalOrdered "numeric" region (anyTypeKinds).
var roundTruncExprOps = []string{"$round", "$trunc"}

var roundTruncRegionBindings = []regionBinding{{label: "numeric", ops: roundTruncExprOps, region: "numeric"}}

func addRoundTruncRegionEvidence(m map[string][]string) {
	addRegionEvidence(m, roundTruncRegionBindings, "TestDiffRoundTruncRegions")
}

func TestRoundTruncPartitionConsistency(t *testing.T) {
	checkPartitionConsistency(t, catalogue.RoundTruncPartitions())
}
func TestRoundTruncPartitionCoverage(t *testing.T) {
	checkPartitionCoverage(t, catalogue.RoundTruncPartitions(), genAnyTypeOperand)
}
func TestRoundTruncRegionsCoverDeclaredParityRows(t *testing.T) {
	checkRegionsCoverDeclaredParityRows(t, roundTruncRegionBindings, catalogue.RoundTruncPartitions())
}
