package expr

import (
	"strings"
	"time"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// datemath.go — the date arithmetic operators (expression.cpp + date_time_support.cpp r8.0.23):
// $dateAdd / $dateSubtract (ExpressionDateArithmetics), $dateDiff (ExpressionDateDiff), and $dateTrunc
// (ExpressionDateTrunc). These port timelib's dateAdd / dateDiff / truncateDate one-to-one onto Go's
// time package, reusing wallToInstant (date.go) for the wall-clock→instant step so curated
// named-DST-zone results match the oracle exactly. Historical/transition-zone divergence applies where
// Go's bundled IANA snapshot differs from mongod's timelib snapshot; the differentials curate named zones
// to a verified zone/date envelope.

// --- time unit & day-of-week parsing ---

type timeUnit int

const (
	unitYear timeUnit = iota
	unitQuarter
	unitMonth
	unitWeek
	unitDay
	unitHour
	unitMinute
	unitSecond
	unitMillisecond
)

var timeUnitNames = map[string]timeUnit{
	"year": unitYear, "quarter": unitQuarter, "month": unitMonth, "week": unitWeek,
	"day": unitDay, "hour": unitHour, "minute": unitMinute, "second": unitSecond,
	"millisecond": unitMillisecond,
}

// IsTimeUnit reports whether name is a recognized time-unit string (year … millisecond) — the parse-time
// validation for the $setWindowFields range-based window 'unit', which (unlike $integral/$derivative)
// accepts any unit, including the calendar units.
func IsTimeUnit(name string) bool {
	_, ok := timeUnitNames[name]
	return ok
}

// DateAddMillis adds 'amount' of the named time unit to the epoch-millisecond instant 'millis' in UTC,
// returning the resulting instant — mongod's dateAdd with the default (UTC) timezone, used to compute the
// boundary of a $setWindowFields range-based window with a time 'unit' (partition_iterator.cpp). The unit
// is expected to be pre-validated (IsTimeUnit); an unknown unit is FailedToParse.
func DateAddMillis(millis int64, unitName string, amount int64) (int64, error) {
	u, ok := timeUnitNames[unitName]
	if !ok {
		return 0, mongoerr.Newf(mongoerr.CodeFailedToParse, "unknown time unit value: %s", unitName)
	}
	return dateAddUnit(millis, u, amount, time.UTC)
}

// dayOfWeek is timelib's DayOfWeek: Monday=1 .. Sunday=7.
type dayOfWeek int

const startOfWeekDefault dayOfWeek = 7 // Sunday (kStartOfWeekDefault)

var dayOfWeekNames = map[string]dayOfWeek{
	"monday": 1, "mon": 1, "tuesday": 2, "tue": 2, "wednesday": 3, "wed": 3,
	"thursday": 4, "thu": 4, "friday": 5, "fri": 5, "saturday": 6, "sat": 6, "sunday": 7, "sun": 7,
}

// evalTimeUnit evaluates a 'unit' expression to a TimeUnit: nullish → (_, true, nil); a non-string is
// 5439013; an unknown string is FailedToParse (parseTimeUnit). op is for the (non-contractual) message.
func evalTimeUnit(e Expr, op string, ctx *EvalCtx) (timeUnit, bool, error) {
	v, err := e.Eval(ctx)
	if err != nil {
		return 0, false, err
	}
	if isNullish(v) {
		return 0, true, nil
	}
	s, ok := v.(value.Str)
	if !ok {
		return 0, false, mongoerr.Newf(mongoerr.CodeTimeUnitType,
			"%s requires 'unit' to be a string, but got %s", op, typeName(v))
	}
	u, ok := timeUnitNames[string(s)]
	if !ok {
		return 0, false, mongoerr.Newf(mongoerr.CodeFailedToParse, "unknown time unit value: %s", string(s))
	}
	return u, false, nil
}

// evalStartOfWeek evaluates a 'startOfWeek' expression: nullish → (_, true, nil); non-string → 5439015;
// unrecognized → 5439016 (case-insensitive full name or three-letter abbreviation).
func evalStartOfWeek(e Expr, op string, ctx *EvalCtx) (dayOfWeek, bool, error) {
	v, err := e.Eval(ctx)
	if err != nil {
		return 0, false, err
	}
	if isNullish(v) {
		return 0, true, nil
	}
	s, ok := v.(value.Str)
	if !ok {
		return 0, false, mongoerr.Newf(mongoerr.CodeStartOfWeekType,
			"%s requires 'startOfWeek' to be a string, but got %s", op, typeName(v))
	}
	d, ok := dayOfWeekNames[strings.ToLower(string(s))]
	if !ok {
		return 0, false, mongoerr.Newf(mongoerr.CodeStartOfWeekVal,
			"%s parameter 'startOfWeek' value cannot be recognized as a day of a week: %s", op, string(s))
	}
	return d, false, nil
}

// --- calendar helpers (proleptic Gregorian, via Go's time in UTC) ---

type civilTime struct {
	y          int64
	mo, d      int
	h, mi, s   int
	offsetSecs int64
}

func localCivil(loc *time.Location, millis int64) civilTime {
	t := time.UnixMilli(millis).In(loc)
	_, off := t.Zone()
	return civilTime{int64(t.Year()), int(t.Month()), t.Day(), t.Hour(), t.Minute(), t.Second(), int64(off)}
}

// civilDays is the day number (days since the Unix epoch) of a civil date at UTC midnight — an exact
// multiple of 86400, so the division is lossless. Matches timelib_day_of_year + daysBetweenYears used
// in differences.
func civilDays(y int64, mo, d int) int64 {
	return time.Date(int(y), time.Month(mo), d, 0, 0, 0, 0, time.UTC).Unix() / 86400
}

// isoDow is timelib_iso_day_of_week: Monday=1 .. Sunday=7.
func isoDow(y int64, mo, d int) int {
	if wd := int(time.Date(int(y), time.Month(mo), d, 0, 0, 0, 0, time.UTC).Weekday()); wd != 0 {
		return wd
	}
	return 7
}

// dowIndex is timelib's dayOfWeek(instant, startOfWeek): 0 for the first day of the week .. 6 for last.
func dowIndex(y int64, mo, d int, sow dayOfWeek) int {
	return (isoDow(y, mo, d) - int(sow) + 7) % 7
}

func daysInMonth(y int64, mo int) int {
	return time.Date(int(y), time.Month(mo)+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// addMonths is date_time_support.cpp addMonths: month + amount, carrying into years.
func addMonths(year, month, amount int64) (int64, int64) {
	m := month + amount
	y := year
	if m > 12 {
		y += m / 12
		m -= 12 * (m / 12)
	}
	if m <= 0 {
		yib := (-m)/12 + 1
		m += 12 * yib
		y -= yib
	}
	return y, m
}

func floorDiv(a, b int64) int64 {
	q := a / b
	if (a%b != 0) && ((a < 0) != (b < 0)) {
		q--
	}
	return q
}

// mulOverflow returns a*b and whether the signed multiplication overflowed int64 (mongod's overflow::mul,
// used by date_time_support.cpp's dateAdd / binSizeInMillis guards). b is always a positive constant here
// (1000, or a unitFixedMillis), so it is never 0 or -1 — the r/b round-trip is exact and cannot itself trap.
func mulOverflow(a, b int64) (int64, bool) {
	r := a * b
	if b != 0 && r/b != a {
		return r, true
	}
	return r, false
}

// --- dateDiff (date_time_support.cpp) ---

func dateDiffUnit(startMillis, endMillis int64, unit timeUnit, loc *time.Location, sow dayOfWeek) (int64, error) {
	if unit == unitMillisecond {
		// mongod's dateDiffMillisecond guards the raw difference (date_time_support.cpp); a difference across
		// the int64 extremes (e.g. int64 max − int64 min) overflows and errors 5166308. The non-millisecond
		// units below diff broken-down components (years ≈ ±2.9e8, days ≈ ±1.1e11), which cannot overflow int64,
		// matching mongod's unguarded paths.
		d, of := subMs(endMillis, startMillis)
		if of {
			return 0, mongoerr.New(mongoerr.CodeDateDiffOverflow, "dateDiff overflowed")
		}
		return d, nil
	}
	s := localCivil(loc, startMillis)
	e := localCivil(loc, endMillis)
	diffDay := civilDays(e.y, e.mo, e.d) - civilDays(s.y, s.mo, s.d)
	switch unit {
	case unitYear:
		return e.y - s.y, nil
	case unitQuarter:
		return int64((e.mo-1)/3-(s.mo-1)/3) + (e.y-s.y)*4, nil
	case unitMonth:
		return int64(e.mo-s.mo) + (e.y-s.y)*12, nil
	case unitWeek:
		return (diffDay + int64(dowIndex(s.y, s.mo, s.d, sow)) - int64(dowIndex(e.y, e.mo, e.d, sow))) / 7, nil
	case unitDay:
		return diffDay, nil
	case unitHour:
		return int64(e.h-s.h) + diffDay*24 + (s.offsetSecs-e.offsetSecs)/3600, nil
	case unitMinute:
		noCorrHour := int64(e.h-s.h) + diffDay*24
		return int64(e.mi-s.mi) + noCorrHour*60 + (s.offsetSecs-e.offsetSecs)/60, nil
	case unitSecond:
		noCorrHour := int64(e.h-s.h) + diffDay*24
		noCorrMin := int64(e.mi-s.mi) + noCorrHour*60
		return int64(e.s-s.s) + noCorrMin*60 + (s.offsetSecs - e.offsetSecs), nil
	}
	return 0, nil
}

// --- dateAdd (date_time_support.cpp) ---

// dateAddMaxAmount is isDateAddAmountValid's per-unit |amount| bound: the result must roughly fit Date_t.
// maxDays = ULLONG_MAX/kMillisecondsPerDay + 1; the rest derive from it (matching the C++ constants).
func dateAddMaxAmount(unit timeUnit) int64 {
	const maxDays = int64(18446744073709551615/86400000) + 1 // 213503982335
	const maxYears = maxDays/365 + 1
	switch unit {
	case unitYear:
		return maxYears
	case unitQuarter:
		return maxYears * 4
	case unitMonth:
		return maxYears * 12
	case unitWeek:
		return maxDays / 7
	case unitDay:
		return maxDays
	case unitHour:
		return maxDays * 24
	case unitMinute:
		return maxDays * 24 * 60
	case unitSecond:
		return maxDays * 24 * 60 * 60
	}
	return 0
}

// dateAddUnit is dateAdd(date, unit, amount, timezone). For day-or-larger units it adds to the local
// wall-clock components and re-resolves via wallToInstant (keeping wall h/m/s across DST); for
// hour/minute/second it adds the fixed duration in UTC. The sub-second remainder is carried verbatim as
// timelib does (millis%1000, truncating — which for a negative sub-second millis differs from the
// floored second by a known timelib quirk that mongod reproduces).
func dateAddUnit(millis int64, unit timeUnit, amount int64, loc *time.Location) (int64, error) {
	if unit == unitMillisecond {
		// mongod's dateAdd millisecond path is `date + Milliseconds(amount)`, whose Duration add is checked
		// (util/duration.h) and errors DurationOverflow (159) on int64 overflow — distinct from the day-or-larger
		// units' sse*1000 guard (5166406) below, since the millisecond unit never reaches the seconds multiply.
		r, of := addMs(millis, amount)
		if of {
			return 0, mongoerr.New(mongoerr.CodeDurationOverflow, "Overflow while adding milliseconds to date")
		}
		return r, nil
	}
	if max := dateAddMaxAmount(unit); !(-max < amount && amount < max) {
		return 0, mongoerr.Newf(mongoerr.CodeDateAddAmountRange,
			"invalid dateAdd 'amount' parameter value: %d", amount)
	}
	sseFloor := floorDiv(millis, 1000)
	usRemMs := millis % 1000
	c := localCivil(loc, millis)
	var newSse int64
	switch unit {
	case unitHour:
		newSse = sseFloor + amount*3600
	case unitMinute:
		newSse = sseFloor + amount*60
	case unitSecond:
		newSse = sseFloor + amount
	case unitDay:
		newSse = wallToInstant(loc, naiveWallSeconds(c.y, int64(c.mo), int64(c.d)+amount, int64(c.h), int64(c.mi), int64(c.s)))
	case unitWeek:
		newSse = wallToInstant(loc, naiveWallSeconds(c.y, int64(c.mo), int64(c.d)+amount*7, int64(c.h), int64(c.mi), int64(c.s)))
	default: // month / quarter / year
		mult := int64(1)
		if unit == unitQuarter {
			mult = 3
		} else if unit == unitYear {
			mult = 12
		}
		months := amount * mult
		if c.d <= 28 && c.offsetSecs == 0 {
			// No last-day-of-month adjustment needed and no zone offset: add months in the broken-down time.
			ry, rmo := addMonths(c.y, int64(c.mo), months)
			newSse = wallToInstant(loc, naiveWallSeconds(ry, rmo, int64(c.d), int64(c.h), int64(c.mi), int64(c.s)))
		} else {
			// Convert to a precise day count, clamping to the last valid day of the target month
			// (timelib daysToAdd), so e.g. Jan 31 + 1 month → Feb 28/29.
			ry, rmo := addMonths(c.y, int64(c.mo), months)
			target := c.d
			if md := daysInMonth(ry, int(rmo)); target > md {
				target = md
			}
			intervalDays := civilDays(ry, int(rmo), target) - civilDays(c.y, c.mo, c.d)
			newSse = wallToInstant(loc, naiveWallSeconds(c.y, int64(c.mo), int64(c.d)+intervalDays, int64(c.h), int64(c.mi), int64(c.s)))
		}
	}
	// mongod's dateAdd guard (date_time_support.cpp): the result seconds→millis multiply is checked, but the
	// subsequent + usRemMs is NOT (mongod adds the sub-second term unguarded after the mul check) — mirror both
	// so an extreme-date result errors 5166406 exactly where mongod does, and wraps in the same absolute corner.
	res, of := mulOverflow(newSse, 1000)
	if of {
		return 0, mongoerr.New(mongoerr.CodeDateAddOverflow, "dateAdd overflowed")
	}
	return res + usRemMs, nil
}

// --- dateTrunc (date_time_support.cpp) ---

func distanceToBinLowerBound(value, binSize int64) int64 {
	r := value % binSize
	if r < 0 {
		r += binSize
	}
	return r
}

func unitFixedMillis(unit timeUnit) int64 {
	switch unit {
	case unitMillisecond:
		return 1
	case unitSecond:
		return 1000
	case unitMinute:
		return 60000
	case unitHour:
		return 3600000
	}
	return 0
}

type dateRefPoint struct {
	ms    int64
	y     int64
	mo, d int
}

// defaultReferencePoint is defaultReferencePointForDateTrunc: 2000-01-01T00:00:00 in 'loc' (the bins'
// reference), shifted for 'week' to the earliest start-of-week day on/after that date.
func defaultReferencePoint(loc *time.Location, unit timeUnit, sow dayOfWeek) dateRefPoint {
	const refUTC = int64(946684800000) // 2000-01-01T00:00:00Z
	_, off := time.UnixMilli(refUTC).In(loc).Zone()
	ms := refUTC - int64(off)*1000
	day := 1
	if unit == unitWeek {
		refDow := (6 - int(sow) + 7) % 7 // 2000-01-01 is Saturday (DayOfWeek 6)
		adjust := (7 - refDow) % 7
		ms += int64(adjust) * 86400000
		day += adjust
	}
	return dateRefPoint{ms: ms, y: 2000, mo: 1, d: day}
}

// truncateDate is truncateDate(date, unit, binSize, timezone, startOfWeek). Fixed units (millisecond..
// hour) truncate in the millisecond axis against the reference point; calendar units (day..year) count
// whole-unit bins from the reference point and re-expand with dateAdd.
func truncateDate(millis int64, unit timeUnit, binSize int64, loc *time.Location, sow dayOfWeek) (int64, error) {
	switch unit {
	case unitMillisecond, unitSecond, unitMinute, unitHour:
		// mongod's truncateDateMillis path (date_time_support.cpp): binSizeInMillis (the binSize×millisPerUnit
		// multiply, 5439002), then date−referencePoint (5439000), then date−distanceToBinLowerBound (5439001) —
		// each checked, since an extreme date or a large fixed-unit binSize overflows int64.
		binMs, of := mulOverflow(binSize, unitFixedMillis(unit))
		if of {
			return 0, mongoerr.New(mongoerr.CodeDateTruncOverflowBinSize, "dateTrunc overflowed")
		}
		ref := defaultReferencePoint(loc, unit, sow)
		shifted, of := subMs(millis, ref.ms)
		if of {
			return 0, mongoerr.New(mongoerr.CodeDateTruncOverflowShift, "dateTrunc overflowed")
		}
		res, of := subMs(millis, distanceToBinLowerBound(shifted, binMs))
		if of {
			return 0, mongoerr.New(mongoerr.CodeDateTruncOverflowResult, "dateTrunc overflowed")
		}
		return res, nil
	default:
		if binSize > 100000000000 {
			return 0, mongoerr.Newf(mongoerr.CodeDateTruncBinRange, "dateTrunc unsupported binSize value")
		}
		ref := defaultReferencePoint(loc, unit, sow)
		e := localCivil(loc, millis)
		var dist int64
		switch unit {
		case unitDay:
			dist = civilDays(e.y, e.mo, e.d) - civilDays(ref.y, ref.mo, ref.d)
		case unitWeek:
			dist = (civilDays(e.y, e.mo, e.d) - civilDays(ref.y, ref.mo, ref.d) +
				int64(dowIndex(ref.y, ref.mo, ref.d, sow)) - int64(dowIndex(e.y, e.mo, e.d, sow))) / 7
		case unitMonth:
			dist = int64(e.mo-ref.mo) + (e.y-ref.y)*12
		case unitQuarter:
			dist = int64((e.mo-1)/3-(ref.mo-1)/3) + (e.y-ref.y)*4
		case unitYear:
			dist = e.y - ref.y
		}
		// mongod's truncateDate calendar path re-expands via dateAdd (which carries the 5166406 overflow guard
		// above). mongod also guards the distance−binLowerBound subtraction (5439004), but that step cannot
		// overflow here: this branch is only reached for binSize ≤ 1e11, and dist is a whole-unit distance from
		// the y2000 reference bounded by ±(int64-millis ÷ 86400000) ≈ ±1.1e11 — so the difference stays within
		// ±2.1e11, far inside int64. The guard is unreachable, so it is omitted (no differential can exercise it).
		binLowerFromRef := dist - distanceToBinLowerBound(dist, binSize)
		return dateAddUnit(ref.ms, unit, binLowerFromRef, loc)
	}
}

// --- shared helpers for the arithmetic expression nodes ---

// coercibleToDate is Value::coercibleToDate: a Date, Timestamp, or ObjectID.
func coercibleToDate(v value.Value) bool {
	switch v.(type) {
	case value.Datetime, value.Timestamp, value.ObjectID:
		return true
	}
	return false
}

// convertBinSize is ExpressionDateTrunc::convertToBinSize: a positive 64-bit integer (5439017 / 5439018).
func convertBinSize(v value.Value) (int64, error) {
	n, ok := value.Integral64(v)
	if !ok {
		return 0, mongoerr.Newf(mongoerr.CodeDateTruncBinType,
			"$dateTrunc requires 'binSize' to be a 64-bit integer, but got value of type %s", typeName(v))
	}
	if n <= 0 {
		return 0, mongoerr.Newf(mongoerr.CodeDateTruncBinPos,
			"$dateTrunc requires 'binSize' to be greater than 0, but got value %d", n)
	}
	return n, nil
}

// dateArithError is the largest negative int64 (LLONG_MIN), rejected by $dateSubtract (cannot negate).
const llongMin = int64(-9223372036854775808)

// --- $dateAdd / $dateSubtract (ExpressionDateArithmetics) ---

type dateArithExpr struct {
	op        string
	subtract  bool
	startDate Expr
	unit      Expr
	amount    Expr
	tz        tzArg
}

func (*dateArithExpr) isExpr() {}

func (e *dateArithExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	sd, err := e.startDate.Eval(ctx)
	if err != nil {
		return nil, err
	}
	if isNullish(sd) {
		return value.Null{}, nil
	}
	unit, un, err := evalTimeUnit(e.unit, e.op, ctx)
	if err != nil || un {
		return nullOr(err)
	}
	am, err := e.amount.Eval(ctx)
	if err != nil {
		return nil, err
	}
	if isNullish(am) {
		return value.Null{}, nil
	}
	loc, _, tnull, err := e.tz.resolve(ctx)
	if err != nil {
		return nil, err
	}
	if tnull {
		return value.Null{}, nil
	}
	if !coercibleToDate(sd) {
		return nil, mongoerr.Newf(mongoerr.CodeDateArithStartType,
			"%s requires startDate to be convertible to a date", e.op)
	}
	amt, ok := value.Integral64(am)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeDateArithAmount,
			"%s expects integer amount of time units", e.op)
	}
	if e.subtract {
		if amt == llongMin {
			return nil, mongoerr.Newf(mongoerr.CodeDateSubtractMin,
				"invalid $dateSubtract 'amount' parameter value: %d", amt)
		}
		amt = -amt
	}
	millis, _ := coerceToDateMillis(sd)
	r, err := dateAddUnit(millis, unit, amt, loc)
	if err != nil {
		return nil, err
	}
	return value.Datetime(r), nil
}

func (e *dateArithExpr) Optimize() (Expr, error) {
	for _, p := range []*Expr{&e.startDate, &e.unit, &e.amount} {
		o, err := (*p).Optimize()
		if err != nil {
			return nil, err
		}
		*p = o
	}
	if err := e.tz.optimizeExpr(); err != nil {
		return nil, err
	}
	if isConst(e.startDate) && isConst(e.unit) && isConst(e.amount) && e.tz.isConstFoldable() {
		v, err := e.Eval(&EvalCtx{Root: value.NewDocument()})
		if err != nil {
			return nil, err
		}
		return &constant{v}, nil
	}
	if isConst(e.unit) {
		_, null, err := evalTimeUnit(e.unit, e.op, &EvalCtx{Root: value.NewDocument()})
		if err != nil {
			return nil, err
		}
		if null {
			return &constant{value.Null{}}, nil
		}
	}
	if cn, err := e.tz.resolveConst(); err != nil {
		return nil, err
	} else if cn {
		return &constant{value.Null{}}, nil
	}
	return e, nil
}

func parseDateArith(op string, subtract bool) func(bson.RawValue, *parseCtx) (Expr, error) {
	return func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
		if rv.Type != bson.TypeEmbeddedDocument {
			return nil, mongoerr.Newf(mongoerr.CodeDateArithNotObj, "%s expects an object as its argument", op)
		}
		doc, _ := rv.DocumentOK()
		elems, err := bson.Raw(doc).Elements()
		if err != nil {
			return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed date arithmetic object")
		}
		e := &dateArithExpr{op: op, subtract: subtract, tz: tzArg{typeErrCode: mongoerr.CodeDateTZType, op: op}}
		for _, el := range elems {
			switch el.Key() {
			case "startDate":
				if e.startDate, err = parseOperand(el.Value(), pc); err != nil {
					return nil, err
				}
			case "unit":
				if e.unit, err = parseOperand(el.Value(), pc); err != nil {
					return nil, err
				}
			case "amount":
				if e.amount, err = parseOperand(el.Value(), pc); err != nil {
					return nil, err
				}
			case "timezone":
				if e.tz.expr, err = parseOperand(el.Value(), pc); err != nil {
					return nil, err
				}
			default:
				return nil, mongoerr.Newf(mongoerr.CodeDateArithUnknown,
					"Unrecognized argument to %s: %s. Expected arguments are startDate, unit, amount, and optionally timezone.", op, el.Key())
			}
		}
		if e.startDate == nil || e.unit == nil || e.amount == nil {
			return nil, mongoerr.Newf(mongoerr.CodeDateArithMissing,
				"%s requires startDate, unit, and amount to be present", op)
		}
		return e, nil
	}
}

// --- $dateDiff (ExpressionDateDiff) ---

type dateDiffExpr struct {
	startDate, endDate, unit Expr
	tz                       tzArg
	startOfWeek              Expr // nil if absent
}

func (*dateDiffExpr) isExpr() {}

func (e *dateDiffExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	sd, err := e.startDate.Eval(ctx)
	if err != nil {
		return nil, err
	}
	if isNullish(sd) {
		return value.Null{}, nil
	}
	ed, err := e.endDate.Eval(ctx)
	if err != nil {
		return nil, err
	}
	if isNullish(ed) {
		return value.Null{}, nil
	}
	unit, un, err := evalTimeUnit(e.unit, "$dateDiff", ctx)
	if err != nil || un {
		return nullOr(err)
	}
	sow := startOfWeekDefault
	if unit == unitWeek && e.startOfWeek != nil {
		d, dn, err := evalStartOfWeek(e.startOfWeek, "$dateDiff", ctx)
		if err != nil || dn {
			return nullOr(err)
		}
		sow = d
	}
	loc, _, tnull, err := e.tz.resolve(ctx)
	if err != nil {
		return nil, err
	}
	if tnull {
		return value.Null{}, nil
	}
	if !coercibleToDate(sd) {
		return nil, mongoerr.Newf(mongoerr.CodeDateDiffDateType,
			"$dateDiff requires 'startDate' to be a date, but got %s", typeName(sd))
	}
	if !coercibleToDate(ed) {
		return nil, mongoerr.Newf(mongoerr.CodeDateDiffDateType,
			"$dateDiff requires 'endDate' to be a date, but got %s", typeName(ed))
	}
	sm, _ := coerceToDateMillis(sd)
	em, _ := coerceToDateMillis(ed)
	d, err := dateDiffUnit(sm, em, unit, loc, sow)
	if err != nil {
		return nil, err
	}
	return value.Int64(d), nil
}

func (e *dateDiffExpr) Optimize() (Expr, error) {
	for _, p := range []*Expr{&e.startDate, &e.endDate, &e.unit} {
		o, err := (*p).Optimize()
		if err != nil {
			return nil, err
		}
		*p = o
	}
	if e.startOfWeek != nil {
		o, err := e.startOfWeek.Optimize()
		if err != nil {
			return nil, err
		}
		e.startOfWeek = o
	}
	if err := e.tz.optimizeExpr(); err != nil {
		return nil, err
	}
	if isConst(e.startDate) && isConst(e.endDate) && isConst(e.unit) && e.tz.isConstFoldable() &&
		(e.startOfWeek == nil || isConst(e.startOfWeek)) {
		v, err := e.Eval(&EvalCtx{Root: value.NewDocument()})
		if err != nil {
			return nil, err
		}
		return &constant{v}, nil
	}
	empty := &EvalCtx{Root: value.NewDocument()}
	if isConst(e.unit) {
		_, null, err := evalTimeUnit(e.unit, "$dateDiff", empty)
		if err != nil {
			return nil, err
		}
		if null {
			return &constant{value.Null{}}, nil
		}
	}
	if e.startOfWeek != nil && isConst(e.startOfWeek) {
		// A constant startOfWeek is resolved at optimize regardless of unit: a nullish one folds the
		// whole expression to null (mongod's isConstant(startOfWeek) branch), a bad one errors at parse.
		_, null, err := evalStartOfWeek(e.startOfWeek, "$dateDiff", empty)
		if err != nil {
			return nil, err
		}
		if null {
			return &constant{value.Null{}}, nil
		}
	}
	if cn, err := e.tz.resolveConst(); err != nil {
		return nil, err
	} else if cn {
		return &constant{value.Null{}}, nil
	}
	return e, nil
}

func parseDateDiff(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	if rv.Type != bson.TypeEmbeddedDocument {
		return nil, mongoerr.New(mongoerr.CodeDateDiffNotObj, "$dateDiff only supports an object as its argument")
	}
	doc, _ := rv.DocumentOK()
	elems, err := bson.Raw(doc).Elements()
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed $dateDiff object")
	}
	e := &dateDiffExpr{tz: tzArg{typeErrCode: mongoerr.CodeDateTZType, op: "$dateDiff"}}
	for _, el := range elems {
		switch el.Key() {
		case "startDate":
			if e.startDate, err = parseOperand(el.Value(), pc); err != nil {
				return nil, err
			}
		case "endDate":
			if e.endDate, err = parseOperand(el.Value(), pc); err != nil {
				return nil, err
			}
		case "unit":
			if e.unit, err = parseOperand(el.Value(), pc); err != nil {
				return nil, err
			}
		case "timezone":
			if e.tz.expr, err = parseOperand(el.Value(), pc); err != nil {
				return nil, err
			}
		case "startOfWeek":
			if e.startOfWeek, err = parseOperand(el.Value(), pc); err != nil {
				return nil, err
			}
		default:
			return nil, mongoerr.Newf(mongoerr.CodeDateDiffUnknown, "Unrecognized argument to $dateDiff: %s", el.Key())
		}
	}
	if e.startDate == nil {
		return nil, mongoerr.New(mongoerr.CodeDateDiffNoStart, "Missing 'startDate' parameter to $dateDiff")
	}
	if e.endDate == nil {
		return nil, mongoerr.New(mongoerr.CodeDateDiffNoEnd, "Missing 'endDate' parameter to $dateDiff")
	}
	if e.unit == nil {
		return nil, mongoerr.New(mongoerr.CodeDateDiffNoUnit, "Missing 'unit' parameter to $dateDiff")
	}
	return e, nil
}

// --- $dateTrunc (ExpressionDateTrunc) ---

type dateTruncExpr struct {
	date, unit  Expr
	binSize     Expr // nil → default 1
	tz          tzArg
	startOfWeek Expr // nil if absent
}

func (*dateTruncExpr) isExpr() {}

func (e *dateTruncExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	dv, err := e.date.Eval(ctx)
	if err != nil {
		return nil, err
	}
	if isNullish(dv) {
		return value.Null{}, nil
	}
	binSize := int64(1)
	if e.binSize != nil {
		bv, err := e.binSize.Eval(ctx)
		if err != nil {
			return nil, err
		}
		if isNullish(bv) {
			return value.Null{}, nil
		}
		if binSize, err = convertBinSize(bv); err != nil {
			return nil, err
		}
	}
	unit, un, err := evalTimeUnit(e.unit, "$dateTrunc", ctx)
	if err != nil || un {
		return nullOr(err)
	}
	sow := startOfWeekDefault
	if unit == unitWeek && e.startOfWeek != nil {
		d, dn, err := evalStartOfWeek(e.startOfWeek, "$dateTrunc", ctx)
		if err != nil || dn {
			return nullOr(err)
		}
		sow = d
	}
	loc, _, tnull, err := e.tz.resolve(ctx)
	if err != nil {
		return nil, err
	}
	if tnull {
		return value.Null{}, nil
	}
	if !coercibleToDate(dv) {
		return nil, mongoerr.Newf(mongoerr.CodeDateTruncDateType,
			"$dateTrunc requires 'date' to be a date, but got %s", typeName(dv))
	}
	millis, _ := coerceToDateMillis(dv)
	r, err := truncateDate(millis, unit, binSize, loc, sow)
	if err != nil {
		return nil, err
	}
	return value.Datetime(r), nil
}

func (e *dateTruncExpr) Optimize() (Expr, error) {
	for _, p := range []*Expr{&e.date, &e.unit} {
		o, err := (*p).Optimize()
		if err != nil {
			return nil, err
		}
		*p = o
	}
	for _, p := range []*Expr{&e.binSize, &e.startOfWeek} {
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
	if isConst(e.date) && isConst(e.unit) && e.tz.isConstFoldable() &&
		(e.binSize == nil || isConst(e.binSize)) && (e.startOfWeek == nil || isConst(e.startOfWeek)) {
		v, err := e.Eval(&EvalCtx{Root: value.NewDocument()})
		if err != nil {
			return nil, err
		}
		return &constant{v}, nil
	}
	empty := &EvalCtx{Root: value.NewDocument()}
	if isConst(e.unit) {
		_, null, err := evalTimeUnit(e.unit, "$dateTrunc", empty)
		if err != nil {
			return nil, err
		}
		if null {
			return &constant{value.Null{}}, nil
		}
	}
	if e.startOfWeek != nil && isConst(e.startOfWeek) {
		// A constant startOfWeek is resolved at optimize regardless of unit: a nullish one folds the
		// whole expression to null (mongod's isConstant(startOfWeek) branch), a bad one errors at parse.
		_, null, err := evalStartOfWeek(e.startOfWeek, "$dateTrunc", empty)
		if err != nil {
			return nil, err
		}
		if null {
			return &constant{value.Null{}}, nil
		}
	}
	if cn, err := e.tz.resolveConst(); err != nil {
		return nil, err
	} else if cn {
		return &constant{value.Null{}}, nil
	}
	// binSize is last in mongod's optimize order: a constant nullish one folds to null, a bad one errors.
	if e.binSize != nil && isConst(e.binSize) {
		bv, _ := e.binSize.Eval(empty)
		if isNullish(bv) {
			return &constant{value.Null{}}, nil
		}
		if _, err := convertBinSize(bv); err != nil {
			return nil, err
		}
	}
	return e, nil
}

func parseDateTrunc(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	if rv.Type != bson.TypeEmbeddedDocument {
		return nil, mongoerr.New(mongoerr.CodeDateTruncNotObj, "$dateTrunc only supports an object as its argument")
	}
	doc, _ := rv.DocumentOK()
	elems, err := bson.Raw(doc).Elements()
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed $dateTrunc object")
	}
	e := &dateTruncExpr{tz: tzArg{typeErrCode: mongoerr.CodeDateTZType, op: "$dateTrunc"}}
	for _, el := range elems {
		switch el.Key() {
		case "date":
			if e.date, err = parseOperand(el.Value(), pc); err != nil {
				return nil, err
			}
		case "unit":
			if e.unit, err = parseOperand(el.Value(), pc); err != nil {
				return nil, err
			}
		case "binSize":
			if e.binSize, err = parseOperand(el.Value(), pc); err != nil {
				return nil, err
			}
		case "timezone":
			if e.tz.expr, err = parseOperand(el.Value(), pc); err != nil {
				return nil, err
			}
		case "startOfWeek":
			if e.startOfWeek, err = parseOperand(el.Value(), pc); err != nil {
				return nil, err
			}
		default:
			return nil, mongoerr.Newf(mongoerr.CodeDateTruncUnknown, "Unrecognized argument to $dateTrunc: %s", el.Key())
		}
	}
	if e.date == nil {
		return nil, mongoerr.New(mongoerr.CodeDateTruncNoDate, "Missing 'date' parameter to $dateTrunc")
	}
	if e.unit == nil {
		return nil, mongoerr.New(mongoerr.CodeDateTruncNoUnit, "Missing 'unit' parameter to $dateTrunc")
	}
	return e, nil
}
