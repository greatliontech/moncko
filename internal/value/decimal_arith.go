package value

import (
	"math"
	"math/big"
	"strconv"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Decimal128 arithmetic over math/big, reproducing mongod's results on the contract-relevant projection
// (the value, compared via big.Rat — not the exact cohort/exponent of the encoding). mongod's Decimal128
// wraps Intel's BID library (src/mongo/platform/decimal128.cpp); each rule here is grounded in that
// source, not inferred:
//   - finite +,-,*,/ round to 34 significant digits round-ties-to-even (the Decimal128 default
//     RoundingMode kRoundTiesToEven) — computed here as an exact rational then rounded once (decFromRat);
//   - a double operand is coerced at 15 significant digits ties-to-even (coerceToDecimal →
//     Decimal128(double, kRoundTo15Digits, kRoundTiesToEven)) — strconv FormatFloat 'g' 15;
//   - modulo is bid128_fmod (quotient truncated toward zero, exact remainder with the dividend's sign);
//   - NaN/Infinity propagate per IEEE; divide/modulo by a finite zero is the caller's command error.
// The variadic accumulators (AddNumeric/MultiplyNumeric) round per step, as AddState/MultiplyState do.

// decClass is the IEEE class of a numeric operand viewed as a decimal.
type decClass int

const (
	decFinite decClass = iota
	decNaN
	decPosInf
	decNegInf
)

// decNum is a numeric value seen through the decimal lens: a class plus, when finite, an exact rational.
type decNum struct {
	cls decClass
	r   *big.Rat // valid iff cls == decFinite
}

// toDecNum converts any numeric Value to a decNum. A double is coerced at 15 significant digits
// (mongod's coerceToDecimal); int/long are exact; a decimal carries its NaN/Inf class.
func toDecNum(v Value) decNum {
	switch x := v.(type) {
	case Int32:
		return decNum{cls: decFinite, r: new(big.Rat).SetInt64(int64(x))}
	case Int64:
		return decNum{cls: decFinite, r: new(big.Rat).SetInt64(int64(x))}
	case Double:
		f := float64(x)
		switch {
		case math.IsNaN(f):
			return decNum{cls: decNaN}
		case math.IsInf(f, 1):
			return decNum{cls: decPosInf}
		case math.IsInf(f, -1):
			return decNum{cls: decNegInf}
		}
		r, _ := new(big.Rat).SetString(strconv.FormatFloat(f, 'g', 15, 64))
		return decNum{cls: decFinite, r: r}
	case Decimal:
		if x.IsNaN() {
			return decNum{cls: decNaN}
		}
		switch x.infSign() {
		case 1:
			return decNum{cls: decPosInf}
		case -1:
			return decNum{cls: decNegInf}
		}
		return decNum{cls: decFinite, r: x.rat()}
	}
	return decNum{cls: decNaN} // unreachable for numeric callers
}

func decFromString(s string) Value {
	d, err := bson.ParseDecimal128(s)
	if err != nil {
		panic("value: decimal encode " + s + ": " + err.Error())
	}
	h, l := d.GetBytes()
	return Decimal{H: h, L: l}
}

// decValue renders a decNum as a Decimal value: NaN/Infinity as themselves, a finite rational rounded to
// 34 significant digits round-half-even.
func decValue(n decNum) Value {
	switch n.cls {
	case decNaN:
		return decFromString("NaN")
	case decPosInf:
		return decFromString("Infinity")
	case decNegInf:
		return decFromString("-Infinity")
	default:
		return decFromRat(n.r)
	}
}

var bigTen = big.NewInt(10)

func pow10(e int) *big.Int { return new(big.Int).Exp(bigTen, big.NewInt(int64(e)), nil) }

func numDigits(x *big.Int) int {
	if x.Sign() == 0 {
		return 1
	}
	return len(new(big.Int).Abs(x).String())
}

// floorLog10 returns floor(log10(n/d)) for positive n, d, using only non-negative powers of ten (so it
// never trips big.Int.Exp's "negative exponent, nil modulus → 1" semantics). The digit-count estimate
// is within one of the answer, resolved by a single comparison: n/d ≥ 10^k iff n ≥ d·10^k.
func floorLog10(n, d *big.Int) int {
	k := numDigits(n) - numDigits(d)
	var lhs, rhs *big.Int
	if k >= 0 {
		lhs, rhs = n, new(big.Int).Mul(d, pow10(k))
	} else {
		lhs, rhs = new(big.Int).Mul(n, pow10(-k)), d
	}
	if lhs.Cmp(rhs) < 0 {
		return k - 1
	}
	return k
}

// decFromRat rounds an exact rational to a 34-significant-digit decimal128 (round-half-even) and encodes
// it — the single rounding IEEE decimal128 arithmetic applies to an exact result.
func decFromRat(r *big.Rat) Value {
	if r.Sign() == 0 {
		return decFromString("0")
	}
	neg := r.Sign() < 0
	n := new(big.Int).Abs(r.Num())
	d := new(big.Int).Set(r.Denom())
	k := floorLog10(n, d) // position of the most significant digit
	// Scale so the 34 significant digits land as an integer coefficient: C ≈ (n/d)·10^(33-k).
	shift := 33 - k
	numS, denS := n, d
	if shift >= 0 {
		numS = new(big.Int).Mul(n, pow10(shift))
	} else {
		denS = new(big.Int).Mul(d, pow10(-shift))
	}
	q := new(big.Int)
	rem := new(big.Int)
	q.QuoRem(numS, denS, rem)
	// round-half-even on rem/denS
	twoRem := new(big.Int).Lsh(rem, 1)
	if c := twoRem.Cmp(denS); c > 0 || (c == 0 && q.Bit(0) == 1) {
		q.Add(q, big.NewInt(1))
	}
	exp := k - 33
	if numDigits(q) == 35 { // a round-up carried into a 35th digit (…9999 → 10000…)
		q.Quo(q, bigTen)
		exp++
	}
	s := q.String()
	if neg {
		s = "-" + s
	}
	return decFromString(s + "E" + strconv.Itoa(exp))
}

// NumberToMs converts a numeric value to integer milliseconds for date arithmetic (mongod's
// addToDateValue): int/long are exact (coerceToLong), a double via llround (round half away from zero),
// a decimal via Decimal128::toLong default rounding — bid128_to_int64_rnint, round-ties-to-even, which
// (the no-'x' variant) does NOT signal inexact, so a non-integer decimal rounds rather than erroring.
// ok=false only on a non-finite or out-of-int64-range value (the date-overflow / kInvalid signal).
func NumberToMs(v Value) (ms int64, ok bool) {
	switch x := v.(type) {
	case Int32:
		return int64(x), true
	case Int64:
		return int64(x), true
	case Double:
		d := float64(x)
		if math.IsNaN(d) || d < float64(math.MinInt64) || d >= float64(math.MaxInt64) {
			return 0, false
		}
		return int64(math.Round(d)), true // math.Round is round-half-away-from-zero == llround
	case Decimal:
		return decToLongHalfEven(x)
	}
	return 0, false
}

// decToLongHalfEven rounds a finite decimal to the nearest int64, ties to even (Decimal128::toLong's
// default rounding); ok=false on NaN/Inf or an out-of-int64-range magnitude.
func decToLongHalfEven(d Decimal) (int64, bool) {
	if d.IsNaN() || d.infSign() != 0 {
		return 0, false
	}
	r := d.rat()
	num := r.Num()
	den := r.Denom()
	q := new(big.Int)
	rem := new(big.Int)
	q.QuoRem(num, den, rem) // q truncated toward zero; rem carries the sign of num
	twoAbsRem := new(big.Int).Abs(new(big.Int).Lsh(rem, 1))
	if c := twoAbsRem.Cmp(den); c > 0 || (c == 0 && q.Bit(0) == 1) {
		if num.Sign() >= 0 {
			q.Add(q, big.NewInt(1))
		} else {
			q.Sub(q, big.NewInt(1))
		}
	}
	if !q.IsInt64() {
		return 0, false
	}
	return q.Int64(), true
}

func (n decNum) neg() decNum {
	switch n.cls {
	case decPosInf:
		return decNum{cls: decNegInf}
	case decNegInf:
		return decNum{cls: decPosInf}
	case decFinite:
		return decNum{cls: decFinite, r: new(big.Rat).Neg(n.r)}
	default:
		return n // NaN
	}
}

// decBinAdd/Sub/Mul/Div/Mod compute decimal128 binary operations (mongod's Decimal128 add/subtract/
// multiply/divide/modulo) with IEEE NaN/Inf handling; the bool on Div/Mod reports division by zero,
// which the caller raises as the appropriate error rather than producing a value.

func decAddNums(a, b decNum) decNum {
	if a.cls == decNaN || b.cls == decNaN {
		return decNum{cls: decNaN}
	}
	if a.cls != decFinite || b.cls != decFinite {
		switch {
		case a.cls == decFinite:
			return b
		case b.cls == decFinite:
			return a
		case a.cls == b.cls: // same infinity
			return a
		default: // +Inf + -Inf
			return decNum{cls: decNaN}
		}
	}
	return decNum{cls: decFinite, r: new(big.Rat).Add(a.r, b.r)}
}

func decBinAdd(a, b Value) Value { return decValue(decAddNums(toDecNum(a), toDecNum(b))) }
func decBinSub(a, b Value) Value { return decValue(decAddNums(toDecNum(a), toDecNum(b).neg())) }

func decBinMul(a, b Value) Value {
	na, nb := toDecNum(a), toDecNum(b)
	if na.cls == decNaN || nb.cls == decNaN {
		return decValue(decNum{cls: decNaN})
	}
	aInf, bInf := na.cls != decFinite, nb.cls != decFinite
	if aInf || bInf {
		// 0 × Inf is NaN; otherwise Inf with the sign of the product.
		if (aInf && nb.cls == decFinite && nb.r.Sign() == 0) || (bInf && na.cls == decFinite && na.r.Sign() == 0) {
			return decValue(decNum{cls: decNaN})
		}
		if decSign(na)*decSign(nb) < 0 {
			return decValue(decNum{cls: decNegInf})
		}
		return decValue(decNum{cls: decPosInf})
	}
	return decValue(decNum{cls: decFinite, r: new(big.Rat).Mul(na.r, nb.r)})
}

// decSign returns the sign of a decNum (+1/-1; 0 only for a finite zero) for infinity-product signing.
func decSign(n decNum) int {
	switch n.cls {
	case decPosInf:
		return 1
	case decNegInf:
		return -1
	case decFinite:
		return n.r.Sign()
	default:
		return 0
	}
}

func decBinDiv(a, b Value) (Value, bool) {
	na, nb := toDecNum(a), toDecNum(b)
	if nb.cls == decFinite && nb.r.Sign() == 0 {
		return nil, true // division by zero is a command error, not a value
	}
	if na.cls == decNaN || nb.cls == decNaN {
		return decValue(decNum{cls: decNaN}), false
	}
	aInf, bInf := na.cls != decFinite, nb.cls != decFinite
	switch {
	case aInf && bInf:
		return decValue(decNum{cls: decNaN}), false
	case aInf:
		if decSign(na)*decSign(nb) < 0 {
			return decValue(decNum{cls: decNegInf}), false
		}
		return decValue(decNum{cls: decPosInf}), false
	case bInf:
		return decValue(decNum{cls: decFinite, r: new(big.Rat)}), false // finite / Inf = 0
	}
	return decValue(decNum{cls: decFinite, r: new(big.Rat).Quo(na.r, nb.r)}), false
}

func decBinMod(a, b Value) (Value, bool) {
	na, nb := toDecNum(a), toDecNum(b)
	if nb.cls == decFinite && nb.r.Sign() == 0 {
		return nil, true // modulo by zero is a command error
	}
	if na.cls == decNaN || nb.cls == decNaN || na.cls != decFinite {
		// NaN propagates; fmod(±Inf, y) is NaN.
		return decValue(decNum{cls: decNaN}), false
	}
	if nb.cls != decFinite { // fmod(x, ±Inf) = x
		return decValue(na), false
	}
	// trunc(a/b) toward zero, remainder = a - b·q (sign of the dividend), like fmod.
	q := new(big.Int).Quo(new(big.Int).Mul(na.r.Num(), nb.r.Denom()),
		new(big.Int).Mul(na.r.Denom(), nb.r.Num()))
	rem := new(big.Rat).Sub(na.r, new(big.Rat).Mul(nb.r, new(big.Rat).SetInt(q)))
	return decValue(decNum{cls: decFinite, r: rem}), false
}
