//go:build conformance

package mongotest

import (
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// The date corpus + spec generators that regionRunGens binds to the dateValue (dateToParts/dateMath),
// dateFromParts, and dateToString runs of TestDiffRegions — all on the byteExact "date" region. Each was the
// inline corpus/spec of a former per-family driver; the shape is standard (the doc fills field paths the spec
// references — no input-coupling), so they fold into the generic driver.

// --- $dateToParts (dateValue / dateToParts run) ---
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

// --- $dateAdd/$dateSubtract/$dateDiff/$dateTrunc (dateValue / dateMath run) ---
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

// --- $dateFromParts (dateFromParts run) ---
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

// --- $dateToString (dateToString run) ---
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
