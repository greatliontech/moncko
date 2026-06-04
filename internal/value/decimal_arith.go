package value

import (
	"math"
	"math/big"
	"strconv"

	eric "github.com/ericlagergren/decimal"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// Decimal128 arithmetic via github.com/ericlagergren/decimal under Context128 (34 significant digits,
// round-ties-to-even — mongod's decimal128 default). moncko stores decimals as raw BID bits
// (Decimal{H,L}); arithmetic converts to a *eric.Big at the boundary through the canonical decimal
// STRING (the bson driver is the BID codec — {H,L} <-> string is byte-faithful and cohort-preserving),
// operates, and converts back. ericlagergren preserves the IEEE result cohort (coefficient AND
// exponent) for +,-,*,/, so the re-encoded bytes match mongod's Intel-BID result byte-for-byte. A
// double operand is coerced at 15 significant digits (mongod's coerceToDecimal, Decimal128(double,
// kRoundTo15Digits)); int/long convert exactly. The variadic accumulators round per step, as
// AddState/MultiplyState do.
//
// Not all decimal ops live here: the transcendental MATH ops are in decimal_math.go, and decimal
// trigonometric functions stay loud-unimplemented because ericlagergren's trig is 1 ULP off mongod.

// ericCtx is the decimal128 arithmetic context (eric.Context128: 34 digits, ties-to-even, GDA).
var ericCtx = eric.Context128

// decToEric converts raw BID bits to a *eric.Big via the canonical decimal string.
func decToEric(d Decimal) *eric.Big {
	z, _ := new(eric.Big).SetString(d.d128().String())
	return z
}

// fromEric converts a *eric.Big back to raw BID bits, preserving the value's coefficient/exponent
// cohort. NaN/±Inf are encoded directly (a finite value's String() is a plain numeral the bson BID
// codec re-parses faithfully).
func fromEric(z *eric.Big) Decimal {
	switch {
	case z.IsNaN(0):
		return decConst("NaN")
	case z.IsInf(1):
		return decConst("Infinity")
	case z.IsInf(-1):
		return decConst("-Infinity")
	}
	d, err := bson.ParseDecimal128(z.String())
	if err != nil {
		return decConst("NaN")
	}
	h, l := d.GetBytes()
	return Decimal{H: h, L: l}
}

func decConst(s string) Decimal {
	d, err := bson.ParseDecimal128(s)
	if err != nil {
		panic("value: bad decimal constant " + s)
	}
	h, l := d.GetBytes()
	return Decimal{H: h, L: l}
}

func DecimalZero() Decimal { return decimalZero }

func DecimalFromInt64(n int64) Decimal { return fromEric(numToEric(Int64(n))) }

// DecimalFromDouble coerces a double to Decimal128 the way mongod's Decimal128(double,
// kRoundTo15Digits) does: 15 significant decimal digits, preserving the selected cohort's trailing
// zeros. NaN uses the canonical Decimal128 NaN payload; mongod's double-NaN payload propagation is a
// documented non-contractual byte gap.
func DecimalFromDouble(f float64) Decimal {
	var s string
	switch {
	case math.IsNaN(f):
		s = "NaN"
	case math.IsInf(f, 1):
		s = "Infinity"
	case math.IsInf(f, -1):
		s = "-Infinity"
	case f == 0:
		s = "0" // mongod's Decimal128(0.0) is the cohort "0", not "0E-14".
		if math.Signbit(f) {
			s = "-0"
		}
	default:
		s = strconv.FormatFloat(f, 'e', 14, 64) // 15 significant digits
	}
	d, err := bson.ParseDecimal128(s)
	if err != nil {
		return decConst("NaN")
	}
	h, l := d.GetBytes()
	return Decimal{H: h, L: l}
}

// DecimalFromNumeric coerces any numeric value to Decimal128, matching mongod's decimal coercion: int/long
// exact, double at 15 significant digits, and Decimal128 unchanged.
func DecimalFromNumeric(v Value) Decimal { return coerceDecimal(v) }

func DecimalNaN() Decimal { return decConst("NaN") }

func DecimalInf(sign int) Decimal {
	if sign < 0 {
		return decConst("-Infinity")
	}
	return decConst("Infinity")
}

func DecimalAdd(a, b Decimal) Decimal { return decBinAdd(a, b).(Decimal) }

func DecimalSub(a, b Decimal) Decimal { return decBinSub(a, b).(Decimal) }

func DecimalMul(a, b Decimal) Decimal { return decBinMul(a, b).(Decimal) }

func DecimalDiv(a, b Decimal) (Decimal, bool) {
	out, zero := decBinDiv(a, b)
	if zero {
		return Decimal{}, true
	}
	return out.(Decimal), false
}

func DecimalNeg(d Decimal) Decimal { return decBinSub(decimalZero, d).(Decimal) }

func DecimalDivInt(d Decimal, n int64) Decimal {
	out, _ := decBinDiv(d, Int64(n))
	return out.(Decimal)
}

// numToEric coerces a numeric value to a *eric.Big, matching mongod's coerceToDecimal: int/long exact,
// a double at 15 significant digits, a decimal unchanged. NaN/±Inf map to their decimal forms.
func numToEric(v Value) *eric.Big {
	switch x := v.(type) {
	case Int32:
		return new(eric.Big).SetMantScale(int64(x), 0)
	case Int64:
		return new(eric.Big).SetMantScale(int64(x), 0)
	case Double:
		f := float64(x)
		z, _ := new(eric.Big).SetString(DecimalFromDouble(f).String())
		return z
	case Decimal:
		return decToEric(x)
	}
	return new(eric.Big).SetNaN(false) // unreachable for numeric callers
}

// ericFiniteZero reports a finite ±0 (the divide/mod-by-zero command-error condition; NaN/±Inf are not
// zero and divide per IEEE).
func ericFiniteZero(z *eric.Big) bool {
	return z.Sign() == 0 && !z.IsNaN(0) && !z.IsInf(0)
}

// decBinAdd/Sub/Mul/Div/Mod compute decimal128 binary operations; the bool on Div/Mod reports a finite
// zero divisor, which the caller raises as the appropriate command error.

func decBinAdd(a, b Value) Value {
	z := new(eric.Big)
	ericCtx.Add(z, numToEric(a), numToEric(b))
	return fromEric(z)
}

func decBinSub(a, b Value) Value {
	z := new(eric.Big)
	ericCtx.Sub(z, numToEric(a), numToEric(b))
	return fromEric(z)
}

func decBinMul(a, b Value) Value {
	z := new(eric.Big)
	ericCtx.Mul(z, numToEric(a), numToEric(b))
	return fromEric(z)
}

func decBinDiv(a, b Value) (Value, bool) {
	bb := numToEric(b)
	if ericFiniteZero(bb) {
		return nil, true
	}
	aa := numToEric(a)
	z := new(eric.Big)
	ericCtx.Quo(z, aa, bb)
	// IEEE preferred exponent for an EXACT quotient is exp(a)-exp(b); the selected cohort member is the
	// one whose exponent is closest to it. ericlagergren reduces to the shortest form (smallest scale),
	// so when the quotient is exact we pad up to the preferred scale if it is larger (e.g. 1.50/1 → the
	// reduced "1.5" is re-quantized to "1.50"). An inexact quotient keeps ericlagergren's 34-digit form.
	if z.Context.Conditions&eric.Inexact == 0 && !z.IsInf(0) && !z.IsNaN(0) && z.Sign() != 0 {
		if preferredScale := aa.Scale() - bb.Scale(); preferredScale > z.Scale() {
			ericCtx.Quantize(z, preferredScale)
		}
	}
	return fromEric(z), false
}

// decBinMod stays on math/big: ericlagergren's Context.Rem is the GDA "remainder", which signals
// DivisionImpossible (→ NaN) when the integer quotient exceeds the 34-digit precision (e.g. 1e34 mod 1),
// whereas mongod's bid128_fmod returns the true remainder at any magnitude. An exact rational quotient
// truncated toward zero matches fmod at any magnitude; bid128_fmod encodes finite remainders at
// min(exponent(lhs), exponent(rhs)) with the dividend sign, so render that cohort directly.
func decBinMod(a, b Value) (Value, bool) {
	na, nb := toDecOperand(a), toDecOperand(b)
	if nb.num.cls == decFinite && nb.num.r.Sign() == 0 {
		return nil, true // modulo by a finite zero is a command error
	}
	if na.num.cls == decNaN {
		return quietDecimalNaN(na.dec), false
	}
	if nb.num.cls == decNaN {
		return quietDecimalNaN(nb.dec), false
	}
	if na.num.cls != decFinite {
		return decValue(decNum{cls: decNaN}), false // fmod(±Inf, y) = NaN
	}
	if nb.num.cls != decFinite { // fmod(x, ±Inf) = x after decimal coercion
		return na.dec, false
	}
	// trunc(a/b) toward zero, remainder = a - b·q (carries the dividend's sign), like fmod.
	q := new(big.Int).Quo(new(big.Int).Mul(na.num.r.Num(), nb.num.r.Denom()),
		new(big.Int).Mul(na.num.r.Denom(), nb.num.r.Num()))
	rem := new(big.Rat).Sub(na.num.r, new(big.Rat).Mul(nb.num.r, new(big.Rat).SetInt(q)))
	return decFromRatExp(rem, min(na.exp, nb.exp), decimalNegative(na.dec)), false
}

// --- math/big decimal machinery (retained for $mod's exact-at-any-magnitude remainder) ---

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

type decOperand struct {
	num decNum
	dec Decimal
	exp int // valid iff num.cls == decFinite
}

func coerceDecimal(v Value) Decimal {
	switch x := v.(type) {
	case Decimal:
		return x
	case Double:
		return DecimalFromDouble(float64(x))
	default:
		return fromEric(numToEric(v))
	}
}

func toDecOperand(v Value) decOperand {
	d := coerceDecimal(v)
	if d.IsNaN() {
		return decOperand{num: decNum{cls: decNaN}, dec: d}
	}
	switch d.infSign() {
	case 1:
		return decOperand{num: decNum{cls: decPosInf}, dec: d}
	case -1:
		return decOperand{num: decNum{cls: decNegInf}, dec: d}
	}
	_, exp, err := d.d128().BigInt()
	if err != nil {
		panic("value: finite Decimal128 BigInt failed: " + err.Error())
	}
	return decOperand{num: decNum{cls: decFinite, r: d.rat()}, dec: d, exp: exp}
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
		d := DecimalFromDouble(float64(x))
		if d.IsNaN() {
			return decNum{cls: decNaN}
		}
		switch d.infSign() {
		case 1:
			return decNum{cls: decPosInf}
		case -1:
			return decNum{cls: decNegInf}
		}
		return decNum{cls: decFinite, r: d.rat()}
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

// decValue renders a decNum as a Decimal value: NaN/Infinity as themselves, a finite rational rounded
// to 34 significant digits round-half-even.
func decValue(n decNum) Value {
	switch n.cls {
	case decNaN:
		return decConst("NaN")
	case decPosInf:
		return decConst("Infinity")
	case decNegInf:
		return decConst("-Infinity")
	default:
		return decFromRat(n.r)
	}
}

func decimalNegative(d Decimal) bool {
	s := d.String()
	return len(s) > 0 && s[0] == '-'
}

func quietDecimalNaN(d Decimal) Decimal {
	const quietMask64 uint64 = 0xfdffffffffffffff
	return Decimal{H: d.H & quietMask64, L: d.L}
}

var bigTen = big.NewInt(10)

func pow10(e int) *big.Int { return new(big.Int).Exp(bigTen, big.NewInt(int64(e)), nil) }

func numDigits(x *big.Int) int {
	if x.Sign() == 0 {
		return 1
	}
	return len(new(big.Int).Abs(x).String())
}

// floorLog10 returns floor(log10(n/d)) for positive n, d, using only non-negative powers of ten.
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

// decFromRat rounds an exact rational to a 34-significant-digit decimal128 (round-half-even) and
// encodes it — the single rounding IEEE decimal128 arithmetic applies to an exact result.
func decFromRat(r *big.Rat) Value {
	if r.Sign() == 0 {
		return decConst("0")
	}
	neg := r.Sign() < 0
	n := new(big.Int).Abs(r.Num())
	d := new(big.Int).Set(r.Denom())
	k := floorLog10(n, d)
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
	twoRem := new(big.Int).Lsh(rem, 1)
	if c := twoRem.Cmp(denS); c > 0 || (c == 0 && q.Bit(0) == 1) {
		q.Add(q, big.NewInt(1))
	}
	exp := k - 33
	if numDigits(q) == 35 {
		q.Quo(q, bigTen)
		exp++
	}
	s := q.String()
	if neg {
		s = "-" + s
	}
	out, err := bson.ParseDecimal128(s + "E" + strconv.Itoa(exp))
	if err != nil {
		panic("value: decFromRat encode: " + err.Error())
	}
	h, l := out.GetBytes()
	return Decimal{H: h, L: l}
}

func decFromRatExp(r *big.Rat, exp int, negZero bool) Decimal {
	neg := r.Sign() < 0 || (r.Sign() == 0 && negZero)
	n := new(big.Int).Abs(r.Num())
	d := new(big.Int).Set(r.Denom())
	if exp < 0 {
		n.Mul(n, pow10(-exp))
	} else if exp > 0 {
		d.Mul(d, pow10(exp))
	}
	q := new(big.Int)
	rem := new(big.Int)
	q.QuoRem(n, d, rem)
	if rem.Sign() != 0 || numDigits(q) > 34 {
		panic("value: fmod remainder does not fit the derived Decimal128 cohort")
	}
	s := q.String()
	if neg {
		s = "-" + s
	}
	out, err := bson.ParseDecimal128(s + "E" + strconv.Itoa(exp))
	if err != nil {
		panic("value: decFromRatExp encode: " + err.Error())
	}
	h, l := out.GetBytes()
	return Decimal{H: h, L: l}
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
// default rounding); ok=false on NaN/Inf or an out-of-int64-range magnitude. (Kept on math/big — it is
// a value→int conversion, not byte-producing arithmetic.)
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
