package value

import (
	"cmp"
	"math"
	"math/big"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// d128 reconstructs the driver's Decimal128 from the raw bits, for its decode/classify helpers.
func (d Decimal) d128() bson.Decimal128 { return bson.NewDecimal128(d.H, d.L) }

// String returns the canonical Decimal128 string (mongod's Decimal128::toString), preserving the stored
// cohort/exponent — e.g. "5.00" stays "5.00", not "5".
func (d Decimal) String() string { return d.d128().String() }

// IsNaN reports whether the decimal is a NaN.
func (d Decimal) IsNaN() bool { return d.d128().IsNaN() }

// InfSign returns +1 for +Inf, -1 for -Inf, 0 for finite (driver IsInf returns the same).
func (d Decimal) InfSign() int { return d.infSign() }

// infSign returns +1 for +Inf, -1 for -Inf, 0 for finite (driver IsInf returns the same).
func (d Decimal) infSign() int { return d.d128().IsInf() }

// rat returns the exact rational value of a FINITE decimal (significand × 10^exponent). Callers must
// rule out NaN/Inf first (BigInt errors on those).
func (d Decimal) rat() *big.Rat {
	sig, exp, err := d.d128().BigInt()
	if err != nil {
		panic("value: Decimal.rat on non-finite decimal: " + err.Error())
	}
	r := new(big.Rat).SetInt(sig)
	pow := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(abs(exp))), nil)
	if exp >= 0 {
		return r.Mul(r, new(big.Rat).SetInt(pow))
	}
	return r.Quo(r, new(big.Rat).SetInt(pow))
}

// Int64Trunc returns the decimal truncated toward zero as an int64, and whether the value is finite
// and representable as an int64 — mongo's representAs<long long>(round(kRoundTowardZero)) used by the
// $mod matcher (matcher/expression_leaf.cpp). NaN, ±Inf, and out-of-range magnitudes return (0, false).
func (d Decimal) Int64Trunc() (int64, bool) {
	if d.IsNaN() || d.infSign() != 0 {
		return 0, false
	}
	r := d.rat()
	// big.Int.Quo is truncated (toward-zero) division; Num/Denom are exact, so this is round-to-zero.
	q := new(big.Int).Quo(r.Num(), r.Denom())
	if !q.IsInt64() {
		return 0, false
	}
	return q.Int64(), true
}

// Int64Exact returns the decimal as an int64 only when it is finite, integral, and representable as
// an int64, and whether it qualifies — mongo's $bits acceptance test (a NaN/±Inf, non-integral, or
// out-of-range NumberDecimal is not a $bits target, matcher/expression_leaf.cpp).
func (d Decimal) Int64Exact() (int64, bool) {
	if d.IsNaN() || d.infSign() != 0 {
		return 0, false
	}
	r := d.rat()
	if !r.IsInt() { // denominator != 1 → has a fractional part
		return 0, false
	}
	if !r.Num().IsInt64() {
		return 0, false
	}
	return r.Num().Int64(), true
}

// Int64RoundTiesToEven returns Decimal128::toLong's default conversion: finite values round to the
// nearest int64 with ties to even, and only NaN/Inf/out-of-range values fail.
func (d Decimal) Int64RoundTiesToEven() (int64, bool) { return decToLongHalfEven(d) }

// Int32Exact returns the decimal as an int32 only when it is finite, integral, and representable as
// an int32 (mongo's Value::integral for NumberDecimal — toIntExact with no rounding flag).
func (d Decimal) Int32Exact() (int32, bool) {
	n, ok := d.Int64Exact()
	if !ok || int64(int32(n)) != n {
		return 0, false
	}
	return int32(n), true
}

// toFloat returns the decimal as a float64 (mongo's Decimal128::toDouble), best-effort rounded for a
// finite value; NaN/±Inf map to their float counterparts. Used by CoerceToDouble.
func (d Decimal) toFloat() float64 {
	if d.IsNaN() {
		return math.NaN()
	}
	if s := d.infSign(); s != 0 {
		return math.Inf(s)
	}
	f, _ := d.rat().Float64()
	return f
}

// compareDecimals ports compare_numbers.h compareDecimals (r8.0.23): numeric order for finite/±Inf,
// then NaN rules — a NaN sorts below every non-NaN, and NaN==NaN. (mongo calls Intel isGreater/
// isLess first, which are false for NaN, then the NaN checks; finite/Inf is the exact value order.)
func compareDecimals(l, r Decimal) int {
	if l.IsNaN() || r.IsNaN() {
		return nanOrder(l.IsNaN(), r.IsNaN())
	}
	if li, ri := l.infSign(), r.infSign(); li != 0 || ri != 0 {
		return cmp.Compare(li, ri) // +Inf > finite(0) > -Inf
	}
	return l.rat().Cmp(r.rat())
}

// compareDecimalToDouble ports compareDecimalToDouble (r8.0.23). mongo's round-toward-negative +
// inexact-flag trick computes the exact value order for finite operands, which is exactly an exact
// rational comparison; NaN/±Inf get the same rules as compareDoubles (NaN lowest).
func compareDecimalToDouble(d Decimal, f float64) int {
	if d.IsNaN() || math.IsNaN(f) {
		return nanOrder(d.IsNaN(), math.IsNaN(f))
	}
	di := d.infSign()
	fi := 0
	switch {
	case math.IsInf(f, 1):
		fi = 1
	case math.IsInf(f, -1):
		fi = -1
	}
	if di != 0 || fi != 0 {
		return cmp.Compare(di, fi)
	}
	return d.rat().Cmp(new(big.Rat).SetFloat64(f)) // SetFloat64 is exact for a finite double
}

// compareDecimalToInt64 compares a decimal to an int/long, which mongo converts exactly to a decimal
// (compareDecimalToInt/Long → compareDecimals). An int is never NaN/Inf.
func compareDecimalToInt64(d Decimal, n int64) int {
	if d.IsNaN() {
		return -1 // a decimal NaN sorts below any finite number
	}
	if s := d.infSign(); s != 0 {
		return s // ±Inf vs a finite int
	}
	return d.rat().Cmp(new(big.Rat).SetInt64(n))
}

// nanOrder returns the comparison of two operands when at least one is NaN: NaN==NaN → 0, otherwise
// the NaN side is the smaller (mongo: NaN sorts below every non-NaN).
func nanOrder(lNaN, rNaN bool) int {
	switch {
	case lNaN && rNaN:
		return 0
	case lNaN:
		return -1
	default:
		return 1
	}
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
