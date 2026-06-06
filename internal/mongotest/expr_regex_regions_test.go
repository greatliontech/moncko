package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
)

// The regex operators on the shared logicalOrdered "string" region (stringConcatKinds). $regexFind/
// $regexFindAll share one corpus driver; $regexMatch keeps its own (different spec shape) but the same spine
// region + coverage generator.
var regexFindRegionBindings = []regionBinding{{label: "string", ops: []string{"$regexFind", "$regexFindAll"}, region: "string"}}
var regexMatchRegionBindings = []regionBinding{{label: "string", ops: []string{"$regexMatch"}, region: "string"}}

func regexBindings() []regionBinding {
	var all []regionBinding
	all = append(all, regexFindRegionBindings...)
	all = append(all, regexMatchRegionBindings...)
	return all
}

func addRegexRegionEvidence(m map[string][]string) {
	addRegionEvidence(m, regexFindRegionBindings, "TestDiffRegexFindRegions")
	addRegionEvidence(m, regexMatchRegionBindings, "TestDiffRegexMatchRegions")
}

func TestRegexPartitionConsistency(t *testing.T) {
	checkPartitionConsistency(t, catalogue.RegexPartitions())
}
func TestRegexPartitionCoverage(t *testing.T) {
	checkPartitionCoverage(t, catalogue.RegexPartitions(), genStringConcatOperand)
}
func TestRegexRegionsCoverDeclaredParityRows(t *testing.T) {
	checkRegionsCoverDeclaredParityRows(t, regexBindings(), catalogue.RegexPartitions())
}
