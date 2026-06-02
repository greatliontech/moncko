package value

import "math"

// Numeric arithmetic over the four numeric BSON types, matching mongod's aggregation arithmetic
// (expression.cpp AddState / MultiplyState / ExpressionSubtract / ExpressionDivide / ExpressionMod):
// the result type follows the widest operand (Int < Long < Double < Decimal), int/long overflow
// promotes to double, and an all-integer result is rendered int32-when-it-fits else int64
// (Value::createIntOrLong). Decimal128 arithmetic (decimal_arith.go) computes the contract-relevant
// value via math/big and a double operand is coerced to decimal at 15 significant digits, matching
// mongod's coerceToDecimal; the variadic accumulators round per step as AddState/MultiplyState do.

// IsNumeric reports whether v is one of the four numeric BSON types (int32/int64/double/decimal).
func IsNumeric(v Value) bool {
	switch v.(type) {
	case Int32, Int64, Double, Decimal:
		return true
	}
	return false
}

// numRank ranks the numeric widening lattice (Int=1 < Long=2 < Double=3 < Decimal=4). Non-numerics
// return 0 — callers guard those out.
func numRank(v Value) int {
	switch v.(type) {
	case Int32:
		return 1
	case Int64:
		return 2
	case Double:
		return 3
	case Decimal:
		return 4
	}
	return 0
}

// runningDecimal converts a partial int/long/double total to a Decimal when an operation promotes to
// decimal: an integer total converts exactly, a double total at 15 significant digits — mongod's
// AddState/MultiplyState decimal conversion (Decimal128(longTotal) / Decimal128(doubleTotal)).
func runningDecimal(widest int, longTotal int64, doubleTotal float64) Value {
	if widest == 3 {
		return fromEric(numToEric(Double(doubleTotal)))
	}
	return fromEric(numToEric(Int64(longTotal)))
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

// addOverflow / subOverflow / MulOverflow report signed int64 overflow (mongod's overflow:: helpers).
// MulOverflow is exported for the $pow expression's integer exponentiation-by-squaring.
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

func MulOverflow(a, b int64) (int64, bool) {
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
	var decTotal Value
	widest := 1
	for _, v := range vals {
		if r := numRank(v); r > widest {
			switch r {
			case 3:
				doubleTotal = float64(longTotal) // Int/Long -> Double carries the running integer total over
			case 4:
				decTotal = runningDecimal(widest, longTotal, doubleTotal)
			}
			widest = r
		}
		switch widest {
		case 4:
			decTotal = decBinAdd(decTotal, v) // rounds to decimal128 each step, like AddState's decimalTotal.add
		case 3:
			doubleTotal += toDouble(v)
		default:
			sum, of := addOverflow(longTotal, toLong(v))
			if of {
				widest = 3 // long overflow promotes to double
				doubleTotal = float64(longTotal) + toDouble(v)
			} else {
				longTotal = sum
			}
		}
	}
	switch widest {
	case 4:
		return decTotal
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
	var decProd Value
	widest := 1
	for _, v := range vals {
		if r := numRank(v); r > widest {
			if r == 4 {
				decProd = runningDecimal(widest, longProd, doubleProd)
			}
			widest = r
		}
		if widest == 4 {
			decProd = decBinMul(decProd, v) // rounds to decimal128 each step
			continue
		}
		d := toDouble(v)
		doubleProd *= d
		if widest != 3 {
			p, of := MulOverflow(longProd, toLong(v))
			if math.IsInf(d, 0) || math.IsNaN(d) || of {
				widest = 3 // abandon the integer product
			} else {
				longProd = p
			}
		}
	}
	switch widest {
	case 4:
		return decProd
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
	if numRank(a) == 4 || numRank(b) == 4 {
		return decBinSub(a, b)
	}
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
	if numRank(a) == 4 || numRank(b) == 4 {
		return decBinDiv(a, b)
	}
	denom := toDouble(b)
	if denom == 0 {
		return nil, true
	}
	return Double(toDouble(a) / denom), false
}

// ModNumeric computes a mod b over int/long/double (mongod $mod: double via fmod, else long, else int).
// The bool reports modulo by zero.
func ModNumeric(a, b Value) (Value, bool) {
	if numRank(a) == 4 || numRank(b) == 4 {
		return decBinMod(a, b)
	}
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

// SafeAdd / SafeMul are the binary arithmetic the update modifiers $inc/$mul use — mongod's SafeNum
// (safe_num.cpp), NOT the aggregation AddState/MultiplyState. The promotion lattice is the same
// (int32-op-int32 → int32-if-fits-else-int64; any double → double; any decimal → decimal) with one
// crucial difference: once a NumberLong is involved the result is int64, and an int64 overflow yields
// an INVALID result (ok=false) — which the caller raises as "Failed to apply" (BadValue) — rather than
// promoting to double the way the aggregation operators do.

func SafeAdd(a, b Value) (Value, bool) {
	ra, rb := numRank(a), numRank(b)
	switch {
	case ra == 4 || rb == 4:
		return decBinAdd(a, b), true
	case ra == 3 || rb == 3:
		return Double(toDouble(a) + toDouble(b)), true
	case ra == 1 && rb == 1: // int32 + int32: int32 if it fits, else int64 (two int32s cannot overflow int64)
		return createIntOrLong(toLong(a) + toLong(b)), true
	default: // at least one int64 → int64 arithmetic; overflow is invalid (not a double)
		s, of := addOverflow(toLong(a), toLong(b))
		if of {
			return nil, false
		}
		return Int64(s), true
	}
}

func SafeMul(a, b Value) (Value, bool) {
	ra, rb := numRank(a), numRank(b)
	switch {
	case ra == 4 || rb == 4:
		return decBinMul(a, b), true
	case ra == 3 || rb == 3:
		return Double(toDouble(a) * toDouble(b)), true
	case ra == 1 && rb == 1: // int32 * int32: product fits int64, then int32-if-fits-else-int64
		return createIntOrLong(toLong(a) * toLong(b)), true
	default:
		p, of := MulOverflow(toLong(a), toLong(b))
		if of {
			return nil, false
		}
		return Int64(p), true
	}
}

// safeMod is a % b guarding the MinInt % -1 overflow (overflow::safeMod): a % -1 is always 0.
func safeMod(a, b int64) int64 {
	if b == -1 {
		return 0
	}
	return a % b
}
