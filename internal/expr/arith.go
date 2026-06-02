package expr

import (
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// Arithmetic expressions ($add/$subtract/$multiply/$divide/$mod) over the numeric types (int/long/
// double/decimal), delegating the promotion/overflow/decimal rules to the value layer (value.AddNumeric
// et al., matching mongod's expression.cpp). Null/missing operands short-circuit to null and non-numeric
// operands raise the same error codes mongod does; the per-operand check ORDER mirrors mongod so the
// null-vs-error outcome agrees. $add and $subtract additionally support Date arithmetic (date±ms,
// Date−Date), computed in integer milliseconds (value.NumberToMs) as mongod does.

func isDate(v value.Value) bool       { _, ok := v.(value.Datetime); return ok }
func isDecimalVal(v value.Value) bool { _, ok := v.(value.Decimal); return ok }

// addMs / subMs add or subtract milliseconds with signed-int64 overflow detection (mongod's overflow::
// add/sub guarding date arithmetic; an overflow is the Overflow command error).
func addMs(a, b int64) (int64, bool) {
	s := a + b
	return s, (a^s) < 0 && (b^s) < 0
}

func subMs(a, b int64) (int64, bool) {
	d := a - b
	return d, (a^b) < 0 && (a^d) < 0
}

func dateOverflow() error { return mongoerr.New(mongoerr.CodeOverflow, "date overflow") }

// --- $add (variadic) ---

type addExpr struct{ args []Expr }

func (*addExpr) isExpr() {}

func (e *addExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	// mongod's AddState: accumulate numerics in the widest numeric type; on the (at most one) Date
	// operand, convert the running total to ms and switch to a date total, into which subsequent
	// numerics are folded as ms. The result is a Date iff a Date operand was seen.
	nums := make([]value.Value, 0, len(e.args))
	dateSeen := false
	var dateMs int64
	for _, a := range e.args {
		v, err := a.Eval(ctx)
		if err != nil {
			return nil, err
		}
		if isNullish(v) {
			return value.Null{}, nil // left-to-right short-circuit: a nullish operand yields null
		}
		if isDate(v) {
			if dateSeen {
				return nil, mongoerr.New(mongoerr.CodeDateOnlyOne, "only one date allowed in an $add expression")
			}
			prior, ok := value.NumberToMs(value.AddNumeric(nums)) // fold the running numeric total to ms
			if !ok {
				return nil, dateOverflow()
			}
			sum, of := addMs(prior, int64(v.(value.Datetime)))
			if of {
				return nil, dateOverflow()
			}
			dateMs, dateSeen, nums = sum, true, nil
			continue
		}
		if !value.IsNumeric(v) {
			return nil, mongoerr.New(mongoerr.CodeTypeMismatch, "$add only supports numeric or date types")
		}
		if dateSeen {
			ms, ok := value.NumberToMs(v)
			if !ok {
				return nil, dateOverflow()
			}
			sum, of := addMs(dateMs, ms)
			if of {
				return nil, dateOverflow()
			}
			dateMs = sum
			continue
		}
		nums = append(nums, v)
	}
	if dateSeen {
		return value.Datetime(dateMs), nil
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
		return value.SubtractNumeric(a, b), nil
	}
	if isNullish(a) || isNullish(b) {
		return value.Null{}, nil
	}
	if isDate(a) {
		if isDate(b) { // Date - Date is the millisecond difference (plain int64 subtraction, mongod wraps)
			return value.Int64(int64(a.(value.Datetime)) - int64(b.(value.Datetime))), nil
		}
		if value.IsNumeric(b) { // Date - number is a Date (date - ms)
			ms, ok := value.NumberToMs(b)
			if !ok {
				return nil, dateOverflow()
			}
			diff, of := subMs(int64(a.(value.Datetime)), ms)
			if of {
				return nil, dateOverflow()
			}
			return value.Datetime(diff), nil
		}
		return nil, mongoerr.New(mongoerr.CodeTypeMismatch, "can't $subtract the given type from Date")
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
		res, zero := value.ModNumeric(a, b)
		if zero {
			// mongod's $mod uses a decimal-specific code (5733415) when either operand is decimal, else 16610.
			if isDecimalVal(a) || isDecimalVal(b) {
				return nil, mongoerr.New(mongoerr.CodeModByZeroDecimal, "can't $mod by zero")
			}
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
