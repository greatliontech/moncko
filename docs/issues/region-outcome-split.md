# Per-outcome region tightening — success/error/null as distinct regions

Lands: now unblocked — the generic spine-driven region driver has landed (`surface.md` §11 step 5: the single
`TestDiffRegions` over the `regionFamilies`/`regionRunGens` registries) and the §11.5 thin per-family migration
is complete. This is its own dedicated chunk that builds the `exprEvalError` runner and retrofits all families
at once. Sequenced after the generic driver so the tight regions compose with it: the generic driver "runs them
all" over whatever regions a partition declares, so the tightening is purely additive (declare the extra
regions + register their generators), not a second rewrite. (The three formerly-bespoke atoms —
`$toHashedIndexKey`, `$convert`, `$toUUID` — are now folded onto the generic driver as the `regionFamilies`
families `hashed`/`convert`/`convertUUID` (coupled/multi-arm Trials over the typed differential core,
`differential-core.md`), so their per-outcome tightening is additive through the same driver, not a special
case.)

## The divergence

`docs/design/surface.md` §3.1 defines a region as *"a guarantee of a definite strength together with
**the inputs on which that strength holds**"*, and enumerates *"a domain/type error on a non-numeric
operand, null on null/missing"* as **distinct regions** of their own strength; §12.2: *"'unsupported' is
a region whose guarantee is loud."* So the spec-faithful encoding of, e.g., `$concat` is **three**
regions — `string → byteExact`, `non-string → error`, `nullish → null` — a layered cover where every
input's strength is the one that actually holds on it.

The §11.5 migration (math pilot + every expr family migrated through it) instead uses a **single
success-region** that claims *all* the operand kinds it governs under one `Compare`, leaning on
`compareResults`' universal outcome-awareness (same outcome required; success → the region's compare;
failure → matching error code) to realize the error/null behaviour. So the math `int/long/double` region
claims `{int,long,double,nullish,other}`, and each migrated single-region family (`regex`, field-access,
array-input-logical, object, dates, ts, hashed, `$convert`, …) claims its full governed kind set under
one success compare.

This was a **deliberate, documented** choice, not drift: the §11.5 transition notes record it
(`compareResults` is universally outcome-aware → *"a region's compare is its success strength; the
null/error outcomes ride free"*) and flag the tight split as the deferred refinement:

> **`exprEvalError` runner (deferred)** — to declare *tight* error regions (non-numeric → a distinct
> declared error region rather than absorbed into the success region)… The math pilot **absorbs** the
> error/null outcomes into the numeric region via `compareResults`… the tight per-outcome split is the
> refinement. **Decide per family whether finer regions earn their keep.**

## Why it matters (the gap, precisely)

The single-region model **tests** the full behaviour (the differential checks outcome-parity universally
and the success compare per region), but it **under-declares** the spine: a `byteExact` region whose
`Kinds` include `{int}` for `$concat` asserts byteExact strength on an input where byteExact does *not*
hold (an int operand errors). That is the exact wording §3.1 forbids — `Kinds` is meant to be *"the
inputs on which that strength holds."* The multi-region feature is therefore only **half-used**: the
**strength-layering axis** is exercised (math `decimal` byteExact vs `int/long/double` approx; `$convert`
has a genuine decimal/deferred excluded layer), but the **outcome axis** (success vs error vs null as
declared regions) is collapsed everywhere.

## Scope of the fix

A coherent fix is cross-cutting, which is why it is one dedicated chunk rather than piecemeal per family:

1. **Build the `exprEvalError` runner** — add `EvidenceExprEvalError` to `surface.Runners`
   (`expectation=error`, `oracle=standaloneRejects`, `compare=[errorCode]`, `placement=[evalTime]`) +
   its `RunnerDef` row-shape, so an error sub-space is a *declared* region with its own evidence, not an
   absorbed kind. A null-result region likewise needs a value-parity-on-null guarantee.
2. **Classifiers for within-`OperandOther` splits** — many success/error boundaries are *inside*
   `OperandOther` (string succeeds, but bool/array/date error for a string op). `operandKind` cannot
   resolve these; a region `Classifier` token (bound to a mongotest predicate, e.g. `isString`) is
   required, and coverage stays static only where the classifier is type-decidable (§3.1 / §11.5 gotcha).
3. **Retrofit every migrated family** so the model is uniform — math and all the single-region expr
   families re-expressed as success/error/null layered covers. The differential still "runs them all";
   the per-region generators narrow to their outcome sub-space.

## Out of scope — value-level boundaries stay widening, not regions

Where the success/error boundary is **value-level within a single kind** (e.g. `$toUUID` always takes a
string; the boundary is *which* string is a valid UUID; `$convert` string→number validity), §3.1 is
explicit that this is **not** a static region split — it is the **widening discipline** (push the
generator across valid+invalid values; `compareResults` checks the outcome). Tightening adds regions only
where **distinct kinds carry distinct strengths**; single-kind operands keep one region.

## Resolution

Implement the chunk above once the thin §11.5 migration has landed; promote the lasting model statement
into `docs/design/surface.md` §3.1/§12 (reconciling the `Kinds = inputs on which the strength holds`
wording with the runner set), and delete this issue. If instead the project decides the thin model is the
intended faithful collapse, the resolution is to **amend §3.1** to bless `Kinds = the kinds a region
governs` + `Compare = success strength` + universal outcome-parity, and delete this issue — spec and code
then agree without the retrofit.
