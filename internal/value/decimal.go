package value

import (
	"cmp"
	"math"
	"math/big"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// d128 reconstructs the driver's Decimal128 from the raw bits, for its decode/classify helpers.
func (d Decimal) d128() bson.Decimal128 { return bson.NewDecimal128(d.H, d.L) }

func (d Decimal) isNaN() bool { return d.d128().IsNaN() }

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

// compareDecimals ports compare_numbers.h compareDecimals (v8.0): numeric order for finite/±Inf,
// then NaN rules — a NaN sorts below every non-NaN, and NaN==NaN. (mongo calls Intel isGreater/
// isLess first, which are false for NaN, then the NaN checks; finite/Inf is the exact value order.)
func compareDecimals(l, r Decimal) int {
	if l.isNaN() || r.isNaN() {
		return nanOrder(l.isNaN(), r.isNaN())
	}
	if li, ri := l.infSign(), r.infSign(); li != 0 || ri != 0 {
		return cmp.Compare(li, ri) // +Inf > finite(0) > -Inf
	}
	return l.rat().Cmp(r.rat())
}

// compareDecimalToDouble ports compareDecimalToDouble (v8.0). mongo's round-toward-negative +
// inexact-flag trick computes the exact value order for finite operands, which is exactly an exact
// rational comparison; NaN/±Inf get the same rules as compareDoubles (NaN lowest).
func compareDecimalToDouble(d Decimal, f float64) int {
	if d.isNaN() || math.IsNaN(f) {
		return nanOrder(d.isNaN(), math.IsNaN(f))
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
	if d.isNaN() {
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
