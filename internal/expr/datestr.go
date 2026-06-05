package expr

import (
	"strconv"
	"strings"
	"time"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// datestr.go — $dateToString (ExpressionDateToString) and its strftime format layer
// (TimeZone::outputDateWithFormat, date_time_support.{h,cpp} r8.0.23). The format string is hand-rolled
// (NOT Go's reference layout); every padded component must fall in [0, 9999] or it is 18537.

// dateToStringSpecifiers is mongod's kDateToStringFormatMap: the format characters valid after '%' in
// $dateToString (plus a literal '%%'). $dateFromString omits 'w' and 'U' (a separate map, chunk 5b).
var dateToStringSpecifiers = map[byte]bool{
	'b': true, 'B': true, 'd': true, 'G': true, 'H': true, 'j': true, 'L': true, 'm': true, 'M': true,
	'S': true, 'w': true, 'u': true, 'U': true, 'V': true, 'Y': true, 'z': true, 'Z': true,
}

var fullMonthNames = [...]string{
	"January", "February", "March", "April", "May", "June",
	"July", "August", "September", "October", "November", "December",
}
var threeLetterMonthNames = [...]string{
	"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec",
}

// validateDateFormat is TimeZone::validateToStringFormat (checkFormatString): every '%' must be
// followed by a valid specifier (or '%'), and the string must not end with a dangling '%'.
func validateDateFormat(format string, allowed map[byte]bool) error {
	for i := 0; i < len(format); i++ {
		if format[i] != '%' {
			continue
		}
		i++
		if i == len(format) {
			return mongoerr.New(mongoerr.CodeDateFormatUnmatched, "Unmatched '%' at end of format string")
		}
		if format[i] != '%' && !allowed[format[i]] {
			return mongoerr.Newf(mongoerr.CodeDateFormatInvalid, "Invalid format character '%%%c' in format string", format[i])
		}
	}
	return nil
}

// insertPadded is TimeZone::insertPadded: zero-pad number to width (1..4). number must be in [0, 9999]
// (18537 otherwise); a number with more digits than width is written without truncation.
func insertPadded(sb *strings.Builder, number, width int) error {
	if number < 0 || number > 9999 {
		return mongoerr.Newf(mongoerr.CodeDateToStringRange,
			"Could not convert date to string: date component was outside the supported range of 0-9999: %d", number)
	}
	digits := 1
	switch {
	case number >= 1000:
		digits = 4
	case number >= 100:
		digits = 3
	case number >= 10:
		digits = 2
	}
	for k := 0; k < width-digits; k++ {
		sb.WriteByte('0')
	}
	sb.WriteString(strconv.Itoa(number))
	return nil
}

// formatDate is TimeZone::formatDate / outputDateWithFormat: render the date at millis in loc per the
// (already-validated) strftime format. The broken-down components come from the zone-local time; %z/%Z
// use its UTC offset; %L uses the raw-millis sub-second remainder.
func formatDate(format string, millis int64, loc *time.Location) (value.Value, error) {
	t := time.UnixMilli(millis).In(loc)
	_, offSecs := t.Zone()
	isoY, isoW := t.ISOWeek()
	var sb strings.Builder
	for i := 0; i < len(format); i++ {
		c := format[i]
		if c != '%' {
			sb.WriteByte(c)
			continue
		}
		i++ // validated: i < len(format)
		var err error
		switch format[i] {
		case '%':
			sb.WriteByte('%')
		case 'Y':
			err = insertPadded(&sb, t.Year(), 4)
		case 'm':
			err = insertPadded(&sb, int(t.Month()), 2)
		case 'd':
			err = insertPadded(&sb, t.Day(), 2)
		case 'H':
			err = insertPadded(&sb, t.Hour(), 2)
		case 'M':
			err = insertPadded(&sb, t.Minute(), 2)
		case 'S':
			err = insertPadded(&sb, t.Second(), 2)
		case 'L':
			err = insertPadded(&sb, dpMillisecond(millis), 3)
		case 'j':
			err = insertPadded(&sb, t.YearDay(), 3)
		case 'w':
			err = insertPadded(&sb, dpDayOfWeek(t), 1)
		case 'u':
			err = insertPadded(&sb, dpIsoDayOfWeek(t), 1)
		case 'U':
			err = insertPadded(&sb, dpWeek(t), 2)
		case 'V':
			err = insertPadded(&sb, isoW, 2)
		case 'G':
			err = insertPadded(&sb, isoY, 4)
		case 'B':
			sb.WriteString(fullMonthNames[int(t.Month())-1])
		case 'b':
			sb.WriteString(threeLetterMonthNames[int(t.Month())-1])
		case 'z':
			if offSecs < 0 {
				sb.WriteByte('-')
			} else {
				sb.WriteByte('+')
			}
			if err = insertPadded(&sb, absInt(offSecs/3600), 2); err == nil {
				err = insertPadded(&sb, absInt(offSecs/60)%60, 2)
			}
		case 'Z':
			sb.WriteString(strconv.Itoa(offSecs / 60))
		}
		if err != nil {
			return nil, err
		}
	}
	return value.Str(sb.String()), nil
}

func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// dateToStringExpr is $dateToString: render a date with an optional strftime format (default
// "%Y-%m-%dT%H:%M:%S.%L", with a trailing "Z" only for the UTC zone), timezone, and onNull replacement.
type dateToStringExpr struct {
	date   Expr
	format Expr // nil → ISO default
	tz     tzArg
	onNull Expr // nil → null when date is nullish
}

func (*dateToStringExpr) isExpr() {}

func (e *dateToStringExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	dv, err := e.date.Eval(ctx)
	if err != nil {
		return nil, err
	}
	// Eagerly validate the format (before the nullish-date check), ignoring a nullish format value.
	var formatVal value.Value
	if e.format != nil {
		if formatVal, err = e.format.Eval(ctx); err != nil {
			return nil, err
		}
		if !isNullish(formatVal) {
			s, ok := formatVal.(value.Str)
			if !ok {
				return nil, mongoerr.Newf(mongoerr.CodeDateToStringFormatType,
					"$dateToString requires that 'format' be a string, found: %s", typeName(formatVal))
			}
			if err := validateDateFormat(string(s), dateToStringSpecifiers); err != nil {
				return nil, err
			}
		}
	}
	loc, isUtc, tnull, err := e.tz.resolve(ctx)
	if err != nil {
		return nil, err
	}
	if isNullish(dv) { // date nullish → onNull (if given) else null; takes precedence over a nullish tz
		if e.onNull != nil {
			return e.onNull.Eval(ctx)
		}
		return value.Null{}, nil
	}
	if tnull {
		return value.Null{}, nil
	}
	if e.format != nil {
		if isNullish(formatVal) {
			return value.Null{}, nil
		}
		millis, err := coerceToDateMillis(dv)
		if err != nil {
			return nil, err
		}
		return formatDate(string(formatVal.(value.Str)), millis, loc)
	}
	millis, err := coerceToDateMillis(dv)
	if err != nil {
		return nil, err
	}
	format := "%Y-%m-%dT%H:%M:%S.%L"
	if isUtc {
		format = "%Y-%m-%dT%H:%M:%S.%LZ"
	}
	return formatDate(format, millis, loc)
}

func (e *dateToStringExpr) Optimize() (Expr, error) {
	for _, p := range []*Expr{&e.date, &e.format, &e.onNull} {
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
	if isConst(e.date) && (e.format == nil || isConst(e.format)) && e.tz.isConstFoldable() &&
		(e.onNull == nil || isConst(e.onNull)) {
		v, err := e.Eval(&EvalCtx{Root: value.NewDocument()})
		if err != nil {
			return nil, err
		}
		return &constant{v}, nil
	}
	// Like the component extractors, ExpressionDateToString::optimize does NOT fold a constant-nullish
	// timezone to null — it only caches it; the const-null signal is ignored.
	if _, err := e.tz.resolveConst(); err != nil {
		return nil, err
	}
	return e, nil
}

func parseDateToString(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	if rv.Type != bson.TypeEmbeddedDocument {
		return nil, mongoerr.New(mongoerr.CodeDateToStringNotObj, "$dateToString only supports an object as its argument")
	}
	doc, _ := rv.DocumentOK()
	elems, err := bson.Raw(doc).Elements()
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed $dateToString object")
	}
	e := &dateToStringExpr{tz: tzArg{typeErrCode: mongoerr.CodeDateTZType, op: "$dateToString"}}
	for _, el := range elems {
		switch el.Key() {
		case "date":
			if e.date, err = parseOperand(el.Value(), pc); err != nil {
				return nil, err
			}
		case "format":
			if e.format, err = parseOperand(el.Value(), pc); err != nil {
				return nil, err
			}
		case "timezone":
			if e.tz.expr, err = parseOperand(el.Value(), pc); err != nil {
				return nil, err
			}
		case "onNull":
			if e.onNull, err = parseOperand(el.Value(), pc); err != nil {
				return nil, err
			}
		default:
			return nil, mongoerr.Newf(mongoerr.CodeDateToStringUnknown, "Unrecognized argument to $dateToString: %s", el.Key())
		}
	}
	if e.date == nil {
		return nil, mongoerr.New(mongoerr.CodeDateToStringNoDate, "Missing 'date' parameter to $dateToString")
	}
	return e, nil
}
