// Package accumulator holds the aggregation accumulators mongod exposes BOTH as $group accumulators
// (DocumentSourceGroup) and as aggregation expressions (ExpressionFromAccumulator) — mongod's
// accumulator.h module. It is a leaf above internal/value, imported by both internal/pipeline (the
// $group stage) and internal/expr (the accumulator-spelled expressions $sum/$avg/$min/$max/$stdDevPop/
// $stdDevSamp), so the kernel math has a single home neither layer has to duplicate.
package accumulator

import (
	"math"
	"sort"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
)

// ValidateN validates the 'n' of an N-accumulator/expression: it must be a positive integral numeric value
// (mongod's classic AccumulatorN::validateN — 5787902 non-numeric, 5787903 non-integral, 5787908 ≤0). This is the
// classic-engine validation shared by ExpressionFromAccumulatorN (internal/expr) and $setWindowFields
// (internal/pipeline); the SBE $group path collapses these to a single CodeNAccBadN and keeps its own check.
func ValidateN(v value.Value) (int, error) {
	if !value.IsNumeric(v) {
		return 0, mongoerr.New(mongoerr.CodeNAccNNotNumeric, "Value for 'n' must be of integral type")
	}
	f := value.CoerceToDouble(v)
	n := int64(f) // coerceToLong truncates toward zero
	if float64(n) != f {
		return 0, mongoerr.New(mongoerr.CodeNAccNNotIntegral, "Value for 'n' must be of integral type")
	}
	if n <= 0 {
		return 0, mongoerr.New(mongoerr.CodeNAccNNotPositive, "'n' must be greater than 0")
	}
	return int(n), nil
}

// Accumulator is a per-group accumulation state — mongod's AccumulatorState. Add feeds one value (it
// returns an error only for accumulators that validate their input); Result finalizes. The $group stage
// drives it over the rows of a group; the expression form (ExpressionFromAccumulator) drives it over the
// elements of an operand array or the operand list.
type Accumulator interface {
	Add(v value.Value) error
	Result() value.Value
}

// Sum / Avg / Min / Max / StdDevPop / StdDevSamp construct the accumulators mongod also exposes as
// aggregation expressions. The math is identical to the $group form — the expression form is only a
// different way of feeding values in — EXCEPT min/max tie-breaking: $group runs mongod's SBE engine,
// which keeps the LAST of several value-equal inputs (Min/Max), while ExpressionFromAccumulator runs the
// classic engine, which keeps the FIRST (MinExpr/MaxExpr). The choice is invisible unless value-equal
// inputs differ in bytes (0.0 vs -0.0, a Decimal128 cohort, or a cross-type Int32(5)/Double(5.0) tie).
func Sum() Accumulator        { return &sumAcc{} }
func Avg() Accumulator        { return &avgAcc{} }
func Min() Accumulator        { return &minMaxAcc{sense: 1} }
func Max() Accumulator        { return &minMaxAcc{sense: -1} }
func StdDevPop() Accumulator  { return &stdDevAcc{} }
func StdDevSamp() Accumulator { return &stdDevAcc{samp: true} }

// MinExpr / MaxExpr are the classic-engine min/max for ExpressionFromAccumulator: on a value-tie they keep
// the FIRST input (mongod's AccumulatorMinMax::processInternal updates only when cmp > 0), so a left-to-
// right fold returns the same value-equal input mongod's classic engine does — byteExact, not the SBE
// $group form's keep-last.
func MinExpr() Accumulator { return &minMaxAcc{sense: 1, keepFirst: true} }
func MaxExpr() Accumulator { return &minMaxAcc{sense: -1, keepFirst: true} }

// MinN / MaxN / FirstN / LastN are the {n, input} accumulators mongod exposes both as $group accumulators and
// as ExpressionFromAccumulatorN expressions: the n smallest, n largest, first n, or last n inputs.
func MinN(n int) Accumulator   { return &minMaxNAcc{n: n, sense: 1} }
func MaxN(n int) Accumulator   { return &minMaxNAcc{n: n, sense: -1} }
func FirstN(n int) Accumulator { return &firstLastNAcc{n: n} }
func LastN(n int) Accumulator  { return &firstLastNAcc{n: n, last: true} }

// minMaxNAcc collects the n smallest ($minN, sense=+1) or n largest ($maxN, sense=-1) non-nullish inputs
// (accumulator_multi.cpp AccumulatorMinMaxN). $minN outputs them ascending, $maxN descending. Inputs are
// gathered and selected at result time; a value-equal-but-byte-distinct tie's kept instance is non-contractual,
// so the result is compared logicalOrdered, not byteExact.
type minMaxNAcc struct {
	n     int
	sense int // +1 = min, -1 = max
	vals  []value.Value
}

func (a *minMaxNAcc) Add(v value.Value) error {
	if !nullish(v) { // $minN/$maxN ignore nullish values
		a.vals = append(a.vals, v)
	}
	return nil
}

func (a *minMaxNAcc) Result() value.Value {
	sorted := append(value.Array{}, a.vals...)
	sort.SliceStable(sorted, func(i, j int) bool { return value.Compare(sorted[i], sorted[j]) < 0 })
	out := value.Array{}
	if a.sense > 0 { // $minN: the first n, ascending
		for i := 0; i < a.n && i < len(sorted); i++ {
			out = append(out, sorted[i])
		}
	} else { // $maxN: the last n, descending
		for i := 0; i < a.n && i < len(sorted); i++ {
			out = append(out, sorted[len(sorted)-1-i])
		}
	}
	return out
}

// firstLastNAcc collects the first ($firstN) or last ($lastN) n inputs in feed order (accumulator_multi.cpp
// AccumulatorFirstLastN); a missing input is stored as null. Output is in insertion order.
type firstLastNAcc struct {
	n    int
	last bool
	vals value.Array
}

func (a *firstLastNAcc) Add(v value.Value) error {
	if value.IsMissing(v) {
		v = value.Null{} // $firstN/$lastN convert missing to null (and keep an explicit null)
	}
	if a.last {
		a.vals = append(a.vals, v)
		if len(a.vals) > a.n {
			a.vals = a.vals[len(a.vals)-a.n:]
		}
		return nil
	}
	if len(a.vals) < a.n { // $firstN stops once it has n
		a.vals = append(a.vals, v)
	}
	return nil
}

func (a *firstLastNAcc) Result() value.Value { return append(value.Array{}, a.vals...) }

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

// minMaxAcc keeps the canonical min (sense=1) or max (sense=-1) of the non-nullish inputs; an empty group
// (no non-nullish value) is null. Among value-EQUAL inputs that differ in bytes (0.0 vs -0.0, a Decimal128
// cohort, or a cross-type Int32(0)/Double(0.0) tie), which one is kept depends on the engine: keepFirst=false
// keeps the LAST (mongod's SBE $group accumulator, verified differentially) and keepFirst=true keeps the FIRST
// (mongod's classic ExpressionFromAccumulator, accumulator_min_max.cpp processInternal swaps only on cmp > 0).
type minMaxAcc struct {
	sense     int
	keepFirst bool // expression form (classic engine) keeps the FIRST tie-winner; $group (SBE) keeps the LAST
	best      value.Value
	have      bool
}

func (a *minMaxAcc) Add(v value.Value) error {
	if nullish(v) {
		return nil
	}
	if !a.have {
		a.best, a.have = v, true
		return nil
	}
	// c > 0: v is strictly better (smaller for min, larger for max) — always swap. c == 0: a value-tie —
	// keep-last swaps to v, keep-first leaves the earlier input in place.
	if c := value.Compare(a.best, v) * a.sense; c > 0 || (c == 0 && !a.keepFirst) {
		a.best = v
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
// operations in the same order). Each numeric input is taken as a float64 via value.CoerceToDouble —
// mongod's input.coerceToDouble(), so a Decimal128 input contributes its correctly-rounded double value
// (CoerceToDouble routes a decimal through big.Rat → nearest float64, matching Intel bid128_to_binary64),
// not 0. The result is sqrt(m2/adjustedCount), with adjustedCount = count (pop) or count-1 (samp); an
// empty group (pop) or fewer than two values (samp) is null. Because the accumulation operations and
// order match mongod, the differential compares the result exactly.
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
	val := value.CoerceToDouble(v)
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

// nullish reports whether a value is null/missing/undefined — the values min/max skip. (Duplicated as in
// expr and pipeline, which each keep their own copy of this trivial predicate.)
func nullish(v value.Value) bool {
	switch v.(type) {
	case value.Null, value.Missing, value.Undefined:
		return true
	}
	return false
}
