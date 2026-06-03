package expr

import (
	"encoding/base64"
	"encoding/hex"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// convert.go — $convert and the $to* shorthands (ExpressionConvert + its ConversionTable, v8.0). A
// conversion is looked up in convTable by (inputType, targetType) and applied; a ConversionFailure
// (code 241) is caught by onError; a nullish input returns onNull; a nullish 'to' returns null.
//
// The whole matrix is implemented except the single string→date cell, which shares $dateFromString's
// free-form timelib parser and stays loud-unimplemented (115, distinct from mongod's ConversionFailure
// 241) — never a silent wrong result (docs/issues/datefromstring.md). double→decimal's NaN payload is a
// documented non-contractual difference (docs/issues/decimal-update-bytes.md).

// targetTypeMissing represents a 'to' of "missing" (mongod's EOO target): it has no conversion cell, so
// any conversion to it is a ConversionFailure — matching mongod.
const targetTypeMissing = value.Type(-128)

// --- double → string (performFormatDouble / fmt::format("{}", d)) ---

// formatDoubleMongo renders a double as mongod's $convert does: the shortest round-trip decimal, in
// scientific notation iff the decimal exponent is < -4 or >= 16 (fmt's threshold, NOT Go's 21), with
// "Infinity"/"-Infinity"/"NaN"/"-0" spellings and a sign+≥2-digit exponent.
func formatDoubleMongo(d float64) string {
	switch {
	case math.IsNaN(d):
		return "NaN"
	case math.IsInf(d, 1):
		return "Infinity"
	case math.IsInf(d, -1):
		return "-Infinity"
	case d == 0:
		if math.Signbit(d) {
			return "-0"
		}
		return "0"
	}
	s := strconv.FormatFloat(d, 'e', -1, 64) // "[-]D[.DDD]e±EE": one leading digit
	neg := false
	if s[0] == '-' {
		neg, s = true, s[1:]
	}
	ei := strings.IndexByte(s, 'e')
	mant, exp := s[:ei], s[ei+1:]
	digits := mant
	if dot := strings.IndexByte(mant, '.'); dot >= 0 {
		digits = mant[:dot] + mant[dot+1:]
	}
	e, _ := strconv.Atoi(exp) // decimal exponent of the leading digit
	var out string
	switch {
	case e < -4 || e >= 16: // scientific
		m := digits[:1]
		if len(digits) > 1 {
			m += "." + digits[1:]
		}
		sign, ae := "+", e
		if e < 0 {
			sign, ae = "-", -e
		}
		es := strconv.Itoa(ae)
		if len(es) < 2 {
			es = "0" + es
		}
		out = m + "e" + sign + es
	case e >= 0:
		if nd := len(digits); e >= nd-1 {
			out = digits + strings.Repeat("0", e-(nd-1))
		} else {
			out = digits[:e+1] + "." + digits[e+1:]
		}
	default: // e in [-4, -1]
		out = "0." + strings.Repeat("0", -e-1) + digits
	}
	if neg {
		out = "-" + out
	}
	return out
}

// --- numeric cast helpers (ConversionFailure on overflow / non-finite) ---

func convFail(format string, args ...any) error {
	return mongoerr.Newf(mongoerr.CodeConversionFailure, format, args...)
}

func castDoubleToInt(d float64) (value.Value, error) {
	if math.IsNaN(d) {
		return nil, convFail("Attempt to convert NaN value to integer type in $convert with no onError value")
	}
	if math.IsInf(d, 0) {
		return nil, convFail("Attempt to convert infinity value to integer type in $convert with no onError value")
	}
	if d < math.MinInt32 || d > math.MaxInt32 {
		return nil, convFail("Conversion would overflow target type in $convert with no onError value: %v", d)
	}
	return value.Int32(int32(d)), nil
}

func castDoubleToLong(d float64) (value.Value, error) {
	if math.IsNaN(d) {
		return nil, convFail("Attempt to convert NaN value to integer type in $convert with no onError value")
	}
	if math.IsInf(d, 0) {
		return nil, convFail("Attempt to convert infinity value to integer type in $convert with no onError value")
	}
	// kLongLongMaxPlusOneAsDouble = 2^63; MinInt64 (-2^63) is exactly representable.
	if d < -9223372036854775808.0 || d >= 9223372036854775808.0 {
		return nil, convFail("Conversion would overflow target type in $convert with no onError value: %v", d)
	}
	return value.Int64(int64(d)), nil
}

func castLongToInt(n int64) (value.Value, error) {
	if n < math.MinInt32 || n > math.MaxInt32 {
		return nil, convFail("Conversion would overflow target type in $convert with no onError value: ")
	}
	return value.Int32(int32(n)), nil
}

// castDecimalToLong is performCastDecimalToInt(NumberLong): round toward zero; NaN/±Inf/overflow are
// ConversionFailure.
func castDecimalToLong(d value.Decimal) (value.Value, error) {
	if d.IsNaN() {
		return nil, convFail("Attempt to convert NaN value to integer type in $convert with no onError value")
	}
	n, ok := d.Int64Trunc()
	if !ok {
		if isDecimalInf(d) {
			return nil, convFail("Attempt to convert infinity value to integer type in $convert with no onError value")
		}
		return nil, convFail("Conversion would overflow target type in $convert with no onError value: %s", d.String())
	}
	return value.Int64(n), nil
}

func castDecimalToInt(d value.Decimal) (value.Value, error) {
	v, err := castDecimalToLong(d)
	if err != nil {
		return nil, err
	}
	n := int64(v.(value.Int64))
	if n < math.MinInt32 || n > math.MaxInt32 {
		return nil, convFail("Conversion would overflow target type in $convert with no onError value: %s", d.String())
	}
	return value.Int32(int32(n)), nil
}

func isDecimalInf(d value.Decimal) bool { return strings.Contains(d.String(), "Inf") }

// numberToDate is performCastNumberToDate: long → millis; double/decimal → millis via the integer cast.
func numberToDate(v value.Value) (value.Value, error) {
	switch x := v.(type) {
	case value.Int64:
		return value.Datetime(int64(x)), nil
	case value.Double:
		r, err := castDoubleToLong(float64(x))
		if err != nil {
			return nil, err
		}
		return value.Datetime(int64(r.(value.Int64))), nil
	case value.Decimal:
		r, err := castDecimalToLong(x)
		if err != nil {
			return nil, err
		}
		return value.Datetime(int64(r.(value.Int64))), nil
	}
	return nil, convFail("number to date")
}

// mkDecimal builds a Decimal from a decimal string (used for exact integer/bool conversions).
func mkDecimal(s string) value.Value {
	d, err := bson.ParseDecimal128(s)
	if err != nil {
		panic("convert: bad decimal literal " + s)
	}
	h, l := d.GetBytes()
	return value.Decimal{H: h, L: l}
}

// --- string → number / objectId (NumberParser semantics) ---

// rejectHexPrefix is mongod's explicit lowercase-"0x" guard applied to every string→number target
// (NumberParser would otherwise accept "0x…" as a hex double). Note it is lowercase-only: "0X…" is not
// rejected here (it falls through to the target's parser).
func rejectHexPrefix(s string) error {
	if strings.HasPrefix(s, "0x") {
		return convFail("Illegal hexadecimal input in $convert with no onError value: %s", s)
	}
	return nil
}

func parseStringToInt(v value.Value) (value.Value, error) {
	s := string(v.(value.Str))
	if err := rejectHexPrefix(s); err != nil {
		return nil, err
	}
	n, err := strconv.ParseInt(s, 10, 32)
	if err != nil {
		return nil, convFail("Failed to parse number '%s' in $convert with no onError value", s)
	}
	return value.Int32(int32(n)), nil
}

func parseStringToLong(v value.Value) (value.Value, error) {
	s := string(v.(value.Str))
	if err := rejectHexPrefix(s); err != nil {
		return nil, err
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return nil, convFail("Failed to parse number '%s' in $convert with no onError value", s)
	}
	return value.Int64(n), nil
}

// parseStringToDouble matches NumberParser base-0: decimal/scientific/inf/nan, a leading sign, no
// whitespace, whole string. mongod's strtod accepts an uppercase-"0X" hex value with no binary
// exponent (e.g. "0X1f" → 31); Go's ParseFloat requires a 'p' exponent for hex, so one is appended.
func parseStringToDouble(v value.Value) (value.Value, error) {
	s := string(v.(value.Str))
	if err := rejectHexPrefix(s); err != nil {
		return nil, err
	}
	parse := s
	if strings.HasPrefix(s, "0X") && !strings.ContainsAny(s, "pP") {
		parse = s + "p0"
	}
	f, err := strconv.ParseFloat(parse, 64)
	if err != nil {
		return nil, convFail("Failed to parse number '%s' in $convert with no onError value", s)
	}
	if math.IsNaN(f) {
		// Go's NaN payload differs from mongod's strtod NaN; use the canonical quiet-NaN bits.
		return value.Double(math.Float64frombits(0x7FF8000000000000)), nil
	}
	if f == 0 && nonzeroSignificand(s) {
		// mongod's NumberParser rejects underflow; Go's ParseFloat silently returns 0.
		return nil, convFail("Failed to parse number '%s' in $convert with no onError value", s)
	}
	return value.Double(f), nil
}

// nonzeroSignificand reports whether s has a nonzero significand digit (used to detect underflow: a
// string that parses to 0.0 but is not a zero literal).
func nonzeroSignificand(s string) bool {
	s = strings.TrimLeft(s, "+-")
	s = strings.TrimPrefix(strings.TrimPrefix(s, "0x"), "0X")
	if i := strings.IndexAny(s, "eEpP"); i >= 0 {
		s = s[:i]
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c >= '1' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') {
			return true
		}
	}
	return false
}

func parseStringToDecimal(v value.Value) (value.Value, error) {
	s := string(v.(value.Str))
	if err := rejectHexPrefix(s); err != nil {
		return nil, err
	}
	d, err := bson.ParseDecimal128(s)
	if err != nil {
		return nil, convFail("Failed to parse number '%s' in $convert with no onError value", s)
	}
	h, l := d.GetBytes()
	return value.Decimal{H: h, L: l}, nil
}

// parseStringToOID is OID::createFromString: exactly 24 hexadecimal characters.
func parseStringToOID(v value.Value) (value.Value, error) {
	s := string(v.(value.Str))
	if len(s) != 24 {
		return nil, convFail("Failed to parse objectId '%s' in $convert with no onError value: "+
			"Invalid string length for parsing to OID, expected 24 but found %d", s, len(s))
	}
	var o value.ObjectID
	for i := 0; i < 12; i++ {
		hi, ok1 := hexNibble(s[2*i])
		lo, ok2 := hexNibble(s[2*i+1])
		if !ok1 || !ok2 {
			return nil, convFail("Failed to parse objectId '%s' in $convert with no onError value: Invalid character", s)
		}
		o[i] = hi<<4 | lo
	}
	return o, nil
}

func hexNibble(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

// decimalToDouble is performCastDecimalToDouble: round ties-to-even; a finite decimal that overflows to
// ±Inf is a ConversionFailure (a NaN/±Inf input passes through unflagged).
func decimalToDouble(v value.Value) (value.Value, error) {
	d := v.(value.Decimal)
	if d.IsNaN() {
		return value.Double(math.Float64frombits(0x7FF8000000000000)), nil // canonical quiet NaN bits
	}
	f := value.CoerceToDouble(d) // big.Rat.Float64 → round-half-to-even, mongod's kRoundTiesToEven
	if f == 0 && strings.HasPrefix(d.String(), "-") {
		f = math.Copysign(0, -1) // big.Rat drops the zero sign; mongod keeps the decimal's sign
	}
	if !isDecimalInf(d) && math.IsInf(f, 0) {
		return nil, convFail("Conversion would overflow target type in $convert with no onError value: %s", d.String())
	}
	return value.Double(f), nil
}

// doubleToDecimal is coerceToDecimal(double) = Decimal128(double): the double rounded to 15 significant
// decimal digits (mongod's 15-digit cohort), preserving trailing zeros. FormatFloat 'e' with precision
// 14 yields 15 significant digits (round ties-to-even, matching), which ParseDecimal128 keeps in cohort.
// (A NaN double yields the canonical decimal NaN; mongod propagates the double's NaN payload into the
// decimal, a non-contractual difference tracked in docs/issues/decimal-update-bytes.md.)
func doubleToDecimal(v value.Value) (value.Value, error) {
	d := float64(v.(value.Double))
	var s string
	switch {
	case math.IsNaN(d):
		s = "NaN"
	case math.IsInf(d, 1):
		s = "Infinity"
	case math.IsInf(d, -1):
		s = "-Infinity"
	case d == 0:
		s = "0" // mongod's Decimal128(0.0) is the cohort "0", not the 15-digit "0E-14"
		if math.Signbit(d) {
			s = "-0"
		}
	default:
		s = strconv.FormatFloat(d, 'e', 14, 64)
	}
	dec, err := bson.ParseDecimal128(s)
	if err != nil {
		return nil, convFail("Failed to convert double to decimal: %s", s)
	}
	h, l := dec.GetBytes()
	return value.Decimal{H: h, L: l}, nil
}

// --- the conversion table ---

type convKey struct{ in, target value.Type }
type convFn func(v value.Value) (value.Value, error)

func identityConv(v value.Value) (value.Value, error) { return v, nil }

// deferredConv is a cell mongod supports that moncko has not implemented yet: a loud Unimplemented
// (115), never a silent ConversionFailure.
func deferredConv(v value.Value) (value.Value, error) {
	return nil, mongoerr.Unimplemented("this $convert conversion")
}

var convTable = map[convKey]convFn{
	// from double
	{value.TypeDouble, value.TypeString}: func(v value.Value) (value.Value, error) {
		return value.Str(formatDoubleMongo(float64(v.(value.Double)))), nil
	},
	{value.TypeDouble, value.TypeDouble}:     identityConv,
	{value.TypeDouble, value.TypeDate}:       numberToDate,
	{value.TypeDouble, value.TypeInt32}:      func(v value.Value) (value.Value, error) { return castDoubleToInt(float64(v.(value.Double))) },
	{value.TypeDouble, value.TypeInt64}:      func(v value.Value) (value.Value, error) { return castDoubleToLong(float64(v.(value.Double))) },
	{value.TypeDouble, value.TypeDecimal128}: doubleToDecimal,

	// from string
	{value.TypeString, value.TypeDouble}:     parseStringToDouble,
	{value.TypeString, value.TypeObjectID}:   parseStringToOID,
	{value.TypeString, value.TypeString}:     identityConv,
	{value.TypeString, value.TypeDate}:       deferredConv, // permanently deferred (free-form parser)
	{value.TypeString, value.TypeInt32}:      parseStringToInt,
	{value.TypeString, value.TypeInt64}:      parseStringToLong,
	{value.TypeString, value.TypeDecimal128}: parseStringToDecimal,
	// string→BinData and the BinData→ cells need the format/subtype arguments, so they are handled
	// directly in performConversion rather than via this (value-only) table.

	// from objectId
	{value.TypeObjectID, value.TypeString}: func(v value.Value) (value.Value, error) {
		return value.Str(oidHex(v.(value.ObjectID))), nil
	},
	{value.TypeObjectID, value.TypeObjectID}: identityConv,
	{value.TypeObjectID, value.TypeDate}: func(v value.Value) (value.Value, error) {
		ms, _ := coerceToDateMillis(v)
		return value.Datetime(ms), nil
	},

	// from bool
	{value.TypeBool, value.TypeDouble}: func(v value.Value) (value.Value, error) {
		if bool(v.(value.Bool)) {
			return value.Double(1), nil
		}
		return value.Double(0), nil
	},
	{value.TypeBool, value.TypeString}: func(v value.Value) (value.Value, error) {
		if bool(v.(value.Bool)) {
			return value.Str("true"), nil
		}
		return value.Str("false"), nil
	},
	{value.TypeBool, value.TypeInt32}: func(v value.Value) (value.Value, error) {
		if bool(v.(value.Bool)) {
			return value.Int32(1), nil
		}
		return value.Int32(0), nil
	},
	{value.TypeBool, value.TypeInt64}: func(v value.Value) (value.Value, error) {
		if bool(v.(value.Bool)) {
			return value.Int64(1), nil
		}
		return value.Int64(0), nil
	},
	{value.TypeBool, value.TypeDecimal128}: func(v value.Value) (value.Value, error) {
		if bool(v.(value.Bool)) {
			return mkDecimal("1"), nil
		}
		return mkDecimal("0"), nil
	},

	// from date
	{value.TypeDate, value.TypeDouble}: func(v value.Value) (value.Value, error) {
		return value.Double(float64(int64(v.(value.Datetime)))), nil
	},
	{value.TypeDate, value.TypeString}: func(v value.Value) (value.Value, error) {
		return formatDate("%Y-%m-%dT%H:%M:%S.%LZ", int64(v.(value.Datetime)), time.UTC)
	},
	{value.TypeDate, value.TypeDate}: identityConv,
	{value.TypeDate, value.TypeInt64}: func(v value.Value) (value.Value, error) {
		return value.Int64(int64(v.(value.Datetime))), nil
	},
	{value.TypeDate, value.TypeDecimal128}: func(v value.Value) (value.Value, error) {
		return mkDecimal(strconv.FormatInt(int64(v.(value.Datetime)), 10)), nil
	},

	// from timestamp
	{value.TypeTimestamp, value.TypeDate}: func(v value.Value) (value.Value, error) {
		ms, _ := coerceToDateMillis(v)
		return value.Datetime(ms), nil
	},

	// from int
	{value.TypeInt32, value.TypeDouble}: func(v value.Value) (value.Value, error) { return value.Double(value.CoerceToDouble(v)), nil },
	{value.TypeInt32, value.TypeString}: func(v value.Value) (value.Value, error) {
		return value.Str(strconv.FormatInt(int64(v.(value.Int32)), 10)), nil
	},
	{value.TypeInt32, value.TypeInt32}: identityConv,
	{value.TypeInt32, value.TypeInt64}: func(v value.Value) (value.Value, error) { return value.Int64(int64(v.(value.Int32))), nil },
	{value.TypeInt32, value.TypeDecimal128}: func(v value.Value) (value.Value, error) {
		return mkDecimal(strconv.FormatInt(int64(v.(value.Int32)), 10)), nil
	},

	// from long
	{value.TypeInt64, value.TypeDouble}: func(v value.Value) (value.Value, error) { return value.Double(value.CoerceToDouble(v)), nil },
	{value.TypeInt64, value.TypeString}: func(v value.Value) (value.Value, error) {
		return value.Str(strconv.FormatInt(int64(v.(value.Int64)), 10)), nil
	},
	{value.TypeInt64, value.TypeDate}:  numberToDate,
	{value.TypeInt64, value.TypeInt32}: func(v value.Value) (value.Value, error) { return castLongToInt(int64(v.(value.Int64))) },
	{value.TypeInt64, value.TypeInt64}: identityConv,
	{value.TypeInt64, value.TypeDecimal128}: func(v value.Value) (value.Value, error) {
		return mkDecimal(strconv.FormatInt(int64(v.(value.Int64)), 10)), nil
	},

	// from decimal
	{value.TypeDecimal128, value.TypeDouble}: decimalToDouble,
	{value.TypeDecimal128, value.TypeString}: func(v value.Value) (value.Value, error) {
		return value.Str(v.(value.Decimal).String()), nil
	},
	{value.TypeDecimal128, value.TypeDate}:       numberToDate,
	{value.TypeDecimal128, value.TypeInt32}:      func(v value.Value) (value.Value, error) { return castDecimalToInt(v.(value.Decimal)) },
	{value.TypeDecimal128, value.TypeInt64}:      func(v value.Value) (value.Value, error) { return castDecimalToLong(v.(value.Decimal)) },
	{value.TypeDecimal128, value.TypeDecimal128}: identityConv,
}

func oidHex(o value.ObjectID) string {
	const hexd = "0123456789abcdef"
	var b [24]byte
	for i, c := range o {
		b[i*2] = hexd[c>>4]
		b[i*2+1] = hexd[c&0xf]
	}
	return string(b[:])
}

// performConversion dispatches a conversion. Target Bool is a uniform coerceToBool over any non-nullish
// input; the BinData cells (which need the format/subtype arguments) are handled inline; everything else
// goes through the value-only table. MinKey/MaxKey participate only as a Bool target; anything with no
// cell is ConversionFailure.
func performConversion(targetType value.Type, subtype value.Value, input value.Value, format binDataFormat, formatPresent bool) (value.Value, error) {
	inType := input.Type()
	if targetType == value.TypeBool {
		return value.Bool(value.CoerceToBool(input)), nil
	}
	unsupported := func() error {
		return convFail("Unsupported conversion from %s to %s in $convert with no onError value", typeName(input), targetType.Name())
	}
	// BinData cells: string→BinData and BinData→BinData need a subtype; string→BinData and BinData→string
	// need a format (4341115 if absent — NOT a ConversionFailure).
	switch {
	case targetType == value.TypeBinData && inType == value.TypeString:
		if !formatPresent {
			return nil, mongoerr.New(mongoerr.CodeConvertFormatMissing, "Format must be specified when converting from 'string' to 'binData'")
		}
		st, err := computeBinDataType(subtype)
		if err != nil {
			return nil, err
		}
		return stringToBinData(string(input.(value.Str)), format, st)
	case targetType == value.TypeBinData && inType == value.TypeBinData:
		st, err := computeBinDataType(subtype)
		if err != nil {
			return nil, err
		}
		b := input.(value.Binary)
		return value.Binary{Subtype: st, Data: b.Data}, nil
	case inType == value.TypeBinData && targetType == value.TypeString:
		if !formatPresent {
			return nil, mongoerr.New(mongoerr.CodeConvertFormatMissing, "Format must be specified when converting from 'binData' to 'string'")
		}
		return binDataToString(input.(value.Binary), format)
	case targetType == value.TypeBinData || inType == value.TypeBinData:
		return nil, unsupported() // any other BinData combo (e.g. int→binData) has no cell
	}
	if inType == value.TypeMinKey || inType == value.TypeMaxKey ||
		targetType == value.TypeMinKey || targetType == value.TypeMaxKey {
		return nil, unsupported()
	}
	fn, ok := convTable[convKey{inType, targetType}]
	if !ok {
		return nil, unsupported()
	}
	return fn(input)
}

// computeTargetType is ExpressionConvert::computeTargetType: a string type alias ("missing" → the EOO
// target), a numeric integral BSON type code, else FailedToParse.
func computeTargetType(v value.Value) (value.Type, error) {
	if s, ok := v.(value.Str); ok {
		if string(s) == "missing" {
			return targetTypeMissing, nil
		}
		t, ok := value.TypeFromAlias(string(s))
		if !ok {
			return 0, mongoerr.Newf(mongoerr.CodeBadValue, "Unknown type name: %s", string(s))
		}
		return t, nil
	}
	if value.IsNumeric(v) {
		n, ok := value.Integral32(v)
		if !ok {
			return 0, mongoerr.New(mongoerr.CodeFailedToParse, "In $convert, numeric 'to' argument is not an integer")
		}
		t, ok := value.TypeFromNumber(n)
		if !ok {
			return 0, mongoerr.Newf(mongoerr.CodeFailedToParse,
				"In $convert, numeric value for 'to' does not correspond to a BSON type: %d", n)
		}
		return t, nil
	}
	return 0, mongoerr.Newf(mongoerr.CodeFailedToParse,
		"$convert's 'to' argument must be a string or number, but is %s", typeName(v))
}

// parseConvertTarget is ConvertTargetTypeInfo::parse: nullish 'to' → no target (→ null result); an
// object form reads its 'type' and 'subtype' fields (subtype defaults to BinDataGeneral=0, consumed
// only by the BinData cells); else the scalar is the type.
func parseConvertTarget(toVal value.Value) (targetType value.Type, subtype value.Value, haveTarget bool, err error) {
	if isNullish(toVal) {
		return 0, nil, false, nil
	}
	typeVal := toVal
	subtype = value.Value(value.Int32(0))
	if doc, ok := toVal.(*value.Document); ok {
		if typeVal, ok = doc.Get("type"); !ok {
			typeVal = value.Missing{}
		}
		if st, ok := doc.Get("subtype"); ok {
			subtype = st
		}
	}
	t, err := computeTargetType(typeVal)
	if err != nil {
		return 0, nil, false, err
	}
	return t, subtype, true, nil
}

// binDataFormat is mongod's BinDataFormat: how a BinData is decoded from / encoded to a string.
type binDataFormat int

const (
	fmtAuto binDataFormat = iota
	fmtBase64
	fmtBase64Url
	fmtHex
	fmtUtf8
	fmtUuid
)

// parseBinDataFormat is mongod's parseBinDataFormat: nullish → not present; a non-string is 4341114; an
// unrecognized format string is 4341125. Validation runs for every $convert though only BinData cells
// consume the result.
func parseBinDataFormat(formatVal value.Value) (binDataFormat, bool, error) {
	if isNullish(formatVal) {
		return 0, false, nil
	}
	s, ok := formatVal.(value.Str)
	if !ok {
		return 0, false, mongoerr.Newf(mongoerr.CodeConvertFormatType,
			"$convert requires that 'format' be a string, found: %s", typeName(formatVal))
	}
	m := map[string]binDataFormat{"auto": fmtAuto, "base64": fmtBase64, "base64url": fmtBase64Url, "hex": fmtHex, "utf8": fmtUtf8, "uuid": fmtUuid}
	f, ok := m[string(s)]
	if !ok {
		return 0, false, mongoerr.Newf(mongoerr.CodeConvertFormatInvalid, "Invalid 'format' argument for $convert: %s", string(s))
	}
	return f, true, nil
}

// computeBinDataType is ExpressionConvert::ConversionTable::computeBinDataType: the target BinData
// subtype, which must be an integral number in 0–8 (predefined) or 128–255 (user-defined). It is read
// only when the target is BinData; its errors (4341106/4341107/4341108) are NOT ConversionFailure.
func computeBinDataType(v value.Value) (byte, error) {
	if !value.IsNumeric(v) {
		return 0, mongoerr.Newf(mongoerr.CodeConvertSubtypeType,
			"For BinData, $convert's 'subtype' argument must be a number, but is %s", typeName(v))
	}
	n, ok := value.Integral32(v)
	if !ok {
		return 0, mongoerr.New(mongoerr.CodeConvertSubtypeNotInt, "In $convert, numeric 'subtype' argument is not an integer")
	}
	// isValidBinDataType (0–9 predefined, incl. Vector=9) ∪ isValidUserDefinedBinDataType (128–255).
	if !((n >= 0 && n <= 9) || (n >= 128 && n <= 255)) {
		return 0, mongoerr.Newf(mongoerr.CodeConvertSubtypeRange,
			"In $convert, numeric value for 'subtype' does not correspond to a BinData type: %d", n)
	}
	return byte(n), nil
}

const binSubtypeUUID = 4 // BinDataType::newUUID

// stringToBinData decodes a string into a BinData of the target subtype per the format (mongod's
// parseStringToBinData). The UUID format requires the newUUID subtype and vice versa (a mismatch, and
// any decode failure, surface as ConversionFailure).
func stringToBinData(s string, format binDataFormat, subtype byte) (value.Value, error) {
	if (format == fmtUuid) != (subtype == binSubtypeUUID) {
		return nil, convFail("Failed to parse BinData '%s' in $convert with no onError value: "+
			"Only the 'uuid' format is allowed with the UUID subtype", s)
	}
	var data []byte
	var err error
	switch format {
	case fmtBase64:
		data, err = base64.StdEncoding.DecodeString(s)
	case fmtBase64Url:
		data, err = base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
	case fmtHex:
		data, err = hex.DecodeString(s)
	case fmtUtf8:
		if !utf8.ValidString(s) {
			err = errInvalidUTF8
		} else {
			data = []byte(s)
		}
	case fmtUuid:
		data, err = uuidParse(s)
	default: // fmtAuto is not a valid string→BinData format
		err = errInvalidFormat
	}
	if err != nil {
		return nil, convFail("Failed to parse BinData '%s' in $convert with no onError value", s)
	}
	return value.Binary{Subtype: subtype, Data: data}, nil
}

// binDataToString encodes a BinData to a string per the format (mongod's performConvertBinDataToString).
func binDataToString(b value.Binary, format binDataFormat) (value.Value, error) {
	isUUID := b.Subtype == binSubtypeUUID && len(b.Data) == 16
	switch format {
	case fmtAuto:
		if isUUID {
			return value.Str(uuidFormat(b.Data)), nil
		}
		return value.Str(base64.StdEncoding.EncodeToString(b.Data)), nil
	case fmtBase64:
		return value.Str(base64.StdEncoding.EncodeToString(b.Data)), nil
	case fmtBase64Url:
		return value.Str(base64.RawURLEncoding.EncodeToString(b.Data)), nil
	case fmtHex:
		return value.Str(strings.ToUpper(hex.EncodeToString(b.Data))), nil // mongod's hexblob::encode is uppercase
	case fmtUtf8:
		if !utf8.Valid(b.Data) {
			return nil, convFail("Failed to convert BinData to string in $convert with no onError value: BinData does not represent a valid UTF-8 string")
		}
		return value.Str(string(b.Data)), nil
	case fmtUuid:
		if !isUUID {
			return nil, convFail("Failed to convert BinData to string in $convert with no onError value: BinData does not represent a valid UUID")
		}
		return value.Str(uuidFormat(b.Data)), nil
	}
	return nil, convFail("invalid BinData format")
}

var errInvalidUTF8 = mongoerr.New(mongoerr.CodeBadValue, "invalid UTF-8")
var errInvalidFormat = mongoerr.New(mongoerr.CodeBadValue, "invalid format")

// uuidParse parses the canonical 8-4-4-4-12 hex UUID string into 16 bytes.
func uuidParse(s string) ([]byte, error) {
	if len(s) != 36 || s[8] != '-' || s[13] != '-' || s[18] != '-' || s[23] != '-' {
		return nil, mongoerr.Newf(mongoerr.CodeBadValue, "Invalid UUID string: %s", s)
	}
	b := make([]byte, 16)
	j := 0
	for i := 0; i < 36; i++ {
		if s[i] == '-' {
			continue
		}
		hi, ok1 := hexNibble(s[i])
		i++
		lo, ok2 := hexNibble(s[i])
		if !ok1 || !ok2 {
			return nil, mongoerr.Newf(mongoerr.CodeBadValue, "Invalid UUID string: %s", s)
		}
		b[j] = hi<<4 | lo
		j++
	}
	return b, nil
}

func uuidFormat(b []byte) string {
	h := hex.EncodeToString(b)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

func isConversionFailure(err error) bool {
	var ce *mongoerr.CommandError
	return errors.As(err, &ce) && ce.Code == mongoerr.CodeConversionFailure
}

// --- the $convert expression node ---

type convertExpr struct {
	input, to       Expr
	format          Expr // nil if absent
	onError, onNull Expr // nil if absent
}

func (*convertExpr) isExpr() {}

func (e *convertExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	toVal, err := e.to.Eval(ctx)
	if err != nil {
		return nil, err
	}
	inputVal, err := e.input.Eval(ctx)
	if err != nil {
		return nil, err
	}
	var formatVal value.Value = value.Missing{}
	if e.format != nil {
		if formatVal, err = e.format.Eval(ctx); err != nil {
			return nil, err
		}
	}
	// Parse 'to' and 'format' before the input-nullish short-circuit's converse: mongod parses the
	// target (which can throw FailedToParse), then short-circuits a nullish input to onNull, then a
	// nullish target to null, then validates format, then converts (catching ConversionFailure).
	targetType, subtype, haveTarget, err := parseConvertTarget(toVal)
	if err != nil {
		return nil, err
	}
	if isNullish(inputVal) {
		if e.onNull != nil {
			return e.onNull.Eval(ctx)
		}
		return value.Null{}, nil
	}
	if !haveTarget {
		return value.Null{}, nil
	}
	format, formatPresent, err := parseBinDataFormat(formatVal)
	if err != nil {
		return nil, err
	}
	res, cerr := performConversion(targetType, subtype, inputVal, format, formatPresent)
	if cerr != nil {
		if e.onError != nil && isConversionFailure(cerr) {
			return e.onError.Eval(ctx)
		}
		return nil, cerr
	}
	return res, nil
}

func (e *convertExpr) Optimize() (Expr, error) {
	for _, p := range []*Expr{&e.input, &e.to, &e.format, &e.onError, &e.onNull} {
		if *p != nil {
			o, err := (*p).Optimize()
			if err != nil {
				return nil, err
			}
			*p = o
		}
	}
	// Fold only when every child is constant (mongod's allNullOrConstant case); onError/onNull are
	// evaluated lazily, so a non-constant onError/onNull blocks folding even if the conversion would
	// not need them.
	allConst := isConst(e.input) && isConst(e.to) &&
		(e.format == nil || isConst(e.format)) &&
		(e.onError == nil || isConst(e.onError)) && (e.onNull == nil || isConst(e.onNull))
	if allConst {
		v, err := e.Eval(&EvalCtx{Root: value.NewDocument()})
		if err != nil {
			return nil, err
		}
		return &constant{v}, nil
	}
	return e, nil
}

func parseConvert(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	if rv.Type != bson.TypeEmbeddedDocument {
		return nil, mongoerr.Newf(mongoerr.CodeFailedToParse,
			"$convert expects an object of named arguments but found: %s", rv.Type.String())
	}
	doc, _ := rv.DocumentOK()
	elems, err := bson.Raw(doc).Elements()
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed $convert object")
	}
	e := &convertExpr{}
	for _, el := range elems {
		var dst *Expr
		switch el.Key() {
		case "input":
			dst = &e.input
		case "to":
			dst = &e.to
		case "format":
			dst = &e.format
		case "onError":
			dst = &e.onError
		case "onNull":
			dst = &e.onNull
		default:
			return nil, mongoerr.Newf(mongoerr.CodeFailedToParse, "$convert found an unknown argument: %s", el.Key())
		}
		if *dst, err = parseOperand(el.Value(), pc); err != nil {
			return nil, err
		}
	}
	if e.input == nil {
		return nil, mongoerr.New(mongoerr.CodeFailedToParse, "Missing 'input' parameter to $convert")
	}
	if e.to == nil {
		return nil, mongoerr.New(mongoerr.CodeFailedToParse, "Missing 'to' parameter to $convert")
	}
	return e, nil
}

// parseConvertAlias parses a $to* shorthand: a single argument (singleton array or unwrapped, 50723)
// desugared to $convert with a fixed 'to' (and, for $toString/$toUUID, an implicit format). When
// subtype ≥ 0 (only $toUUID), 'to' is the {type, subtype} object form.
func parseConvertAlias(op, to, format string, subtype int) func(bson.RawValue, *parseCtx) (Expr, error) {
	var toConst Expr
	if subtype >= 0 {
		d := value.NewDocument()
		d.Set("type", value.Str(to))
		d.Set("subtype", value.Int32(int32(subtype)))
		toConst = &constant{d}
	} else {
		toConst = &constant{value.Str(to)}
	}
	return func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
		args, err := parseArgs(rv, pc)
		if err != nil {
			return nil, err
		}
		if len(args) != 1 {
			return nil, mongoerr.Newf(mongoerr.CodeConvertAliasArity,
				"%s requires a single argument, got %d", op, len(args))
		}
		e := &convertExpr{input: args[0], to: toConst}
		if format != "" {
			e.format = &constant{value.Str(format)}
		}
		return e, nil
	}
}
