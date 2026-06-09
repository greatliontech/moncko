package pipeline

import (
	"math"
	"testing"

	"github.com/greatliontech/moncko/internal/value"
)

// TestNewAccumulatorKernelBridge pins that newAccumulator wires the six shared internal/accumulator
// kernels ($sum/$avg/$min/$max/$stdDevPop/$stdDevSamp) through the kernelAcc adapter: a value fed via the
// pipeline-local add must reach the kernel's Add, and result must return the kernel's Result. A broken
// bridge (add/result not delegating) or a swapped kernel changes the value — the $group/$setWindowFields
// paths that consume these are otherwise only exercised by the conformance suite.
func TestNewAccumulatorKernelBridge(t *testing.T) {
	feed := func(k accumKind, vs ...value.Value) value.Value {
		acc := newAccumulator(k)
		for _, v := range vs {
			if err := acc.add(v); err != nil {
				t.Fatalf("add: %v", err)
			}
		}
		return acc.result()
	}
	i := func(n int32) value.Value { return value.Int32(n) }
	eq := func(got, want value.Value) {
		t.Helper()
		if value.Compare(got, want) != 0 {
			t.Fatalf("got %#v, want %#v", got, want)
		}
	}
	eq(feed(accSum, i(2), i(3)), i(5))
	eq(feed(accAvg, i(2), i(4)), value.Double(3))
	eq(feed(accMin, i(9), i(4)), i(4))
	eq(feed(accMax, i(9), i(4)), i(9))
	eq(feed(accStdDevPop, i(2), i(4)), value.Double(1))
	eq(feed(accStdDevSamp, i(2), i(4)), value.Double(math.Sqrt(2)))
}
