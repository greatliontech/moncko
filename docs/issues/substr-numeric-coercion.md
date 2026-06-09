# $substr* — double / decimal input coercion not differentially proven (coverage gap)

Lands: when `$substrBytes`/`$substr`/`$substrCP` coercion of a double (%g) and a decimal
(canonical Decimal128 string) input is proven byte-exact against the oracle and added to
the success generator

## The gap

The coercing substring operators coerce their input to a string via `coerceToString`
(`internal/expr/string.go`), which accepts a number of any numeric kind — int/long
(base-10), **double (C `%g`, default precision 6 — `formatDoubleG`)**, and **decimal
(canonical Decimal128 string)** — plus strings and nullish (`→ ""`).

The honest per-outcome split (region-outcome-split) gives `$substr*` a value-level
success region whose Domain (`ClassifierToken "stringCoercible"`, a faithful mirror of
`coerceToString`'s nil-error set) **includes double and decimal**. But the success
*generator* `genStringCoercibleV` draws only string / int32 / int64 / nullish — the
proven-byteExact subset. So the region **claims** byteExact on a double/decimal input
yet does not **exercise** one. The closure must stay faithful (narrowing it to exclude
double/decimal would mis-classify them as `16007` errors in the `nonStringCoercible`
arm — they coerce *successfully*), so the honest fix is to prove the coercion and widen
the generator, not to shrink the Domain.

This is a **pre-existing** gap: the prior lumped corpus (`stringConcatKinds`, and the
agreement gen `genSubstrStr`) was already int-only among the numerics ("claim what is
proven"). The split made the Domain claim explicit, which is what surfaces it.

## Why not proven yet

- **Double `%g`**: `formatDoubleG` mirrors mongod's `str::stream << double` (`%g`), but it
  has not been differentially exercised for `$substr*`. The **non-finite** cases
  (`NaN → "nan"`, `±Inf → "inf"/"-inf"`) and the `-0.0` / scientific-notation boundaries
  are the risk — the same class as the non-finite-double divergences elsewhere.
- **Decimal canonical**: `value.Decimal.String()` vs mongod's canonical Decimal128
  rendering rides the open decimal byte-gap issues (`decimal-update-bytes.md`,
  `decimal-math-ops.md`) — not yet byte-exact across the board.

## On resolution

Add a double (and, once the decimal rendering gap closes, a decimal) arm to
`genStringCoercibleV` and to the `genSubstrSpec` agreement corpus; if finite double `%g`
proves byteExact, land that arm and narrow this gap to non-finite-double + decimal. When
the whole `stringCoercible` Domain is exercised, promote the rationale into the
`genStringCoercibleV` / `coerceStringPartition` comments and delete this issue doc.

NOTE (stringCase landing): the string-case ops ($toLower/$toUpper/$strcasecmp) share
`coerceStringPartition` and their success source `genStringCaseCoercibleV` DOES exercise the
full coercible set (string/int/long/double incl. NaN/Inf, decimal incl. NaN/Inf/-0/high-
precision) byteExact at conformance @1000 — so `coerceToString`'s double/decimal rendering is
now PROVEN byteExact. Closing this gap requires only widening `$substr*`'s `genStringCoercibleV`
to draw double/decimal (its held index 0 / length 1000 capture the whole coerced string, so the
substring equals the coerced string the string-case ops already prove) + the `genSubstrSpec`
agreement corpus, then promote-and-delete.
