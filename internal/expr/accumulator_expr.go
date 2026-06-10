package expr

import (
	"github.com/greatliontech/moncko/internal/accumulator"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// accumExpr is ExpressionFromAccumulator (expression.h): an accumulator mongod also exposes as an aggregation
// expression ($sum/$avg/$min/$max/$stdDevPop/$stdDevSamp). Per expression.h:674 evaluate: with a SINGLE argument
// it folds the accumulator over the elements of an ARRAY operand, or processes a single non-array operand; with
// MULTIPLE arguments it processes each. The per-value semantics are the shared internal/accumulator kernel's —
// identical to the $group form (the expression form only differs in how values are fed in). The kernels skip
// non-numeric/nullish input and never error, so accumExpr never errors at eval beyond an operand's own error.
type accumExpr struct {
	newAcc func() accumulator.Accumulator
	args   []Expr
}

func (*accumExpr) isExpr() {}

func (e *accumExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	acc := e.newAcc()
	if len(e.args) == 1 {
		v, err := e.args[0].Eval(ctx)
		if err != nil {
			return nil, err
		}
		if arr, ok := v.(value.Array); ok {
			for _, el := range arr {
				if err := acc.Add(el); err != nil {
					return nil, err
				}
			}
		} else if err := acc.Add(v); err != nil {
			return nil, err
		}
	} else {
		for _, a := range e.args {
			v, err := a.Eval(ctx)
			if err != nil {
				return nil, err
			}
			if err := acc.Add(v); err != nil {
				return nil, err
			}
		}
	}
	return acc.Result(), nil
}

func (e *accumExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

// parseAccumExpr binds an accumulator-spelled expression: ExpressionVariadic argument parsing (a top-level array
// operand is the argument LIST, a non-array is a single argument — parseArgs), wrapping the accumulator kernel.
func parseAccumExpr(newAcc func() accumulator.Accumulator) func(bson.RawValue, *parseCtx) (Expr, error) {
	return func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
		args, err := parseArgs(rv, pc)
		if err != nil {
			return nil, err
		}
		return &accumExpr{newAcc: newAcc, args: args}, nil
	}
}
