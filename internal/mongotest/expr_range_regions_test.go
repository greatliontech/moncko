package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// rangeExprOps is $range, driven by the byteExact "int/long" region.
var rangeExprOps = []string{"$range"}

var rangeRegionBindings = []regionBinding{{label: "int/long", ops: rangeExprOps, region: "int/long"}}

// genRangeOperand roams the $range arg region's claimed domain (numericKinds): int/long integer args
// (byteExact success), a double or non-numeric "other" (→ 34443/34445/34447, ride free), and null (→ null).
func genRangeOperand(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 4).Draw(t, "rgk") {
	case 0:
		return value.Int32(int32(rapid.IntRange(-8, 8).Draw(t, "rgi")))
	case 1:
		return value.Int64(int64(rapid.IntRange(-8, 8).Draw(t, "rgl")))
	case 2:
		return value.Double(genFloat(t))
	case 3:
		return value.Null{}
	default:
		return value.Str("x")
	}
}

func addRangeRegionEvidence(m map[string][]string) {
	addRegionEvidence(m, rangeRegionBindings, "TestDiffRangeRegions")
}

func TestRangePartitionConsistency(t *testing.T) {
	checkPartitionConsistency(t, catalogue.RangePartitions())
}
func TestRangePartitionCoverage(t *testing.T) {
	checkPartitionCoverage(t, catalogue.RangePartitions(), genRangeOperand)
}
func TestRangeRegionsCoverDeclaredParityRows(t *testing.T) {
	checkRegionsCoverDeclaredParityRows(t, rangeRegionBindings, catalogue.RangePartitions())
}
