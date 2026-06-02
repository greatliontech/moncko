package value

import (
	"math"

	eric "github.com/ericlagergren/decimal"
)

// Decimal128 math operators via github.com/ericlagergren/decimal (Context128), for the expression
// layer's $abs/$ceil/$floor/$sqrt decimal paths. (+,-,*,/ live in decimal_arith.go.) These are exact
// ($abs/$ceil/$floor) or IEEE correctly-rounded ($sqrt), so ericlagergren matches mongod's Intel-BID
// VALUE; the cohort is restored to mongod's: $ceil/$floor quantize to exponent 0, and $sqrt re-quantizes
// an EXACT root to the preferred exponent floor(opExp/2) / pads an inexact root to 34 significant
// digits. The transcendentals ($exp/$ln/$log10/$pow/$log) and trig are NOT here — ericlagergren's
// decimal transcendentals are 1 ULP off mongod, so they stay loud-unimplemented (decimal-math-ops.md).

// DecAbs returns |d| (sign cleared; coefficient/exponent preserved).
func DecAbs(d Decimal) Value {
	z := new(eric.Big)
	ericCtx.Abs(z, decToEric(d))
	return fromEric(z)
}

var (
	ericCtxCeil  = ctxWithRounding(eric.ToPositiveInf)
	ericCtxFloor = ctxWithRounding(eric.ToNegativeInf)
	ericCtxTrunc = ctxWithRounding(eric.ToZero)
)

// RoundTrunc rounds (tiesEven → $round, ties-to-even) or truncates (toward zero → $trunc) a numeric
// value to `precision` decimal places — mongod's evaluateRoundOrTrunc, which routes every type through
// decimal128 quantize. int/long with precision≥0 are returned unchanged; a double/decimal ±Inf is
// returned unchanged. ok=false only on an int/long → long overflow (the 51080 case). The caller has
// already validated the value type (51081) and the precision (51082/51083). The decimal result is
// byte-exact (quantize fixes the exponent to −precision); the double result is float64(quantized).
func RoundTrunc(v Value, precision int, tiesEven bool) (Value, bool) {
	ctx := ericCtx
	if !tiesEven {
		ctx = ericCtxTrunc
	}
	switch x := v.(type) {
	case Int32:
		if precision >= 0 {
			return v, true
		}
		out, ok := quantizeLong(int64(x), precision, ctx)
		if !ok {
			return nil, false
		}
		if out > math.MaxInt32 { // mongod: an int result that overflows int32 becomes a long
			return Int64(out), true
		}
		return Int32(int32(out)), true
	case Int64:
		if precision >= 0 {
			return v, true
		}
		out, ok := quantizeLong(int64(x), precision, ctx)
		if !ok {
			return nil, false
		}
		return Int64(out), true
	case Double:
		f := float64(x)
		if math.IsInf(f, 0) {
			return v, true
		}
		b := new(eric.Big)
		ericCtx.Set(b, new(eric.Big).SetFloat64(f)) // double → 34-sig-digit decimal (kRoundTo34Digits)
		ctx.Quantize(b, precision)
		if b.IsNaN(0) {
			// Quantize overflows (>34 digits) when the value is too coarse to express at -precision;
			// Intel/mongod leave it unchanged (rounding has no effect), so return the original double.
			// (A NaN input also lands here → NaN, which is f.)
			return v, true
		}
		out, _ := b.Float64()
		return Double(out), true
	case Decimal:
		if x.IsNaN() || x.infSign() != 0 {
			return v, true // mongod: an infinite decimal is returned unchanged; NaN → NaN (canonical = v)
		}
		z := decToEric(x)
		ctx.Quantize(z, precision)
		if z.IsNaN(0) {
			return v, true // quantize overflow → value unchanged (too coarse to round at -precision)
		}
		return fromEric(z), true
	}
	return v, true
}

func quantizeLong(n int64, precision int, ctx eric.Context) (int64, bool) {
	b := new(eric.Big).SetMantScale(n, 0)
	ctx.Quantize(b, precision)
	return b.Int64()
}

func ctxWithRounding(rm eric.RoundingMode) eric.Context {
	c := eric.Context128
	c.RoundingMode = rm
	return c
}

// DecCeil/DecFloor round to an integer (exponent 0) toward +∞ / −∞ — mongod's
// quantize(kNormalizedZero, kRoundTowardPositive/Negative). NaN/±Inf are returned unchanged.
func DecCeil(d Decimal) Value  { return decQuantizeInt(d, ericCtxCeil) }
func DecFloor(d Decimal) Value { return decQuantizeInt(d, ericCtxFloor) }

func decQuantizeInt(d Decimal, ctx eric.Context) Value {
	z := decToEric(d)
	if z.IsNaN(0) || z.IsInf(0) {
		// mongod quantizes to exponent 0; quantize(NaN) and quantize(±Inf, finite) both yield NaN.
		return fromEric(new(eric.Big).SetNaN(false))
	}
	ctx.Quantize(z, 0) // scale 0 = exponent 0
	return fromEric(z)
}

// DecSqrt returns √d; ok=false when d is finite-negative (the 28714 domain error; NaN/-0 pass). sqrt is
// IEEE correctly-rounded so the value matches mongod; ericlagergren reduces to the shortest cohort, so
// we restore mongod's: an EXACT root to the IEEE preferred exponent floor(opExp/2) (√16.00 → "4.0"),
// an INEXACT root to 34 significant digits (√2 keeps its trailing-zero 34th digit).
func DecSqrt(d Decimal) (Value, bool) {
	x := decToEric(d)
	if !x.IsNaN(0) && x.Sign() < 0 {
		return nil, false
	}
	z := new(eric.Big)
	ericCtx.Sqrt(z, x)
	if !z.IsInf(0) && !z.IsNaN(0) && z.Sign() != 0 {
		if decExactSquare(z, x) {
			// exact perfect square: IEEE preferred exponent floor(opExp/2) (ericlagergren's Inexact flag
			// is unreliable here — it clears it for near-square inputs — so re-square exactly instead).
			opExp := -x.Scale()
			prefExp := opExp / 2
			if opExp%2 != 0 && opExp < 0 {
				prefExp = (opExp - 1) / 2 // floor toward −∞ for an odd negative exponent
			}
			if prefScale := -prefExp; prefScale > z.Scale() {
				ericCtx.Quantize(z, prefScale)
			}
		} else {
			padTo34(z) // inexact: mongod expresses the correctly-rounded root at 34 significant digits
		}
	}
	return fromEric(z), true
}

// ericHiCtx has enough precision to multiply two 34-digit decimals exactly (≤68 digits).
var ericHiCtx = func() eric.Context { c := eric.Context128; c.Precision = 80; return c }()

// decExactSquare reports whether z is the EXACT square root of x (z·z == x with no rounding) — used to
// pick mongod's sqrt cohort (exact → preferred exponent; inexact → 34 significant digits).
func decExactSquare(z, x *eric.Big) bool {
	sq := new(eric.Big)
	ericHiCtx.Mul(sq, z, z)
	return sq.Cmp(x) == 0
}

// padTo34 pads a finite non-zero decimal with trailing zeros to exactly 34 significant digits (mongod's
// full-precision transcendental cohort); a result already at ≥34 digits is left as-is.
func padTo34(z *eric.Big) {
	floorLog := (z.Precision() - 1) - z.Scale() // adjusted exponent (floor(log10|z|))
	if targetScale := 33 - floorLog; targetScale > z.Scale() {
		ericCtx.Quantize(z, targetScale)
	}
}
