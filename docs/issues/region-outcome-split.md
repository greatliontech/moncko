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

## Build progress & decisions (in-flight — keep current)

The chunk is being built incrementally (foundation → families), NOT "all families at once" as the original
framing assumed — looking closely, each non-math family carries real structure. **Landed (committed):**

- **R1** (`feat(surface): split the math family ... (region-outcome R1)`): the **`exprEvalError` runner**
  foundation (`surface.Runners` + `nonPayloadRunners`; the error twin of `exprParity`) + the math family split
  into four honest regions — `int/long/double`={int,long,double} success, `decimal`, `null`={nullish}
  (byteExact null result), `non-numeric error`={other} (errorCode). Vocabulary: `bothFail`/`aggBothFailProbe`/
  `projectErrorTrial` (both-reject + code-parity), `nullResultRegion`/`exprEvalErrorRegion` catalogue helpers,
  the `TestDiffRegions` error-region branch, `TestRegionsCoverDeclaredParityRows`→`...RegionRows` generalized
  via `isRegionRunner`, and the `TestSeqBothFail` discriminating self-test. Math success generators narrowed
  to numeric-only (trig keeps its CURATED operands — arbitrary doubles diverge under argument reduction).
- **R1.5** (`refactor(surface): make the region characterization a sealed sum type ...`): `Region.{Kinds,
  Classifier}` → a sealed `Domain` sum (`KindSet | ClassifierToken | Wildcard`) — the "both forms at once"
  illegal state is now UNREPRESENTABLE (the runtime panic + two tests that policed it are deleted);
  `surface.AllOperandKinds` added; `mightOverlap`/`Kinds()`/coverage type-switch. Plus the `regionRuns()
  iter.Seq[regionRun]` run-view (collapses the repeated family→run loops; driver keeps its nested `t.Run`).
  Hardenings: `projectErrorTrial` has no `emptyOK` (an error trial needs ≥1 doc, by construction);
  `genNonNumeric` draws string/bool/array; `bothFailCtx` restores the diagnostic.
- **rename** (`refactor(catalogue): rename numericKinds -> lumpedKinds`): the lumped `{int,long,double,nullish,
  other}` set was misleadingly named; it is the §3.1-dishonest success+null+error claim the split removes.
- **R2a** (`feat(surface): build the expr structural-parse-error foundation ...`): the **`exprParseError`
  runner** + `EvidenceCaseExprArity` case — the expr twin of `EvidenceStageParseError`/`MetaParseError`
  (error/standaloneRejects/errorCode/**parseTime**), the STRUCTURAL-axis analog of `exprEvalError`. Code is
  single-source (case→code via `exprParseErrorExpectedCode`, the meta-runner discipline; the fixture carries
  no code). Mechanism: hermetic fixtures (`expr_parse_error_fixtures_test.go`) + `payloadChecker` +
  `payloadExecutor` + `runExprParseErrorPayload`, driven by the generic `TestDiffSurfaceGuarantees`. First
  concrete rows: `$round`/`$trunc` **arity** (a 3-arg form → 28667), declared ALONGSIDE — never inside — the
  roundTrunc operand-kind partition (so `Partition.Consistent/Kinds`/coverage are untouched). §3.2 amended to
  name the fourth parse-error runner. **Scope is the minimal non-vacuous proof**: arity rows on `$round`/
  `$trunc` only; the broader arity sweep across the other fixed-arity expr atoms rides the per-family R2b+
  passes (NOT a §3.2 totality gap — every such atom already carries its region row; the parse-error row is
  *additional* attribution).
- **R2b(bitwise)** (`refactor(catalogue): split the bitwise family into per-outcome regions ...`): the
  bitwise family ($bitAnd/$bitOr/$bitXor/$bitNot) split into three honest regions — `int/long` {int,long}
  byteExact, `null` {nullish}, `non-integer error` {double,other} (the double-in-error wrinkle). Generators
  rewritten to homogeneous-outcome doc+spec pairs (success multi-operand; null/error single-operand, like the
  math $n runs); the error run preserves the optimize-time constant-merge TypeMismatch path. Old mixed
  generators removed. **DISCOVERY (shapes the structural slice):** expr arity codes SPLIT by mongod's
  arity-shape — **ranged** arity is `CodeRangedArity` 28667 ($round/$trunc/$range, `rangedArityErr`); **fixed**
  arity is `CodeExprArity` 16020 ($bitNot/$pow/$log/$atan2 and the exactly-N ops, `arityErr`). So the R2a
  `EvidenceCaseExprArity→28667` mapping is RANGED-only; the structural slice needs a second case
  (`EvidenceCaseExprFixedArity→16020`) and should rename the R2a case to `EvidenceCaseExprRangedArity` for a
  1:1 case→code naming (clean break, pre-v1, one-commit-old symbol).

**Settled DECISIONS (do not re-litigate):**

1. **Two error axes, modeled separately.** Operand-**kind** (success / null / error-by-kind) → **regions**.
   Orthogonal **structural** errors (wrong arity, arg-shape) → **declared parse-error rows** on an expr
   structural-parse-error mechanism (to be built in R2a — does NOT exist yet; today's parse-error runners are
   stage/$meta/command-only), coexisting with the atom's region partition. This refines the original "Scope of
   the fix" step 2 below: a region characterizes the *operand*; arity is *expression-shape* validation — they
   are different guarantee axes and must not both be "regions". `Classifier` is NOT used for structural errors.
2. **RETIRED — superseded by the Domain predicate algebra** (`docs/design/domain-algebra.md`). The original
   open question ("refine `OperandKind` *vs* add a `Classifier`" for within-`other` value boundaries) is moot:
   a region's `Domain` is a **predicate over the argument tuple**, so value-level boundaries
   (`$range`/`$round`-precision integrality, `$toUUID` validity) and positional asymmetry are first-class, not
   escape hatches. **ENCODING (settled — see `domain-algebra.md` §0):** a first attempt encoded the predicate as
   a data-AST on the spine (`KindAt`/`ValueAt`/`And`/`Selector` + a `satisfies` evaluator + a static
   structural-overlap engine) — it was *more complex than the production eval and needed its own test*, and was
   **reverted** (`c2a8952`). The landed encoding is a **test-side closure**: the spine keeps the simple
   `KindSet | ClassifierToken | Wildcard` data; a region's predicate is `regionPred(r) func([]value.Value) bool`
   (a `KindSet`→kind check, a `ClassifierToken`→a value-level closure mirroring prod, `Wildcard`→true); and
   consistency/coverage are **dynamic property tests** over those closures (`CompareImplies` = the strength
   order; static `Partition.Consistent`/`mightOverlap` deleted). Landed: `refactor: consistency/coverage as
   dynamic property tests over per-region closures` (`22a85de`).

**Corrected remaining plan:**

- **R2a — expr structural-parse-error foundation. — LANDED** (see the R2a entry under "Landed" above): the
  `exprParseError` runner + `EvidenceCaseExprArity` case + the `$round`/`$trunc` arity rows. The mechanism R2b+
  extends; remaining structural malformations (range arity, etc.) land as more `exprParseError` rows/cases.
- **`$range` — NEXT (the Domain-algebra payoff; the closure encoding is landed and ready).** DERISKED against
  the live oracle (moncko agrees with mongod on every case): `$range` is **irreducibly value-level** — NO clean
  success kind (`step=0` errors even an all-int tuple; `long`/`double` are value-split). Behaviour (the
  catalogue comment is WRONG — it says nullish→null): nullish→**ERROR** (34443 start / 34445 end NonNumeric);
  non-numeric→34443; integral double `3.0`→**success**; non-integral `1.5` / huge `long`→**error** (34444
  NonInt); `step=0`→**error** (34449 StepZero); `2.5` step→34448. Codes are position-specific. **Model:** two
  complementary `ClassifierToken` regions — `valid` (`EvidenceExprParity`/byteExact, `ClassifierToken("rangeValid")`)
  and `invalid` (`EvidenceExprEvalError`/errorCode, `ClassifierToken("rangeInvalid") = ¬rangeValid`); bind both
  in `classifierPred` to closures mirroring `internal/expr/array.go` `rangeInt` (numeric ∧ `value.Integral32` ∧
  step≠0). Disjoint by construction → dynamic consistency trivially passes, yet the value-level guarantee is
  **declared**. Two runs (valid→byteExact, invalid→both-reject) + a **mixed agreement run** (the order-dependent
  multi-operand space, regions ⊥ agreement, like bitwise). Replaces the old single lumped "int/long" range
  region + its generators (`genRangeDoc`/`genRangeSpec`/`genRangeField`/`genRangeArg`).
- **`roundTrunc`, `$arrayElemAt`/`$slice`/`$indexOfArray`** (positional-kind + value-level), **`$convert`/`$toUUID`**
  (value-within-cell — likely regions ⊥ agreement, not a region). Each is a `ClassifierToken`→closure (value-level)
  and/or a `KindSet` (kind) region, with the closures mirroring prod. roundTrunc value-operand is a clean
  kind-split (numeric→success / nullish→null / other→51081); its precision is a `Pos`-1 value boundary
  (51082/51083/16004) — a `ClassifierToken` closure.
- **generator⊆Domain honesty check (the payoff the closures ENABLE).** A meta-test asserting each region-run's
  generator emits only inputs its `regionPred` accepts — moves §3.1 honesty from convention to enforced. Trivial
  now that `regionPred` exists; land it alongside `$range` or just after.
- **structural-arity slice — move the remaining arity errors onto `exprParseError` rows.** Generalize the R2a
  arity case per the R2b(bitwise) DISCOVERY: rename `EvidenceCaseExprArity`→`EvidenceCaseExprRangedArity` (28667),
  add `EvidenceCaseExprFixedArity` (16020); then declare arity rows for `$bitNot` (fixed, 16020), `$range`
  (ranged, 28667), the fixed-arity math binaries ($pow/$log/$atan2, 16020), etc. Each row + a fixture; the
  mechanism is R2a's.
- **`arith` — decision-slice.** Its partition is DELIBERATELY PARTIAL: only the byteExact `{decimal,int,long}`
  region is declared; the full double/null/error parity lives in a SEPARATE `TestDiffArithmeticRapid`, not
  regions (catalogue `arithKinds` comment). §3.1-totality needs a **double region**, but double⊕decimal
  byte-fidelity is non-contractual (Intel-BID NaN payload — `decimal-math-ops.md`) and double⊕double
  value-parity needs a compare mode. FORK: model the full domain (hard double region) vs. keep
  partial-region + separate-test as a documented §3.1-totality exception. Surface before coding.
- **`typeOp` — `$binarySize`/`$bsonSize` split.** They REJECT the kinds they cannot size but are lumped into
  the all-kinds byteExact `anyTypeKinds` region (errors ride free — the comment admits it). Split those two
  into their own partition with success/error regions; `$type`/`$isArray`/`$isNumber` are genuinely total
  (byteExact over any type) — leave them.
- **R3+ — string / array / date / object / ts families** (the within-`other` decision #2 applies).

**Systemic context:** every non-math family STILL claims `lumpedKinds`/`anyTypeKinds` under one success compare
with the null/error outcomes "riding free through the outcome-aware `compareResults`" (documented in each
catalogue partition comment). That is the §3.1 under-declaration this chunk removes family by family.

**Invariant + per-slice loop (carry forward):** the §3.1 honesty invariant — *a region's `Domain`/`Kinds` are
exactly the inputs on which its strength holds* — is enforced per-region by (a) the run's generator emitting
ONLY that region's kinds, (b) the compare asserting the matching outcome (`aggBothFailProbe`'s both-reject for
error regions; byteExact-null for null), and (c) `Partition.Consistent` rejecting a strength-distinct overlap
(a parity vs errorCode region must be kind-disjoint). Each slice runs the full loop: edits → gofmt/vet → stage
→ mutation-test any new relation (a non-erroring error operand must trip `aggBothFailProbe`; a kind-overlap
must trip `Consistent`) → fresh-eyes general-purpose review → `task conformance` (CHECKS=1000, ~200-230s, run
it yourself as the commit gate) → commit. Smoke each family with the
`MONCKO_ORACLE_GLIBC_TUNABLES='glibc.cpu.hwcaps=-AVX512F,-AVX512DQ,-AVX512VL,-AVX512BW'` prefix.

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
