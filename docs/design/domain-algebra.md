# Domain as a Predicate — Region Input Characterization

> **Status: implemented design.** A region's `Domain` identifies the inputs on which that region's
> guarantee holds. The spine stores domain tokens as data; `internal/conformance` binds those tokens to
> test-side predicates and proves coverage/consistency dynamically.

## 0. Encoding

`Region.Domain` is a data token with these forms:

| Form | Meaning | Test binding |
|---|---|---|
| `KindSet` | BSON kind membership | generated from the declared kind set |
| `ClassifierToken` | named value-level or tuple predicate | `classifierPred(token) -> func([]value.Value) bool` |
| `Wildcard` | all generated inputs | `true` |

The predicate is a test-side closure:

```go
regionPred(r surface.Region) func([]value.Value) bool
```

The closure receives the argument tuple for the atom under test. For a `KindSet`, it checks the relevant
operand kind according to the family/run. For a `ClassifierToken`, it delegates to the token's predicate
binding. For `Wildcard`, it accepts every sampled tuple.

This keeps the spine hostable in `internal/catalogue` while allowing value-level predicates to mirror the
production evaluator exactly where MongoDB's boundary is value-dependent.

## 1. Contract

`surface.md` §3.1 defines a region as a guarantee of a definite strength together with the inputs on
which that strength holds. The `Domain` model supplies the input side of that contract.

A correct `Domain` model must express three shapes:

- **Kind boundaries** — a region applies to one or more BSON type classes.
- **Value-level boundaries** — a region applies only when a value satisfies a predicate inside a kind,
  such as integral-int32 validity, a non-zero `$range` step, or a valid UUID string.
- **Tuple boundaries** — a region applies to a relationship across arguments, such as `$convert`'s
  `(input, target, onError/onNull)` cell.

The spine remains data-only. It names a domain, but it does not evaluate arbitrary Go functions.

## 2. Examples

| Atom / region | Domain predicate |
|---|---|
| math `$abs` success | operand kind is int, long, double, or decimal |
| bitwise success | every operand is int or long |
| bitwise null | at least one operand is nullish in the clean null region |
| `$range` success | all operands are numeric, integral-int32, step is non-zero, and the result clears MongoDB's 100 MiB range memory guard |
| `$range` error | an operand is nullish/unsupported, non-integral/out-of-range, step is zero, or the range would exceed the memory guard |
| `$round` precision | precision operand is an integer in `[-20, 100]` |
| `$arrayElemAt` success | first operand is array and index is integral-int32 |
| `$convert` agreement | the `(input, target, onError/onNull)` cell determines success/null/error |
| `$toUUID` success | input is a valid UUID string |

The common case stays terse (`KindSet`). `ClassifierToken` is reserved for predicates that cannot be
represented honestly by kind alone.

## 5. Meta-Tests

The test layer enforces the domain contract dynamically:

- **Coverage** — every sampled input tuple satisfies at least one declared region for the atom.
- **Consistency** — if two regions claim the same sampled input, their guarantee strengths are comparable
  by `surface.CompareImplies`; overlapping claims cannot contradict each other.
- **Generator honesty** — every input a region run generates satisfies that region's declared `Domain`.
- **Region coverage** — every declared region's generator fires, so a region cannot exist only on paper.

These tests are property checks over the closures, so value-dependent predicates are tested by executing
the same predicate shape that defines the region.

## 6. Regions And Agreement Differentials

Some mixed multi-argument spaces are order-dependent. For example, bitwise expressions can return null or
error depending on which operand determines the outcome first. A region should characterize where a
specific guarantee holds; it should not encode evaluation order as a region predicate.

Those spaces are covered by a separate **regions-⊥-agreement** run: it asserts that both backends agree on
the outcome for the mixed/order-dependent space without declaring which outcome the region should produce.
Clean regions still carry precise domains; agreement runs cover the messy cross-product.

## 7. Spec-First Collapse-Check

`Spec-first: canonical=surface.md §3.1 (a region = strength + the inputs it holds on) + §8/§8.1
(consistency/coverage/region-coverage meta-tests; data-only spine with test-side execution bindings).
contract=Domain identifies exactly the inputs on which a region's strength holds, while the spine remains
data-only. mechanism=KindSet|ClassifierToken|Wildcard tokens bound to test-side closures over the argument
tuple. collapse-check=faithful: not finer (no function moves onto the spine), not coarser (value-level and
tuple boundaries are expressible by classifier predicates), not foreclosing (new value-dependent atoms add
classifier bindings without changing the spine shape).`

## 8. Decisions

1. **Domain predicates live test-side.** The spine stores tokens; conformance binds tokens to closures.
2. **Use `KindSet` for kind-only regions.** It remains the default, concise representation.
3. **Use `ClassifierToken` for value-level or tuple boundaries.** Tokens are named, auditable, and bound to
   predicates that mirror production behavior.
4. **Use agreement runs for order-dependent mixed spaces.** Regions stay clean; agreement differentials cover
   mixed spaces whose result is not a single region guarantee.
