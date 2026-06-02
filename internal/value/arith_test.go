package value

import (
	"math"
	"testing"
)

// These pin the result TYPE of int/long/double arithmetic (int32-when-it-fits, overflow->double,
// widening), which the expression differential cannot observe until $project lands — so the unit test
// is the authoritative type check here. Values mirror mongod's AddState/MultiplyState/Subtract/
// Divide/Mod (expression.cpp).

func TestAddNumeric(t *testing.T) {
	cases := []struct {
		name string
		in   []Value
		want Value
	}{
		{"int+int fits int32", []Value{Int32(1), Int32(2)}, Int32(3)},
		{"int+int overflows to long", []Value{Int32(2000000000), Int32(2000000000)}, Int64(4000000000)},
		{"int+double -> double", []Value{Int32(1), Double(2.0)}, Double(3.0)},
		{"long+int -> long", []Value{Int64(5000000000), Int32(1)}, Int64(5000000001)},
		{"long+int back into int32 range stays long", []Value{Int64(5000000000), Int64(-4999999999)}, Int64(1)},
		{"long overflow -> double", []Value{Int64(math.MaxInt64), Int64(1)}, Double(float64(math.MaxInt64) + 1)},
		{"empty -> int32 0", []Value{}, Int32(0)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := AddNumeric(c.in); !sameNum(got, c.want) {
				t.Errorf("AddNumeric(%v) = %#v, want %#v", c.in, got, c.want)
			}
		})
	}
}

func TestMultiplyNumeric(t *testing.T) {
	cases := []struct {
		name string
		in   []Value
		want Value
	}{
		{"int*int fits int32", []Value{Int32(3), Int32(4)}, Int32(12)},
		{"int*int overflows to long", []Value{Int32(100000), Int32(100000)}, Int64(10000000000)},
		{"int*double -> double", []Value{Int32(2), Double(0.5)}, Double(1.0)},
		{"long overflow -> double", []Value{Int64(math.MaxInt64), Int64(2)}, Double(float64(math.MaxInt64) * 2)},
		{"empty -> int32 1", []Value{}, Int32(1)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := MultiplyNumeric(c.in); !sameNum(got, c.want) {
				t.Errorf("MultiplyNumeric(%v) = %#v, want %#v", c.in, got, c.want)
			}
		})
	}
}

func TestSubtractNumeric(t *testing.T) {
	cases := []struct {
		name string
		a, b Value
		want Value
	}{
		{"int-int int32", Int32(5), Int32(3), Int32(2)},
		{"int-int negative still int32", Int32(3), Int32(5), Int32(-2)},
		{"long-int long", Int64(5000000000), Int32(1), Int64(4999999999)},
		{"int-double double", Int32(5), Double(1.5), Double(3.5)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := SubtractNumeric(c.a, c.b); !sameNum(got, c.want) {
				t.Errorf("SubtractNumeric(%v,%v) = %#v, want %#v", c.a, c.b, got, c.want)
			}
		})
	}
}

func TestDivideNumeric(t *testing.T) {
	if got, zero := DivideNumeric(Int32(10), Int32(2)); zero || !sameNum(got, Double(5.0)) {
		t.Errorf("10/2 = %#v zero=%v, want Double(5)", got, zero)
	}
	if _, zero := DivideNumeric(Int32(1), Int32(0)); !zero {
		t.Errorf("1/0 should report divide-by-zero")
	}
	if _, zero := DivideNumeric(Double(1), Double(0)); !zero {
		t.Errorf("1.0/0.0 should report divide-by-zero")
	}
}

func TestModNumeric(t *testing.T) {
	cases := []struct {
		name string
		a, b Value
		want Value
	}{
		{"int%int int32", Int32(10), Int32(3), Int32(1)},
		{"long%int long", Int64(10), Int32(3), Int64(1)},
		{"double%int double", Double(10), Int32(3), Double(1.0)},
		{"int%-1 is 0 (no overflow)", Int32(math.MinInt32), Int32(-1), Int32(0)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, zero := ModNumeric(c.a, c.b)
			if zero || !sameNum(got, c.want) {
				t.Errorf("ModNumeric(%v,%v) = %#v zero=%v, want %#v", c.a, c.b, got, zero, c.want)
			}
		})
	}
	if _, zero := ModNumeric(Int32(10), Int32(0)); !zero {
		t.Errorf("10%%0 should report mod-by-zero")
	}
}

// sameNum reports whether two numeric values have the same dynamic type AND value (NaN-aware), so the
// tests pin the exact result type, not just the numeric magnitude.
func sameNum(a, b Value) bool {
	switch x := a.(type) {
	case Int32:
		y, ok := b.(Int32)
		return ok && x == y
	case Int64:
		y, ok := b.(Int64)
		return ok && x == y
	case Double:
		y, ok := b.(Double)
		if !ok {
			return false
		}
		if math.IsNaN(float64(x)) {
			return math.IsNaN(float64(y))
		}
		return x == y
	}
	return false
}
