package expr

import (
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// bitwise.go — the integer bitwise expression operators (expression.cpp / safe_num.cpp). $bitAnd/$bitOr/
// $bitXor are variadic and fold from an identity ($bitAnd from all-ones -1, $bitOr/$bitXor from 0); a
// nullish operand makes the whole result null, and a non-int/long operand is a TypeMismatch (14). The
// result is a NumberLong if ANY operand (the identity excluded) is a long, else a NumberInt — mirroring
// SafeNum's int∘int→int, anything-with-long→long rule (an int operand is sign-extended into the int64
// fold, so the low bits are identical either way). $bitNot is a single int/long operand.

// intOrLong returns v's value sign-extended to int64, whether it is a long, and whether it is an integer
// type at all (int or long). A double/decimal/non-numeric is not an integer type here.
func intOrLong(v value.Value) (n int64, isLong, ok bool) {
	switch x := v.(type) {
	case value.Int32:
		return int64(x), false, true
	case value.Int64:
		return int64(x), true, true
	default:
		return 0, false, false
	}
}

// bitwiseExpr is $bitAnd/$bitOr/$bitXor (ExpressionBitwise, variadic).
type bitwiseExpr struct {
	op       string
	identity int64
	combine  func(a, b int64) int64
	args     []Expr
}

func (*bitwiseExpr) isExpr() {}

func (e *bitwiseExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	acc := e.identity
	isLong := false
	for _, a := range e.args {
		v, err := a.Eval(ctx)
		if err != nil {
			return nil, err
		}
		if isNullish(v) {
			return value.Null{}, nil
		}
		n, long, ok := intOrLong(v)
		if !ok {
			return nil, mongoerr.Newf(mongoerr.CodeTypeMismatch, "%s only supports int and long operands.", e.op)
		}
		acc = e.combine(acc, n)
		isLong = isLong || long
	}
	if isLong {
		return value.Int64(acc), nil
	}
	return value.Int32(int32(acc)), nil
}

// Optimize mirrors ExpressionNary::optimize for the bitwise ops (associative AND commutative): constant
// operands are gathered and merged, surfacing a non-int/long-constant TypeMismatch at parse even when an
// earlier dynamic operand would be nullish at runtime. Reordering is safe — the result type (long iff any
// operand is long) and value are order-independent.
func (e *bitwiseExpr) Optimize() (Expr, error) {
	if err := optimizeKids(e.args); err != nil {
		return nil, err
	}
	return optimizeNaryCommutative(e.args, func(a []Expr) Expr {
		return &bitwiseExpr{op: e.op, identity: e.identity, combine: e.combine, args: a}
	})
}

func parseBitwise(op string, identity int64, combine func(a, b int64) int64) func(bson.RawValue, *parseCtx) (Expr, error) {
	return func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
		args, err := parseArgs(rv, pc)
		if err != nil {
			return nil, err
		}
		return &bitwiseExpr{op: op, identity: identity, combine: combine, args: args}, nil
	}
}

// bitNotExpr is $bitNot (ExpressionSingleNumericArg): a nullish argument → null; a non-numeric argument →
// 28765 (the numeric() check); a numeric but non-integer argument (double/decimal) → TypeMismatch (14).
type bitNotExpr struct {
	args []Expr
}

func (*bitNotExpr) isExpr() {}

func (e *bitNotExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	v, err := e.args[0].Eval(ctx)
	if err != nil {
		return nil, err
	}
	if isNullish(v) {
		return value.Null{}, nil
	}
	if !value.IsNumeric(v) {
		return nil, mongoerr.Newf(mongoerr.CodeMathNonNumeric, "$bitNot only supports numeric types, not %s", typeName(v))
	}
	switch x := v.(type) {
	case value.Int32:
		return ^x, nil
	case value.Int64:
		return ^x, nil
	default: // a double or decimal is numeric but not an integer type
		return nil, mongoerr.Newf(mongoerr.CodeTypeMismatch, "$bitNot only supports int and long, not: %s.", typeName(v))
	}
}

func (e *bitNotExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

func parseBitNot(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	if len(args) != 1 {
		return nil, arityErr("$bitNot", 1, len(args))
	}
	return &bitNotExpr{args: args}, nil
}
