package expr

import (
	"testing"

	"github.com/greatliontech/moncko/internal/accumulator"
	"github.com/greatliontech/moncko/internal/mongoerr"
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

// TestAccumNExprFold pins ExpressionFromAccumulatorN: a valid n + array input folds the N-kernel; a non-array
// input is 5788200; an invalid n is the classic 5787902/5787903/5787908; and n is validated BEFORE the array
// check (mongod's startNewGroup precedes the output array check).
func TestAccumNExprFold(t *testing.T) {
	lit := func(v value.Value) Expr { return &constant{v} }
	av := func(vs ...value.Value) value.Value { return value.Array(vs) }
	in := func(n int32) value.Value { return value.Int32(n) }
	eval := func(newAcc func(int) accumulator.Accumulator, n, input Expr) (value.Value, error) {
		return (&accumNExpr{newAcc: newAcc, n: n, input: input}).Eval(&EvalCtx{})
	}
	// valid n + array → the selected array.
	got, err := eval(accumulator.MinN, lit(in(2)), lit(av(in(3), in(1), in(2))))
	if err != nil {
		t.Fatal(err)
	}
	if value.Compare(got, av(in(1), in(2))) != 0 {
		t.Fatalf("$minN n=2 of [3,1,2] = %#v, want [1,2]", got)
	}
	// non-array input → 5788200 (a nullish input is NOT a null result — same error).
	_, err = eval(accumulator.MinN, lit(in(2)), lit(in(5)))
	assertExprCode(t, err, mongoerr.CodeNAccInputNotArray)
	_, err = eval(accumulator.MinN, lit(in(2)), lit(value.Null{}))
	assertExprCode(t, err, mongoerr.CodeNAccInputNotArray)
	// invalid n: non-numeric / fractional / non-positive.
	_, err = eval(accumulator.MinN, lit(value.Str("x")), lit(av(in(1))))
	assertExprCode(t, err, mongoerr.CodeNAccNNotNumeric)
	_, err = eval(accumulator.MinN, lit(value.Double(1.5)), lit(av(in(1))))
	assertExprCode(t, err, mongoerr.CodeNAccNNotIntegral)
	_, err = eval(accumulator.MinN, lit(in(0)), lit(av(in(1))))
	assertExprCode(t, err, mongoerr.CodeNAccNNotPositive)
	// n is validated BEFORE the array check: an invalid n wins over a non-array input.
	_, err = eval(accumulator.MinN, lit(in(0)), lit(in(5)))
	assertExprCode(t, err, mongoerr.CodeNAccNNotPositive)
}
