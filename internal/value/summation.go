package value

import (
	"math"

	eric "github.com/ericlagergren/decimal"
)

// summation.go — DoubleDoubleSum is a faithful port of mongod's DoubleDoubleSummation
// (util/summation.{h,cpp}): an error-free-transformation ("2Sum"/Neumaier) compensated sum that keeps a
// (sum, addend) double-double pair so a long run of additions stays far more accurate than naive
// left-to-right += — the algorithm the $sum/$avg accumulators use for their non-decimal running total.
// Every step is exact IEEE-754 double arithmetic, and Go performs float64 operations at float64
// precision (no extended-precision intermediates), matching mongod's SSE build, so the result is
// bit-identical to mongod's for the same sequence of additions.

// DoubleDoubleSum is the compensated running sum. The zero value is a valid empty sum (0).
type DoubleDoubleSum struct {
	sum     float64
	addend  float64
	special float64 // simple running sum, returned when sum is NaN (keeps ±Inf from spuriously NaN-ing)
}

// fast2Sum returns (a+b, error) assuming |a| >= |b| (summation.h _fast2Sum).
func fast2Sum(a, b float64) (s, t float64) {
	s = a + b
	z := s - a
	t = b - z
	return
}

// twoSum returns (a+b, error) for arbitrary magnitudes (summation.h _2Sum).
func twoSum(a, b float64) (s, t float64) {
	s = a + b
	aPrime := s - b
	bPrime := s - aPrime
	deltaA := a - aPrime
	deltaB := b - bPrime
	t = deltaA + deltaB
	return
}

// AddDouble adds x to the running sum (summation.h addDouble).
func (d *DoubleDoubleSum) AddDouble(x float64) {
	d.special += x // keep a simple sum to use in case of NaN
	x, d.addend = fast2Sum(x, d.addend)
	d.sum, x = twoSum(d.sum, x)
	d.addend += x
}

// AddInt adds an int32 (summation.h addInt → addDouble).
func (d *DoubleDoubleSum) AddInt(x int32) { d.AddDouble(float64(x)) }

// AddLong adds an int64, splitting it into two exactly-representable doubles so the partial sums stay
// exact (summation.h addLong).
func (d *DoubleDoubleSum) AddLong(x int64) {
	high := x / (1 << 32) * (1 << 32)
	low := x - high
	d.AddDouble(float64(low))
	d.AddDouble(float64(high))
}

// AddNumeric adds an int32/int64/double Value. It panics on any other kind — the caller must route
// decimal (and guard non-numeric) before calling.
func (d *DoubleDoubleSum) AddNumeric(v Value) {
	switch x := v.(type) {
	case Int32:
		d.AddInt(int32(x))
	case Int64:
		d.AddLong(int64(x))
	case Double:
		d.AddDouble(float64(x))
	default:
		panic("value: DoubleDoubleSum.AddNumeric on a non-int/long/double value")
	}
}

// GetDouble returns the sum as a double (summation.h getDouble): the simple sum if the compensated sum
// went NaN (so +Inf/-Inf survive), else the compensated sum.
func (d *DoubleDoubleSum) GetDouble() float64 {
	if math.IsNaN(d.sum) {
		return d.special
	}
	return d.sum
}

// GetDecimal returns mongod's DoubleDoubleSummation::getDecimal: convert the nearest double and the
// compensation addend separately to Decimal128 at 34 digits, then decimal-add them. Non-finite sums use
// the simple running sum (`special`) just like GetDouble.
func (d *DoubleDoubleSum) GetDecimal() Decimal {
	if !math.IsInf(d.sum, 0) && !math.IsNaN(d.sum) {
		z := ericFromFloat64(d.sum)
		ericCtx.Add(z, z, ericFromFloat64(d.addend))
		return fromEric(z)
	}
	return fromEric(ericFromFloat64(d.special))
}

func ericFromFloat64(f float64) *eric.Big {
	switch {
	case math.IsNaN(f):
		return new(eric.Big).SetNaN(false)
	case math.IsInf(f, 1):
		return new(eric.Big).SetInf(false)
	case math.IsInf(f, -1):
		return new(eric.Big).SetInf(true)
	default:
		z := new(eric.Big)
		ericCtx.Set(z, new(eric.Big).SetFloat64(f)) // Decimal128(double, kRoundTo34Digits)
		return z
	}
}

// maxLongAsDouble is static_cast<double>(LLONG_MAX) = 2^63 (LLONG_MAX is not exactly representable as a
// double and rounds up); minLongAsDouble is -2^63, which IS exact.
const (
	maxLongAsDouble = float64(math.MaxInt64)
	minLongAsDouble = float64(math.MinInt64)
)

// FitsLong reports whether the rounded sum is in int64 range (summation.h fitsLong). Correct for
// NaN/±Inf (they are out of range → false).
func (d *DoubleDoubleSum) FitsLong() bool {
	// Fast path: a rounded sum strictly inside the bounds is always valid.
	if d.sum > minLongAsDouble && d.sum < maxLongAsDouble {
		return true
	}
	// _sum == LLONG_MAX+1 (2^63): the addend must round us down below it (strictly < -0.5).
	if d.sum == maxLongAsDouble {
		return d.addend < -0.5
	}
	// _sum == LLONG_MIN: the addend must not round us below it (>= -0.5).
	if d.sum == minLongAsDouble {
		return d.addend >= -0.5
	}
	return false
}

// GetLong returns the sum rounded to the nearest int64, ties away from zero (summation.h getLong). The
// caller must have checked FitsLong (mongod uassert-overflows otherwise).
func (d *DoubleDoubleSum) GetLong() int64 {
	if d.sum == maxLongAsDouble {
		// _sum overflowed to 2^63; recover via the (negative) addend without overflowing.
		return llround(d.addend) - math.MinInt64
	}
	sum := llround(d.sum)
	sum += llround((d.sum - float64(sum)) + d.addend)
	return sum
}

// llround rounds to the nearest int64 with ties away from zero (C's llround / Go's math.Round).
func llround(x float64) int64 { return int64(math.Round(x)) }

// SumNonDecimalDD computes mongod's $sum over a sequence of int32/int64/double values via
// DoubleDoubleSummation, applying the accumulator's result-type rule (AccumulatorSum::getValue): the
// total type widens int→long→double across the inputs; an int/long total that fits a 64-bit integer is
// returned exactly (createIntOrLong / NumberLong), otherwise (or for a double total) the compensated
// double is returned. An empty/no-numeric sum is NumberInt(0). Caller guarantees no decimal inputs.
func SumNonDecimalDD(vals []Value) Value {
	var dd DoubleDoubleSum
	widest := 1 // 1=int, 2=long, 3=double (numRank for the non-decimal numeric types)
	for _, v := range vals {
		dd.AddNumeric(v)
		if r := numRank(v); r > widest {
			widest = r
		}
	}
	switch widest {
	case 3: // NumberDouble total
		return Double(dd.GetDouble())
	case 2: // NumberLong total
		if dd.FitsLong() {
			return Int64(dd.GetLong())
		}
		return Double(dd.GetDouble())
	default: // NumberInt total
		if dd.FitsLong() {
			return createIntOrLong(dd.GetLong())
		}
		return Double(dd.GetDouble())
	}
}

// SumDecimalDD computes mongod's decimal $sum path for a sequence that contains at least one Decimal128:
// decimal inputs accumulate in a Decimal128 total, non-decimals accumulate in DoubleDoubleSummation, and
// the result is decimalTotal + nonDecimalTotal.getDecimal(). Caller guarantees numeric inputs.
func SumDecimalDD(vals []Value) Value {
	var dd DoubleDoubleSum
	decTotal := decConst("0")
	for _, v := range vals {
		switch x := v.(type) {
		case Decimal:
			decTotal = decBinAdd(decTotal, x).(Decimal)
		default:
			dd.AddNumeric(v)
		}
	}
	return decBinAdd(decTotal, dd.GetDecimal())
}

// AvgDecimalDD computes mongod's decimal $avg result: SumDecimalDD(vals) divided by the numeric count.
// Caller guarantees count > 0 and that vals contains at least one Decimal128.
func AvgDecimalDD(vals []Value, count int64) Value {
	out, _ := decBinDiv(SumDecimalDD(vals), Int64(count))
	return out
}
