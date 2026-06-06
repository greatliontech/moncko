//go:build conformance

package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// TestDiffDateToPartsRegions drives $dateToParts per region from the spine (docs/design/surface.md §11.5):
// the single byteExact "date" region (dateValueKinds). It replaces the deleted TestDiffDateToPartsRapid —
// decomposition over Date/Timestamp/ObjectID/non-date/null inputs, constant/dynamic named-or-offset
// timezones and the iso8601 flag, must agree byte-for-byte (the {year,…}/{isoWeekYear,…} document, nullish →
// null, 16006/40517/40485/40521 and the 40520/40522/40524 parse errors). Dates are modern-range so named
// zones are byte-exact (docs/issues/date-tz-snapshot.md).
func TestDiffDateToPartsRegions(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	region, ok := regionByName(catalogue.DateValuePartitions()["$dateToParts"], "date")
	if !ok {
		t.Fatal("date-value region \"date\" not declared")
	}
	spec := compareSpecForRegion(t, region)
	t.Run("date", func(t *testing.T) {
		rapid.Check(t, func(t *rapid.T) {
			clearColl(t, b, coll)
			ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
			docs := make([]bson.Raw, ndocs)
			for i := range docs {
				d := value.NewDocument()
				d.Set("_id", value.Int32(int32(i)))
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
				raw, err := d.ToRaw()
				if err != nil {
					panic(err)
				}
				docs[i] = raw
			}
			insertBoth(t, b, coll, docs)

			// Build the argument: a valid {date, [timezone], [iso8601]} object, or a parse-error form.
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
			pipeline := bson.A{
				bD(bE("$sort", bD(bE("_id", 1)))),
				bD(bE("$project", bD(bE("r", bD(bE("$dateToParts", arg)))))),
			}
			cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
			compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), spec)
		})
	})
}

// TestDiffDateFromPartsRegions drives $dateFromParts per region from the spine (§11.5): the single byteExact
// "date" region (numericKinds — the part-value domain). It replaces the deleted TestDiffDateFromPartsRapid —
// natural and ISO construction with rollover, the int16 part bounds (31034), the [1,9999] year bounds
// (40523/31095), non-integral parts (40515), natural/ISO mixing (40489/40525/40516), nullish propagation,
// and a UTC/offset timezone — byte-for-byte. Timezones are DST-free here; named DST zones are covered by the
// supplementary TestDiffDateFromPartsTZRapid.
func TestDiffDateFromPartsRegions(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	region, ok := regionByName(catalogue.DateFromPartsPartitions()["$dateFromParts"], "date")
	if !ok {
		t.Fatal("date-from-parts region \"date\" not declared")
	}
	spec := compareSpecForRegion(t, region)
	t.Run("date", func(t *testing.T) {
		rapid.Check(t, func(t *rapid.T) {
			clearColl(t, b, coll)
			d := value.NewDocument()
			d.Set("_id", value.Int32(0))
			switch rapid.IntRange(0, 3).Draw(t, "tzf") {
			case 0:
				d.Set("tz", value.Str(rapid.SampledFrom([]string{"UTC", "+05:30", "-08:00", "Bogus/Z"}).Draw(t, "tzfs")))
			case 1:
				d.Set("tz", value.Null{})
			case 2:
				d.Set("tz", value.Int32(5))
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			insertBoth(t, b, coll, []bson.Raw{raw})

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

			expr := bD(bE("$dateFromParts", fields))
			pipeline := bson.A{bD(bE("$sort", bD(bE("_id", 1)))), bD(bE("$project", bD(bE("r", expr))))}
			cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
			compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), spec)
		})
	})
}

// TestDiffDateMathRegions drives the date arithmetic ($dateAdd/$dateSubtract/$dateDiff/$dateTrunc) per region
// from the spine (§11.5): the same single byteExact "date" region as $dateToParts. It replaces the deleted
// TestDiffDateMathRapid — the computed date/diff (a NumberLong for $dateDiff, a Date for the others), nullish
// propagation, and the parse/eval error codes — byte-for-byte over modern dates and the curated zone set.
func TestDiffDateMathRegions(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	region, ok := regionByName(catalogue.DateValuePartitions()["$dateAdd"], "date")
	if !ok {
		t.Fatal("date-value region \"date\" not declared")
	}
	spec := compareSpecForRegion(t, region)
	t.Run("date", func(t *testing.T) {
		rapid.Check(t, func(t *rapid.T) {
			clearColl(t, b, coll)
			d := value.NewDocument()
			d.Set("_id", value.Int32(0))
			d.Set("d", value.Datetime(rapid.Int64Range(dateTZ1990, dateTZ2200).Draw(t, "docd")))
			d.Set("amt", value.Int64(rapid.Int64Range(-4000, 4000).Draw(t, "docamt")))
			if v := genDateTZFieldV(t); !value.IsMissing(v) {
				d.Set("tz", v)
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			insertBoth(t, b, coll, []bson.Raw{raw})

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
			pipeline := bson.A{bD(bE("$sort", bD(bE("_id", 1)))), bD(bE("$project", bD(bE("r", expr))))}
			cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
			compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), spec)
		})
	})
}

// TestDiffDateToStringRegions drives $dateToString per region from the spine (§11.5): the single byteExact
// "date" region (dateToStringKinds). It replaces the deleted TestDiffDateToStringRapid — the rendered string,
// the default-format "Z" suffix, nullish/onNull handling, the 18533/18535/18536 format errors, 18537
// out-of-range, 16006 non-date, and the timezone errors — byte-for-byte over modern (and occasional far)
// dates and the UTC/named/offset zones.
func TestDiffDateToStringRegions(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	region, ok := regionByName(catalogue.DateToStringPartitions()["$dateToString"], "date")
	if !ok {
		t.Fatal("date-to-string region \"date\" not declared")
	}
	spec := compareSpecForRegion(t, region)
	t.Run("date", func(t *testing.T) {
		rapid.Check(t, func(t *rapid.T) {
			clearColl(t, b, coll)
			d := value.NewDocument()
			d.Set("_id", value.Int32(0))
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
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			insertBoth(t, b, coll, []bson.Raw{raw})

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
			expr := bD(bE("$dateToString", args))
			cmd := bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$sort", bD(bE("_id", 1)))), bD(bE("$project", bD(bE("r", expr))))}), bE("cursor", bD()))
			compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), spec)
		})
	})
}
