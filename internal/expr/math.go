package expr

import (
	"math"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// Math expressions ($abs/$ceil/$floor/$sqrt/$exp/$ln/$log10/$log/$pow + trig), grounded in
// expression.cpp / expression_trigonometric.h (v8.0). int32/int64/double are computed with Go's math
// (transcendental results compared under a relative tolerance — libm vs Go math differ by a few ULPs).
//
// Decimal: the EXACT/correctly-rounded ops $abs/$ceil/$floor/$sqrt go through the ericlagergren backend
// (value/decimal_math.go) and are byte-exact with mongod. The transcendentals $exp/$ln/$log10/$pow/$log
// and the trig family are loud-unimplemented for decimal (mathDecimalUnimplemented) — ericlagergren's
// decimal transcendentals are 1 ULP off mongod's Intel-BID rounding (docs/issues/decimal-math-ops.md).

func mathDecimalUnimplemented(op string) error {
	return mongoerr.Unimplemented(op + " with a decimal (NumberDecimal) argument")
}

// --- single-numeric-argument base (ExpressionSingleNumericArg): arity 1, nullish→null, non-numeric→
// 28765, decimal→loud-unimplemented; the per-op fn handles int32/int64/double. ---

type singleNumericExpr struct {
	op    string
	fn    func(value.Value) (value.Value, error)   // int/long/double path
	decFn func(value.Decimal) (value.Value, error) // decimal path; nil → loud-unimplemented
	args  []Expr
}

func (*singleNumericExpr) isExpr() {}

func (e *singleNumericExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	v, err := e.args[0].Eval(ctx)
	if err != nil {
		return nil, err
	}
	if isNullish(v) {
		return value.Null{}, nil
	}
	if !value.IsNumeric(v) {
		return nil, mongoerr.Newf(mongoerr.CodeMathNonNumeric, "%s only supports numeric types, not %s", e.op, typeName(v))
	}
	if d, ok := v.(value.Decimal); ok {
		if e.decFn != nil {
			return e.decFn(d)
		}
		return nil, mathDecimalUnimplemented(e.op)
	}
	return e.fn(v)
}

func (e *singleNumericExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

func parseSingleNumeric(op string, fn func(value.Value) (value.Value, error), decFn func(value.Decimal) (value.Value, error)) func(bson.RawValue, *parseCtx) (Expr, error) {
	return func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
		args, err := parseArgs(rv, pc)
		if err != nil {
			return nil, err
		}
		if len(args) != 1 {
			return nil, arityErr(op, 1, len(args))
		}
		return &singleNumericExpr{op: op, fn: fn, decFn: decFn, args: args}, nil
	}
}

// Decimal paths for the byte-exact single-numeric math ops (decimal_math.go in the value layer). The
// transcendentals (exp/ln/log10/pow) and trig are NOT here — ericlagergren is 1 ULP off mongod for
// those, so they stay loud-unimplemented for decimal (decimal-math-ops.md).
func decAbsFn(d value.Decimal) (value.Value, error)   { return value.DecAbs(d), nil }
func decCeilFn(d value.Decimal) (value.Value, error)  { return value.DecCeil(d), nil }
func decFloorFn(d value.Decimal) (value.Value, error) { return value.DecFloor(d), nil }

func decSqrtFn(d value.Decimal) (value.Value, error) {
	r, ok := value.DecSqrt(d)
	if !ok {
		return nil, mongoerr.New(mongoerr.CodeSqrtNegative, "$sqrt's argument must be greater than or equal to 0")
	}
	return r, nil
}

// asInt64 returns the int64 value of an int32/int64 (callers guard non-integers / decimal out).
func asInt64(v value.Value) int64 {
	switch x := v.(type) {
	case value.Int32:
		return int64(x)
	case value.Int64:
		return int64(x)
	}
	return 0
}

func isLongVal(v value.Value) bool { _, ok := v.(value.Int64); return ok }

// --- $abs ---

func absNumeric(v value.Value) (value.Value, error) {
	if d, ok := v.(value.Double); ok {
		return value.Double(math.Abs(float64(d))), nil
	}
	n := asInt64(v)
	if n == math.MinInt64 {
		return nil, mongoerr.New(mongoerr.CodeAbsLongMin, "can't take $abs of long long min")
	}
	if n < 0 {
		n = -n
	}
	if isLongVal(v) {
		return value.Int64(n), nil // a long stays a long
	}
	return value.IntOrLong(n), nil // an int → int32 if it fits, else int64 (abs of int32 min is 2^31)
}

// --- $ceil / $floor (int/long are already integral → unchanged) ---

func ceilNumeric(v value.Value) (value.Value, error) {
	if d, ok := v.(value.Double); ok {
		return value.Double(math.Ceil(float64(d))), nil
	}
	return v, nil
}

func floorNumeric(v value.Value) (value.Value, error) {
	if d, ok := v.(value.Double); ok {
		return value.Double(math.Floor(float64(d))), nil
	}
	return v, nil
}

// --- $sqrt (always a double for int/long/double; negative → 28714, NaN passes through) ---

func sqrtNumeric(v value.Value) (value.Value, error) {
	d := value.CoerceToDouble(v)
	if d < 0 { // NaN < 0 is false → sqrt(NaN) = NaN, no error (mongod's !(argDouble < 0))
		return nil, mongoerr.New(mongoerr.CodeSqrtNegative, "$sqrt's argument must be greater than or equal to 0")
	}
	return value.Double(math.Sqrt(d)), nil
}

// --- $exp / $ln / $log10 (always a double for int/long/double) ---

func expNumeric(v value.Value) (value.Value, error) {
	return value.Double(math.Exp(value.CoerceToDouble(v))), nil
}

func lnNumeric(v value.Value) (value.Value, error) {
	d := value.CoerceToDouble(v)
	if !(d > 0 || math.IsNaN(d)) {
		return nil, mongoerr.Newf(mongoerr.CodeLnNonPositive, "$ln's argument must be a positive number, but is %v", d)
	}
	return value.Double(math.Log(d)), nil
}

func log10Numeric(v value.Value) (value.Value, error) {
	d := value.CoerceToDouble(v)
	if !(d > 0 || math.IsNaN(d)) {
		return nil, mongoerr.Newf(mongoerr.CodeLog10NonPos, "$log10's argument must be a positive number, but is %v", d)
	}
	return value.Double(math.Log10(d)), nil
}

// --- $log ({arg, base}) — custom two-arg with its own codes (NOT the 51044/51045 base) ---

type logExpr struct{ args []Expr }

func (*logExpr) isExpr() {}

func (e *logExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	arg, err := e.args[0].Eval(ctx)
	if err != nil {
		return nil, err
	}
	base, err := e.args[1].Eval(ctx) // mongod evaluates BOTH before any nullish/type check
	if err != nil {
		return nil, err
	}
	if isNullish(arg) || isNullish(base) {
		return value.Null{}, nil
	}
	if !value.IsNumeric(arg) {
		return nil, mongoerr.Newf(mongoerr.CodeLogArgNonNum, "$log's argument must be numeric, not %s", typeName(arg))
	}
	if !value.IsNumeric(base) {
		return nil, mongoerr.Newf(mongoerr.CodeLogBaseNonNum, "$log's base must be numeric, not %s", typeName(base))
	}
	if isDecimalVal(arg) || isDecimalVal(base) {
		return nil, mathDecimalUnimplemented("$log")
	}
	argD := value.CoerceToDouble(arg)
	baseD := value.CoerceToDouble(base)
	if !(argD > 0 || math.IsNaN(argD)) {
		return nil, mongoerr.Newf(mongoerr.CodeLogArgNonPos, "$log's argument must be a positive number, but is %v", argD)
	}
	if !((baseD > 0 && baseD != 1) || math.IsNaN(baseD)) {
		return nil, mongoerr.Newf(mongoerr.CodeLogBaseInvalid, "$log's base must be a positive number not equal to 1, but is %v", baseD)
	}
	return value.Double(math.Log(argD) / math.Log(baseD)), nil
}

func (e *logExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

// --- $pow ({base, exp}) — custom two-arg; preserves an integer result when both args are int/long ---

type powExpr struct{ args []Expr }

func (*powExpr) isExpr() {}

func (e *powExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	base, err := e.args[0].Eval(ctx)
	if err != nil {
		return nil, err
	}
	exp, err := e.args[1].Eval(ctx)
	if err != nil {
		return nil, err
	}
	if isNullish(base) || isNullish(exp) {
		return value.Null{}, nil
	}
	if !value.IsNumeric(base) {
		return nil, mongoerr.Newf(mongoerr.CodePowBaseNonNum, "$pow's base must be numeric, not %s", typeName(base))
	}
	if !value.IsNumeric(exp) {
		return nil, mongoerr.Newf(mongoerr.CodePowExpNonNum, "$pow's exponent must be numeric, not %s", typeName(exp))
	}
	if isDecimalVal(base) || isDecimalVal(exp) {
		return nil, mathDecimalUnimplemented("$pow") // ericlagergren decimal pow is 1 ULP off (decimal-math-ops.md)
	}
	baseD := value.CoerceToDouble(base)
	expD := value.CoerceToDouble(exp)
	if baseD == 0 && expD < 0 {
		return nil, mongoerr.New(mongoerr.CodePowZeroNegExp, "$pow cannot take a base of 0 and a negative exponent")
	}
	if _, ok := base.(value.Double); ok {
		return value.Double(math.Pow(baseD, expD)), nil // either a double → double result
	}
	if _, ok := exp.(value.Double); ok {
		return value.Double(math.Pow(baseD, expD)), nil
	}
	// Both int/long: an integer result if it fits in int64, else a double.
	baseL, expL := asInt64(base), asInt64(exp)
	res, ok := powLong(baseL, expL)
	if !ok {
		return value.Double(math.Pow(float64(baseL), float64(expL))), nil
	}
	if isLongVal(base) || isLongVal(exp) {
		return value.Int64(res), nil
	}
	return value.IntOrLong(res), nil
}

func (e *powExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

// powLong computes base^exp as an int64 by exponentiation-by-squaring, returning (result, true) when
// it fits in int64. It returns (0, false) when the result cannot be represented (mongod uses a
// precomputed limit table for the same decision; an overflow-checked squaring is the equivalent —
// every intermediate square is bounded by the final magnitude, so it never false-negatives). The
// base 0/1/-1 and out-of-range-exponent shortcuts mirror ExpressionPow::evaluate.
func powLong(base, exp int64) (int64, bool) {
	switch base {
	case 0:
		if exp == 0 {
			return 1, true // 0^0 = 1
		}
		return 0, true // 0^x (x>0) = 0; x<0 was rejected (28764)
	case 1:
		return 1, true
	case -1:
		if exp%2 == 0 {
			return 1, true
		}
		return -1, true
	}
	if exp > 63 || exp < 0 { // |base|>=2 with such an exponent cannot fit in an int64
		return 0, false
	}
	result, b, e := int64(1), base, exp
	for e > 1 {
		if e%2 == 1 {
			r, of := value.MulOverflow(result, b)
			if of {
				return 0, false
			}
			result, e = r, e-1
		}
		sq, of := value.MulOverflow(b, b)
		if of {
			return 0, false
		}
		b, e = sq, e/2
	}
	if e == 1 {
		r, of := value.MulOverflow(result, b)
		if of {
			return 0, false
		}
		result = r
	}
	return result, true
}

// --- $round / $trunc ({value, precision?}) — quantize to `precision` decimal places ---

type roundTruncExpr struct {
	op       string
	tiesEven bool // true → $round (ties-to-even); false → $trunc (toward zero)
	args     []Expr
}

func (*roundTruncExpr) isExpr() {}

func (e *roundTruncExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	v, err := e.args[0].Eval(ctx)
	if err != nil {
		return nil, err
	}
	if isNullish(v) {
		return value.Null{}, nil
	}
	if !value.IsNumeric(v) {
		return nil, mongoerr.Newf(mongoerr.CodeRoundNonNumeric, "%s only supports numeric types, not %s", e.op, typeName(v))
	}
	precision := 0
	if len(e.args) == 2 {
		p, err := e.args[1].Eval(ctx)
		if err != nil {
			return nil, err
		}
		if isNullish(p) {
			return value.Null{}, nil
		}
		if !value.IsNumeric(p) { // mongod coerceToLong rejects a non-numeric precision first
			return nil, mongoerr.New(mongoerr.CodeCoerceToLong, "can't coerce a non-numeric precision to long")
		}
		p64, ok := value.Integral32(p)
		if !ok {
			return nil, mongoerr.Newf(mongoerr.CodeRoundPrecNonInt, "precision argument to %s must be a integral value", e.op)
		}
		if p64 < -20 || p64 > 100 {
			return nil, mongoerr.Newf(mongoerr.CodeRoundPrecRange,
				"cannot apply %s with precision value %d value must be in [-20, 100]", e.op, p64)
		}
		precision = int(p64)
	}
	r, ok := value.RoundTrunc(v, precision, e.tiesEven)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeRoundLongOverflow, "invalid conversion from Decimal128 result in %s", e.op)
	}
	return r, nil
}

func (e *roundTruncExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

func parseRoundTrunc(op string, tiesEven bool, rv bson.RawValue, pc *parseCtx) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	if len(args) < 1 || len(args) > 2 {
		return nil, mongoerr.Newf(mongoerr.CodeRangedArity,
			"Expression %s takes at least 1 arguments, and at most 2, but %d were passed in.", op, len(args))
	}
	return &roundTruncExpr{op: op, tiesEven: tiesEven, args: args}, nil
}

func parseLog(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	if len(args) != 2 {
		return nil, arityErr("$log", 2, len(args))
	}
	return &logExpr{args: args}, nil
}

func parsePow(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	if len(args) != 2 {
		return nil, arityErr("$pow", 2, len(args))
	}
	return &powExpr{args: args}, nil
}
