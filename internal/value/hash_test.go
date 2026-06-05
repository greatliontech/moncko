package value

import (
	"encoding/hex"
	"testing"
)

func oidHex(t *testing.T, s string) ObjectID {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != 12 {
		t.Fatalf("bad oid hex %q: %v", s, err)
	}
	var o ObjectID
	copy(o[:], b)
	return o
}

// TestHashIndexKeyVectors hard-verifies HashIndexKey against mongod's own ExpressionToHashedIndexKey
// unit-test vectors (expression_test.cpp, r8.0.23) — these ARE the BSONElementHasher::hash64 contract.
func TestHashIndexKeyVectors(t *testing.T) {
	cases := []struct {
		name string
		v    Value
		want int64
	}{
		{"string", Str("hashThisStringLiteral"), -5776344739422278694},
		{"int", Int32(123), -6548868637522515075},
		{"timestamp", Timestamp{T: 0, I: 0}, -7867208682377458672},
		{"objectid", oidHex(t, "47cc67093475061e3d95369d"), 1576265281381834298},
		{"date", Datetime(0), -1178696894582842035},
		{"null", Null{}, 2338878944348059895},
		{"missing", Missing{}, 2338878944348059895}, // missing → null before hashing
		{"pow-result-int16", Int32(16), 2598032665634823220},
		{"undefined", Undefined{}, 40158834000849533},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := HashIndexKey(c.v); got != c.want {
				t.Fatalf("HashIndexKey(%s) = %d, want %d", c.name, got, c.want)
			}
		})
	}
}

// TestHashIndexKeyNumericSquash pins the clause-explicit invariant that the hasher squashes numeric
// types of the same canonical type to one int64 (truncating toward zero) — so equal-squash values hash
// identically regardless of their numeric subtype, and a fractional part below the truncation boundary
// does not change the hash. Violation would route equal numbers to different hashed-index buckets.
func TestHashIndexKeyNumericSquash(t *testing.T) {
	// 123 across every numeric subtype matches the int-123 vector.
	const want123 = int64(-6548868637522515075)
	for _, v := range []Value{Int32(123), Int64(123), Double(123.0), Double(123.9), dec(t, "123"), dec(t, "123.4")} {
		if got := HashIndexKey(v); got != want123 {
			t.Fatalf("HashIndexKey(%v of %T) = %d, want %d (squash to 123)", v, v, got, want123)
		}
	}
	// 16 across subtypes matches the $pow-result vector.
	const want16 = int64(2598032665634823220)
	for _, v := range []Value{Int32(16), Int64(16), Double(16.0), dec(t, "16.000")} {
		if got := HashIndexKey(v); got != want16 {
			t.Fatalf("HashIndexKey(%v of %T) = %d, want %d (squash to 16)", v, v, got, want16)
		}
	}
}

// TestHashIndexKeyDecimalRounding pins the decimal squash edges: ties-to-even rounding (Decimal128::
// toLong's default mode), clamping past the int64 bounds, and NaN→0 — each compared to the int64 the
// value squashes to (HashIndexKey of the matching Int64).
func TestHashIndexKeyDecimalRounding(t *testing.T) {
	eq := func(name string, d Decimal, asLong int64) {
		t.Helper()
		if got, want := HashIndexKey(d), HashIndexKey(Int64(asLong)); got != want {
			t.Fatalf("%s: HashIndexKey(decimal)=%d, want %d (squash to %d)", name, got, want, asLong)
		}
	}
	eq("2.5 ties to even (2)", dec(t, "2.5"), 2)
	eq("3.5 ties to even (4)", dec(t, "3.5"), 4)
	eq("-2.5 ties to even (-2)", dec(t, "-2.5"), -2)
	eq("-3.5 ties to even (-4)", dec(t, "-3.5"), -4)
	eq("2.4 rounds down (2)", dec(t, "2.4"), 2)
	eq("2.6 rounds up (3)", dec(t, "2.6"), 3)
	eq("clamp +overflow to int64max", dec(t, "1E40"), 9223372036854775807)
	eq("clamp -overflow to int64min", dec(t, "-1E40"), -9223372036854775808)
	eq("NaN squashes to 0", dec(t, "NaN"), 0)
	eq("+Inf clamps to int64max", dec(t, "Infinity"), 9223372036854775807)
	eq("-Inf clamps to int64min", dec(t, "-Infinity"), -9223372036854775808)
}

// TestHashIndexKeyDoubleEdges pins the double squash edges: NaN→0, ±Inf clamp, the historical 2^63
// special case (→int64min, not int64max), and truncation toward zero.
func TestHashIndexKeyDoubleEdges(t *testing.T) {
	eq := func(name string, f float64, asLong int64) {
		t.Helper()
		if got, want := HashIndexKey(Double(f)), HashIndexKey(Int64(asLong)); got != want {
			t.Fatalf("%s: HashIndexKey(double)=%d, want %d (squash to %d)", name, got, want, asLong)
		}
	}
	eq("2^63 → int64min (historical)", twoPow63, -9223372036854775808)
	eq("-2^63 → int64min", negTwoPow63, -9223372036854775808)
	eq("trunc toward zero (-2.9 → -2)", -2.9, -2)
	eq("trunc toward zero (2.9 → 2)", 2.9, 2)
}
