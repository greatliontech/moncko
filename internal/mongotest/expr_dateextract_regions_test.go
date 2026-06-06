package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
	"github.com/greatliontech/moncko/internal/surface"
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// dateExtractExprOps are the UTC date-component extractors driven by the "date" region (the family's operator
// set; the spine owns the region, mongotest owns the generators).
var dateExtractExprOps = []string{
	"$year", "$month", "$dayOfMonth", "$hour", "$minute", "$second", "$millisecond",
	"$dayOfWeek", "$dayOfYear", "$week", "$isoDayOfWeek", "$isoWeek", "$isoWeekYear",
}

// genDateExtractOperand roams the date region's claimed operand domain — a date (byteExact success, lands in
// OperandOther), an int/double (→ 16006, rides free), and null (→ null) — one value of each claimed kind so
// the §3.1 coverage proof has teeth. Hermetic coverage analog of the conformance corpus (genDateFieldV).
func genDateExtractOperand(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 3).Draw(t, "dek") {
	case 0:
		return value.Datetime(rapid.Int64().Draw(t, "det")) // a date → OperandOther (the success case)
	case 1:
		return value.Int32(rapid.Int32().Draw(t, "dei"))
	case 2:
		return value.Double(genFloat(t))
	default:
		return value.Null{}
	}
}

// dateExtractRegionBinding ties the date-extractor parity region (catalogue.DateExtractPartitions) to the
// per-region differential subtest that proves it (§11.5).
type dateExtractRegionBinding struct {
	label  string
	ops    []string
	region string
}

// dateExtractRegionBindings is the spine-driven binding for the date-extractor parity region: the single
// byteExact "date" region, run over the thirteen extractors.
func dateExtractRegionBindings() []dateExtractRegionBinding {
	return []dateExtractRegionBinding{
		{label: "date", ops: dateExtractExprOps, region: "date"},
	}
}

func dateExtractRegionEvidenceLabel(binding string) string {
	return "TestDiffDateExtractRegions/" + binding
}

// addDateExtractRegionEvidence binds each date-extractor parity row to its region differential.
func addDateExtractRegionEvidence(m map[string][]string) {
	for _, b := range dateExtractRegionBindings() {
		for _, op := range b.ops {
			key := evidenceKey(surface.FamilyExpr, op, b.region)
			m[key] = append(m[key], dateExtractRegionEvidenceLabel(b.label))
		}
	}
}

// TestDateExtractPartitionConsistency pins that every date-extractor atom's partition is strength-consistent
// (docs/design/surface.md §3.1, §8). Single-region, so trivially satisfied.
func TestDateExtractPartitionConsistency(t *testing.T) {
	parts := catalogue.DateExtractPartitions()
	if len(parts) == 0 {
		t.Fatal("catalogue.DateExtractPartitions() is empty")
	}
	for name, p := range parts {
		if err := p.Consistent(); err != nil {
			t.Errorf("%s partition inconsistent: %v", name, err)
		}
	}
}

// TestDateExtractPartitionCoverage is the §8 coverage proof: a generator roams the "date" region's claimed
// operand domain and every sampled operand's kind is claimed — no gaps. Dropping a kind would fail here.
func TestDateExtractPartitionCoverage(t *testing.T) {
	for name, p := range catalogue.DateExtractPartitions() {
		claimed := map[surface.OperandKind]bool{}
		for _, r := range p.Regions {
			for _, k := range r.Kinds {
				claimed[k] = true
			}
		}
		t.Run(name, func(t *testing.T) {
			rapid.Check(t, func(t *rapid.T) {
				v := genDateExtractOperand(t)
				if k := operandKind(v); !claimed[k] {
					t.Fatalf("%s: operand kind %q (value %#v) is claimed by no region; partition does not cover it", name, k, v)
				}
			})
		})
	}
}

// TestDateExtractRegionsCoverDeclaredParityRows pins the §11.5 inversion both ways.
func TestDateExtractRegionsCoverDeclaredParityRows(t *testing.T) {
	declared := map[string]surface.Guarantee{}
	for _, row := range allSurfaceGuarantees() {
		declared[row.Key()] = row
	}
	covered := map[string]string{}
	for _, b := range dateExtractRegionBindings() {
		for _, op := range b.ops {
			key := evidenceKey(surface.FamilyExpr, op, b.region)
			row, ok := declared[key]
			if !ok || row.Evidence.Runner != surface.EvidenceExprParity {
				t.Fatalf("%s: binding names undeclared/non-parity row %q", b.label, key)
			}
			if prev := covered[key]; prev != "" {
				t.Fatalf("row %s driven by both %q and %q", describeSurface(row), prev, b.label)
			}
			covered[key] = b.label
		}
	}
	owned := map[string]bool{}
	for name := range catalogue.DateExtractPartitions() {
		owned[name] = true
	}
	for _, row := range allSurfaceGuarantees() {
		if row.Evidence.Runner != surface.EvidenceExprParity || !owned[row.Atom.Name] {
			continue
		}
		if covered[row.Key()] == "" {
			t.Fatalf("%s: date-extractor parity row driven by no region run", describeSurface(row))
		}
	}
}
