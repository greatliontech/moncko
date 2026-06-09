package expr

import (
	"math"
	"math/bits"
	"strconv"
	"strings"
	"time"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// string.go — string-manipulation expression operators (expression.cpp). This file holds the
// coercion-free, string-strict ops: $concat (any nullish arg → null; any non-string non-nullish → 16702)
// and $strLenBytes / $strLenCP (a non-string argument — INCLUDING nullish — errors, 34473 / 34471). The
// codes are classic and verified identical on the SBE aggregate path (probe). $strLenBytes is the byte
// length; $strLenCP counts UTF-8 code points (non-continuation bytes), matching str::lengthInUTF8CodePoints.

// concatExpr is $concat (ExpressionConcat): it concatenates its string arguments left to right, returns
// null if ANY argument is nullish, and errors (16702) on a non-string non-nullish argument. Zero args
// yields the empty string.
type concatExpr struct {
	args []Expr
}

func (*concatExpr) isExpr() {}

func (e *concatExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	var sb strings.Builder
	for _, a := range e.args {
		v, err := a.Eval(ctx)
		if err != nil {
			return nil, err
		}
		if isNullish(v) {
			return value.Null{}, nil
		}
		s, ok := v.(value.Str)
		if !ok {
			return nil, mongoerr.Newf(mongoerr.CodeConcatNonString, "$concat only supports strings, not %s", typeName(v))
		}
		sb.WriteString(string(s))
	}
	return value.Str(sb.String()), nil
}

// Optimize mirrors ExpressionNary::optimize for $concat (associative, not commutative): it merges each
// run of consecutive constant operands, which surfaces a non-string-constant 16702 at parse even when an
// earlier dynamic operand would be nullish at runtime.
func (e *concatExpr) Optimize() (Expr, error) {
	if err := optimizeKids(e.args); err != nil {
		return nil, err
	}
	return optimizeNaryAssociative(e.args, func(a []Expr) Expr { return &concatExpr{args: a} })
}

func parseConcat(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	return &concatExpr{args: args}, nil
}

// strLenExpr is $strLenBytes (cp=false) or $strLenCP (cp=true). The argument must be a string; any other
// type, including a nullish value, errors. $strLenBytes returns the byte length, $strLenCP the number of
// UTF-8 code points (bytes whose high bits are not the 10xxxxxx continuation marker).
type strLenExpr struct {
	op   string
	cp   bool
	code mongoerr.Code
	args []Expr
}

func (*strLenExpr) isExpr() {}

func (e *strLenExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	v, err := e.args[0].Eval(ctx)
	if err != nil {
		return nil, err
	}
	s, ok := v.(value.Str)
	if !ok {
		return nil, mongoerr.Newf(e.code, "%s requires a string argument, found: %s", e.op, typeName(v))
	}
	if e.cp {
		return value.Int32(int32(codePointLen(string(s)))), nil
	}
	return value.Int32(int32(len(s))), nil
}

func (e *strLenExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

// codePointLen counts UTF-8 code points the way mongod does (str::lengthInUTF8CodePoints): one per byte
// that is not a 10xxxxxx continuation byte. For valid UTF-8 this is the rune count.
func codePointLen(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i]&0xC0 != 0x80 {
			n++
		}
	}
	return n
}

func parseStrLen(op string, cp bool, code mongoerr.Code) func(bson.RawValue, *parseCtx) (Expr, error) {
	return func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
		args, err := parseArgs(rv, pc)
		if err != nil {
			return nil, err
		}
		if len(args) != 1 {
			return nil, arityErr(op, 1, len(args))
		}
		return &strLenExpr{op: op, cp: cp, code: code, args: args}, nil
	}
}

// coerceToString mirrors Value::coerceToString (value.cpp): string/symbol/code → the raw string;
// int/long → base-10; double → C printf %g (default precision 6, lossy — matching str::stream<<double,
// builder.h SBNUM "%g"); decimal → its canonical Decimal128 string; null/missing/undefined → "". A Date
// renders as the UTC ISO string (kIsoFormatStringZ "%Y-%m-%dT%H:%M:%S.%LZ") — the SAME date→string output
// $convert/$toString use (convert.go's {Date,String} entry is the identical formatDate call). A Timestamp
// coerces via mongod's ctime/local-tz Timestamp::toStringPretty, which stays loud-unimplemented (see the
// Timestamp case). Any other type errors 16007.
func coerceToString(v value.Value) (string, error) {
	switch x := v.(type) {
	case value.Str:
		return string(x), nil
	case value.Symbol:
		return string(x), nil
	case value.JavaScript:
		return string(x), nil
	case value.Int32:
		return strconv.FormatInt(int64(x), 10), nil
	case value.Int64:
		return strconv.FormatInt(int64(x), 10), nil
	case value.Double:
		return formatDoubleG(float64(x)), nil
	case value.Decimal:
		return x.String(), nil
	case value.Null, value.Missing, value.Undefined:
		return "", nil
	case value.Datetime:
		// value.cpp Value::coerceToString's Date case → utcZone().formatDate(kIsoFormatStringZ); reuse the
		// identical UTC-ISO render $convert/$toString(Date) use. A year ∉ [0,9999] surfaces formatDate's 18537
		// range error, exactly as $toString(Date) does — never a silent wrong string.
		s, err := formatDate("%Y-%m-%dT%H:%M:%S.%LZ", int64(x), time.UTC)
		if err != nil {
			return "", err
		}
		return string(s.(value.Str)), nil
	case value.Timestamp:
		// Timestamp::toStringPretty → time_t_to_String_short(secs):increment renders a year-dropped
		// "%b %e %H:%M:%S" in the server's LOCAL timezone (ctime_r/localtime). That output is environment-
		// coupled (server TZ) and outside moncko's UTC date subsystem, so it stays loud-unimplemented
		// (deferred) rather than a silent wrong string.
		return "", mongoerr.Unimplemented("coercing a timestamp to string (ctime/local-tz toStringPretty, deferred)")
	default:
		return "", mongoerr.Newf(mongoerr.CodeCoerceToStringType, "can't convert from BSON type %s to String", typeName(v))
	}
}

// formatDoubleG reproduces C's snprintf("%g", x) (default precision 6) — mongod's StringBuilder
// operator<<(double). Go's 'g' with precision 6 is byte-identical for finite values; NaN/±Inf print as
// C does ("nan"/"inf"/"-inf"), where Go's default would give "NaN"/"+Inf"/"-Inf".
func formatDoubleG(x float64) string {
	switch {
	case math.IsNaN(x):
		return "nan"
	case math.IsInf(x, 1):
		return "inf"
	case math.IsInf(x, -1):
		return "-inf"
	}
	return strconv.FormatFloat(x, 'g', 6, 64)
}

// asciiLower / asciiUpper fold case the way boost::to_lower / boost::to_upper do under mongod's C locale:
// only A-Z / a-z transform. Every byte ≥ 0x80 (all multibyte UTF-8) is left untouched, so "HÉLLO"
// lowercases to "hÉllo".
func asciiLower(s string) string {
	b := []byte(s)
	for i := range b {
		if b[i] >= 'A' && b[i] <= 'Z' {
			b[i] += 'a' - 'A'
		}
	}
	return string(b)
}

func asciiUpper(s string) string {
	b := []byte(s)
	for i := range b {
		if b[i] >= 'a' && b[i] <= 'z' {
			b[i] -= 'a' - 'A'
		}
	}
	return string(b)
}

// caseExpr is $toLower (upper=false) or $toUpper (upper=true) — ExpressionToLower/ToUpper: coerce the
// single argument to a string, then ASCII-fold its case.
type caseExpr struct {
	op    string
	upper bool
	args  []Expr
}

func (*caseExpr) isExpr() {}

func (e *caseExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	v, err := e.args[0].Eval(ctx)
	if err != nil {
		return nil, err
	}
	s, err := coerceToString(v)
	if err != nil {
		return nil, err
	}
	if e.upper {
		return value.Str(asciiUpper(s)), nil
	}
	return value.Str(asciiLower(s)), nil
}

func (e *caseExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

func parseCase(op string, upper bool) func(bson.RawValue, *parseCtx) (Expr, error) {
	return func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
		args, err := parseArgs(rv, pc)
		if err != nil {
			return nil, err
		}
		if len(args) != 1 {
			return nil, arityErr(op, 1, len(args))
		}
		return &caseExpr{op: op, upper: upper, args: args}, nil
	}
}

// strcasecmpExpr is $strcasecmp (ExpressionStrcasecmp): coerce both arguments to strings, ASCII-uppercase
// both, and compare — returning -1, 0, or 1. Both arguments are evaluated before either is coerced.
type strcasecmpExpr struct {
	args []Expr
}

func (*strcasecmpExpr) isExpr() {}

func (e *strcasecmpExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	a, err := e.args[0].Eval(ctx)
	if err != nil {
		return nil, err
	}
	b, err := e.args[1].Eval(ctx)
	if err != nil {
		return nil, err
	}
	sa, err := coerceToString(a)
	if err != nil {
		return nil, err
	}
	sb, err := coerceToString(b)
	if err != nil {
		return nil, err
	}
	return value.Int32(int32(strings.Compare(asciiUpper(sa), asciiUpper(sb)))), nil
}

func (e *strcasecmpExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

func parseStrcasecmp(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	if len(args) != 2 {
		return nil, arityErr("$strcasecmp", 2, len(args))
	}
	return &strcasecmpExpr{args: args}, nil
}

// isCont reports whether b is a UTF-8 continuation byte (10xxxxxx) — str::isUTF8ContinuationByte.
func isCont(b byte) bool { return b&0xC0 == 0x80 }

// codePointBytes is str::getCodePointLength: the number of bytes in the UTF-8 code point that begins
// with lead byte b (1 for ASCII; otherwise the count of leading one-bits). An invalid lead byte can
// return > 4, which the $substrCP walk rejects.
func codePointBytes(b byte) int {
	if b&0x80 == 0 {
		return 1
	}
	return bits.LeadingZeros8(^b)
}

// substrCoerceToLong is Value::coerceToLong for $substrBytes' index/length: int/long exactly, double
// truncated toward zero with a 31109 out-of-[int64]-range guard (assertValueInRangeLong). A NumberDecimal
// index hits mongod's quirky union-aliased range check; rather than reproduce that, it is loud-deferred.
func substrCoerceToLong(v value.Value) (int64, error) {
	switch x := v.(type) {
	case value.Int32:
		return int64(x), nil
	case value.Int64:
		return int64(x), nil
	case value.Double:
		f := float64(x)
		const twoTo63 = 9223372036854775808.0 // kLongLongMaxPlusOneAsDouble
		if math.IsNaN(f) || f < -twoTo63 || f >= twoTo63 {
			return 0, mongoerr.Newf(mongoerr.CodeCoerceOutOfRangeLong, "Can't coerce out of range value %s to long", formatDoubleG(f))
		}
		return int64(f), nil // truncation toward zero
	case value.Decimal:
		return 0, mongoerr.Unimplemented("$substrBytes/$substr with a NumberDecimal index (rides with decimal coercion)")
	}
	return 0, nil // unreachable: callers check IsNumeric first
}

// substrBytesExpr is $substrBytes / $substr (ExpressionSubstrBytes; $substr is a deprecated alias that
// parses identically). It coerces the input to a string and returns the BYTE substring [lower, lower+
// length): lower/length must be numeric (16034/16035), lower >= 0 after a truncating coerceToLong
// (50752), a negative length means "the rest of the string", and the range must not begin (28656) or end
// (28657) inside a UTF-8 character. A lower at or past the end yields "".
type substrBytesExpr struct {
	op   string
	args []Expr
}

func (*substrBytesExpr) isExpr() {}

func (e *substrBytesExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	sv, err := e.args[0].Eval(ctx)
	if err != nil {
		return nil, err
	}
	lv, err := e.args[1].Eval(ctx)
	if err != nil {
		return nil, err
	}
	gv, err := e.args[2].Eval(ctx)
	if err != nil {
		return nil, err
	}
	str, err := coerceToString(sv)
	if err != nil {
		return nil, err
	}
	if !value.IsNumeric(lv) {
		return nil, mongoerr.Newf(mongoerr.CodeSubstrBytesStartType, "%s:  starting index must be a numeric type (is BSON type %s)", e.op, typeName(lv))
	}
	if !value.IsNumeric(gv) {
		return nil, mongoerr.Newf(mongoerr.CodeSubstrBytesLenType, "%s:  length must be a numeric type (is BSON type %s)", e.op, typeName(gv))
	}
	lower, err := substrCoerceToLong(lv)
	if err != nil {
		return nil, err
	}
	if lower < 0 {
		return nil, mongoerr.Newf(mongoerr.CodeSubstrBytesStartNeg, "%s:  starting index must be non-negative (got: %d)", e.op, lower)
	}
	signedLen, err := substrCoerceToLong(gv)
	if err != nil {
		return nil, err
	}
	strlen := int64(len(str))
	length := signedLen
	if signedLen < 0 {
		length = strlen // negative length → the rest of the string
	}
	if lower < strlen && isCont(str[lower]) {
		return nil, mongoerr.Newf(mongoerr.CodeSubstrBytesStartCont, "%s:  Invalid range, starting index is a UTF-8 continuation byte.", e.op)
	}
	// 28657 fires only when the end falls strictly inside the string (lower+length < strlen) — computed
	// overflow-safe (length < strlen-lower implies lower+length < strlen, and both are bounded).
	if lower < strlen && length < strlen-lower && isCont(str[lower+length]) {
		return nil, mongoerr.Newf(mongoerr.CodeSubstrBytesEndCont, "%s:  Invalid range, ending index is in the middle of a UTF-8 character.", e.op)
	}
	if lower >= strlen {
		return value.Str(""), nil
	}
	end := strlen
	if length < strlen-lower {
		end = lower + length
	}
	return value.Str(str[lower:end]), nil
}

func (e *substrBytesExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

// substrCPExpr is $substrCP (ExpressionSubstrCP): like $substrBytes but the index and length count UTF-8
// CODE POINTS. The index/length must be numeric (34450/34452) AND integral in int32 range (34451/34453,
// via Value::integral — a fractional double is rejected), length >= 0 (34454, NOT "rest of string"), and
// index >= 0 (34455). The walk advances whole code points (34456-34459 guard malformed UTF-8).
type substrCPExpr struct {
	args []Expr
}

func (*substrCPExpr) isExpr() {}

func (e *substrCPExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	sv, err := e.args[0].Eval(ctx)
	if err != nil {
		return nil, err
	}
	lv, err := e.args[1].Eval(ctx)
	if err != nil {
		return nil, err
	}
	gv, err := e.args[2].Eval(ctx)
	if err != nil {
		return nil, err
	}
	str, err := coerceToString(sv)
	if err != nil {
		return nil, err
	}
	if !value.IsNumeric(lv) {
		return nil, mongoerr.Newf(mongoerr.CodeSubstrCPStartType, "$substrCP: starting index must be a numeric type (is BSON type %s)", typeName(lv))
	}
	start64, ok := value.Integral32(lv)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeSubstrCPStartIntegral, "$substrCP: starting index cannot be represented as a 32-bit integral value: %s", coerceNumStr(lv))
	}
	if !value.IsNumeric(gv) {
		return nil, mongoerr.Newf(mongoerr.CodeSubstrCPLenType, "$substrCP: length must be a numeric type (is BSON type %s)", typeName(gv))
	}
	len64, ok := value.Integral32(gv)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeSubstrCPLenIntegral, "$substrCP: length cannot be represented as a 32-bit integral value: %s", coerceNumStr(gv))
	}
	start, length := int(start64), int(len64)
	if length < 0 {
		return nil, mongoerr.New(mongoerr.CodeSubstrCPLenNeg, "$substrCP: length must be a nonnegative integer.")
	}
	if start < 0 {
		return nil, mongoerr.New(mongoerr.CodeSubstrCPStartNeg, "$substrCP: the starting index must be nonnegative integer.")
	}
	startBytes := 0
	for i := 0; i < start; i++ {
		if startBytes >= len(str) {
			return value.Str(""), nil
		}
		if isCont(str[startBytes]) {
			return nil, mongoerr.New(mongoerr.CodeSubstrCPBadUTF8, "$substrCP: invalid UTF-8 string")
		}
		cpl := codePointBytes(str[startBytes])
		if cpl > 4 {
			return nil, mongoerr.New(mongoerr.CodeSubstrCPBadUTF8, "$substrCP: invalid UTF-8 string")
		}
		startBytes += cpl
	}
	endBytes := startBytes
	for i := 0; i < length && endBytes < len(str); i++ {
		if isCont(str[endBytes]) {
			return nil, mongoerr.New(mongoerr.CodeSubstrCPBadUTF8, "$substrCP: invalid UTF-8 string")
		}
		cpl := codePointBytes(str[endBytes])
		if cpl > 4 {
			return nil, mongoerr.New(mongoerr.CodeSubstrCPBadUTF8, "$substrCP: invalid UTF-8 string")
		}
		endBytes += cpl
	}
	if startBytes > len(str) {
		startBytes = len(str)
	}
	if endBytes > len(str) {
		endBytes = len(str)
	}
	return value.Str(str[startBytes:endBytes]), nil
}

func (e *substrCPExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

// coerceNumStr renders a numeric value for the $substrCP non-integral error message (Value::toString). It
// is best-effort (the message is non-contractual; only the code is pinned).
func coerceNumStr(v value.Value) string {
	switch x := v.(type) {
	case value.Int32:
		return strconv.FormatInt(int64(x), 10)
	case value.Int64:
		return strconv.FormatInt(int64(x), 10)
	case value.Double:
		return formatDoubleG(float64(x))
	case value.Decimal:
		return x.String()
	default:
		return typeName(v)
	}
}

func parseSubstrBytes(op string) func(bson.RawValue, *parseCtx) (Expr, error) {
	return func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
		args, err := parseArgs(rv, pc)
		if err != nil {
			return nil, err
		}
		if len(args) != 3 {
			return nil, arityErr(op, 3, len(args))
		}
		return &substrBytesExpr{op: op, args: args}, nil
	}
}

func parseSubstrCP(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	if len(args) != 3 {
		return nil, arityErr("$substrCP", 3, len(args))
	}
	return &substrCPExpr{args: args}, nil
}

// splitExpr is $split (ExpressionSplit): splits the input string on every occurrence of a non-empty
// separator and returns the array of pieces. Either argument being nullish yields null (checked before
// the type checks); a non-string input/separator errors (40085/40086); an empty separator errors
// (40087). The split is byte-wise (std::search), matching strings.Split — a trailing separator yields a
// trailing "", and no match yields a one-element array of the whole string.
type splitExpr struct {
	args []Expr
}

func (*splitExpr) isExpr() {}

func (e *splitExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	in, err := e.args[0].Eval(ctx)
	if err != nil {
		return nil, err
	}
	sep, err := e.args[1].Eval(ctx)
	if err != nil {
		return nil, err
	}
	if isNullish(in) || isNullish(sep) {
		return value.Null{}, nil
	}
	is, ok := in.(value.Str)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeSplitInputType, "$split requires an expression that evaluates to a string as a first argument, found: %s", typeName(in))
	}
	ss, ok := sep.(value.Str)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeSplitSepType, "$split requires an expression that evaluates to a string as a second argument, found: %s", typeName(sep))
	}
	if ss == "" {
		return nil, mongoerr.New(mongoerr.CodeSplitEmptySep, "$split requires a non-empty separator")
	}
	parts := strings.Split(string(is), string(ss))
	out := make(value.Array, len(parts))
	for i, p := range parts {
		out[i] = value.Str(p)
	}
	return out, nil
}

func (e *splitExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

func parseSplit(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	if len(args) != 2 {
		return nil, arityErr("$split", 2, len(args))
	}
	return &splitExpr{args: args}, nil
}

// defaultTrimWhitespace is str_trim_utils::kDefaultTrimWhitespaceChars — the code points $trim/$ltrim/
// $rtrim strip when no 'chars' is given, each as its UTF-8 bytes: NUL, the ASCII whitespace run, NBSP,
// the Ogham space, and the En-quad…Hair-space block.
var defaultTrimWhitespace = []string{
	"\x00", " ", "\t", "\n", "\v", "\f", "\r",
	" ", " ",
	" ", " ", " ", " ", " ", " ",
	" ", " ", " ", " ", " ",
}

// trimCodePointLen is str_trim_utils::numberOfBytesForCodePoint: the UTF-8 byte count for the code point
// beginning with lead byte b (4/3/2 for the multibyte lead patterns, else 1 — an invalid lead byte
// degrades to 1, as mongod's does).
func trimCodePointLen(b byte) int {
	switch {
	case b&0xF8 == 0xF0:
		return 4
	case b&0xF0 == 0xE0:
		return 3
	case b&0xE0 == 0xC0:
		return 2
	default:
		return 1
	}
}

// extractTrimCodePoints splits the 'chars' string into its code points (one byte-slice each), erroring
// 5156305 on a continuation byte where a code point should start (invalid UTF-8) — str_trim_utils::
// extractCodePointsFromChars.
func extractTrimCodePoints(s string) ([]string, error) {
	var cps []string
	i := 0
	for i < len(s) {
		if isCont(s[i]) {
			return nil, mongoerr.New(mongoerr.CodeTrimInvalidUTF8,
				`Failed to parse "chars" argument to $trim/$ltrim/$rtrim: Detected invalid UTF-8. Got continuation byte when expecting the start of a new code point.`)
		}
		end := i + trimCodePointLen(s[i])
		if end > len(s) {
			end = len(s)
		}
		cps = append(cps, s[i:end])
		i = end
	}
	return cps, nil
}

// cpMatchesAt reports whether the bytes of code point cp appear in input starting at idx (false past the
// end) — str_trim_utils::codePointMatchesAtIndex.
func cpMatchesAt(input string, idx int, cp string) bool {
	for i := 0; i < len(cp); i++ {
		if idx+i >= len(input) || input[idx+i] != cp[i] {
			return false
		}
	}
	return true
}

// doTrim strips, from the requested ends, any leading/trailing run of code points in cps (byte-wise
// matching) — str_trim_utils::doTrim/trimFromLeft/trimFromRight.
func doTrim(input string, cps []string, trimLeft, trimRight bool) string {
	left, right := 0, len(input)
	if trimLeft {
	leftLoop:
		for left < right {
			for _, cp := range cps {
				if len(cp) > 0 && cpMatchesAt(input, left, cp) {
					left += len(cp)
					continue leftLoop
				}
			}
			break
		}
	}
	if trimRight {
	rightLoop:
		for right > left {
			for _, cp := range cps {
				n := len(cp)
				if n > 0 && right-left >= n && cpMatchesAt(input, right-n, cp) {
					right -= n
					continue rightLoop
				}
			}
			break
		}
	}
	return input[left:right]
}

// trimExpr is $trim / $ltrim / $rtrim (ExpressionTrim). Object form {input, chars?}: input nullish → null,
// non-string → 50699; chars (a code-point set) absent → the default whitespace set, nullish → null,
// non-string → 50700. The trim is byte-wise code-point matching from the requested end(s).
type trimExpr struct {
	op    string
	left  bool
	right bool
	input Expr
	chars Expr // nil when the 'chars' argument is absent
}

func (*trimExpr) isExpr() {}

func (e *trimExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	in, err := e.input.Eval(ctx)
	if err != nil {
		return nil, err
	}
	if isNullish(in) {
		return value.Null{}, nil
	}
	is, ok := in.(value.Str)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeTrimInputType, "%s requires its input to be a string, got a value of type %s instead.", e.op, typeName(in))
	}
	cps := defaultTrimWhitespace
	if e.chars != nil {
		cv, err := e.chars.Eval(ctx)
		if err != nil {
			return nil, err
		}
		if isNullish(cv) {
			return value.Null{}, nil
		}
		cs, ok := cv.(value.Str)
		if !ok {
			return nil, mongoerr.Newf(mongoerr.CodeTrimCharsType, "%s requires 'chars' to be a string, got a value of type %s instead.", e.op, typeName(cv))
		}
		if cps, err = extractTrimCodePoints(string(cs)); err != nil {
			return nil, err
		}
	}
	return value.Str(doTrim(string(is), cps, e.left, e.right)), nil
}

func (e *trimExpr) Optimize() (Expr, error) {
	in, err := e.input.Optimize()
	if err != nil {
		return nil, err
	}
	e.input = in
	allConst := isConst(e.input)
	if e.chars != nil {
		ch, err := e.chars.Optimize()
		if err != nil {
			return nil, err
		}
		e.chars = ch
		allConst = allConst && isConst(e.chars)
	}
	if allConst { // ExpressionTrim::optimize folds when input (and chars, if present) are constant
		v, err := e.Eval(&EvalCtx{Root: value.NewDocument()})
		if err != nil {
			return nil, err
		}
		return &constant{v}, nil
	}
	return e, nil
}

// replaceExpr is $replaceOne (all=false) or $replaceAll (all=true) — ExpressionReplaceOne/All. Object
// form {input, find, replacement}: each must be a string or nullish (else 51746/51745/51744, checked in
// that order), and any nullish argument makes the result null. The match is byte-wise. Unlike most
// string ops, ExpressionReplaceBase::optimize does NOT constant-fold, so a constant bad argument surfaces
// per-document (not at parse) — Optimize only optimizes the children.
type replaceExpr struct {
	op          string
	all         bool
	input       Expr
	find        Expr
	replacement Expr
}

func (*replaceExpr) isExpr() {}

func (e *replaceExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	in, err := e.input.Eval(ctx)
	if err != nil {
		return nil, err
	}
	fnd, err := e.find.Eval(ctx)
	if err != nil {
		return nil, err
	}
	rep, err := e.replacement.Eval(ctx)
	if err != nil {
		return nil, err
	}
	inStr, inOK := in.(value.Str)
	if !inOK && !isNullish(in) {
		return nil, mongoerr.Newf(mongoerr.CodeReplaceInputType, "%s requires that 'input' be a string, found: %s", e.op, typeName(in))
	}
	fndStr, fndOK := fnd.(value.Str)
	if !fndOK && !isNullish(fnd) {
		return nil, mongoerr.Newf(mongoerr.CodeReplaceFindType, "%s requires that 'find' be a string, found: %s", e.op, typeName(fnd))
	}
	repStr, repOK := rep.(value.Str)
	if !repOK && !isNullish(rep) {
		return nil, mongoerr.Newf(mongoerr.CodeReplaceReplacementType, "%s requires that 'replacement' be a string, found: %s", e.op, typeName(rep))
	}
	if isNullish(in) || isNullish(fnd) || isNullish(rep) {
		return value.Null{}, nil
	}
	if e.all {
		return value.Str(replaceAll(string(inStr), string(fndStr), string(repStr))), nil
	}
	return value.Str(strings.Replace(string(inStr), string(fndStr), string(repStr), 1)), nil
}

func (e *replaceExpr) Optimize() (Expr, error) {
	in, err := e.input.Optimize()
	if err != nil {
		return nil, err
	}
	e.input = in
	fnd, err := e.find.Optimize()
	if err != nil {
		return nil, err
	}
	e.find = fnd
	rep, err := e.replacement.Optimize()
	if err != nil {
		return nil, err
	}
	e.replacement = rep
	return e, nil
}

// replaceAll is ExpressionReplaceAll::_doEval: replace every non-overlapping occurrence of find. An empty
// find inserts the replacement around every BYTE (not rune — mongod iterates bytes), so strings.ReplaceAll
// (which inserts around runes) cannot be used for that case.
func replaceAll(input, find, replacement string) string {
	if find == "" {
		var sb strings.Builder
		for i := 0; i < len(input); i++ {
			sb.WriteString(replacement)
			sb.WriteByte(input[i])
		}
		sb.WriteString(replacement)
		return sb.String()
	}
	return strings.ReplaceAll(input, find, replacement)
}

func parseReplace(op string, all bool) func(bson.RawValue, *parseCtx) (Expr, error) {
	return func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
		if rv.Type != bson.TypeEmbeddedDocument {
			return nil, mongoerr.Newf(mongoerr.CodeReplaceNotObject, "%s requires an object as an argument, found: %s", op, rv.Type.String())
		}
		doc, _ := rv.DocumentOK()
		elems, err := bson.Raw(doc).Elements()
		if err != nil {
			return nil, mongoerr.Newf(mongoerr.CodeBadValue, "malformed %s object", op)
		}
		var inputRV, findRV, repRV bson.RawValue
		var haveInput, haveFind, haveRep bool
		for _, el := range elems {
			switch el.Key() {
			case "input":
				inputRV, haveInput = el.Value(), true
			case "find":
				findRV, haveFind = el.Value(), true
			case "replacement":
				repRV, haveRep = el.Value(), true
			default:
				return nil, mongoerr.Newf(mongoerr.CodeReplaceUnknownArg, "%s found an unknown argument: %s", op, el.Key())
			}
		}
		if !haveInput {
			return nil, mongoerr.Newf(mongoerr.CodeReplaceMissingInput, "%s requires 'input' to be specified", op)
		}
		if !haveFind {
			return nil, mongoerr.Newf(mongoerr.CodeReplaceMissingFind, "%s requires 'find' to be specified", op)
		}
		if !haveRep {
			return nil, mongoerr.Newf(mongoerr.CodeReplaceMissingReplacement, "%s requires 'replacement' to be specified", op)
		}
		e := &replaceExpr{op: op, all: all}
		if e.input, err = parseOperand(inputRV, pc); err != nil {
			return nil, err
		}
		if e.find, err = parseOperand(findRV, pc); err != nil {
			return nil, err
		}
		if e.replacement, err = parseOperand(repRV, pc); err != nil {
			return nil, err
		}
		return e, nil
	}
}

// stringHasTokenAt reports whether token's bytes occur in input starting at byte index idx — mongod's
// stringHasTokenAtIndex.
func stringHasTokenAt(idx int, input, token string) bool {
	if idx+len(token) > len(input) {
		return false
	}
	return input[idx:idx+len(token)] == token
}

// indexOfBytesExpr is $indexOfBytes (ExpressionIndexOfBytes, ranged arity 2-4): the BYTE index of the
// first occurrence of the token within input[start:end), or -1. A nullish input → null; a non-string
// input/token errors (40091/40092); the optional start/end indices must be integral & non-negative
// (40096/40097, via indexArg), and end is clamped to len(input).
type indexOfBytesExpr struct {
	args []Expr
}

func (*indexOfBytesExpr) isExpr() {}

func (e *indexOfBytesExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	sv, err := e.args[0].Eval(ctx)
	if err != nil {
		return nil, err
	}
	if isNullish(sv) {
		return value.Null{}, nil
	}
	is, ok := sv.(value.Str)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeIndexOfBytesInputType, "$indexOfBytes requires a string as the first argument, found: %s", typeName(sv))
	}
	tv, err := e.args[1].Eval(ctx)
	if err != nil {
		return nil, err
	}
	tok, ok := tv.(value.Str)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeIndexOfBytesTokenType, "$indexOfBytes requires a string as the second argument, found: %s", typeName(tv))
	}
	input, token := string(is), string(tok)
	start := 0
	if len(e.args) > 2 {
		v, err := e.args[2].Eval(ctx)
		if err != nil {
			return nil, err
		}
		if start, err = indexArg(v, "starting index"); err != nil {
			return nil, err
		}
	}
	end := len(input)
	if len(e.args) > 3 {
		v, err := e.args[3].Eval(ctx)
		if err != nil {
			return nil, err
		}
		e2, err := indexArg(v, "ending index")
		if err != nil {
			return nil, err
		}
		end = min(len(input), e2)
	}
	if start > len(input) || end < start {
		return value.Int32(-1), nil
	}
	pos := strings.Index(input[start:end], token)
	if pos < 0 {
		return value.Int32(-1), nil
	}
	return value.Int32(int32(start + pos)), nil
}

func (e *indexOfBytesExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

// indexOfCPExpr is $indexOfCP (ExpressionIndexOfCP, ranged arity 2-4): like $indexOfBytes but the result
// and the start/end bounds count UTF-8 CODE POINTS. Bad UTF-8 in the input errors 40095.
type indexOfCPExpr struct {
	args []Expr
}

func (*indexOfCPExpr) isExpr() {}

func (e *indexOfCPExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	sv, err := e.args[0].Eval(ctx)
	if err != nil {
		return nil, err
	}
	if isNullish(sv) {
		return value.Null{}, nil
	}
	is, ok := sv.(value.Str)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeIndexOfCPInputType, "$indexOfCP requires a string as the first argument, found: %s", typeName(sv))
	}
	tv, err := e.args[1].Eval(ctx)
	if err != nil {
		return nil, err
	}
	tok, ok := tv.(value.Str)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeIndexOfCPTokenType, "$indexOfCP requires a string as the second argument, found: %s", typeName(tv))
	}
	input, token := string(is), string(tok)
	startCP := 0
	if len(e.args) > 2 {
		v, err := e.args[2].Eval(ctx)
		if err != nil {
			return nil, err
		}
		if startCP, err = indexArg(v, "starting index"); err != nil {
			return nil, err
		}
	}
	// Walk the input to count its code points and find the byte offset of the start-th code point.
	cpLen, startByte := 0, 0
	for byteIx := 0; byteIx < len(input); cpLen++ {
		if cpLen == startCP {
			startByte = byteIx
		}
		if isCont(input[byteIx]) {
			return nil, mongoerr.New(mongoerr.CodeIndexOfCPBadUTF8, "$indexOfCP found bad UTF-8 in the input")
		}
		byteIx += codePointBytes(input[byteIx])
	}
	endCP := cpLen
	if len(e.args) > 3 {
		v, err := e.args[3].Eval(ctx)
		if err != nil {
			return nil, err
		}
		e2, err := indexArg(v, "ending index")
		if err != nil {
			return nil, err
		}
		endCP = min(cpLen, e2)
	}
	if endCP < startCP {
		return value.Int32(-1), nil
	}
	if startByte == 0 && input == "" && token == "" {
		return value.Int32(0), nil
	}
	curCP, byteIx := startCP, startByte
	for curCP < endCP {
		if stringHasTokenAt(byteIx, input, token) {
			return value.Int32(int32(curCP)), nil
		}
		byteIx += codePointBytes(input[byteIx])
		curCP++
	}
	return value.Int32(-1), nil
}

func (e *indexOfCPExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

func parseIndexOfStr(op string, cp bool) func(bson.RawValue, *parseCtx) (Expr, error) {
	return func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
		args, err := parseArgs(rv, pc)
		if err != nil {
			return nil, err
		}
		if len(args) < 2 || len(args) > 4 {
			return nil, rangedArityErr(op, 2, 4, len(args))
		}
		if cp {
			return &indexOfCPExpr{args: args}, nil
		}
		return &indexOfBytesExpr{args: args}, nil
	}
}

func parseTrim(op string, left, right bool) func(bson.RawValue, *parseCtx) (Expr, error) {
	return func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
		if rv.Type != bson.TypeEmbeddedDocument {
			return nil, mongoerr.Newf(mongoerr.CodeTrimNotObject, "%s only supports an object as an argument, found %s", op, rv.Type.String())
		}
		doc, _ := rv.DocumentOK()
		elems, err := bson.Raw(doc).Elements()
		if err != nil {
			return nil, mongoerr.Newf(mongoerr.CodeBadValue, "malformed %s object", op)
		}
		var inputRV, charsRV bson.RawValue
		var haveInput, haveChars bool
		for _, el := range elems {
			switch el.Key() {
			case "input":
				inputRV, haveInput = el.Value(), true
			case "chars":
				charsRV, haveChars = el.Value(), true
			default:
				return nil, mongoerr.Newf(mongoerr.CodeTrimUnknownArg, "%s found an unknown argument: %s", op, el.Key())
			}
		}
		if !haveInput {
			return nil, mongoerr.Newf(mongoerr.CodeTrimMissingInput, "%s requires an 'input' field", op)
		}
		input, err := parseOperand(inputRV, pc)
		if err != nil {
			return nil, err
		}
		e := &trimExpr{op: op, left: left, right: right, input: input}
		if haveChars {
			if e.chars, err = parseOperand(charsRV, pc); err != nil {
				return nil, err
			}
		}
		return e, nil
	}
}
