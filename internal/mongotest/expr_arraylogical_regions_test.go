package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
)

// The array-input logical operators on the shared logicalOrdered "array" region (mapFilterKinds
// {int,nullish,other}). The accessors ($size/$arrayElemAt/$first/$last) and the
// concat/membership/truthiness operators ($concatArrays/$in/$anyElementTrue/$allElementsTrue) keep their own
// corpora + drivers but share the spine partition + coverage generator (genStringConcatOperand, kind-level:
// an array success rides the "other" arm).
var arrayAccessorRegionBindings = []regionBinding{{label: "array", ops: []string{"$size", "$arrayElemAt", "$first", "$last"}, region: "array"}}
var setArrayRegionBindings = []regionBinding{{label: "array", ops: []string{"$concatArrays", "$in", "$anyElementTrue", "$allElementsTrue"}, region: "array"}}

func arrayLogicalBindings() []regionBinding {
	var all []regionBinding
	all = append(all, arrayAccessorRegionBindings...)
	all = append(all, setArrayRegionBindings...)
	return all
}

func addArrayLogicalRegionEvidence(m map[string][]string) {
	addRegionEvidence(m, arrayAccessorRegionBindings, "TestDiffArrayAccessorRegions")
	addRegionEvidence(m, setArrayRegionBindings, "TestDiffSetArrayRegions")
}

func TestArrayLogicalPartitionConsistency(t *testing.T) {
	checkPartitionConsistency(t, catalogue.ArrayLogicalPartitions())
}
func TestArrayLogicalPartitionCoverage(t *testing.T) {
	checkPartitionCoverage(t, catalogue.ArrayLogicalPartitions(), genStringConcatOperand)
}
func TestArrayLogicalRegionsCoverDeclaredParityRows(t *testing.T) {
	checkRegionsCoverDeclaredParityRows(t, arrayLogicalBindings(), catalogue.ArrayLogicalPartitions())
}
