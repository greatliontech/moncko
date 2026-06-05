package expr

import (
	"math"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// Trigonometric expressions (expression_trigonometric.h r8.0.23) over int32/int64/double — bounded
// ($sin/$cos/$tan/$asin/$acos/$atanh/$acosh), unbounded ($atan/$sinh/$cosh/$tanh/$asinh), the
// two-argument $atan2, and the $degreesToRadians/$radiansToDegrees conversions. A decimal argument is
// loud-unimplemented (the single-arg ops via singleNumericExpr, $atan2 via twoNumericExpr) — mongod's
// decimal128 trig has no Go equivalent in the available decimal backend. Results are doubles whose low
// bits are compared under bounded tolerance (libm vs Go math).

// trigUnbounded returns a single-numeric fn applying fn to the operand coerced to double.
func trigUnbounded(fn func(float64) float64) func(value.Value) (value.Value, error) {
	return func(v value.Value) (value.Value, error) {
		return value.Double(fn(value.CoerceToDouble(v))), nil
	}
}

// trigBounded returns a single-numeric fn for a bounded trig function: NaN bypasses the bound check
// (mongod returns fn(NaN)=NaN), an out-of-domain value is 50989. Bounds are inclusive or exclusive per
// ExpressionBoundedTrigonometric ([-1,1] for asin/acos/atanh; [1,+Inf] for acosh; (-Inf,+Inf) — i.e.
// finite only — for sin/cos/tan).
func trigBounded(op string, fn func(float64) float64, lower, upper float64, inclusive bool) func(value.Value) (value.Value, error) {
	return func(v value.Value) (value.Value, error) {
		d := value.CoerceToDouble(v)
		if !math.IsNaN(d) {
			var inBounds bool
			if inclusive {
				inBounds = d >= lower && d <= upper
			} else {
				inBounds = d > lower && d < upper
			}
			if !inBounds {
				return nil, mongoerr.Newf(mongoerr.CodeTrigOutOfBounds,
					"cannot apply %s to %v, value must be in bounds", op, d)
			}
		}
		return value.Double(fn(d)), nil
	}
}

// degreeRadian returns a single-numeric fn multiplying the operand (as double) by factor — mongod's
// $degreesToRadians (×π/180) and $radiansToDegrees (×180/π), unbounded.
func degreeRadian(factor float64) func(value.Value) (value.Value, error) {
	return func(v value.Value) (value.Value, error) {
		return value.Double(value.CoerceToDouble(v) * factor), nil
	}
}

// --- two-numeric-argument base (ExpressionTwoNumericArgs): arg1 nullish→null / non-numeric→51044,
// then arg2 nullish→null / non-numeric→51045, decimal→loud-unimplemented; the per-op fn handles the
// int/long/double pair. ($atan2 is the only user; $log/$pow have their own codes.) ---

type twoNumericExpr struct {
	op   string
	fn   func(a, b value.Value) (value.Value, error)
	args []Expr
}

func (*twoNumericExpr) isExpr() {}

func (e *twoNumericExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	a, err := e.args[0].Eval(ctx)
	if err != nil {
		return nil, err
	}
	if isNullish(a) {
		return value.Null{}, nil
	}
	if !value.IsNumeric(a) {
		return nil, mongoerr.Newf(mongoerr.CodeTwoNumericArg1, "%s only supports numeric types, not %s", e.op, typeName(a))
	}
	b, err := e.args[1].Eval(ctx) // arg2 is evaluated only after arg1 validates (mongod order)
	if err != nil {
		return nil, err
	}
	if isNullish(b) {
		return value.Null{}, nil
	}
	if !value.IsNumeric(b) {
		return nil, mongoerr.Newf(mongoerr.CodeTwoNumericArg2, "%s only supports numeric types, not %s", e.op, typeName(b))
	}
	if isDecimalVal(a) || isDecimalVal(b) {
		return nil, mathDecimalUnimplemented(e.op)
	}
	return e.fn(a, b)
}

func (e *twoNumericExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

func parseTwoNumeric(op string, fn func(a, b value.Value) (value.Value, error)) func(bson.RawValue, *parseCtx) (Expr, error) {
	return func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
		args, err := parseArgs(rv, pc)
		if err != nil {
			return nil, err
		}
		if len(args) != 2 {
			return nil, arityErr(op, 2, len(args))
		}
		return &twoNumericExpr{op: op, fn: fn, args: args}, nil
	}
}

func atan2Numeric(a, b value.Value) (value.Value, error) {
	return value.Double(math.Atan2(value.CoerceToDouble(a), value.CoerceToDouble(b))), nil
}
