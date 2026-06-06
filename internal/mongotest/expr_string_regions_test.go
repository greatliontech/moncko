package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
)

// The byteExact string operators on the shared "string" region (stringConcatKinds). Each family keeps its
// own conformance driver (different spec shape) but they share the spine partition + coverage generator.
var substrRegionBindings = []regionBinding{{label: "string", ops: []string{"$substrBytes", "$substr", "$substrCP"}, region: "string"}}
var splitRegionBindings = []regionBinding{{label: "string", ops: []string{"$split"}, region: "string"}}
var trimRegionBindings = []regionBinding{{label: "string", ops: []string{"$trim", "$ltrim", "$rtrim"}, region: "string"}}
var indexOfRegionBindings = []regionBinding{{label: "string", ops: []string{"$indexOfBytes", "$indexOfCP"}, region: "string"}}
var replaceRegionBindings = []regionBinding{{label: "string", ops: []string{"$replaceOne", "$replaceAll"}, region: "string"}}

func stringByteExactBindings() []regionBinding {
	var all []regionBinding
	all = append(all, substrRegionBindings...)
	all = append(all, splitRegionBindings...)
	all = append(all, trimRegionBindings...)
	all = append(all, indexOfRegionBindings...)
	all = append(all, replaceRegionBindings...)
	return all
}

func addStringByteExactRegionEvidence(m map[string][]string) {
	addRegionEvidence(m, substrRegionBindings, "TestDiffSubstrRegions")
	addRegionEvidence(m, splitRegionBindings, "TestDiffSplitRegions")
	addRegionEvidence(m, trimRegionBindings, "TestDiffTrimRegions")
	addRegionEvidence(m, indexOfRegionBindings, "TestDiffIndexOfRegions")
	addRegionEvidence(m, replaceRegionBindings, "TestDiffReplaceRegions")
}

func TestStringByteExactPartitionConsistency(t *testing.T) {
	checkPartitionConsistency(t, catalogue.StringByteExactPartitions())
}
func TestStringByteExactPartitionCoverage(t *testing.T) {
	checkPartitionCoverage(t, catalogue.StringByteExactPartitions(), genStringConcatOperand)
}
func TestStringByteExactRegionsCoverDeclaredParityRows(t *testing.T) {
	checkRegionsCoverDeclaredParityRows(t, stringByteExactBindings(), catalogue.StringByteExactPartitions())
}
