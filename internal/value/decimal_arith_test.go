package value

import (
	"math"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// dec builds a Decimal value from a decimal128 literal string.
func decLit(s string) Value {
	d, err := bson.ParseDecimal128(s)
	if err != nil {
		panic("bad decimal literal " + s + ": " + err.Error())
	}
	h, l := d.GetBytes()
	return Decimal{H: h, L: l}
}

// eqDec reports whether got is a Decimal whose value equals the decimal literal want (via the canonical
// big.Rat comparison — the contract-relevant projection; the exact cohort/exponent is not compared).
func eqDec(got Value, want string) bool {
	if _, ok := got.(Decimal); !ok {
		return false
	}
	return Compare(got, decLit(want)) == 0
}

func TestDecimalArith(t *testing.T) {
	cases := []struct {
		name string
		got  Value
		want string
	}{
		{"1.5+1.5", AddNumeric([]Value{decLit("1.5"), decLit("1.5")}), "3"},
		{"0.1+0.2", AddNumeric([]Value{decLit("0.1"), decLit("0.2")}), "0.3"},
		{"0.1+0.1 (the hang repro: value < 1)", AddNumeric([]Value{decLit("0.1"), decLit("0.1")}), "0.2"},
		{"int+dec widens to decimal", AddNumeric([]Value{Int32(1), decLit("2.5")}), "3.5"},
		{"double 0.1 coerces at 15 digits", AddNumeric([]Value{Double(0.1), decLit("1")}), "1.1"},
		{"1-0.1", SubtractNumeric(decLit("1"), decLit("0.1")), "0.9"},
		{"1.5*2", MultiplyNumeric([]Value{decLit("1.5"), decLit("2")}), "3"},
		{"large product, exact within 34 digits", MultiplyNumeric([]Value{decLit("9007199254740992"), decLit("8")}), "72057594037927936"},
		{"tiny divide does not hang", func() Value { v, _ := DivideNumeric(decLit("1"), decLit("1000000000000")); return v }(), "0.000000000001"},
		{"1/4 exact", func() Value { v, _ := DivideNumeric(decLit("1"), decLit("4")); return v }(), "0.25"},
		{"1/3 rounds to 34 sig digits", func() Value { v, _ := DivideNumeric(decLit("1"), decLit("3")); return v }(), "0.3333333333333333333333333333333333"},
		{"10 mod 3", func() Value { v, _ := ModNumeric(decLit("10"), decLit("3")); return v }(), "1"},
		{"10.5 mod 3", func() Value { v, _ := ModNumeric(decLit("10.5"), decLit("3")); return v }(), "1.5"},
		{"-7 mod 3 keeps dividend sign", func() Value { v, _ := ModNumeric(decLit("-7"), decLit("3")); return v }(), "-1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if !eqDec(c.got, c.want) {
				t.Errorf("got %v, want decimal %s", c.got, c.want)
			}
		})
	}
}

func TestDecimalArithSpecials(t *testing.T) {
	isNaN := func(v Value) bool { d, ok := v.(Decimal); return ok && d.IsNaN() }
	isInf := func(v Value, sign int) bool { d, ok := v.(Decimal); return ok && d.infSign() == sign }

	if !isNaN(AddNumeric([]Value{decLit("NaN"), decLit("1")})) {
		t.Errorf("NaN + 1 should be NaN")
	}
	if !isNaN(SubtractNumeric(decLit("Infinity"), decLit("Infinity"))) {
		t.Errorf("Inf - Inf should be NaN")
	}
	if !isInf(AddNumeric([]Value{decLit("Infinity"), decLit("1")}), 1) {
		t.Errorf("Inf + 1 should be +Inf")
	}
	if !isInf(MultiplyNumeric([]Value{decLit("-Infinity"), decLit("2")}), -1) {
		t.Errorf("-Inf * 2 should be -Inf")
	}
	if !isNaN(MultiplyNumeric([]Value{decLit("Infinity"), decLit("0")})) {
		t.Errorf("Inf * 0 should be NaN")
	}
	if _, zero := DivideNumeric(decLit("1"), decLit("0")); !zero {
		t.Errorf("1 / 0.0dec should report divide-by-zero")
	}
	if _, zero := ModNumeric(decLit("5"), decLit("0")); !zero {
		t.Errorf("5 mod 0dec should report mod-by-zero")
	}
}

func TestDecimalModCohort(t *testing.T) {
	cases := []struct {
		name string
		a, b Value
		want string
	}{
		{"trailing zeros from dividend", decLit("1.50"), decLit("1"), "0.50"},
		{"trailing zeros from divisor", Int32(5), decLit("2.00"), "1.00"},
		{"large quotient remains exact", decLit("1E+34"), decLit("1"), "0"},
		{"negative remainder keeps scale", decLit("-7.50"), decLit("2"), "-1.50"},
		{"negative zero keeps dividend sign", decLit("-1.00"), decLit("1"), "-0.00"},
		{"infinite divisor returns coerced dividend", Int64(5), decLit("Infinity"), "5"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, zero := ModNumeric(c.a, c.b)
			d, ok := got.(Decimal)
			if zero || !ok || d.String() != c.want {
				t.Errorf("ModNumeric(%v,%v) = %#v zero=%v, want decimal %s", c.a, c.b, got, zero, c.want)
			}
		})
	}
}

func TestDecimalModNaNPayload(t *testing.T) {
	quietPayload := Decimal{H: 0x7c00000000000000, L: 0x1}
	signalingPayload := Decimal{H: 0x7e00000000000000, L: 0x2}
	cases := []struct {
		name string
		a, b Value
		want Decimal
	}{
		{"left quiet payload", quietPayload, decLit("1"), quietPayload},
		{"left signaling payload", signalingPayload, decLit("1"), quietDecimalNaN(signalingPayload)},
		{"right quiet payload", decLit("1"), quietPayload, quietPayload},
		{"right signaling payload", decLit("1"), signalingPayload, quietDecimalNaN(signalingPayload)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, zero := ModNumeric(c.a, c.b)
			d, ok := got.(Decimal)
			if zero || !ok || d != c.want {
				t.Errorf("ModNumeric(%v,%v) = %#v zero=%v, want %#v", c.a, c.b, got, zero, c.want)
			}
		})
	}
}

func TestIdenticalDecimal(t *testing.T) {
	if !Identical(decLit("1.0"), decLit("1")) {
		t.Errorf("decimal cohorts with the same numeric value should be identical")
	}
	if !Identical(decLit("-0"), decLit("0")) {
		t.Errorf("decimal -0 and +0 should be identical")
	}
	if Identical(decLit("NaN"), decLit("NaN")) {
		t.Errorf("decimal NaN should not be identical to itself")
	}
	if Identical(decLit("1"), Int32(1)) {
		t.Errorf("different numeric types should not be identical")
	}
}

func TestDecimalFromDoubleCohort(t *testing.T) {
	cases := []struct {
		name string
		in   float64
		want string
	}{
		{"preserves 15 digit cohort", 1.2, "1.20000000000000"},
		{"zero cohort", 0, "0"},
		{"negative zero cohort", math.Copysign(0, -1), "-0"},
		{"infinity", math.Inf(1), "Infinity"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := DecimalFromNumeric(Double(c.in))
			want := decLit(c.want).(Decimal)
			if got != want {
				t.Fatalf("DecimalFromNumeric(Double(%v)) = %s (%#v), want %s (%#v)", c.in, got.String(), got, c.want, want)
			}
		})
	}
}

func TestDecimalAccumulatorTotals(t *testing.T) {
	cases := []struct {
		name string
		got  Value
		want string
	}{
		{"sum two decimals", SumDecimalDD([]Value{decLit("-10.100"), decLit("20.200")}), "10.100"},
		{"sum long long decimal", SumDecimalDD([]Value{Int64(10), Int64(10), decLit("10.000")}), "30.000"},
		{"sum double decimal", SumDecimalDD([]Value{Double(2.5), decLit("2.5")}), "5.0"},
		{"sum double infinity decimal", SumDecimalDD([]Value{Double(math.Inf(1)), decLit("2.5")}), "Infinity"},
		{"sum double negative infinity decimal", SumDecimalDD([]Value{Double(math.Inf(-1)), decLit("2.5")}), "-Infinity"},
		{"avg two decimals", AvgDecimalDD([]Value{decLit("-1234567890.1234567889"), decLit("-1234567890.1234567891")}, 2), "-1234567890.1234567890"},
		{"avg long long decimal", AvgDecimalDD([]Value{Int64(1234567890123456788), Int64(1234567890123456789), decLit("1234567890123456790.037037036703702")}, 3), "1234567890123456789.012345678901234"},
		{"avg double decimal", AvgDecimalDD([]Value{Double(1.0e22), decLit("9999999999999999999999.9999999999")}, 2), "9999999999999999999999.99999999995"},
		{"avg double infinity decimal", AvgDecimalDD([]Value{Double(math.Inf(1)), decLit("2.5")}, 2), "Infinity"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d, ok := c.got.(Decimal)
			if !ok || d.String() != c.want {
				t.Errorf("got %#v (%v), want decimal %s", c.got, c.got, c.want)
			}
		})
	}
}

func TestNumberToMs(t *testing.T) {
	cases := []struct {
		name string
		in   Value
		want int64
		ok   bool
	}{
		{"int", Int32(5), 5, true},
		{"long", Int64(-9), -9, true},
		{"double 1.5 -> 2 (away from zero)", Double(1.5), 2, true},
		{"double 2.5 -> 3 (away from zero)", Double(2.5), 3, true},
		{"double -1.5 -> -2", Double(-1.5), -2, true},
		{"decimal 1.5 -> 2 (half-even)", decLit("1.5"), 2, true},
		{"decimal 2.5 -> 2 (half-even)", decLit("2.5"), 2, true},
		{"decimal 0.5 -> 0 (half-even)", decLit("0.5"), 0, true},
		{"decimal 3.5 -> 4 (half-even)", decLit("3.5"), 4, true},
		{"decimal NaN -> not ok", decLit("NaN"), 0, false},
		{"double Inf -> not ok", Double(math.Inf(1)), 0, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := NumberToMs(c.in)
			if ok != c.ok || (ok && got != c.want) {
				t.Errorf("NumberToMs(%v) = %d, %v; want %d, %v", c.in, got, ok, c.want, c.ok)
			}
		})
	}
}
