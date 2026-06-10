package expr

import (
	"testing"

	"github.com/greatliontech/moncko/internal/accumulator"
	"github.com/greatliontech/moncko/internal/value"
)

// TestAccumExprFold pins ExpressionFromAccumulator's three feeding paths (expression.h:674): a SINGLE array
// operand folds over its elements, a single non-array operand is processed alone, and MULTIPLE arguments are
// each processed. The per-value math is the shared kernel's (tested in internal/accumulator) — here we pin that
// the expression node feeds values in correctly.
func TestAccumExprFold(t *testing.T) {
	arr := func(vs ...value.Value) Expr { return &constant{value.Array(vs)} }
	lit := func(v value.Value) Expr { return &constant{v} }
	i := func(n int32) value.Value { return value.Int32(n) }
	eval := func(newAcc func() accumulator.Accumulator, args ...Expr) value.Value {
		t.Helper()
		got, err := (&accumExpr{newAcc: newAcc, args: args}).Eval(&EvalCtx{})
		if err != nil {
			t.Fatalf("eval: %v", err)
		}
		return got
	}
	eq := func(got, want value.Value) {
		t.Helper()
		if value.Compare(got, want) != 0 {
			t.Fatalf("got %#v, want %#v", got, want)
		}
	}

	// 1-arg ARRAY operand → fold over the elements (MaxExpr is the constructor surface.go binds for $max).
	eq(eval(accumulator.Sum, arr(i(1), i(2), i(3))), i(6))
	eq(eval(accumulator.MaxExpr, arr(i(3), i(1), i(2))), i(3))
	// 1-arg non-array SCALAR operand → process the single value.
	eq(eval(accumulator.Sum, lit(i(5))), i(5))
	eq(eval(accumulator.MaxExpr, lit(i(5))), i(5))
	// MULTIPLE arguments → process each ({$sum: [1,2,3]} parses to three args).
	eq(eval(accumulator.Sum, lit(i(1)), lit(i(2)), lit(i(3))), i(6))
	// A non-numeric scalar is skipped by $sum → the empty-sum identity 0 (not an error).
	eq(eval(accumulator.Sum, lit(value.Str("x"))), i(0))
	// A 1-arg empty array → empty fold → 0 ($sum) without touching the n-arg path.
	eq(eval(accumulator.Sum, arr()), i(0))
}
