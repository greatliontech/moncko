package value

import (
	"math"
	"testing"
)

// TestDoubleDoubleExactIntegers: the compensated sum recovers integer sums exactly via GetLong,
// including int64 values beyond 2^53 (where a plain double cannot represent them) thanks to AddLong's
// hi/lo split.
func TestDoubleDoubleExactIntegers(t *testing.T) {
	cases := []struct {
		name string
		add  func(*DoubleDoubleSum)
		want int64
	}{
		{"small ints", func(d *DoubleDoubleSum) { d.AddInt(5); d.AddInt(-3); d.AddInt(1000000) }, 1000002},
		{"2^53+1 alone", func(d *DoubleDoubleSum) { d.AddLong(1<<53 + 1) }, 1<<53 + 1},
		{"mix long beyond 2^53", func(d *DoubleDoubleSum) {
			d.AddLong(9007199254740993) // 2^53+1
			d.AddLong(9007199254740993)
			d.AddLong(-3)
		}, 2*9007199254740993 - 3},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var d DoubleDoubleSum
			c.add(&d)
			if !d.FitsLong() {
				t.Fatalf("FitsLong=false, want true")
			}
			if got := d.GetLong(); got != c.want {
				t.Fatalf("GetLong=%d, want %d", got, c.want)
			}
		})
	}
}

// TestDoubleDoubleCompensation: the compensated sum recovers low-order bits a naive left-to-right sum
// loses. [1, 1e16, 1, -1e16] is 0 under naive addition (each 1 is swallowed by 1e16) but 2 exactly
// under the double-double algorithm.
func TestDoubleDoubleCompensation(t *testing.T) {
	vals := []float64{1, 1e16, 1, -1e16}
	var naive float64
	var d DoubleDoubleSum
	for _, v := range vals {
		naive += v
		d.AddDouble(v)
	}
	if naive != 0 {
		t.Fatalf("precondition: expected naive sum 0, got %v", naive)
	}
	if got := d.GetDouble(); got != 2.0 {
		t.Fatalf("compensated sum = %v, want 2", got)
	}
}

// TestDoubleDoubleSpecial: ±Inf survive (getDouble falls back to the simple sum when the compensated
// sum is NaN), and +Inf + -Inf is NaN.
func TestDoubleDoubleSpecial(t *testing.T) {
	mk := func(vs ...float64) float64 {
		var d DoubleDoubleSum
		for _, v := range vs {
			d.AddDouble(v)
		}
		return d.GetDouble()
	}
	if got := mk(math.Inf(1), 1, 2); !math.IsInf(got, 1) {
		t.Fatalf("+Inf+1+2 = %v, want +Inf", got)
	}
	if got := mk(1, math.Inf(-1), 5); !math.IsInf(got, -1) {
		t.Fatalf("1-Inf+5 = %v, want -Inf", got)
	}
	if got := mk(math.Inf(1), math.Inf(-1)); !math.IsNaN(got) {
		t.Fatalf("+Inf-Inf = %v, want NaN", got)
	}
}

// TestSumNonDecimalDDType pins the result-type widening: int total → NumberInt (createIntOrLong),
// long total → NumberLong, any double → NumberDouble, empty → NumberInt(0).
func TestSumNonDecimalDDType(t *testing.T) {
	cases := []struct {
		name string
		vals []Value
		want Value
	}{
		{"empty", nil, Int32(0)},
		{"ints", []Value{Int32(2), Int32(3)}, Int32(5)},
		{"long total", []Value{Int32(2), Int64(3)}, Int64(5)},
		{"double total", []Value{Int32(2), Double(0.5)}, Double(2.5)},
		{"int sum stays int32", []Value{Int32(40), Int32(2)}, Int32(42)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := SumNonDecimalDD(c.vals)
			if !SameStored(got, c.want) {
				t.Fatalf("SumNonDecimalDD = %#v, want %#v", got, c.want)
			}
		})
	}
}
