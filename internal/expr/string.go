package expr

import (
	"math"
	"strconv"
	"strings"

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

func (e *concatExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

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
// builder.h SBNUM "%g"); decimal → its canonical Decimal128 string; null/missing/undefined → "". Any
// other type errors 16007. Date and Timestamp DO coerce in mongod (ISO / pretty), but that formatting is
// part of the date subsystem and is loud-unimplemented here until it lands (never a silent wrong string).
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
	case value.Datetime, value.Timestamp:
		return "", mongoerr.Unimplemented("coercing a date/timestamp to string (rides with the date subsystem)")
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
