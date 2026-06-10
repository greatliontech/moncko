//go:build conformance

package conformance

import (
	"math"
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
// non-overflowing date window (genDateValueDateV) to keep this a byteExact-SUCCESS region: date arithmetic on
// an extreme Datetime overflows the representable range and ERRORS on both backends (a both-error outcome,
// exercised by TestDiffDateArithOverflow, not a success operand). The null and error sources reuse dateExtract's
// (a nullish/non-date operand short-circuits before any arithmetic, so they carry no overflow exposure).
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

// --- date-arithmetic overflow agreement (regions ⊥ agreement) ---

// genDateOverflowMillis draws Datetime millis at and near the int64 boundary (and mid-range), where date
// arithmetic overflows mongod's representable range. The run exercises BOTH the overflow outcome (both backends
// error, same code) and the non-overflow boundary (both byteExact) — which the per-outcome dateValue "date"
// success region deliberately excludes (its source genDateValueDateV stays in the non-overflowing window to keep
// it an honest byteExact-SUCCESS region; overflow is a both-error outcome, so it lives here in the agreement run).
//
// Operands are EXACT-SECOND multiples: at a SUB-second NEGATIVE millis within ~1s of the int64 floor/ceiling,
// moncko's floorDiv-based seconds and mongod's timelib seconds differ by one at the extreme, so the overflow
// boundary lands a hair apart (moncko a valid in-range Datetime, mongod 5166406) — a distinct ±1-second edge
// effect filed in docs/issues/date-extreme-subsecond-boundary.md, NOT the gross overflow this run pins (a
// day-magnitude result clears the int64 range by far more than that ±1000ms, so it agrees regardless). Second
// alignment (floor == trunc, usRemMs == 0) isolates this run to the gross overflow the guards address.
func genDateOverflowMillis(t *rapid.T, label string) int64 {
	secs := rapid.SampledFrom([]int64{
		math.MinInt64 / 1000, math.MaxInt64 / 1000,
		math.MinInt64/1000 + 1, math.MaxInt64/1000 - 1,
		math.MinInt64/1000 + 86400, math.MaxInt64/1000 - 86400, // ~1 day inside the boundary
		dateValueSafeMin / 1000, dateValueSafeMax / 1000, 0,
		rapid.Int64Range(math.MinInt64/1000, math.MaxInt64/1000).Draw(t, label+"rand"),
	}).Draw(t, label)
	return secs * 1000
}

// genDateOverflowDoc seeds {_id, d, e}: two near-boundary Datetimes — d is the operand under test, e the
// opposite endpoint for $dateDiff (so an extreme−extreme difference overflows the millisecond unit).
func genDateOverflowDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("d", value.Datetime(genDateOverflowMillis(t, "d")))
	d.Set("e", value.Datetime(genDateOverflowMillis(t, "e")))
	return mustRawDoc(d)
}

// dateOverflowUnits spans every unit (the calendar units overflow via dateAdd's re-expansion 5166406; the
// fixed units via truncateDateMillis 5439000/5439001; the millisecond unit via $dateDiff 5166308).
var dateOverflowUnits = []any{"year", "quarter", "month", "week", "day", "hour", "minute", "second", "millisecond"}

// dateOverflowZones are UTC / fixed offsets only — extreme dates reach years far outside the curated named-zone
// envelope (date-tz-snapshot), and offsets have no transitions, so the overflow boundary is exact at any instant.
var dateOverflowZones = []any{nil, "UTC", "+05:30", "-08:00"}

// genDateOverflowSpec applies one date operator to $d (with the opposite endpoint $e for $dateDiff) over an
// extreme unit/amount/binSize, so the result overflows the representable range and both backends must agree on
// the rejection code (or, off the boundary, the byteExact result). $dateAdd's amount stays within the per-unit
// dateAddMaxAmount range (a small ±1, or a wide-but-valid value) so the OVERFLOW guard (5166406) fires, not the
// amount-range guard (5976500) — both agree either way, but ±1 on an extreme date is the overflow case.
func genDateOverflowSpec(t *rapid.T) bson.D {
	unit := rapid.SampledFrom(dateOverflowUnits).Draw(t, "u")
	tz := rapid.SampledFrom(dateOverflowZones).Draw(t, "tz")
	withTz := func(args bson.D) bson.D {
		if tz != nil {
			args = append(args, bE("timezone", tz))
		}
		return args
	}
	switch rapid.IntRange(0, 3).Draw(t, "op") {
	case 0, 1:
		op := "$dateAdd"
		if rapid.Bool().Draw(t, "sub") {
			op = "$dateSubtract"
		}
		amount := rapid.SampledFrom([]any{int32(1), int32(-1), int64(1_000_000_000), int64(-1_000_000_000)}).Draw(t, "amt")
		return bD(bE("r", bD(bE(op, withTz(bson.D{bE("startDate", "$d"), bE("unit", unit), bE("amount", amount)})))))
	case 2:
		return bD(bE("r", bD(bE("$dateDiff", withTz(bson.D{bE("startDate", "$d"), bE("endDate", "$e"), bE("unit", unit)})))))
	default:
		// binSize: 1/5 (boundary via the date), plus a huge value that overflows binSize×millisPerUnit for a
		// FIXED unit (5439002) — calendar units cap binSize at 1e11 (5439006) before that multiply.
		binSize := rapid.SampledFrom([]any{int32(1), int64(5), int64(1_000_000_000_000_000_000)}).Draw(t, "bin")
		return bD(bE("r", bD(bE("$dateTrunc", withTz(bson.D{bE("date", "$d"), bE("unit", unit), bE("binSize", binSize)})))))
	}
}

// TestDiffDateArithOverflow is the date-arithmetic overflow agreement differential: it drives
// $dateAdd/$dateSubtract/$dateDiff/$dateTrunc over near-int64-boundary Datetimes and
// asserts both backends agree on the outcome — the same overflow rejection code (5166406 / 5166308 / 5439000 /
// 5439001 / 5439002) where the result leaves the representable range, or the same byteExact result off the
// boundary. Pre-fix moncko silently wrapped (a wrong Datetime) where mongod errors; this pins the parity.
func TestDiffDateArithOverflow(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	trial := projectTrial(6, false, genDateOverflowDoc, genDateOverflowSpec, bsoncompare.ByteExact())
	rapid.Check(t, func(t *rapid.T) {
		runTrial(t, b, coll, trial)
	})
}
