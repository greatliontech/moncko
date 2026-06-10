package expr

import (
	"github.com/greatliontech/moncko/internal/accumulator"
	"github.com/greatliontech/moncko/internal/mongoerr"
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

// accumNExpr is ExpressionFromAccumulatorN (expression.h:742): an {n, input} accumulator exposed as an expression
// ($minN/$maxN/$firstN/$lastN). Eval validates 'n' (classic codes via accumulator.ValidateN), evaluates 'input'
// — which MUST be an array (5788200 otherwise, nullish included) — folds the N-kernel over its elements, then
// returns the result array. 'n' is validated BEFORE the input is required to be an array (mongod's order:
// startNewGroup(n) precedes the output array check). The result is compared logicalOrdered (a value-tie's kept
// instance is non-contractual; see the kernel).
type accumNExpr struct {
	newAcc func(n int) accumulator.Accumulator
	n      Expr
	input  Expr
}

func (*accumNExpr) isExpr() {}

func (e *accumNExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	nv, err := e.n.Eval(ctx)
	if err != nil {
		return nil, err
	}
	n, err := accumulator.ValidateN(nv)
	if err != nil {
		return nil, err
	}
	in, err := e.input.Eval(ctx)
	if err != nil {
		return nil, err
	}
	arr, ok := in.(value.Array)
	if !ok {
		return nil, mongoerr.New(mongoerr.CodeNAccInputNotArray, "Input must be an array")
	}
	acc := e.newAcc(n)
	for _, el := range arr {
		if err := acc.Add(el); err != nil {
			return nil, err
		}
	}
	return acc.Result(), nil
}

// Optimize optimizes the n/input sub-expressions but does NOT constant-fold the whole node: unlike the variadic
// accumulators, ExpressionFromAccumulatorN extends Expression (not ExpressionNary), so mongod does not fold it —
// and folding could raise its n / non-array errors at parse time for an operand a lazy branch never evaluates.
func (e *accumNExpr) Optimize() (Expr, error) {
	var err error
	if e.n, err = e.n.Optimize(); err != nil {
		return nil, err
	}
	if e.input, err = e.input.Optimize(); err != nil {
		return nil, err
	}
	return e, nil
}

// parseAccumNExpr binds an N-accumulator expression: the {n, input} object spec (AccumulatorN::parseArgs — the
// same parse the $group accumulator uses, so the spec-object / unknown-field / missing-field codes match). The
// spec-not-object code differs by family ($minN/$maxN: 5787900; $firstN/$lastN: 5787801).
func parseAccumNExpr(specCode mongoerr.Code, newAcc func(n int) accumulator.Accumulator) func(bson.RawValue, *parseCtx) (Expr, error) {
	return func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
		obj, ok := rv.DocumentOK()
		if !ok {
			return nil, mongoerr.Newf(specCode, "specification must be an object; found %s", rv.String())
		}
		elems, err := bson.Raw(obj).Elements()
		if err != nil {
			return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed n-operator object")
		}
		var nRV, inputRV bson.RawValue
		var haveN, haveInput bool
		for _, el := range elems {
			switch el.Key() {
			case "input":
				inputRV, haveInput = el.Value(), true
			case "n":
				nRV, haveN = el.Value(), true
			default:
				return nil, mongoerr.Newf(mongoerr.CodeNAccUnknownArg, "Unknown argument for 'n' operator: %s", el.Key())
			}
		}
		if !haveN {
			return nil, mongoerr.New(mongoerr.CodeNAccMissingN, "Missing value for 'n'")
		}
		if !haveInput {
			return nil, mongoerr.New(mongoerr.CodeNAccMissingInput, "Missing value for 'input'")
		}
		nExpr, err := parseOperand(nRV, pc)
		if err != nil {
			return nil, err
		}
		inputExpr, err := parseOperand(inputRV, pc)
		if err != nil {
			return nil, err
		}
		return &accumNExpr{newAcc: newAcc, n: nExpr, input: inputExpr}, nil
	}
}
