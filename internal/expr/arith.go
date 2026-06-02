package expr

import (
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// Arithmetic expressions ($add/$subtract/$multiply/$divide/$mod) over the int/long/double types,
// delegating the numeric promotion/overflow rules to the value layer (value.AddNumeric et al.,
// matching mongod's expression.cpp). Null/missing operands short-circuit to null and non-numeric
// operands raise the same error codes mongod does; the per-operand check ORDER mirrors mongod so the
// null-vs-error outcome agrees. Decimal128 operands — and Date operands in $add/$subtract, which mongod
// treats specially — are deferred loudly (docs/issues/decimal-arithmetic.md, date-arithmetic.md) so
// they are never silently miscomputed; the arithmetic generators avoid them.

func isDecimal(v value.Value) bool { _, ok := v.(value.Decimal); return ok }
func isDate(v value.Value) bool    { _, ok := v.(value.Datetime); return ok }

// --- $add (variadic) ---

type addExpr struct{ args []Expr }

func (*addExpr) isExpr() {}

func (e *addExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	nums := make([]value.Value, 0, len(e.args))
	for _, a := range e.args {
		v, err := a.Eval(ctx)
		if err != nil {
			return nil, err
		}
		if isNullish(v) {
			return value.Null{}, nil // left-to-right short-circuit: a nullish operand yields null
		}
		if isDate(v) {
			return nil, mongoerr.Unimplemented("$add with a Date operand")
		}
		if isDecimal(v) {
			return nil, mongoerr.Unimplemented("$add with a NumberDecimal operand")
		}
		if !value.IsNumeric(v) {
			return nil, mongoerr.New(mongoerr.CodeTypeMismatch, "$add only supports numeric or date types")
		}
		nums = append(nums, v)
	}
	return value.AddNumeric(nums), nil
}

func (e *addExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

// --- $multiply (variadic) ---

type multiplyExpr struct{ args []Expr }

func (*multiplyExpr) isExpr() {}

func (e *multiplyExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	nums := make([]value.Value, 0, len(e.args))
	for _, a := range e.args {
		v, err := a.Eval(ctx)
		if err != nil {
			return nil, err
		}
		if isNullish(v) {
			return value.Null{}, nil
		}
		if isDecimal(v) {
			return nil, mongoerr.Unimplemented("$multiply with a NumberDecimal operand")
		}
		if !value.IsNumeric(v) { // a Date is non-numeric for $multiply -> TypeMismatch (matches mongod)
			return nil, mongoerr.New(mongoerr.CodeTypeMismatch, "$multiply only supports numeric types")
		}
		nums = append(nums, v)
	}
	return value.MultiplyNumeric(nums), nil
}

func (e *multiplyExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

// --- binary arithmetic ($subtract/$divide/$mod) ---
//
// When BOTH operands raise (e.g. one divides by zero, the other is non-numeric), WHICH error surfaces
// is fixed by the order the operands are evaluated. mongod's $subtract and $divide evaluate via
// apply(children[0]->evaluate(), children[1]->evaluate()) — under the pinned oracle build's C++
// argument-evaluation order the RIGHT operand evaluates first, so its error wins; $mod evaluates the
// left operand first (it assigns lhs then rhs in separate statements). This is observable and
// deterministic on the digest-pinned oracle (architecture §0), so moncko matches that order exactly.

// evalBinaryRTL evaluates the right operand first, then the left ($subtract/$divide).
func evalBinaryRTL(ctx *EvalCtx, args []Expr) (a, b value.Value, err error) {
	if b, err = args[1].Eval(ctx); err != nil {
		return nil, nil, err
	}
	if a, err = args[0].Eval(ctx); err != nil {
		return nil, nil, err
	}
	return a, b, nil
}

// evalBinaryLTR evaluates the left operand first, then the right ($mod).
func evalBinaryLTR(ctx *EvalCtx, args []Expr) (a, b value.Value, err error) {
	if a, err = args[0].Eval(ctx); err != nil {
		return nil, nil, err
	}
	if b, err = args[1].Eval(ctx); err != nil {
		return nil, nil, err
	}
	return a, b, nil
}

type subtractExpr struct{ args []Expr }

func (*subtractExpr) isExpr() {}

func (e *subtractExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	a, b, err := evalBinaryRTL(ctx, e.args)
	if err != nil {
		return nil, err
	}
	if value.IsNumeric(a) && value.IsNumeric(b) { // mongod computes only when BOTH are numeric
		if isDecimal(a) || isDecimal(b) {
			return nil, mongoerr.Unimplemented("$subtract with a NumberDecimal operand")
		}
		return value.SubtractNumeric(a, b), nil
	}
	if isNullish(a) || isNullish(b) {
		return value.Null{}, nil
	}
	if isDate(a) { // Date - {Date|number} (date arithmetic) is deferred
		return nil, mongoerr.Unimplemented("$subtract from a Date operand")
	}
	return nil, mongoerr.New(mongoerr.CodeTypeMismatch, "can't $subtract the given types")
}

func (e *subtractExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

type divideExpr struct{ args []Expr }

func (*divideExpr) isExpr() {}

func (e *divideExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	a, b, err := evalBinaryRTL(ctx, e.args)
	if err != nil {
		return nil, err
	}
	if value.IsNumeric(a) && value.IsNumeric(b) {
		if isDecimal(a) || isDecimal(b) {
			return nil, mongoerr.Unimplemented("$divide with a NumberDecimal operand")
		}
		res, zero := value.DivideNumeric(a, b)
		if zero {
			return nil, mongoerr.New(mongoerr.CodeBadValue, "can't $divide by zero")
		}
		return res, nil
	}
	if isNullish(a) || isNullish(b) {
		return value.Null{}, nil
	}
	return nil, mongoerr.New(mongoerr.CodeTypeMismatch, "$divide only supports numeric types")
}

func (e *divideExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

type modExpr struct{ args []Expr }

func (*modExpr) isExpr() {}

func (e *modExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	a, b, err := evalBinaryLTR(ctx, e.args)
	if err != nil {
		return nil, err
	}
	if value.IsNumeric(a) && value.IsNumeric(b) {
		if isDecimal(a) || isDecimal(b) {
			return nil, mongoerr.Unimplemented("$mod with a NumberDecimal operand")
		}
		res, zero := value.ModNumeric(a, b)
		if zero {
			return nil, mongoerr.New(mongoerr.CodeModByZero, "can't $mod by zero")
		}
		return res, nil
	}
	if isNullish(a) || isNullish(b) {
		return value.Null{}, nil
	}
	return nil, mongoerr.New(mongoerr.CodeModNonNumeric, "$mod only supports numeric types")
}

func (e *modExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

// --- parsing (dispatched from parseExprOp) ---

// parseVariadicArith parses an operator that accepts any number of operands ($add/$multiply).
func parseVariadicArith(rv bson.RawValue, pc *parseCtx, build func([]Expr) Expr) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	return build(args), nil
}

// parseBinaryArith parses a fixed-arity-2 operator ($subtract/$divide/$mod); a wrong operand count is
// the 16020 arity error, matching mongod's ExpressionFixedArity.
func parseBinaryArith(name string, rv bson.RawValue, pc *parseCtx, build func([]Expr) Expr) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	if len(args) != 2 {
		return nil, arityErr(name, 2, len(args))
	}
	return build(args), nil
}
