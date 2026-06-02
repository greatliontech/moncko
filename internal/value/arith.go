package value

import "math"

// Numeric arithmetic over the int32/int64/double types, matching mongod's aggregation arithmetic
// (expression.cpp AddState / MultiplyState / ExpressionSubtract / ExpressionDivide / ExpressionMod):
// the result type follows the widest operand (Int < Long < Double), int/long overflow promotes to
// double, and an all-integer result is rendered int32-when-it-fits else int64 (Value::createIntOrLong).
//
// Decimal128 is intentionally NOT handled here: Go's bson.Decimal128 carries no arithmetic and matching
// IEEE-754 decimal128 rounding is a separate effort (docs/issues/decimal-arithmetic.md). Callers must
// guard decimal (and, for $add/$subtract, date) operands before calling these; numRank returns 0 for a
// decimal so it would be mis-ranked here.

// IsNumeric reports whether v is one of the four numeric BSON types (int32/int64/double/decimal).
func IsNumeric(v Value) bool {
	switch v.(type) {
	case Int32, Int64, Double, Decimal:
		return true
	}
	return false
}

// numRank ranks the int/long/double widening lattice (Int=1 < Long=2 < Double=3). Decimal and
// non-numerics return 0 — callers guard those out.
func numRank(v Value) int {
	switch v.(type) {
	case Int32:
		return 1
	case Int64:
		return 2
	case Double:
		return 3
	}
	return 0
}

func toLong(v Value) int64 {
	switch x := v.(type) {
	case Int32:
		return int64(x)
	case Int64:
		return int64(x)
	case Double:
		return int64(x) // truncation toward zero (mongod coerceToLong)
	}
	return 0
}

func toDouble(v Value) float64 {
	switch x := v.(type) {
	case Int32:
		return float64(x)
	case Int64:
		return float64(x)
	case Double:
		return float64(x)
	}
	return 0
}

// createIntOrLong renders an integer total as int32 when it fits, else int64 (Value::createIntOrLong).
func createIntOrLong(n int64) Value {
	if int64(int32(n)) == n {
		return Int32(int32(n))
	}
	return Int64(n)
}

// addOverflow / subOverflow / mulOverflow report signed int64 overflow (mongod's overflow:: helpers).
func addOverflow(a, b int64) (int64, bool) {
	s := a + b
	if (a^s) < 0 && (b^s) < 0 {
		return 0, true
	}
	return s, false
}

func subOverflow(a, b int64) (int64, bool) {
	d := a - b
	if (a^b) < 0 && (a^d) < 0 {
		return 0, true
	}
	return d, false
}

func mulOverflow(a, b int64) (int64, bool) {
	if a == 0 || b == 0 {
		return 0, false
	}
	p := a * b
	if p/b != a || (a == math.MinInt64 && b == -1) {
		return 0, true
	}
	return p, false
}

// AddNumeric sums int/long/double values with mongod's AddState semantics (variadic; serves $add and
// the binary $inc). Operands must be int/long/double — guard decimal/date first.
func AddNumeric(vals []Value) Value {
	var longTotal int64
	var doubleTotal float64
	widest := 1
	for _, v := range vals {
		if r := numRank(v); r > widest {
			if r == 3 {
				doubleTotal = float64(longTotal) // Int/Long -> Double carries the running integer total over
			}
			widest = r
		}
		if widest == 3 {
			doubleTotal += toDouble(v)
			continue
		}
		sum, of := addOverflow(longTotal, toLong(v))
		if of {
			widest = 3 // long overflow promotes to double
			doubleTotal = float64(longTotal) + toDouble(v)
		} else {
			longTotal = sum
		}
	}
	switch widest {
	case 3:
		return Double(doubleTotal)
	case 2:
		return Int64(longTotal)
	default:
		return createIntOrLong(longTotal)
	}
}

// MultiplyNumeric multiplies int/long/double values with mongod's MultiplyState semantics (variadic;
// serves $multiply and the binary $mul). The double product is tracked in parallel so a promotion to
// double (on a non-finite operand or an int64 overflow) keeps the full product.
func MultiplyNumeric(vals []Value) Value {
	doubleProd := 1.0
	var longProd int64 = 1
	widest := 1
	for _, v := range vals {
		if r := numRank(v); r > widest {
			widest = r
		}
		d := toDouble(v)
		doubleProd *= d
		if widest != 3 {
			p, of := mulOverflow(longProd, toLong(v))
			if math.IsInf(d, 0) || math.IsNaN(d) || of {
				widest = 3 // abandon the integer product
			} else {
				longProd = p
			}
		}
	}
	switch widest {
	case 3:
		return Double(doubleProd)
	case 2:
		return Int64(longProd)
	default:
		return createIntOrLong(longProd)
	}
}

// SubtractNumeric computes a - b over int/long/double (the numeric arm of $subtract; date arithmetic is
// the caller's concern). Int/long overflow promotes to double.
func SubtractNumeric(a, b Value) Value {
	switch max(numRank(a), numRank(b)) {
	case 3:
		return Double(toDouble(a) - toDouble(b))
	case 2:
		d, of := subOverflow(toLong(a), toLong(b))
		if of {
			return Double(toDouble(a) - toDouble(b))
		}
		return Int64(d)
	default:
		return createIntOrLong(toLong(a) - toLong(b)) // two int32s cannot overflow int64
	}
}

// DivideNumeric computes a / b over int/long/double — always a double (mongod $divide). The bool reports
// division by zero (the caller raises "can't $divide by zero").
func DivideNumeric(a, b Value) (Value, bool) {
	denom := toDouble(b)
	if denom == 0 {
		return nil, true
	}
	return Double(toDouble(a) / denom), false
}

// ModNumeric computes a mod b over int/long/double (mongod $mod: double via fmod, else long, else int).
// The bool reports modulo by zero.
func ModNumeric(a, b Value) (Value, bool) {
	if toDouble(b) == 0 {
		return nil, true
	}
	ra, rb := numRank(a), numRank(b)
	if ra == 3 || rb == 3 {
		return Double(math.Mod(toDouble(a), toDouble(b))), false
	}
	if ra == 2 || rb == 2 {
		return Int64(safeMod(toLong(a), toLong(b))), false
	}
	return Int32(int32(safeMod(toLong(a), toLong(b)))), false
}

// safeMod is a % b guarding the MinInt % -1 overflow (overflow::safeMod): a % -1 is always 0.
func safeMod(a, b int64) int64 {
	if b == -1 {
		return 0
	}
	return a % b
}
