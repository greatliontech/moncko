package accumulator

import (
	"math"
	"testing"

	"github.com/greatliontech/moncko/internal/value"
)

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

func TestStdDev(t *testing.T) {
	if got := feed(StdDevPop()); !isNull(got) {
		t.Fatalf("StdDevPop() empty = %#v, want null", got)
	}
	if got := feed(StdDevSamp(), i(7)); !isNull(got) {
		t.Fatalf("StdDevSamp() single = %#v, want null", got) // sample stddev needs >= 2
	}
	eq(t, feed(StdDevPop(), i(2), i(4)), d(1))             // population: sqrt(((1)+(1))/2) = 1
	eq(t, feed(StdDevSamp(), i(2), i(4)), d(math.Sqrt(2))) // sample:     sqrt(((1)+(1))/1) = sqrt(2)
}
