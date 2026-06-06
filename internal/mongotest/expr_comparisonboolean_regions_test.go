package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
)

// The comparison and boolean operators on a shared byteExact "any type" region (anyTypeKinds). Both are total
// (never error on operand kind → a byteExact bool / -1,0,1), so the region is permanently single (no
// error/null/strength sub-space). Each keeps its own corpus + driver but joins the same spine region by name.
var comparisonRegionBindings = []regionBinding{{label: "any type", ops: []string{"$eq", "$ne", "$lt", "$lte", "$gt", "$gte", "$cmp"}, region: "any type"}}
var booleanRegionBindings = []regionBinding{{label: "any type", ops: []string{"$and", "$or", "$not"}, region: "any type"}}

func comparisonBooleanBindings() []regionBinding {
	var all []regionBinding
	all = append(all, comparisonRegionBindings...)
	all = append(all, booleanRegionBindings...)
	return all
}

func addComparisonBooleanRegionEvidence(m map[string][]string) {
	addRegionEvidence(m, comparisonRegionBindings, "TestDiffComparisonRegions")
	addRegionEvidence(m, booleanRegionBindings, "TestDiffBooleanRegions")
}

func TestComparisonBooleanPartitionConsistency(t *testing.T) {
	checkPartitionConsistency(t, catalogue.ComparisonBooleanPartitions())
}
func TestComparisonBooleanPartitionCoverage(t *testing.T) {
	checkPartitionCoverage(t, catalogue.ComparisonBooleanPartitions(), genAnyTypeOperand)
}
func TestComparisonBooleanRegionsCoverDeclaredParityRows(t *testing.T) {
	checkRegionsCoverDeclaredParityRows(t, comparisonBooleanBindings(), catalogue.ComparisonBooleanPartitions())
}
