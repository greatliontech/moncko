package expr

import (
	"strings"
	"time"
	_ "time/tzdata" // embed the IANA tz database so zone resolution is host-independent

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// date.go — the date component extractors (DateExpressionAcceptingTimeZone, expression.h v8.0):
// $year $month $dayOfMonth $hour $minute $second $millisecond $dayOfWeek $dayOfYear $week
// $isoDayOfWeek $isoWeek $isoWeekYear. Each takes a date argument (optionally inside a
// {date, timezone} object) and reports one calendar component. mongod evaluates these through
// timelib's UTC/local broken-down time; moncko computes the same with Go's time package.
//
// For the UTC zone the two are byte-identical across the entire int64-millis range — including year
// 0, year 10000, and the int64 extremes — so UTC needs no date-range curation. For a named/offset
// zone, the offset arithmetic is byte-exact and modern-range IANA offsets match the oracle; the
// residual gaps (pre-~1990 historical DST edges where Go's bundled tz snapshot differs from mongod's
// timelib bundle, and identifier-set membership at IANA-version boundaries) are tracked in
// docs/issues/date-tz-snapshot.md and bounded by the differential's curated zone/date envelope.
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

// parseUtcOffset is TimeZoneDatabase::parseUtcOffset verbatim: a UTC offset spelled ±HH, ±HHMM, or
// ±HH:MM (digits only, exact lengths), returned as a signed second count. Minutes/hours are NOT
// range-checked (matching mongod): "+0560" is 5h60m and "+99:99" is 99h99m. Any other shape is not an
// offset.
func parseUtcOffset(spec string) (int, bool) {
	if spec == "" || (spec[0] != '+' && spec[0] != '-') {
		return 0, false
	}
	bias := 1
	if spec[0] == '-' {
		bias = -1
	}
	allDigits := func(s string) bool {
		for i := 0; i < len(s); i++ {
			if s[i] < '0' || s[i] > '9' {
				return false
			}
		}
		return len(s) > 0
	}
	switch {
	case len(spec) == 3 && allDigits(spec[1:3]): // ±HH
		h := int(spec[1]-'0')*10 + int(spec[2]-'0')
		return bias * h * 3600, true
	case len(spec) == 5 && allDigits(spec[1:5]): // ±HHMM
		v := int(spec[1]-'0')*1000 + int(spec[2]-'0')*100 + int(spec[3]-'0')*10 + int(spec[4]-'0')
		return bias*(v/100)*3600 + bias*(v%100)*60, true
	case len(spec) == 6 && allDigits(spec[1:3]) && spec[3] == ':' && allDigits(spec[4:6]): // ±HH:MM
		h := int(spec[1]-'0')*10 + int(spec[2]-'0')
		m := int(spec[4]-'0')*10 + int(spec[5]-'0')
		return bias*h*3600 + bias*m*60, true
	}
	return 0, false
}

// resolveTimeZone is TimeZoneDatabase::getTimeZone: a UTC-offset spec or a named IANA zone, else the
// 40485 error. Go's time.LoadLocation has non-timelib special cases — "" → UTC and "Local" → the host
// zone — which mongod rejects, so they are guarded to 40485 to keep resolution host-independent.
func resolveTimeZone(id string) (*time.Location, error) {
	if off, ok := parseUtcOffset(id); ok {
		return time.FixedZone(id, off), nil
	}
	if id == "" || id == "Local" {
		return nil, mongoerr.Newf(mongoerr.CodeBadTimeZone, "unrecognized time zone identifier: \"%s\"", id)
	}
	loc, err := time.LoadLocation(id)
	if err != nil {
		return nil, mongoerr.Newf(mongoerr.CodeBadTimeZone, "unrecognized time zone identifier: \"%s\"", id)
	}
	return loc, nil
}

// dateExtractExpr is one date component operator: a date argument, an optional timezone argument, and
// the component function. With no timezone argument the zone is UTC. A constant timezone is resolved
// once at Optimize (so a bad constant zone errors at parse, like mongod's optimize-time resolution),
// captured in the tzConst* fields; a dynamic timezone is resolved per Eval.
type dateExtractExpr struct {
	op   string
	fn   dateComponent
	date Expr
	tz   Expr // nil if no timezone argument was given

	tzConstResolved bool           // tz was a constant and has been resolved at Optimize
	tzConstLoc      *time.Location // the resolved constant zone (nil when tzConstNullish)
	tzConstNullish  bool           // the constant timezone evaluated to nullish → result is null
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
	loc, null, err := e.resolveZone(ctx)
	if err != nil {
		return nil, err
	}
	if null {
		return value.Null{}, nil // a nullish timezone yields null (mongod's makeTimeZone → none)
	}
	return e.fn(time.UnixMilli(millis).In(loc), millis), nil
}

// resolveZone returns the target zone for this evaluation. (UTC if no timezone; the pre-resolved
// constant zone; else the per-eval dynamic resolution.) The bool reports a nullish timezone (→ null).
func (e *dateExtractExpr) resolveZone(ctx *EvalCtx) (*time.Location, bool, error) {
	switch {
	case e.tz == nil:
		return time.UTC, false, nil
	case e.tzConstResolved:
		return e.tzConstLoc, e.tzConstNullish, nil
	default:
		tv, err := e.tz.Eval(ctx)
		if err != nil {
			return nil, false, err
		}
		return resolveZoneValue(e.op, tv)
	}
}

// resolveZoneValue maps an evaluated timezone value to a zone: nullish → null result; a non-string is
// the 40533 error; a string resolves via resolveTimeZone (40485 if unrecognized). This is mongod's
// makeTimeZone body.
func resolveZoneValue(op string, tv value.Value) (*time.Location, bool, error) {
	if isNullish(tv) {
		return nil, true, nil
	}
	s, ok := tv.(value.Str)
	if !ok {
		return nil, false, mongoerr.Newf(mongoerr.CodeTimeZoneType,
			"%s requires a string for the timezone argument, but was given a %s", op, typeName(tv))
	}
	loc, err := resolveTimeZone(string(s))
	if err != nil {
		return nil, false, err
	}
	return loc, false, nil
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
		// A constant timezone is resolved once, here, so a bad constant zone (40485) or a non-string
		// constant (40533) surfaces at parse — matching mongod resolving _parsedTimeZone in optimize
		// (and so erroring even over an empty collection).
		if c, ok := e.tz.(*constant); ok {
			loc, null, err := resolveZoneValue(e.op, c.v)
			if err != nil {
				return nil, err
			}
			e.tzConstResolved, e.tzConstLoc, e.tzConstNullish = true, loc, null
		}
	}
	// Fold to a constant when the date is constant and the timezone is absent or constant
	// (DateExpressionAcceptingTimeZone::optimize's all-null-or-constant case); surfaces a constant
	// date's type error at parse.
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
