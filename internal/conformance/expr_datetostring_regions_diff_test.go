//go:build conformance

package conformance

import (
	"testing"

	"github.com/greatliontech/moncko/internal/bsoncompare"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// --- $dateToString: honest per-outcome region runs (date success / null / non-date error) ---

// The three region corpora DERIVE the date operand field "a" from the per-region source (genDateCoercibleV — a
// Datetime/Timestamp/ObjectID; genStrNullishV — null/missing; genNonDateV — a non-date non-nullish value),
// REUSING the dateExtract sources, so the corpus cannot drift from the region's Domain claim (domain-algebra.md
// §5). The full-range date source is sound here because the held NON-YEAR format renders every date-coercible
// operand byteExact (no overflow, no out-of-range 18537 — only %Y/%G can exceed the [0,9999] pad bound).
func genDateToStringSuccessDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genDateCoercibleV, "a")
}
func genDateToStringNullDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genStrNullishV, "a")
}
func genDateToStringErrorDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genNonDateV, "a")
}

// genDateToStringRegionSpec applies $dateToString to the date operand $a with a held NON-YEAR format
// ("%H:%M:%S.%L") and OMITTING 'onNull' and 'timezone' — so $a alone drives the outcome: a date-coercible operand
// → the byteExact rendered string, nullish → null (no onNull → null, not the onNull value), a non-date → the
// CodeConvertToDate (16006) error. The non-year format renders every date-coercible operand (no 18537). The same
// spec serves all 3 runs.
func genDateToStringRegionSpec(*rapid.T) bson.D {
	return bD(bE("r", bD(bE("$dateToString", bD(bE("date", "$a"), bE("format", "%H:%M:%S.%L"))))))
}

// --- $dateToString: the agreement run's mixed corpus + spec generators ---

// genDateToStringDoc / genDateToStringSpec feed TestDiffDateToStringAgreement (the format incl. %Y and its 18537
// out-of-range error / onNull / timezone / format-shape space the region runs hold at a non-year format).
func genDateToStringDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	switch rapid.IntRange(0, 6).Draw(t, "dk") {
	case 0:
		d.Set("d", value.Null{})
	case 1:
		// missing date
	case 2:
		d.Set("d", value.Str("x")) // non-date → 16006
	case 3:
		d.Set("d", value.Datetime(rapid.Int64Range(253402300800000, 290000000000000).Draw(t, "far"))) // year ≥10000 → 18537
	default:
		d.Set("d", value.Datetime(rapid.Int64Range(dateTZ1990, dateTZ2200).Draw(t, "d")))
	}
	if v := genDateTZFieldV(t); !value.IsMissing(v) {
		d.Set("tz", v)
	}
	return mustRawDoc(d)
}

func genDateToStringSpec(t *rapid.T) bson.D {
	args := bson.D{bE("date", rapid.SampledFrom([]any{"$d", "$nope"}).Draw(t, "dop"))}
	switch rapid.IntRange(0, 4).Draw(t, "fk") { // format: random string / null / non-string / absent
	case 0, 1, 2:
		n := rapid.IntRange(0, 6).Draw(t, "flen")
		var f string
		for i := 0; i < n; i++ {
			f += rapid.SampledFrom(d2sSpecifiers).Draw(t, "fs")
		}
		args = append(args, bE("format", f))
	case 3:
		args = append(args, bE("format", nil))
	}
	if rapid.Bool().Draw(t, "htz") {
		args = append(args, bE("timezone", rapid.SampledFrom(d2sZones).Draw(t, "tz")))
	}
	if rapid.Bool().Draw(t, "honnull") {
		args = append(args, bE("onNull", rapid.SampledFrom([]any{"N/A", int32(7), nil}).Draw(t, "on")))
	}
	return bD(bE("r", bD(bE("$dateToString", args))))
}

// TestDiffDateToStringAgreement is $dateToString's agreement differential (regions ⊥ agreement, domain-algebra.md
// §6): the full format (incl. %Y and its 18537 out-of-range error) / onNull / timezone / format-shape space over a
// mixed date/non-date/null corpus (genDateToStringDoc), asserting both backends agree on the outcome (a byteExact
// rendered string or the same rejection code) — restoring the format/onNull/tz coverage the per-outcome region
// runs hold at a non-year format. Compared byteExact: the result is a string, never a constructed document.
func TestDiffDateToStringAgreement(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	trial := projectTrial(6, false, genDateToStringDoc, genDateToStringSpec, bsoncompare.ByteExact())
	rapid.Check(t, func(t *rapid.T) {
		runTrial(t, b, coll, trial)
	})
}
