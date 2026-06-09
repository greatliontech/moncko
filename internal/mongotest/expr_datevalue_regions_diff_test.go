//go:build conformance

package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/bsoncompare"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// --- dateValue ($dateToParts + date arithmetic): honest per-outcome region runs (date / null / non-date error) ---

// The three region corpora DERIVE the date operand field "a" from the per-region source (genDateValueDateV — a
// NON-OVERFLOWING Datetime / Timestamp / ObjectID; genStrNullishV — null/missing; genNonDateV — a non-date
// non-nullish value), so the corpus cannot drift from the region's Domain claim (domain-algebra.md §5). Every
// other argument is held valid so $a alone drives the outcome. The success operand is bounded to the
// non-overflowing date window (genDateValueDateV) because date arithmetic overflows mongod's range on extreme
// Datetimes while moncko silently wraps (docs/issues/date-arith-overflow.md) — the date-arithmetic success
// region's §3.1 true edge; the null and error sources reuse dateExtract's (a nullish/non-date operand short-
// circuits before any arithmetic, so they carry no overflow exposure).
func genDateValueSuccessDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genDateValueDateV, "a")
}
func genDateValueNullDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genStrNullishV, "a")
}
func genDateValueErrorDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genNonDateV, "a")
}

// genDateValueRegionSpec applies one of the single-date-operand date operators to the date operand $a, with EVERY
// other argument held at a valid constant — so $a alone drives the outcome: a date-coercible operand → the
// byteExact result, nullish → null, a non-date → the per-op coercion error. The held args are REQUIRED to be
// valid: each atom evaluates them before the date coercibility check, so a nullish other-arg would short-circuit a
// non-date operand to null instead of the error (datemath.go / date.go). $dateDiff's endDate is held at a valid
// constant date ({$toDate: 0}) so the startDate operand alone drives the outcome. The same spec serves all 3 runs.
func genDateValueRegionSpec(t *rapid.T) bson.D {
	switch rapid.SampledFrom(dateValueExprOps).Draw(t, "dvOp") {
	case "$dateToParts":
		return bD(bE("r", bD(bE("$dateToParts", bD(bE("date", "$a"))))))
	case "$dateAdd":
		return bD(bE("r", bD(bE("$dateAdd", bD(bE("startDate", "$a"), bE("unit", "day"), bE("amount", int32(1)))))))
	case "$dateSubtract":
		return bD(bE("r", bD(bE("$dateSubtract", bD(bE("startDate", "$a"), bE("unit", "day"), bE("amount", int32(1)))))))
	case "$dateDiff":
		return bD(bE("r", bD(bE("$dateDiff", bD(bE("startDate", "$a"), bE("endDate", bD(bE("$toDate", int64(0)))), bE("unit", "day"))))))
	default: // $dateTrunc
		return bD(bE("r", bD(bE("$dateTrunc", bD(bE("date", "$a"), bE("unit", "day"))))))
	}
}

// --- dateValue: the agreement runs' mixed corpus + spec generators ---

// genDateToPartsDoc / genDateToPartsSpec feed TestDiffDateToPartsAgreement (the timezone / iso8601 / arg-shape /
// 40520/40522/40524 parse-error space the region runs hold at {date: $a}).
func genDateToPartsDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	if rapid.IntRange(0, 5).Draw(t, "p_d") != 0 {
		d.Set("d", genDatePartsDateV(t))
	}
	if v := genDateTZFieldV(t); !value.IsMissing(v) {
		d.Set("tz", v)
	}
	switch rapid.IntRange(0, 4).Draw(t, "p_flag") {
	case 0:
		d.Set("flag", value.Bool(rapid.Bool().Draw(t, "fb")))
	case 1:
		d.Set("flag", value.Null{})
	case 2:
		d.Set("flag", value.Int32(7))
	}
	return mustRawDoc(d)
}

func genDateToPartsSpec(t *rapid.T) bson.D {
	// A valid {date, [timezone], [iso8601]} object, or a parse-error form.
	var arg any
	switch rapid.IntRange(0, 9).Draw(t, "shape") {
	case 0:
		arg = "notanobject" // 40524
	case 1:
		arg = bD(bE("timezone", "UTC")) // 40522 missing date
	case 2:
		arg = bD(bE("date", "$d"), bE("bogus", int32(1))) // 40520
	default:
		fields := bson.D{bE("date", rapid.SampledFrom([]string{"$d", "$nope", "$$ROOT"}).Draw(t, "dop"))}
		if rapid.Bool().Draw(t, "havetz") {
			fields = append(fields, bE("timezone", genDateTZArg(t)))
		}
		if rapid.Bool().Draw(t, "haveiso") {
			fields = append(fields, bE("iso8601", genIso8601Arg(t)))
		}
		arg = fields
	}
	return bD(bE("r", bD(bE("$dateToParts", arg))))
}

// genDateMathDoc / genDateMathSpec feed TestDiffDateMathAgreement (the unit / amount / endDate / timezone /
// binSize / startOfWeek / required-arg space the region runs hold at valid constants).
func genDateMathDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("d", value.Datetime(rapid.Int64Range(dateTZ1990, dateTZ2200).Draw(t, "docd")))
	d.Set("amt", value.Int64(rapid.Int64Range(-4000, 4000).Draw(t, "docamt")))
	if v := genDateTZFieldV(t); !value.IsMissing(v) {
		d.Set("tz", v)
	}
	return mustRawDoc(d)
}

func genDateMathSpec(t *rapid.T) bson.D {
	var expr bson.D
	switch rapid.IntRange(0, 3).Draw(t, "op") {
	case 0, 1:
		op := "$dateAdd"
		if rapid.Bool().Draw(t, "sub") {
			op = "$dateSubtract"
		}
		args := bson.D{
			bE("startDate", genDateMathDate(t, "sd")),
			bE("unit", rapid.SampledFrom(dateMathUnits).Draw(t, "u")),
			bE("amount", genDateAmount(t)),
		}
		if rapid.Bool().Draw(t, "htz") {
			args = append(args, bE("timezone", rapid.SampledFrom(dateMathSafeZones).Draw(t, "tz")))
		}
		if rapid.IntRange(0, 9).Draw(t, "drop") == 0 { // occasionally drop a required arg / add unknown
			args = args[:rapid.IntRange(0, len(args)).Draw(t, "n")]
		}
		expr = bD(bE(op, args))
	case 2:
		args := bson.D{
			bE("startDate", genDateMathDate(t, "sd")),
			bE("endDate", genDateMathDate(t, "ed")),
			bE("unit", rapid.SampledFrom(dateMathUnits).Draw(t, "u")),
		}
		if rapid.Bool().Draw(t, "htz") {
			args = append(args, bE("timezone", rapid.SampledFrom(dateMathZones).Draw(t, "tz")))
		}
		if rapid.Bool().Draw(t, "hsow") {
			args = append(args, bE("startOfWeek", rapid.SampledFrom(dateMathSOW).Draw(t, "sow")))
		}
		expr = bD(bE("$dateDiff", args))
	default:
		args := bson.D{
			bE("date", genDateMathDate(t, "dd")),
			bE("unit", rapid.SampledFrom(dateMathUnits).Draw(t, "u")),
		}
		if rapid.Bool().Draw(t, "hbin") {
			args = append(args, bE("binSize", rapid.SampledFrom([]any{int32(1), int32(5), int32(0), int32(-3), int64(15), 2.5, nil, "$amt"}).Draw(t, "bin")))
		}
		if rapid.Bool().Draw(t, "htz") {
			args = append(args, bE("timezone", rapid.SampledFrom(dateMathSafeZones).Draw(t, "tz")))
		}
		if rapid.Bool().Draw(t, "hsow") {
			args = append(args, bE("startOfWeek", rapid.SampledFrom(dateMathSOW).Draw(t, "sow")))
		}
		expr = bD(bE("$dateTrunc", args))
	}
	return bD(bE("r", expr))
}

// TestDiffDateToPartsAgreement / TestDiffDateMathAgreement are dateValue's agreement differentials (regions ⊥
// agreement, domain-algebra.md §6): the full timezone / iso8601 / unit / amount / endDate / binSize / startOfWeek
// / arg-shape / parse-error space the per-outcome region runs hold at valid constants, asserting both backends
// agree on the outcome (a byteExact result — a {year,…} document, a Date, or a NumberLong — or the same rejection
// code). Compared byteExact: $dateToParts's document field order is fixed and matches mongod's; the arithmetic
// results are scalars.
func TestDiffDateToPartsAgreement(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	trial := projectTrial(6, false, genDateToPartsDoc, genDateToPartsSpec, bsoncompare.ByteExact())
	rapid.Check(t, func(t *rapid.T) {
		runTrial(t, b, coll, trial)
	})
}

func TestDiffDateMathAgreement(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	trial := projectTrial(6, false, genDateMathDoc, genDateMathSpec, bsoncompare.ByteExact())
	rapid.Check(t, func(t *rapid.T) {
		runTrial(t, b, coll, trial)
	})
}
