package value

import (
	"math"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// CoerceToBool is mongo's Value::coerceToBool (the truthiness used by $cond/$and/$or/$not and $expr):
// false, numeric zero, Null, Missing, and Undefined are false; everything else — any non-zero number
// (NaN is non-zero → true), any string, document, array, date, ObjectID, etc. — is true.
func CoerceToBool(v Value) bool {
	switch x := v.(type) {
	case Bool:
		return bool(x)
	case Missing, Null, Undefined:
		return false
	case Int32:
		return x != 0
	case Int64:
		return x != 0
	case Double:
		return x != 0 // NaN != 0 is true, matching mongo (NaN is truthy)
	case Decimal:
		return Compare(x, decimalZero) != 0 // exact; NaN compares unequal to 0 → truthy
	default:
		return true
	}
}

// Integral32 reports whether v is a numeric value exactly representable as a 32-bit int (mongo's
// Value::integral), returning that value as an int64. A non-numeric, fractional, out-of-int32-range,
// or NaN/±Inf value is not integral. The int64 result is the index/count callers ($arrayElemAt) need.
func Integral32(v Value) (int64, bool) {
	switch x := v.(type) {
	case Int32:
		return int64(x), true
	case Int64:
		if int64(int32(x)) == int64(x) {
			return int64(x), true
		}
		return 0, false
	case Double:
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) || f != math.Trunc(f) || f < math.MinInt32 || f > math.MaxInt32 {
			return 0, false
		}
		return int64(f), true
	case Decimal:
		n, ok := x.Int32Exact()
		return int64(n), ok
	}
	return 0, false
}

// Integral64 reports whether v is a numeric value exactly representable as a 64-bit int (mongo's
// Value::integral64Bit), returning that value as an int64. Int/Long are always integral; a Double must
// be a whole number exactly representable as int64 (representAs<int64_t>); a Decimal must convert to
// int64 with no rounding (toLongExact). NaN/±Inf and fractional/out-of-range values are not integral.
func Integral64(v Value) (int64, bool) {
	switch x := v.(type) {
	case Int32:
		return int64(x), true
	case Int64:
		return int64(x), true
	case Double:
		f := float64(x)
		// 2^63 is the first double above MaxInt64 (MaxInt64 itself is not representable as a double);
		// MinInt64 (-2^63) is exactly representable, so the low bound is inclusive.
		if math.IsNaN(f) || math.IsInf(f, 0) || f != math.Trunc(f) || f < -9223372036854775808.0 || f >= 9223372036854775808.0 {
			return 0, false
		}
		return int64(f), true
	case Decimal:
		return x.Int64Exact()
	}
	return 0, false
}

// CoerceToDouble converts a numeric value to a float64 (mongo's Value::coerceToDouble); a non-numeric
// value yields 0 (callers guard non-numerics). Decimal is rounded to nearest (toFloat).
func CoerceToDouble(v Value) float64 {
	switch x := v.(type) {
	case Int32:
		return float64(x)
	case Int64:
		return float64(x)
	case Double:
		return float64(x)
	case Decimal:
		return x.toFloat()
	}
	return 0
}

// IntOrLong renders an integer as int32 when it fits, else int64 (Value::createIntOrLong) — the result
// type $size and the collection-length operators use.
func IntOrLong(n int64) Value { return createIntOrLong(n) }

var decimalZero = func() Decimal {
	d, err := bson.ParseDecimal128("0")
	if err != nil {
		panic(err)
	}
	h, l := d.GetBytes()
	return Decimal{H: h, L: l}
}()
