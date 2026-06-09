package pipeline

import (
	"math"
	"testing"

	"github.com/greatliontech/moncko/internal/value"
)

// TestWindowAvgNonRemovableGetDouble pins the window $avg's two mongod-faithful extraction paths over a sum
// whose DoubleDoubleSummation compensation addend rounds the integer across a boundary: {int64Max, int64Min}
// gives _sum=0 / _addend=-1, so getLong rounds 0+(-1) → -1 but getDouble → 0.
//
//   - A left-unbounded (NON-removable) window uses mongod's AccumulatorAvg, which divides getDouble (= _sum,
//     dropping the addend) by the count → 0/2 = 0.0.
//   - A bounded (removable) window uses mongod's WindowFunctionAvg, which coerces RemovableSum::getValue (the
//     getLong-narrowed integer) to double → -1, then / count → -0.5.
//
// Regression for the window-range flake (moncko previously routed both through getLong, returning -0.5 for the
// non-removable case where mongod returns 0.0).
func TestWindowAvgNonRemovableGetDouble(t *testing.T) {
	in := []value.Value{value.Int64(math.MaxInt64), value.Int64(math.MinInt64)}
	spans := [][2]int{{0, 1}, {0, 1}} // both documents see the whole [0,1] window

	nonRemovable := slideRemovableSum(in, spans, false, true)
	for j, v := range nonRemovable {
		if d, ok := v.(value.Double); !ok || float64(d) != 0.0 {
			t.Fatalf("non-removable $avg{int64Max,int64Min} doc %d = %v, want Double(0) (mongod AccumulatorAvg getDouble)", j, v)
		}
	}

	removable := slideRemovableSum(in, spans, true, true)
	for j, v := range removable {
		if d, ok := v.(value.Double); !ok || float64(d) != -0.5 {
			t.Fatalf("removable $avg{int64Max,int64Min} doc %d = %v, want Double(-0.5) (mongod WindowFunctionAvg getLong)", j, v)
		}
	}
}

func TestWindowOutputValidatePayload(t *testing.T) {
	if err := (windowOutput{op: wopCount}).validatePayload(); err != nil {
		t.Fatalf("wopCount without input should be valid: %v", err)
	}
	if err := (windowOutput{op: wopRank}).validatePayload(); err != nil {
		t.Fatalf("rank without input should be valid: %v", err)
	}
	if err := (windowOutput{op: wopSum}).validatePayload(); err == nil {
		t.Fatal("wopSum without input should be rejected")
	}
	if err := (windowOutput{op: wopNAcc}).validatePayload(); err == nil {
		t.Fatal("wopNAcc without accumulator payload should be rejected")
	}
}
