# $round/$trunc of a double can diverge from mongod in the last ULP (ericlagergren backend)

Lands: when the roundTrunc family is split per-outcome (region-outcome-split), OR when the
ericlagergren↔Intel-BID decimal backend gap is closed (rides docs/issues/decimal-math-ops.md)

## The divergence (demonstrated)

`TestDiffRegions/roundTrunc/numeric` rarely fails (seed-dependent, ~1 in 4 runs at CHECKS=1000):

    $round(2305843.0625, 12)
      oracle: 2305843.0625              (exact — the value has 4 decimal places; rounding to 12 is a no-op)
      moncko: 2305843.0624999995        (last bits perturbed)

(repro seed 7890972186144264559). The contractual answer is the exact value, so moncko is wrong here.

## Root cause

moncko's `value.RoundTrunc` (`internal/value/codec`/decimal path) routes a **double** operand through the
ericlagergren decimal backend: `SetFloat64(f)` → a 34-significant-digit decimal (mongod's
`Decimal128(d, kRoundTo34Digits)`), `Quantize(precision)`, then back to a double. mongod does the same
with Intel-BID Decimal128. The two decimal backends are a ULP apart for some values (the SAME root cause
as `decimal-math-ops.md`: ericlagergren is ~1 ULP off Intel-BID), so the double→decimal→quantize→double
round-trip can land on a different double than mongod's.

The roundTrunc "numeric" region uses the **strict `logicalOrdered`** compare, which treats a last-ULP
double difference as a failure (unlike the math transcendental/trig regions, which use
`boundedDoubleApprox` precisely because of libm/backend low-bit divergence).

## Why deferred (adjacent, pre-existing)

This is independent of the region-outcome honesty rollout: roundTrunc still carries the lumped single
"numeric" `anyTypeKinds` region (not yet split), and `value.RoundTrunc` predates the honesty work. The
flake is rare and surfaces only on a high-precision double operand.

## The fix when it lands (two coherent options)

When roundTrunc is split per-outcome (its planned slice), reconcile the double path:

1. **Split the double region's strength** — model the double success as `boundedDoubleApprox` (like the
   math transcendentals), honestly declaring that a double `$round`/`$trunc` is low-bit-approximate
   because it rides the decimal backend; OR
2. **Curate / cap the double generator** — avoid the high-precision-double combos where ericlagergren and
   Intel-BID disagree (the trig-curated-operand precedent), with this issue tracking the residual.

Either way the real cure is the ericlagergren↔Intel-BID gap (`decimal-math-ops.md`); until then the region
must declare a strength its backend can actually meet on doubles.
