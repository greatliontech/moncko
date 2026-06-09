// Package accumulator holds the aggregation accumulators mongod exposes BOTH as $group accumulators
// (DocumentSourceGroup) and as aggregation expressions (ExpressionFromAccumulator) — mongod's
// accumulator.h module. It is a leaf above internal/value, imported by both internal/pipeline (the
// $group stage) and internal/expr (the accumulator-spelled expressions $sum/$avg/$min/$max/$stdDevPop/
// $stdDevSamp), so the kernel math has a single home neither layer has to duplicate.
package accumulator

import (
	"math"

	"github.com/greatliontech/moncko/internal/value"
)

// Accumulator is a per-group accumulation state — mongod's AccumulatorState. Add feeds one value (it
// returns an error only for accumulators that validate their input); Result finalizes. The $group stage
// drives it over the rows of a group; the expression form (ExpressionFromAccumulator) drives it over the
// elements of an operand array or the operand list.
type Accumulator interface {
	Add(v value.Value) error
	Result() value.Value
}

// Sum / Avg / Min / Max / StdDevPop / StdDevSamp construct the six accumulators mongod also exposes as
// aggregation expressions. The math is identical to the $group form — the expression form is only a
// different way of feeding values in.
func Sum() Accumulator        { return &sumAcc{} }
func Avg() Accumulator        { return &avgAcc{} }
func Min() Accumulator        { return &minMaxAcc{sense: 1} }
func Max() Accumulator        { return &minMaxAcc{sense: -1} }
func StdDevPop() Accumulator  { return &stdDevAcc{} }
func StdDevSamp() Accumulator { return &stdDevAcc{samp: true} }

// sumAcc sums the numeric inputs (non-numeric ignored); an empty sum is Int32(0). The non-decimal total
// uses mongo's DoubleDoubleSummation (value.SumNonDecimalDD) so int/long/double sums are byte-exact with
// the oracle. A group containing any decimal follows AccumulatorSum's split state: decimal inputs in a
// Decimal128 total, non-decimals in DoubleDoubleSummation, then decimalTotal + nonDecimalTotal.getDecimal.
type sumAcc struct{ nums []value.Value }

func (a *sumAcc) Add(v value.Value) error {
	if value.IsNumeric(v) {
		a.nums = append(a.nums, v)
	}
	return nil
}
func (a *sumAcc) Result() value.Value {
	if anyDecimal(a.nums) {
		return value.SumDecimalDD(a.nums)
	}
	return value.SumNonDecimalDD(a.nums)
}

// avgAcc averages the numeric inputs (non-numeric ignored); an empty group is null. For non-decimal
// inputs the result is a double = DoubleDoubleSummation total / count (mongo's
// nonDecimalTotal.getDouble()/count). A group containing any decimal uses the same split decimal/non-
// decimal state as sumAcc, then divides the Decimal128 total by the count.
type avgAcc struct {
	nums  []value.Value
	count int64
}

func (a *avgAcc) Add(v value.Value) error {
	if value.IsNumeric(v) {
		a.nums = append(a.nums, v)
		a.count++
	}
	return nil
}
func (a *avgAcc) Result() value.Value {
	if a.count == 0 {
		return value.Null{}
	}
	if anyDecimal(a.nums) {
		return value.AvgDecimalDD(a.nums, a.count)
	}
	var dd value.DoubleDoubleSum
	for _, v := range a.nums {
		dd.AddNumeric(v)
	}
	return value.Double(dd.GetDouble() / float64(a.count))
}

// minMaxAcc keeps the canonical min (sense=1) or max (sense=-1) of the non-nullish inputs; an empty
// group (no non-nullish value) is null. Among value-EQUAL inputs of different numeric type (e.g.
// Int32(0) and Double(0.0), which value.Compare ranks equal), the LAST one seen is kept — mongod's
// observed accumulator behaviour: a tie replaces the running value (verified differentially; the
// distinction is invisible for same-type ties and is otherwise non-contractual).
type minMaxAcc struct {
	sense int
	best  value.Value
	have  bool
}

func (a *minMaxAcc) Add(v value.Value) error {
	if nullish(v) {
		return nil
	}
	if !a.have || value.Compare(a.best, v)*a.sense >= 0 {
		a.best = v
		a.have = true
	}
	return nil
}
func (a *minMaxAcc) Result() value.Value {
	if !a.have {
		return value.Null{}
	}
	return a.best
}

// stdDevAcc computes the population (StdDevPop) or sample (StdDevSamp) standard deviation of the numeric
// inputs (non-numeric ignored), via Welford's online algorithm exactly as mongod does
// (accumulator_std_dev.cpp / sbe/vm/arith.cpp aggStdDevImpl — the two engines do the identical
// operations in the same order). Inputs are evaluated as float64 (numToFloat). The result is
// sqrt(m2/adjustedCount), with adjustedCount = count (pop) or count-1 (samp); an empty group (pop) or
// fewer than two values (samp) is null. Because the accumulation operations and order match mongod, the
// differential compares the result exactly.
type stdDevAcc struct {
	samp  bool
	count int64
	mean  float64
	m2    float64
}

func (a *stdDevAcc) Add(v value.Value) error {
	if !value.IsNumeric(v) {
		return nil // non-numeric values do not affect the standard deviation
	}
	val := numToFloat(v)
	a.count++
	delta := val - a.mean
	a.mean += delta / float64(a.count)
	a.m2 += delta * (val - a.mean)
	return nil
}

func (a *stdDevAcc) Result() value.Value {
	if a.count == 0 || (a.samp && a.count == 1) {
		return value.Null{} // standard deviation is not well defined here
	}
	adjusted := a.count
	if a.samp {
		adjusted = a.count - 1
	}
	return value.Double(math.Sqrt(a.m2 / float64(adjusted)))
}

// anyDecimal reports whether any value is a NumberDecimal — the guard that routes Sum/Avg to the
// deferred decimal path (the non-decimal path is the byte-exact DoubleDoubleSummation).
func anyDecimal(nums []value.Value) bool {
	for _, v := range nums {
		if _, ok := v.(value.Decimal); ok {
			return true
		}
	}
	return false
}

// numToFloat reads an int/long/double as a float64 (any other type, including a decimal, is 0) — the
// stddev kernel's input conversion. (group.go keeps its own copy for the percentile/N-accumulator paths,
// matching the existing per-package duplication of this trivial helper.)
func numToFloat(v value.Value) float64 {
	switch x := v.(type) {
	case value.Int32:
		return float64(x)
	case value.Int64:
		return float64(x)
	case value.Double:
		return float64(x)
	default:
		return 0
	}
}

// nullish reports whether a value is null/missing/undefined — the values min/max skip. (Duplicated as in
// expr and pipeline, which each keep their own copy of this trivial predicate.)
func nullish(v value.Value) bool {
	switch v.(type) {
	case value.Null, value.Missing, value.Undefined:
		return true
	}
	return false
}
