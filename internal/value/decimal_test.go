package value

import (
	"math"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func dec(t *testing.T, s string) Decimal {
	t.Helper()
	d, err := bson.ParseDecimal128(s)
	if err != nil {
		t.Fatalf("ParseDecimal128(%q): %v", s, err)
	}
	h, l := d.GetBytes()
	return Decimal{H: h, L: l}
}

// TestDecimalCompare hard-verifies the decimal ordering edges against the r8.0.23 compare_numbers.h
// semantics: representation-independent value equality, NaN below all (NaN==NaN), ±Inf, -0==+0,
// and exact cross-type comparison with int/long/double (incl. the inexact-double boundary). Each
// case asserts forward, reverse (=-want), and Equal. (The live differential additionally checks
// these against real mongo:8.0.23.)
func TestDecimalCompare(t *testing.T) {
	cases := []struct {
		name string
		a, b Value
		want int
	}{
		// decimal vs decimal — value, not representation
		{"1.50 == 1.5", dec(t, "1.50"), dec(t, "1.5"), 0},
		{"1 < 2", dec(t, "1"), dec(t, "2"), -1},
		{"150E-2 == 1.5", dec(t, "150E-2"), dec(t, "1.5"), 0},
		{"high precision", dec(t, "1.0000000000000000000000000000001"), dec(t, "1"), 1},
		{"-0 == 0", dec(t, "-0"), dec(t, "0"), 0},
		// NaN: below everything, NaN==NaN
		{"NaN < 1", dec(t, "NaN"), dec(t, "1"), -1},
		{"NaN == NaN", dec(t, "NaN"), dec(t, "NaN"), 0},
		{"NaN < Infinity", dec(t, "NaN"), dec(t, "Infinity"), -1},
		// ±Inf
		{"Inf > 1", dec(t, "Infinity"), dec(t, "1"), 1},
		{"-Inf < 1", dec(t, "-Infinity"), dec(t, "1"), -1},
		{"Inf > -Inf", dec(t, "Infinity"), dec(t, "-Infinity"), 1},
		{"Inf == Inf", dec(t, "Infinity"), dec(t, "Infinity"), 0},
		// decimal vs int32/int64 — exact
		{"5 == int32 5", dec(t, "5"), Int32(5), 0},
		{"5 == int64 5", dec(t, "5"), Int64(5), 0},
		{"5.5 > int32 5", dec(t, "5.5"), Int32(5), 1},
		{"maxint64 == int64", dec(t, "9223372036854775807"), Int64(math.MaxInt64), 0},
		{"maxint64+1 > int64 max", dec(t, "9223372036854775808"), Int64(math.MaxInt64), 1},
		{"Inf > int64 max", dec(t, "Infinity"), Int64(math.MaxInt64), 1},
		// decimal vs double — exact, incl. the inexact-double boundary
		{"1.5 == double 1.5", dec(t, "1.5"), Double(1.5), 0},
		{"decimal 0.1 < double 0.1", dec(t, "0.1"), Double(0.1), -1}, // double(0.1) ≈ 0.1000…055 > 0.1
		{"NaN dec < double 1", dec(t, "NaN"), Double(1), -1},
		{"NaN dec == double NaN", dec(t, "NaN"), Double(math.NaN()), 0},
		{"Inf dec == double +Inf", dec(t, "Infinity"), Double(math.Inf(1)), 0},
		{"Inf dec > double 1e308", dec(t, "Infinity"), Double(1e308), 1},
		// canonical-rank path (number < string), through the full Compare
		{"decimal < string", dec(t, "5"), Str("a"), -1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := sign(Compare(c.a, c.b)); got != c.want {
				t.Errorf("Compare = %d, want %d", got, c.want)
			}
			if got := sign(Compare(c.b, c.a)); got != -c.want {
				t.Errorf("reverse Compare = %d, want %d", got, -c.want)
			}
			if Equal(c.a, c.b) != (c.want == 0) {
				t.Errorf("Equal = %v, want %v", Equal(c.a, c.b), c.want == 0)
			}
		})
	}
}
