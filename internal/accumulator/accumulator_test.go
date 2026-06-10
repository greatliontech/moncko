package accumulator

import (
	"math"
	"testing"

	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// dec builds a Decimal128 value from its canonical string.
func dec(s string) value.Value {
	d, err := bson.ParseDecimal128(s)
	if err != nil {
		panic(err)
	}
	h, l := d.GetBytes()
	return value.Decimal{H: h, L: l}
}

// feed drives an accumulator over vs and returns its finalized result.
func feed(acc Accumulator, vs ...value.Value) value.Value {
	for _, v := range vs {
		if err := acc.Add(v); err != nil {
			panic(err)
		}
	}
	return acc.Result()
}

func i(n int32) value.Value   { return value.Int32(n) }
func d(f float64) value.Value { return value.Double(f) }

func isNull(v value.Value) bool { _, ok := v.(value.Null); return ok }

// eq asserts value-equality (type-agnostic across numerics, like the differential's compare).
func eq(t *testing.T, got, want value.Value) {
	t.Helper()
	if value.Compare(got, want) != 0 {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func TestSum(t *testing.T) {
	if got := feed(Sum()); value.Compare(got, value.Int32(0)) != 0 {
		t.Fatalf("Sum() empty = %#v, want 0", got) // identity is 0, not null
	}
	eq(t, feed(Sum(), i(1), i(2), i(3)), i(6))
	eq(t, feed(Sum(), i(1), value.Str("x"), i(2)), i(3)) // non-numeric skipped
}

func TestAvg(t *testing.T) {
	if got := feed(Avg()); !isNull(got) {
		t.Fatalf("Avg() empty = %#v, want null", got)
	}
	if got := feed(Avg(), value.Str("x"), value.Bool(true)); !isNull(got) {
		t.Fatalf("Avg() no-numeric = %#v, want null", got)
	}
	eq(t, feed(Avg(), i(2), i(4)), d(3)) // mean
}

func TestMinMax(t *testing.T) {
	if got := feed(Min()); !isNull(got) {
		t.Fatalf("Min() empty = %#v, want null", got)
	}
	if got := feed(Max()); !isNull(got) {
		t.Fatalf("Max() empty = %#v, want null", got)
	}
	eq(t, feed(Min(), i(3), i(1), i(2)), i(1))
	eq(t, feed(Max(), i(3), i(1), i(2)), i(3))
	// min/max skip nullish, so a group of only nullish is null, and nullish never wins.
	if got := feed(Min(), value.Null{}, value.Missing{}); !isNull(got) {
		t.Fatalf("Min() all-nullish = %#v, want null", got)
	}
	eq(t, feed(Min(), value.Null{}, i(5), value.Missing{}), i(5))
}

// TestMinMaxTieKeep pins the engine-specific tie rule: 0.0 and -0.0 are value-equal but byte-distinct, so the
// keep-last $group form (Min) returns the LAST and the keep-first expression form (MinExpr) returns the FIRST.
func TestMinMaxTieKeep(t *testing.T) {
	negZero := value.Double(math.Copysign(0, -1))
	last := feed(Min(), d(0), negZero) // keep-last → -0.0
	if !math.Signbit(float64(last.(value.Double))) {
		t.Fatalf("Min() keep-last of [0.0,-0.0] = %v, want -0.0", last)
	}
	first := feed(MinExpr(), d(0), negZero) // keep-first → 0.0
	if math.Signbit(float64(first.(value.Double))) {
		t.Fatalf("MinExpr() keep-first of [0.0,-0.0] = %v, want 0.0", first)
	}
	// keep-first preserves the FIRST byte-representation regardless of order.
	rev := feed(MinExpr(), negZero, d(0))
	if !math.Signbit(float64(rev.(value.Double))) {
		t.Fatalf("MinExpr() keep-first of [-0.0,0.0] = %v, want -0.0", rev)
	}
	// A Decimal128 cohort: "1.5" and "1.50" are value-equal but byte-distinct; keep-first returns the first.
	if coh := feed(MinExpr(), dec("1.5"), dec("1.50")); coh != dec("1.5") {
		t.Fatalf("MinExpr() cohort tie = %#v, want 1.5 (first)", coh)
	}
	// A cross-type tie: Int32(5) and Double(5.0) are value-equal; keep-first returns the first (the Int32).
	if ct := feed(MaxExpr(), i(5), d(5)); ct != value.Int32(5) {
		t.Fatalf("MaxExpr() cross-type tie = %#v (%T), want Int32(5) (first)", ct, ct)
	}
}

// TestNAccumulators pins the {n, input} accumulators: $minN/$maxN select the n smallest/largest (ascending/
// descending, skipping nullish), $firstN/$lastN keep the first/last n in feed order (missing → null).
func TestNAccumulators(t *testing.T) {
	arr := func(vs ...value.Value) value.Value { return value.Array(vs) }
	eqA := func(got, want value.Value) {
		t.Helper()
		if value.Compare(got, want) != 0 {
			t.Fatalf("got %#v, want %#v", got, want)
		}
	}
	in := []value.Value{i(3), i(1), i(2), i(5)}
	eqA(feed(MinN(2), in...), arr(i(1), i(2)))                                     // n smallest, ascending
	eqA(feed(MaxN(2), in...), arr(i(5), i(3)))                                     // n largest, descending
	eqA(feed(FirstN(2), in...), arr(i(3), i(1)))                                   // first n, feed order
	eqA(feed(LastN(2), in...), arr(i(2), i(5)))                                    // last n, feed order
	eqA(feed(MinN(10), i(2), i(1)), arr(i(1), i(2)))                               // n exceeds input → all
	eqA(feed(MinN(2), value.Null{}, i(4), value.Missing{}, i(1)), arr(i(1), i(4))) // nullish skipped
	eqA(feed(FirstN(2), value.Missing{}, i(7)), arr(value.Null{}, i(7)))           // missing → null
}

func TestStdDev(t *testing.T) {
	if got := feed(StdDevPop()); !isNull(got) {
		t.Fatalf("StdDevPop() empty = %#v, want null", got)
	}
	if got := feed(StdDevSamp(), i(7)); !isNull(got) {
		t.Fatalf("StdDevSamp() single = %#v, want null", got) // sample stddev needs >= 2
	}
	eq(t, feed(StdDevPop(), i(2), i(4)), d(1))             // population: sqrt(((1)+(1))/2) = 1
	eq(t, feed(StdDevSamp(), i(2), i(4)), d(math.Sqrt(2))) // sample:     sqrt(((1)+(1))/1) = sqrt(2)
	// A Decimal128 input contributes its coerced double value (mongod's input.coerceToDouble), not 0 — the
	// stddev of two distinct decimals is non-zero, and mixed decimal+double folds together.
	eq(t, feed(StdDevPop(), dec("2"), dec("4")), d(1))
	eq(t, feed(StdDevSamp(), dec("2"), dec("4")), d(math.Sqrt(2)))
	eq(t, feed(StdDevPop(), dec("2"), d(4)), d(1))
}
