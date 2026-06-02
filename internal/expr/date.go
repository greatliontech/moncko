package expr

import (
	"math"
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
// zone — which mongod rejects, so they are guarded to 40485 to keep resolution host-independent. The
// isUtc return is mongod's TimeZone::isUtcZone (the default $dateToString format appends "Z" only for
// it): true for "UTC" and a zero-offset UTC-offset spec, but false for a named zone (even GMT/Etc/UTC).
func resolveTimeZone(id string) (loc *time.Location, isUtc bool, err error) {
	if off, ok := parseUtcOffset(id); ok {
		return time.FixedZone(id, off), off == 0, nil
	}
	if id == "" || id == "Local" {
		return nil, false, mongoerr.Newf(mongoerr.CodeBadTimeZone, "unrecognized time zone identifier: \"%s\"", id)
	}
	if id == "UTC" { // mongod stores "UTC" as TimeZone{nullptr}, the canonical UTC zone
		return time.UTC, true, nil
	}
	loc, e := time.LoadLocation(id)
	if e != nil {
		return nil, false, mongoerr.Newf(mongoerr.CodeBadTimeZone, "unrecognized time zone identifier: \"%s\"", id)
	}
	return loc, false, nil
}

// tzArg is the optional timezone argument shared by the date operators. A constant timezone is
// resolved once at Optimize (so a bad constant zone errors at parse — matching mongod resolving
// _parsedTimeZone in optimize, and so erroring even over an empty collection); a dynamic timezone is
// resolved per Eval. The type-mismatch error code differs by operator family — 40533 for the
// component extractors (DateExpressionAcceptingTimeZone), 40517 for $dateToParts/$dateFromParts/
// $dateFromString — so it is carried here.
type tzArg struct {
	expr        Expr          // nil → UTC
	typeErrCode mongoerr.Code // 40533 or 40517
	op          string        // for the (non-contractual) error message

	constResolved bool           // expr was a constant and has been resolved at Optimize
	constLoc      *time.Location // the resolved constant zone (nil when constNullish)
	constIsUtc    bool           // the resolved constant zone is mongod's UTC zone
	constNullish  bool           // the constant timezone evaluated to nullish → result is null
}

func (z *tzArg) isConstFoldable() bool { return z.expr == nil || isConst(z.expr) }

// optimizeExpr optimizes the timezone sub-expression but does NOT resolve it. Resolution is deferred so
// that a whole-expression constant fold (whose evaluate may short-circuit to null on a nullish date or
// part before reaching the timezone) is not pre-empted by a constant-timezone error — matching mongod,
// which only pre-resolves the timezone (the isNullOrConstant branch) when the all-constant fold did not
// already collapse the node.
func (z *tzArg) optimizeExpr() error {
	if z.expr == nil {
		return nil
	}
	e, err := z.expr.Optimize()
	if err != nil {
		return err
	}
	z.expr = e
	return nil
}

// resolveConst pre-resolves a constant timezone (surfacing 40533/40517 or 40485 at parse), so a dynamic
// date with a constant zone resolves once. Called only when the node did not fold to a constant. It
// reports whether the constant timezone is nullish: mongod's optimize folds the WHOLE expression to
// null in that case (the isNullOrConstant(timezone) → const-null branch), pre-empting later eval-time
// validations — so the caller must return a constant null.
func (z *tzArg) resolveConst() (constNull bool, err error) {
	c, ok := z.expr.(*constant)
	if !ok {
		return false, nil
	}
	loc, isUtc, null, err := z.resolveValue(c.v)
	if err != nil {
		return false, err
	}
	z.constResolved, z.constLoc, z.constIsUtc, z.constNullish = true, loc, isUtc, null
	return null, nil
}

// resolve returns the target zone for an evaluation (UTC if no timezone; the pre-resolved constant
// zone; else the per-eval dynamic resolution). isUtc is mongod's isUtcZone; the null bool reports a
// nullish timezone (→ null result).
func (z *tzArg) resolve(ctx *EvalCtx) (loc *time.Location, isUtc, null bool, err error) {
	switch {
	case z.expr == nil:
		return time.UTC, true, false, nil
	case z.constResolved:
		return z.constLoc, z.constIsUtc, z.constNullish, nil
	default:
		tv, err := z.expr.Eval(ctx)
		if err != nil {
			return nil, false, false, err
		}
		return z.resolveValue(tv)
	}
}

// resolveValue maps an evaluated timezone value to a zone (mongod's makeTimeZone body): nullish → null
// result; a non-string is the type-mismatch error; a string resolves via resolveTimeZone (40485 if
// unrecognized).
func (z *tzArg) resolveValue(tv value.Value) (loc *time.Location, isUtc, null bool, err error) {
	if isNullish(tv) {
		return nil, false, true, nil
	}
	s, ok := tv.(value.Str)
	if !ok {
		return nil, false, false, mongoerr.Newf(z.typeErrCode,
			"%s requires a string for the timezone argument, but was given a %s", z.op, typeName(tv))
	}
	loc, isUtc, err = resolveTimeZone(string(s))
	if err != nil {
		return nil, false, false, err
	}
	return loc, isUtc, false, nil
}

// dateExtractExpr is one date component operator: a date argument, an optional timezone, and the
// component function. With no timezone the zone is UTC.
type dateExtractExpr struct {
	op   string
	fn   dateComponent
	date Expr
	tz   tzArg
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
	loc, _, null, err := e.tz.resolve(ctx)
	if err != nil {
		return nil, err
	}
	if null {
		return value.Null{}, nil // a nullish timezone yields null (mongod's makeTimeZone → none)
	}
	return e.fn(time.UnixMilli(millis).In(loc), millis), nil
}

func (e *dateExtractExpr) Optimize() (Expr, error) {
	de, err := e.date.Optimize()
	if err != nil {
		return nil, err
	}
	e.date = de
	if err := e.tz.optimizeExpr(); err != nil {
		return nil, err
	}
	// Fold to a constant when the date is constant and the timezone is absent or constant
	// (DateExpressionAcceptingTimeZone::optimize's all-null-or-constant case, tried FIRST so a nullish
	// constant date short-circuits to null before the timezone is resolved). Only if it does not fold
	// is a constant timezone pre-resolved (mongod's isNullOrConstant branch).
	if isConst(e.date) && e.tz.isConstFoldable() {
		v, err := e.Eval(&EvalCtx{Root: value.NewDocument()})
		if err != nil {
			return nil, err
		}
		return &constant{v}, nil
	}
	// Unlike the other date operators, DateExpressionAcceptingTimeZone::optimize does NOT fold a
	// constant-nullish timezone to null — it only caches it; at eval the date is coerced (16006) before
	// the nullish-timezone check. So resolveConst's const-null signal is intentionally ignored here.
	if _, err := e.tz.resolveConst(); err != nil {
		return nil, err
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
		tz := tzArg{typeErrCode: mongoerr.CodeTimeZoneType, op: op}
		if haveTZ {
			if tz.expr, err = parseOperand(tzRV, pc); err != nil {
				return nil, err
			}
		}
		return &dateExtractExpr{op: op, fn: fn, date: dateE, tz: tz}, nil
	}
}

// --- $dateToParts / $dateFromParts (construction & decomposition with component rollover) ---

// naiveWallSeconds is timelib's sse before zone adjustment: the y/m/d/h/m/s interpreted as if UTC, in
// epoch seconds, with timelib's mktime-style rollover for out-of-range components (month 13 → next
// January, day 0 → previous month, hour 25 → next day, …). time.Date in UTC normalizes identically and
// its Unix() is the same absolute instant (proleptic Gregorian, same month/day carry).
func naiveWallSeconds(year, month, day, hour, minute, second int64) int64 {
	return time.Date(int(year), time.Month(month), int(day), int(hour), int(minute), int(second), 0, time.UTC).Unix()
}

// timelibTransitionMin mirrors timelib's INT64_MIN sentinel for transition_time when no transition
// precedes an instant (the instant is before a zone's first transition).
const timelibTransitionMin = math.MinInt64

// zoneOffsetInfo is timelib_get_time_zone_offset_info for instant ts (epoch seconds) in loc: the UTC
// offset in effect, the start of that offset period (timelibTransitionMin if none precedes ts — Go's
// zero ZoneBounds start), and whether it is DST. ZoneBounds/IsDST/Zone read the same tzfile transition
// table (and POSIX-extended future) that timelib walks, so they agree on offsets and transition times.
func zoneOffsetInfo(loc *time.Location, ts int64) (offset, transitionTime int64, isDst bool) {
	tm := time.Unix(ts, 0).In(loc)
	_, off := tm.Zone()
	tt := int64(timelibTransitionMin)
	if start, _ := tm.ZoneBounds(); !start.IsZero() {
		tt = start.Unix()
	}
	return int64(off), tt, tm.IsDST()
}

// wallToInstant maps a naive wall-clock time w (the y/m/d/h/m/s interpreted as if UTC, in epoch
// seconds) to the real UTC instant in loc, a faithful port of timelib's do_adjust_timezone (the
// ZONETYPE_ID path that TimeZone::createFrom*DateParts takes). It resolves ambiguous wall times — DST
// spring-forward gaps and fall-back overlaps — exactly as mongod does, including timelib's
// sign-asymmetric DST correction. have_zone is always 1 here, and tz->dst is the zone's DST flag at the
// epoch: adjustTimeZone calls timelib_set_timezone before timelib_update_ts computes sse, so the flag
// is read at sse=0, not at the wall time. (UTC and fixed offsets have no transitions, so this collapses
// to w - offset.)
func wallToInstant(loc *time.Location, w int64) int64 {
	_, _, dstAtEpoch := zoneOffsetInfo(loc, 0) // timelib's tz->dst, taken at sse=0 by set_timezone

	currentOffset, _, currentIsDst := zoneOffsetInfo(loc, w)
	afterOffset, afterTT, _ := zoneOffsetInfo(loc, w-currentOffset)
	actualOffset, actualTT := afterOffset, afterTT

	if currentOffset == afterOffset { // have_zone == 1 always
		switch {
		case currentOffset >= 0 && dstAtEpoch && !currentIsDst:
			// Zone at/east of UTC: the local time read as UTC may leave DST before the actual local time.
			earlierOffset, earlierTT, _ := zoneOffsetInfo(loc, w-currentOffset-7200)
			if earlierOffset != afterOffset && w-earlierOffset < afterTT {
				actualOffset, actualTT = earlierOffset, earlierTT
			}
		case currentOffset <= 0 && currentIsDst && !dstAtEpoch:
			// Zone west of UTC: the local time read as UTC may leave DST after the actual local time.
			laterOffset, laterTT, _ := zoneOffsetInfo(loc, w-currentOffset+7200)
			if laterOffset != afterOffset && w-laterOffset >= laterTT {
				actualOffset, actualTT = laterOffset, laterTT
			}
		}
	}

	inTransition := actualTT != timelibTransitionMin &&
		w-actualOffset >= actualTT+(currentOffset-actualOffset) &&
		w-actualOffset < actualTT

	adjustment := -currentOffset
	if currentOffset != actualOffset && !inTransition {
		adjustment = -actualOffset
	}
	return w + adjustment
}

// createFromDateParts is TimeZone::createFromDateParts: interpret the wall-clock components in the zone
// (wallToInstant matches timelib's DST resolution) and add millisecond directly to the instant (mongod
// carries it in the separate 'us' field, NOT through the broken-down time), so it needs no bound and
// matches for any value.
func createFromDateParts(year, month, day, hour, minute, second, millisecond int64, loc *time.Location) value.Datetime {
	w := naiveWallSeconds(year, month, day, hour, minute, second)
	return value.Datetime(wallToInstant(loc, w)*1000 + millisecond)
}

// createFromIso8601DateParts is TimeZone::createFromIso8601DateParts: convert (isoYear, isoWeek,
// isoDayOfWeek) to a calendar date, then build the instant like createFromDateParts. ISO week 1 is the
// week (Mon–Sun) containing the year's first Thursday, equivalently the week containing Jan 4; out-of-
// range isoWeek/isoDayOfWeek roll over through the day arithmetic, matching timelib_date_from_isodate
// followed by normalization.
func createFromIso8601DateParts(isoYear, isoWeek, isoDayOfWeek, hour, minute, second, millisecond int64, loc *time.Location) value.Datetime {
	jan4 := time.Date(int(isoYear), 1, 4, 0, 0, 0, 0, time.UTC) // zone-independent calendar computation
	isoDowJan4 := (int(jan4.Weekday())+6)%7 + 1                 // Mon=1 .. Sun=7
	week1Monday := jan4.AddDate(0, 0, -(isoDowJan4 - 1))
	target := week1Monday.AddDate(0, 0, int((isoWeek-1)*7+(isoDayOfWeek-1)))
	y, mo, d := target.Date()
	w := naiveWallSeconds(int64(y), int64(mo), int64(d), hour, minute, second)
	return value.Datetime(wallToInstant(loc, w)*1000 + millisecond)
}

// evalDatePart evaluates an optional numeric date-part expression (ExpressionDateFromParts::
// evaluateNumberWithDefault[AndBounds]): a nil expression yields the default; a nullish value reports
// nullish (the caller returns null); a non-integral value is 40515; and, when bounded, a value outside
// the int16 range [-32768, 32767] is 31034.
func evalDatePart(e Expr, name string, def int64, bounded bool, ctx *EvalCtx) (val int64, nullish bool, err error) {
	if e == nil {
		return def, false, nil
	}
	v, err := e.Eval(ctx)
	if err != nil {
		return 0, false, err
	}
	if isNullish(v) {
		return 0, true, nil
	}
	n, ok := value.Integral64(v)
	if !ok {
		return 0, false, mongoerr.Newf(mongoerr.CodeDatePartNotInt,
			"'%s' must evaluate to an integer, found %s", name, typeName(v))
	}
	if bounded && (n < -32768 || n > 32767) {
		return 0, false, mongoerr.Newf(mongoerr.CodeDatePartRange,
			"'%s' must evaluate to a value in the range [-32768, 32767]; value %d is not in range", name, n)
	}
	return n, false, nil
}

// dateFromPartsExpr is $dateFromParts (ExpressionDateFromParts): a natural {year, month, day, …} or ISO
// {isoWeekYear, isoWeek, isoDayOfWeek, …} construction (never mixed — enforced at parse), with shared
// hour/minute/second/millisecond and an optional timezone. The result is a Date.
type dateFromPartsExpr struct {
	iso                                bool
	year, month, day                   Expr
	isoWeekYear, isoWeek, isoDayOfWeek Expr
	hour, minute, second, millisecond  Expr
	tz                                 tzArg
}

func (*dateFromPartsExpr) isExpr() {}

func (e *dateFromPartsExpr) parts() []*Expr {
	return []*Expr{&e.year, &e.month, &e.day, &e.isoWeekYear, &e.isoWeek, &e.isoDayOfWeek,
		&e.hour, &e.minute, &e.second, &e.millisecond}
}

func (e *dateFromPartsExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	// Time-of-day parts are evaluated first, in order, short-circuiting to null on the first nullish
	// (matching mongod's chained `!eval(...) || !eval(...)`); a bad part errors immediately.
	hour, null, err := evalDatePart(e.hour, "hour", 0, true, ctx)
	if err != nil || null {
		return nullOr(err)
	}
	minute, null, err := evalDatePart(e.minute, "minute", 0, true, ctx)
	if err != nil || null {
		return nullOr(err)
	}
	second, null, err := evalDatePart(e.second, "second", 0, false, ctx)
	if err != nil || null {
		return nullOr(err)
	}
	milli, null, err := evalDatePart(e.millisecond, "millisecond", 0, false, ctx)
	if err != nil || null {
		return nullOr(err)
	}

	loc, _, tnull, err := e.tz.resolve(ctx)
	if err != nil {
		return nil, err
	}
	if tnull {
		return value.Null{}, nil
	}

	if !e.iso {
		// All three of year/month/day are evaluated (short-circuiting on the first nullish) BEFORE the
		// [1,9999] range check — mongod's uassert(40523) follows the whole `!eval(...) || …` chain, so a
		// nullish month/day yields null even when year is out of range.
		year, null, err := evalDatePart(e.year, "year", 1970, false, ctx)
		if err != nil || null {
			return nullOr(err)
		}
		month, null, err := evalDatePart(e.month, "month", 1, true, ctx)
		if err != nil || null {
			return nullOr(err)
		}
		day, null, err := evalDatePart(e.day, "day", 1, true, ctx)
		if err != nil || null {
			return nullOr(err)
		}
		if year < 1 || year > 9999 {
			return nil, mongoerr.Newf(mongoerr.CodeDateFromPartsYear,
				"'year' must evaluate to an integer in the range 1 to 9999, found %d", year)
		}
		return createFromDateParts(year, month, day, hour, minute, second, milli, loc), nil
	}

	isoWeekYear, null, err := evalDatePart(e.isoWeekYear, "isoWeekYear", 1970, false, ctx)
	if err != nil || null {
		return nullOr(err)
	}
	isoWeek, null, err := evalDatePart(e.isoWeek, "isoWeek", 1, true, ctx)
	if err != nil || null {
		return nullOr(err)
	}
	isoDow, null, err := evalDatePart(e.isoDayOfWeek, "isoDayOfWeek", 1, true, ctx)
	if err != nil || null {
		return nullOr(err)
	}
	if isoWeekYear < 1 || isoWeekYear > 9999 {
		return nil, mongoerr.Newf(mongoerr.CodeDateFromPartsIsoYear,
			"'isoWeekYear' must evaluate to an integer in the range 1 to 9999, found %d", isoWeekYear)
	}
	return createFromIso8601DateParts(isoWeekYear, isoWeek, isoDow, hour, minute, second, milli, loc), nil
}

// nullOr propagates a part-evaluation error, or returns null (the nullish-part short-circuit). It is
// only called when err != nil or the part was nullish, so a nil err means a nullish part → null.
func nullOr(err error) (value.Value, error) {
	if err != nil {
		return nil, err
	}
	return value.Null{}, nil
}

func (e *dateFromPartsExpr) Optimize() (Expr, error) {
	for _, p := range e.parts() {
		if *p != nil {
			o, err := (*p).Optimize()
			if err != nil {
				return nil, err
			}
			*p = o
		}
	}
	if err := e.tz.optimizeExpr(); err != nil {
		return nil, err
	}
	allConst := e.tz.isConstFoldable()
	for _, p := range e.parts() {
		if *p != nil && !isConst(*p) {
			allConst = false
		}
	}
	// Fold first (Eval short-circuits to null on a nullish part before resolving the timezone); only
	// pre-resolve a constant timezone when the node does not fold.
	if allConst {
		v, err := e.Eval(&EvalCtx{Root: value.NewDocument()})
		if err != nil {
			return nil, err
		}
		return &constant{v}, nil
	}
	if cn, err := e.tz.resolveConst(); err != nil {
		return nil, err
	} else if cn {
		return &constant{value.Null{}}, nil
	}
	return e, nil
}

func parseDateFromParts(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	if rv.Type != bson.TypeEmbeddedDocument {
		return nil, mongoerr.New(mongoerr.CodeDateFromPartsNotObj,
			"$dateFromParts only supports an object as its argument")
	}
	doc, _ := rv.DocumentOK()
	elems, err := bson.Raw(doc).Elements()
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed $dateFromParts object")
	}
	e := &dateFromPartsExpr{tz: tzArg{typeErrCode: mongoerr.CodeDateTZType, op: "$dateFromParts"}}
	var haveYear, haveMonth, haveDay, haveIWY, haveIW, haveIDW bool
	for _, el := range elems {
		var dst *Expr
		switch el.Key() {
		case "year":
			dst, haveYear = &e.year, true
		case "month":
			dst, haveMonth = &e.month, true
		case "day":
			dst, haveDay = &e.day, true
		case "hour":
			dst = &e.hour
		case "minute":
			dst = &e.minute
		case "second":
			dst = &e.second
		case "millisecond":
			dst = &e.millisecond
		case "isoWeekYear":
			dst, haveIWY = &e.isoWeekYear, true
		case "isoWeek":
			dst, haveIW = &e.isoWeek, true
		case "isoDayOfWeek":
			dst, haveIDW = &e.isoDayOfWeek, true
		case "timezone":
			if e.tz.expr, err = parseOperand(el.Value(), pc); err != nil {
				return nil, err
			}
			continue
		default:
			return nil, mongoerr.Newf(mongoerr.CodeDateFromPartsUnknown,
				"Unrecognized argument to $dateFromParts: %s", el.Key())
		}
		if *dst, err = parseOperand(el.Value(), pc); err != nil {
			return nil, err
		}
	}
	if !haveYear && !haveIWY {
		return nil, mongoerr.New(mongoerr.CodeDateFromPartsNoYear,
			"$dateFromParts requires either 'year' or 'isoWeekYear' to be present")
	}
	if haveYear && (haveIWY || haveIW || haveIDW) {
		return nil, mongoerr.New(mongoerr.CodeDateFromPartsMixNat,
			"$dateFromParts does not allow mixing natural dates with ISO dates")
	}
	if haveIWY && (haveYear || haveMonth || haveDay) {
		return nil, mongoerr.New(mongoerr.CodeDateFromPartsMixIso,
			"$dateFromParts does not allow mixing ISO dates with natural dates")
	}
	e.iso = haveIWY
	return e, nil
}

// dateToPartsExpr is $dateToParts (ExpressionDateToParts): decompose a date into a {year, month, day,
// …} (or, with iso8601:true, {isoWeekYear, isoWeek, isoDayOfWeek, …}) document. Every field is a
// NumberInt — including isoWeekYear here (Iso8601DateParts.year is int), unlike the standalone
// $isoWeekYear extractor (NumberLong).
type dateToPartsExpr struct {
	date    Expr
	tz      tzArg
	iso8601 Expr // nil → default false
}

func (*dateToPartsExpr) isExpr() {}

func (e *dateToPartsExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	dv, err := e.date.Eval(ctx) // date expression is evaluated first; coercion is deferred to the end
	if err != nil {
		return nil, err
	}
	loc, _, tnull, err := e.tz.resolve(ctx)
	if err != nil {
		return nil, err
	}
	if tnull {
		return value.Null{}, nil
	}
	iso, isonull, err := e.evalIso8601(ctx)
	if err != nil {
		return nil, err
	}
	if isonull {
		return value.Null{}, nil
	}
	if isNullish(dv) {
		return value.Null{}, nil
	}
	millis, err := coerceToDateMillis(dv)
	if err != nil {
		return nil, err
	}
	t := time.UnixMilli(millis).In(loc)
	d := value.NewDocument()
	if iso {
		y, w := t.ISOWeek()
		d.Append("isoWeekYear", value.Int32(int32(y)))
		d.Append("isoWeek", value.Int32(int32(w)))
		d.Append("isoDayOfWeek", value.Int32(int32(dpIsoDayOfWeek(t))))
	} else {
		d.Append("year", value.Int32(int32(t.Year())))
		d.Append("month", value.Int32(int32(t.Month())))
		d.Append("day", value.Int32(int32(t.Day())))
	}
	d.Append("hour", value.Int32(int32(t.Hour())))
	d.Append("minute", value.Int32(int32(t.Minute())))
	d.Append("second", value.Int32(int32(t.Second())))
	d.Append("millisecond", value.Int32(int32(dpMillisecond(millis))))
	return d, nil
}

// evalIso8601 evaluates the optional iso8601 flag: nil → false; nullish → nullish (result null); a
// non-bool → 40521.
func (e *dateToPartsExpr) evalIso8601(ctx *EvalCtx) (val bool, nullish bool, err error) {
	if e.iso8601 == nil {
		return false, false, nil
	}
	v, err := e.iso8601.Eval(ctx)
	if err != nil {
		return false, false, err
	}
	if isNullish(v) {
		return false, true, nil
	}
	b, ok := v.(value.Bool)
	if !ok {
		return false, false, mongoerr.Newf(mongoerr.CodeDateToPartsIso8601,
			"iso8601 must evaluate to a bool, found %s", typeName(v))
	}
	return bool(b), false, nil
}

func (e *dateToPartsExpr) Optimize() (Expr, error) {
	d, err := e.date.Optimize()
	if err != nil {
		return nil, err
	}
	e.date = d
	if e.iso8601 != nil {
		io, err := e.iso8601.Optimize()
		if err != nil {
			return nil, err
		}
		e.iso8601 = io
	}
	if err := e.tz.optimizeExpr(); err != nil {
		return nil, err
	}
	// Fold first (Eval resolves the timezone in mongod's evaluate order — before the date-nullish
	// check — so a constant non-string/bad zone surfaces even with a null date); only pre-resolve a
	// constant timezone when the node does not fold.
	if isConst(e.date) && e.tz.isConstFoldable() && (e.iso8601 == nil || isConst(e.iso8601)) {
		v, err := e.Eval(&EvalCtx{Root: value.NewDocument()})
		if err != nil {
			return nil, err
		}
		return &constant{v}, nil
	}
	if cn, err := e.tz.resolveConst(); err != nil {
		return nil, err
	} else if cn {
		return &constant{value.Null{}}, nil
	}
	return e, nil
}

func parseDateToParts(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	if rv.Type != bson.TypeEmbeddedDocument {
		return nil, mongoerr.New(mongoerr.CodeDateToPartsNotObj,
			"$dateToParts only supports an object as its argument")
	}
	doc, _ := rv.DocumentOK()
	elems, err := bson.Raw(doc).Elements()
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed $dateToParts object")
	}
	e := &dateToPartsExpr{tz: tzArg{typeErrCode: mongoerr.CodeDateTZType, op: "$dateToParts"}}
	var haveDate bool
	for _, el := range elems {
		switch el.Key() {
		case "date":
			if e.date, err = parseOperand(el.Value(), pc); err != nil {
				return nil, err
			}
			haveDate = true
		case "timezone":
			if e.tz.expr, err = parseOperand(el.Value(), pc); err != nil {
				return nil, err
			}
		case "iso8601":
			if e.iso8601, err = parseOperand(el.Value(), pc); err != nil {
				return nil, err
			}
		default:
			return nil, mongoerr.Newf(mongoerr.CodeDateToPartsUnknown,
				"Unrecognized argument to $dateToParts: %s", el.Key())
		}
	}
	if !haveDate {
		return nil, mongoerr.New(mongoerr.CodeDateToPartsNoDate, "Missing 'date' parameter to $dateToParts")
	}
	return e, nil
}
