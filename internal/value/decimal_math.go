package value

import eric "github.com/ericlagergren/decimal"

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
)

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
