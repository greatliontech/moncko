//go:build conformance

package conformance

import (
	"testing"

	"github.com/greatliontech/moncko/internal/bsoncompare"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// --- $dateFromParts: honest per-outcome region runs (validYear success / null / invalid-year error) ---

// The three region corpora DERIVE the 'year'-part field "a" from the per-region source (genValidYearV — an
// integer in [1,9999]; genStrNullishV — null/missing; genInvalidYearV — a non-integral / out-of-range / non-
// numeric value), so the corpus cannot drift from the region's Domain claim (domain-algebra.md §5). The spec
// supplies ONLY 'year' (month/day/hour/… default), so the year part alone drives the outcome.
func genDateFromPartsSuccessDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genValidYearV, "a")
}
func genDateFromPartsNullDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genStrNullishV, "a")
}
func genDateFromPartsErrorDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genInvalidYearV, "a")
}

// genDateFromPartsRegionSpec applies $dateFromParts to a SINGLE proxy part — {year: $a}, every other part
// defaulted — so $a alone drives the outcome: a validYear (an integer in [1,9999]) → the byteExact Date(year,1,1),
// a nullish 'year' → null, an invalidYear (non-integral or out-of-range) → the 40515 / 40523 error. The same spec
// serves all 3 runs.
func genDateFromPartsRegionSpec(*rapid.T) bson.D {
	return bD(bE("r", bD(bE("$dateFromParts", bD(bE("year", "$a"))))))
}

// --- $dateFromParts: the agreement run's mixed corpus + spec generators ---

// genDateFromPartsDoc / genDateFromPartsSpec feed TestDiffDateFromPartsAgreement (the full multi-part / iso-form /
// month/day/hour / timezone / iso-vs-natural mixing / unknown-field space the region runs hold at {year: $a}).
func genDateFromPartsDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	switch rapid.IntRange(0, 3).Draw(t, "tzf") {
	case 0:
		d.Set("tz", value.Str(rapid.SampledFrom([]string{"UTC", "+05:30", "-08:00", "Bogus/Z"}).Draw(t, "tzfs")))
	case 1:
		d.Set("tz", value.Null{})
	case 2:
		d.Set("tz", value.Int32(5))
	}
	return mustRawDoc(d)
}

func genDateFromPartsSpec(t *rapid.T) bson.D {
	fields := bson.D{}
	iso := rapid.Bool().Draw(t, "iso")
	if iso {
		fields = append(fields, bE("isoWeekYear", rapid.SampledFrom([]any{int32(1), int32(2024), int32(9999), int32(0), int32(10000), 2024.0, "x", nil}).Draw(t, "iwy")))
		if rapid.Bool().Draw(t, "hiw") {
			fields = append(fields, bE("isoWeek", genDatePartV(t, "iw")))
		}
		if rapid.Bool().Draw(t, "hidw") {
			fields = append(fields, bE("isoDayOfWeek", genDatePartV(t, "idw")))
		}
	} else {
		fields = append(fields, bE("year", rapid.SampledFrom([]any{int32(1), int32(1990), int32(2024), int32(9999), int32(0), int32(10000), 2024.0, "x", nil}).Draw(t, "yr")))
		if rapid.Bool().Draw(t, "hmo") {
			fields = append(fields, bE("month", genDatePartV(t, "mo")))
		}
		if rapid.Bool().Draw(t, "hd") {
			fields = append(fields, bE("day", genDatePartV(t, "dy")))
		}
	}
	for _, tc := range []struct {
		key  string
		have string
	}{{"hour", "hh"}, {"minute", "mi"}, {"second", "se"}, {"millisecond", "ms"}} {
		if rapid.Bool().Draw(t, tc.have) {
			fields = append(fields, bE(tc.key, genDatePartV(t, tc.have+"v")))
		}
	}
	if rapid.Bool().Draw(t, "htz") {
		fields = append(fields, bE("timezone", rapid.SampledFrom(dfpOffsetZones).Draw(t, "tzc")))
	}
	// Occasionally inject a mixing/unknown error.
	switch rapid.IntRange(0, 8).Draw(t, "err") {
	case 0:
		if iso {
			fields = append(fields, bE("month", int32(5))) // ISO + month → 40525
		} else {
			fields = append(fields, bE("isoWeek", int32(5))) // natural + isoWeek → 40489
		}
	case 1:
		fields = append(fields, bE("bogus", int32(1))) // 40518
	}
	return bD(bE("r", bD(bE("$dateFromParts", fields))))
}

// TestDiffDateFromPartsAgreement is $dateFromParts' agreement differential (regions ⊥ agreement, domain-algebra.md
// §6): the full multi-part / iso-form / month/day/hour / timezone / iso-vs-natural mixing / unknown-field space
// (genDateFromPartsSpec) over a mixed part corpus, asserting both backends agree on the outcome (a byteExact Date
// or the same rejection code) — restoring the multi-part coverage the per-outcome region runs hold at {year: $a}.
// The multi-part order-dependent null-vs-error precedence is the $zip case (NOT a region). Compared byteExact:
// a success result is a Date — never a constructed document; the mixing/unknown/range error cases compare as
// failure-parity + matching code (compareResults' outcome-awareness), independent of the byteExact doc compare.
func TestDiffDateFromPartsAgreement(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	trial := projectTrial(6, false, genDateFromPartsDoc, genDateFromPartsSpec, bsoncompare.ByteExact())
	rapid.Check(t, func(t *rapid.T) {
		runTrial(t, b, coll, trial)
	})
}
