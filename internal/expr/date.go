package expr

import (
	"strings"
	"time"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// date.go — the date component extractors (DateExpressionAcceptingTimeZone, expression.h v8.0):
// $year $month $dayOfMonth $hour $minute $second $millisecond $dayOfWeek $dayOfYear $week
// $isoDayOfWeek $isoWeek $isoWeekYear. Each takes a date argument (optionally inside a
// {date, timezone} object) and reports one calendar component. mongod evaluates these through
// timelib's UTC/local broken-down time; moncko computes the same with Go's time package. For the UTC
// zone the two are byte-identical across the entire int64-millis range — including year 0, year
// 10000, and the int64 extremes — so the differential needs no date-range curation (verified directly
// against the mongo:8.0 oracle). This chunk implements the UTC zone only — a specified timezone
// loud-fails Unimplemented until the fixed-offset / IANA resolver lands (the next chunk).
//
// Result types match mongod exactly: every component is a 32-bit int (Value(int) → NumberInt)
// EXCEPT $isoWeekYear, whose TimeZone::isoYear returns long long → NumberLong.

// --- the broken-down components, computed against a time.Time already in the target zone ---
//
// These mirror date_time_support.cpp's TimeZone methods one-to-one:
//   - dayOfWeek = timelib_day_of_week (0=Sun..6=Sat) + 1   → [1,7], Sunday=1
//   - dayOfYear = timelib_day_of_year (0-based) + 1         → [1,366]
//   - isoDayOfWeek = timelib_iso_day_of_week               → [1,7], Monday=1..Sunday=7
//   - week = the Sunday-based US week number (the exact integer formula below)
//   - isoWeek / isoYear = timelib_isoweek_from_date (ISO 8601)
// Go's time.Weekday (Sun=0), YearDay (1-based) and ISOWeek (ISO 8601) line up with each.

func dpDayOfWeek(t time.Time) int { return int(t.Weekday()) + 1 } // Sunday=1 .. Saturday=7

func dpIsoDayOfWeek(t time.Time) int {
	if wd := int(t.Weekday()); wd != 0 {
		return wd // Monday=1 .. Saturday=6
	}
	return 7 // Go's Sunday=0 → ISO Sunday=7
}

// dpWeek is TimeZone::week verbatim: the one-based index of the week of the previous Sunday,
// computed via the next Sunday's zero-based week (date_time_support.cpp). nextSunday is always in
// [1,372], so the truncating division matches C++.
func dpWeek(t time.Time) int {
	weekDay := dpDayOfWeek(t)
	yearDay := t.YearDay()
	prevSundayDayOfYear := yearDay - weekDay       // may be negative
	nextSundayDayOfYear := prevSundayDayOfYear + 7 // positive
	return nextSundayDayOfYear / 7
}

// dpMillisecond is TimeZone::DateParts' millisecond: the in-second remainder taken from the raw
// epoch millis (NOT the broken-down time), wrapped into [0,999] for pre-1970 negative millis.
func dpMillisecond(millis int64) int {
	ms := millis % 1000
	if ms < 0 {
		ms += 1000
	}
	return int(ms)
}

// dateComponent is the per-operator extraction, applied to the zone-local time and the raw millis.
type dateComponent func(t time.Time, millis int64) value.Value

var dateComponents = map[string]dateComponent{
	"$year":         func(t time.Time, _ int64) value.Value { return value.Int32(int32(t.Year())) },
	"$month":        func(t time.Time, _ int64) value.Value { return value.Int32(int32(t.Month())) },
	"$dayOfMonth":   func(t time.Time, _ int64) value.Value { return value.Int32(int32(t.Day())) },
	"$hour":         func(t time.Time, _ int64) value.Value { return value.Int32(int32(t.Hour())) },
	"$minute":       func(t time.Time, _ int64) value.Value { return value.Int32(int32(t.Minute())) },
	"$second":       func(t time.Time, _ int64) value.Value { return value.Int32(int32(t.Second())) },
	"$millisecond":  func(_ time.Time, ms int64) value.Value { return value.Int32(int32(dpMillisecond(ms))) },
	"$dayOfWeek":    func(t time.Time, _ int64) value.Value { return value.Int32(int32(dpDayOfWeek(t))) },
	"$dayOfYear":    func(t time.Time, _ int64) value.Value { return value.Int32(int32(t.YearDay())) },
	"$week":         func(t time.Time, _ int64) value.Value { return value.Int32(int32(dpWeek(t))) },
	"$isoDayOfWeek": func(t time.Time, _ int64) value.Value { return value.Int32(int32(dpIsoDayOfWeek(t))) },
	"$isoWeek":      func(t time.Time, _ int64) value.Value { _, w := t.ISOWeek(); return value.Int32(int32(w)) },
	// $isoWeekYear alone reports a NumberLong (TimeZone::isoYear returns long long).
	"$isoWeekYear": func(t time.Time, _ int64) value.Value { y, _ := t.ISOWeek(); return value.Int64(int64(y)) },
}

// coerceToDateMillis is Value::coerceToDate (value.cpp): Date → itself; Timestamp → secs*1000;
// ObjectID → its embedded timestamp (a signed big-endian int32 of seconds) *1000; anything else
// (after the caller's nullish short-circuit) is the 16006 type error.
func coerceToDateMillis(v value.Value) (int64, error) {
	switch x := v.(type) {
	case value.Datetime:
		return int64(x), nil
	case value.Timestamp:
		return int64(x.T) * 1000, nil
	case value.ObjectID:
		secs := int32(uint32(x[0])<<24 | uint32(x[1])<<16 | uint32(x[2])<<8 | uint32(x[3]))
		return int64(secs) * 1000, nil
	default:
		return 0, mongoerr.Newf(mongoerr.CodeConvertToDate,
			"can't convert from BSON type %s to Date", typeName(v))
	}
}

// dateExtractExpr is one date component operator: a date argument, an optional timezone argument,
// and the component function. With no timezone the zone is UTC.
type dateExtractExpr struct {
	op   string
	fn   dateComponent
	date Expr
	tz   Expr // nil if no timezone argument was given
}

func (*dateExtractExpr) isExpr() {}

func (e *dateExtractExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	dv, err := e.date.Eval(ctx)
	if err != nil {
		return nil, err
	}
	if isNullish(dv) {
		return value.Null{}, nil // mongod short-circuits a nullish date to null before coercion
	}
	millis, err := coerceToDateMillis(dv)
	if err != nil {
		return nil, err
	}
	if e.tz != nil {
		// Fixed-offset and IANA timezones land in the next chunk; loud-fail until then rather than
		// silently treating a specified zone as UTC (which would be a wrong result).
		return nil, mongoerr.Unimplemented(e.op + " with a timezone argument")
	}
	return e.fn(time.UnixMilli(millis).UTC(), millis), nil
}

func (e *dateExtractExpr) Optimize() (Expr, error) {
	de, err := e.date.Optimize()
	if err != nil {
		return nil, err
	}
	e.date = de
	if e.tz != nil {
		tze, err := e.tz.Optimize()
		if err != nil {
			return nil, err
		}
		e.tz = tze
	}
	// Fold to a constant when every argument is constant (DateExpressionAcceptingTimeZone::optimize's
	// all-null-or-constant case); surfaces a constant date's type error — or the timezone loud-fail —
	// at parse time.
	if isConst(e.date) && (e.tz == nil || isConst(e.tz)) {
		v, err := e.Eval(&EvalCtx{Root: value.NewDocument()})
		if err != nil {
			return nil, err
		}
		return &constant{v}, nil
	}
	return e, nil
}

// parseDateExtract parses a date component operator in any of its argument shapes
// (DateExpressionAcceptingTimeZone::parse): the {date, timezone} object, a single-element array, a
// bare date expression, or an embedded operator object ({$op: {$add: …}}) treated as the date.
func parseDateExtract(op string) func(bson.RawValue, *parseCtx) (Expr, error) {
	fn := dateComponents[op]
	return func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
		var dateRV, tzRV bson.RawValue
		haveDate, haveTZ := false, false

		switch rv.Type {
		case bson.TypeEmbeddedDocument:
			doc, _ := rv.DocumentOK()
			elems, err := bson.Raw(doc).Elements()
			if err != nil {
				return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed date operator object")
			}
			if len(elems) > 0 && strings.HasPrefix(elems[0].Key(), "$") {
				// An operator object ({$add: …}) is itself the date expression.
				dateRV, haveDate = rv, true
			} else {
				// The {date, timezone} options form (also the empty-object case → missing date).
				for _, el := range elems {
					switch el.Key() {
					case "date":
						dateRV, haveDate = el.Value(), true
					case "timezone":
						tzRV, haveTZ = el.Value(), true
					default:
						return nil, mongoerr.Newf(mongoerr.CodeDateUnknownOption,
							"unrecognized option to %s: \"%s\"", op, el.Key())
					}
				}
				if !haveDate {
					return nil, mongoerr.Newf(mongoerr.CodeDateMissingDate,
						"missing 'date' argument to %s", op)
				}
			}
		case bson.TypeArray:
			arr, _ := rv.ArrayOK()
			elems, err := bson.Raw(arr).Elements()
			if err != nil {
				return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed date operator array")
			}
			if len(elems) != 1 {
				return nil, mongoerr.Newf(mongoerr.CodeDateArrayArity,
					"%s accepts exactly one argument if given an array, but was given %d", op, len(elems))
			}
			dateRV, haveDate = elems[0].Value(), true
		default:
			dateRV, haveDate = rv, true
		}

		dateE, err := parseOperand(dateRV, pc)
		if err != nil {
			return nil, err
		}
		var tzE Expr
		if haveTZ {
			if tzE, err = parseOperand(tzRV, pc); err != nil {
				return nil, err
			}
		}
		return &dateExtractExpr{op: op, fn: fn, date: dateE, tz: tzE}, nil
	}
}
