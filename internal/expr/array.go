package expr

import (
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// Array-accessor expressions ($size/$arrayElemAt/$first/$last), grounded in expression.cpp v8.0.
// These are the EXPRESSION forms — distinct from the $size query operator and the $first/$last $group
// accumulators (separate nodes). Null/missing propagation and the argument-error codes are pinned by
// the differential; the classic codes (17124/28689/28690/28691) match mongod's SBE aggregate path too
// (probe-verified — unlike $switch, these accessors share their codes across engines).

// typeName is the BSON type alias for an error message; a Missing value renders as "missing" (mongod's
// typeName(EOO)). Messages are non-contractual — only the code is compared — so this is for fidelity.
func typeName(v value.Value) string {
	if value.IsMissing(v) {
		return "missing"
	}
	return v.Type().Name()
}

// --- $size (arity 1) ---

type sizeExpr struct{ args []Expr }

func (*sizeExpr) isExpr() {}

func (e *sizeExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	v, err := e.args[0].Eval(ctx)
	if err != nil {
		return nil, err
	}
	arr, ok := v.(value.Array)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeSizeNonArray,
			"The argument to $size must be an array, but was of type: %s", typeName(v))
	}
	return value.IntOrLong(int64(len(arr))), nil
}

func (e *sizeExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

// --- $arrayElemAt (arity 2) / $first / $last (arity 1) ---

type arrayElemAtExpr struct {
	op   string // "$arrayElemAt" / "$first" / "$last" (for the op name in the error message)
	args []Expr // [array, index] for $arrayElemAt; [array] for $first/$last
}

func (*arrayElemAtExpr) isExpr() {}

func (e *arrayElemAtExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	array, err := e.args[0].Eval(ctx)
	if err != nil {
		return nil, err
	}
	var idx value.Value
	switch e.op {
	case "$first":
		idx = value.Int32(0) // $first ≡ $arrayElemAt:[<array>, 0]
	case "$last":
		idx = value.Int32(-1) // $last ≡ $arrayElemAt:[<array>, -1]
	default:
		if idx, err = e.args[1].Eval(ctx); err != nil {
			return nil, err
		}
	}
	return arrayElemAt(e.op, len(e.args), array, idx)
}

func (e *arrayElemAtExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

// arrayElemAt is mongod's shared accessor (expression.cpp arrayElemAt): a null/missing array OR index
// yields null; a non-array array argument is 28689, a non-numeric index 28690, an index not exactly
// representable as a 32-bit integer 28691; a negative index counts from the end; any out-of-range
// index (positive too-large or negative-too-large) yields missing.
func arrayElemAt(opName string, arity int, array, idx value.Value) (value.Value, error) {
	if isNullish(array) || isNullish(idx) {
		return value.Null{}, nil
	}
	arr, ok := array.(value.Array)
	if !ok {
		which := "first argument"
		if arity == 1 {
			which = "argument"
		}
		return nil, mongoerr.Newf(mongoerr.CodeArrayElemAtNonArray,
			"%s's %s must be an array, but is %s", opName, which, typeName(array))
	}
	if !value.IsNumeric(idx) {
		return nil, mongoerr.Newf(mongoerr.CodeArrayElemAtIdxType,
			"%s's second argument must be a numeric value, but is %s", opName, typeName(idx))
	}
	i, ok := value.Integral32(idx)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeArrayElemAtIdxInt,
			"%s's second argument must be representable as a 32-bit integer: %v", opName, value.CoerceToDouble(idx))
	}
	n := int64(len(arr))
	if i < 0 {
		if -i > n {
			return value.Missing{}, nil // negative index past the front → missing
		}
		i = n + i
	}
	if i >= n {
		return value.Missing{}, nil // positive index past the end → missing
	}
	return arr[i], nil
}

// --- $concatArrays (variadic) ---

type concatArraysExpr struct{ args []Expr }

func (*concatArraysExpr) isExpr() {}

func (e *concatArraysExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	out := value.Array{}
	for _, a := range e.args {
		v, err := a.Eval(ctx)
		if err != nil {
			return nil, err
		}
		if isNullish(v) {
			return value.Null{}, nil // left-to-right short-circuit: any nullish argument → null
		}
		arr, ok := v.(value.Array)
		if !ok {
			return nil, mongoerr.Newf(mongoerr.CodeConcatArraysNonArray,
				"$concatArrays only supports arrays, not %s", typeName(v))
		}
		out = append(out, arr...)
	}
	return out, nil
}

func (e *concatArraysExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

// --- $in (arity 2: [value, array]) ---

type inExpr struct{ args []Expr }

func (*inExpr) isExpr() {}

func (e *inExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	arg, err := e.args[0].Eval(ctx)
	if err != nil {
		return nil, err
	}
	arrVal, err := e.args[1].Eval(ctx)
	if err != nil {
		return nil, err
	}
	arr, ok := arrVal.(value.Array)
	if !ok { // no nullish handling: a null/missing second argument is the 40081 error, not false
		return nil, mongoerr.Newf(mongoerr.CodeInSecondArgNonArray,
			"$in requires an array as a second argument, found: %s", typeName(arrVal))
	}
	for _, el := range arr {
		if value.Equal(arg, el) { // exact value equality (default binary comparator), not the matcher's traversal
			return value.Bool(true), nil
		}
	}
	return value.Bool(false), nil
}

func (e *inExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

// --- $anyElementTrue / $allElementsTrue (arity 1) ---

type elementsTrueExpr struct {
	all  bool // true → $allElementsTrue; false → $anyElementTrue
	args []Expr
}

func (*elementsTrueExpr) isExpr() {}

func (e *elementsTrueExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	v, err := e.args[0].Eval(ctx)
	if err != nil {
		return nil, err
	}
	arr, ok := v.(value.Array)
	if !ok { // no nullish handling: a null/missing argument is the 17040/17041 error
		code := mongoerr.CodeAnyElementNonArray
		name := "$anyElementTrue"
		if e.all {
			code, name = mongoerr.CodeAllElementsNonArray, "$allElementsTrue"
		}
		return nil, mongoerr.Newf(code, "%s's argument must be an array, but is %s", name, typeName(v))
	}
	for _, el := range arr {
		if value.CoerceToBool(el) != e.all { // $any: stop on truthy→true; $all: stop on falsy→false
			return value.Bool(!e.all), nil
		}
	}
	return value.Bool(e.all), nil // $any exhausted→false; $all exhausted→true
}

func (e *elementsTrueExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

// --- parsing (dispatched from parseExprOp) ---

func parseSize(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	if len(args) != 1 {
		return nil, arityErr("$size", 1, len(args))
	}
	return &sizeExpr{args: args}, nil
}

func parseArrayElemAt(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	if len(args) != 2 {
		return nil, arityErr("$arrayElemAt", 2, len(args))
	}
	return &arrayElemAtExpr{op: "$arrayElemAt", args: args}, nil
}

func parseFirstLast(op string, rv bson.RawValue, pc *parseCtx) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	if len(args) != 1 {
		return nil, arityErr(op, 1, len(args))
	}
	return &arrayElemAtExpr{op: op, args: args}, nil
}

func parseConcatArrays(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	return &concatArraysExpr{args: args}, nil // variadic; no args → empty array
}

func parseIn(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	if len(args) != 2 {
		return nil, arityErr("$in", 2, len(args))
	}
	return &inExpr{args: args}, nil
}

func parseElementsTrue(all bool, op string, rv bson.RawValue, pc *parseCtx) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	if len(args) != 1 {
		return nil, arityErr(op, 1, len(args))
	}
	return &elementsTrueExpr{all: all, args: args}, nil
}
