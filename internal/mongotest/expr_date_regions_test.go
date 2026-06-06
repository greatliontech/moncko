package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// The date operators on a byteExact "date" region. Three input shapes → three partitions: the date-value
// operators ($dateToParts + the arithmetic) take a single date operand (dateValueKinds {int,nullish,other});
// $dateFromParts is a constructor whose input is parametrized by its part-value kinds (numericKinds);
// $dateToString takes a date operand with no numeric corpus (dateToStringKinds {nullish,other}). Each keeps
// its own corpus + driver (the original heterogeneous specs) but joins the spine region by name.

// genDateToStringOperand roams $dateToString's claimed operand domain — a date-coercible "other" (the
// success / non-date 16006 error, riding free) and null (→ the onNull value) — one of each claimed kind so
// the §8 coverage proof has teeth. The corpus emits no numeric date operand.
func genDateToStringOperand(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 1).Draw(t, "d2s") {
	case 0:
		return value.Null{}
	default:
		return value.Str("x") // an "other" (stands in for the date-coercible / non-date OperandOther corpus)
	}
}

var dateToPartsRegionBindings = []regionBinding{{label: "date", ops: []string{"$dateToParts"}, region: "date"}}
var dateMathRegionBindings = []regionBinding{{label: "date", ops: []string{"$dateAdd", "$dateSubtract", "$dateDiff", "$dateTrunc"}, region: "date"}}
var dateFromPartsRegionBindings = []regionBinding{{label: "date", ops: []string{"$dateFromParts"}, region: "date"}}
var dateToStringRegionBindings = []regionBinding{{label: "date", ops: []string{"$dateToString"}, region: "date"}}

// dateValueBindings is the combined binding set for DateValuePartitions (driven by two drivers:
// TestDiffDateToPartsRegions and TestDiffDateMathRegions).
func dateValueBindings() []regionBinding {
	var all []regionBinding
	all = append(all, dateToPartsRegionBindings...)
	all = append(all, dateMathRegionBindings...)
	return all
}

func addDateRegionEvidence(m map[string][]string) {
	addRegionEvidence(m, dateToPartsRegionBindings, "TestDiffDateToPartsRegions")
	addRegionEvidence(m, dateMathRegionBindings, "TestDiffDateMathRegions")
	addRegionEvidence(m, dateFromPartsRegionBindings, "TestDiffDateFromPartsRegions")
	addRegionEvidence(m, dateToStringRegionBindings, "TestDiffDateToStringRegions")
}

func TestDateValuePartitionConsistency(t *testing.T) {
	checkPartitionConsistency(t, catalogue.DateValuePartitions())
}
func TestDateValuePartitionCoverage(t *testing.T) {
	checkPartitionCoverage(t, catalogue.DateValuePartitions(), genStringConcatOperand)
}
func TestDateValueRegionsCoverDeclaredParityRows(t *testing.T) {
	checkRegionsCoverDeclaredParityRows(t, dateValueBindings(), catalogue.DateValuePartitions())
}

func TestDateFromPartsPartitionConsistency(t *testing.T) {
	checkPartitionConsistency(t, catalogue.DateFromPartsPartitions())
}
func TestDateFromPartsPartitionCoverage(t *testing.T) {
	checkPartitionCoverage(t, catalogue.DateFromPartsPartitions(), genNumericKindsOperand)
}
func TestDateFromPartsRegionsCoverDeclaredParityRows(t *testing.T) {
	checkRegionsCoverDeclaredParityRows(t, dateFromPartsRegionBindings, catalogue.DateFromPartsPartitions())
}

func TestDateToStringPartitionConsistency(t *testing.T) {
	checkPartitionConsistency(t, catalogue.DateToStringPartitions())
}
func TestDateToStringPartitionCoverage(t *testing.T) {
	checkPartitionCoverage(t, catalogue.DateToStringPartitions(), genDateToStringOperand)
}
func TestDateToStringRegionsCoverDeclaredParityRows(t *testing.T) {
	checkRegionsCoverDeclaredParityRows(t, dateToStringRegionBindings, catalogue.DateToStringPartitions())
}
