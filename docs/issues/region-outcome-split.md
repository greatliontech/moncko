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
- **`$range`** (`refactor(catalogue): split $range into value-level valid/invalid regions`): the FIRST
  value-level `ClassifierToken` regions on the landed Domain-closure encoding. `$range` is irreducibly
  value-level (no clean success kind), so the old dishonest lumped "int/long" `lumpedKinds` byteExact region is
  replaced by two complementary regions — `valid` (`ClassifierToken("rangeValid")`, exprParity/byteExact) and
  `invalid` (`ClassifierToken("rangeInvalid")`, exprEvalError/errorCode). `rangeValid` (mongotest) is a faithful
  boolean mirror of `rangeExpr.Eval`'s success path — arity 2|3 ∧ every arg `IsNumeric`+`Integral32` ∧ step≠0 ∧
  the `memNeeded` over-large guard; `rangeInvalid` is exactly its negation (disjoint+total → the dynamic
  consistency/coverage proofs hold trivially while each region's §3.1 guarantee is honest). Two runs (valid →
  byteExact success; invalid → both-reject by a data/position-dependent 34443-34449 code) + a new **regions ⊥
  agreement** run (`TestDiffRangeMixedAgreement`, domain-algebra.md §6) over mixed field-path/constant args incl.
  ±2e9 over-large (ExceededMemoryLimit) — restoring the runtime-determined/over-large coverage the split narrows
  away. The old `genRangeDoc`/`genRangeSpec`/`genRangeField`/`genRangeArg` are removed. The over-large case is
  honestly ∈ `rangeInvalid`'s domain (the memNeeded guard) even though only the agreement run drives it.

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
- **`$range` — LANDED** (see the `$range` entry under "Landed" above): the first value-level `ClassifierToken`
  regions on the Domain-closure encoding — `valid`/`invalid` complementary closures mirroring `rangeExpr.Eval`,
  two runs + the `TestDiffRangeMixedAgreement` regions-⊥-agreement run. The DERISK findings it proved out
  (moncko agrees with mongod on every case): nullish→**ERROR** (34443/34445, NOT null — the old comment was
  wrong); non-numeric→34443; integral double `3.0`→success; non-integral `1.5` / huge `long`→34444; `step=0`→
  34449; `2.5` step→34448; codes position-specific; over-large→ExceededMemoryLimit.
- **generator⊆Domain honesty check — LANDED** (`test(mongotest): enforce generator⊆Domain honesty for $range's
  value-level regions`): the §5 meta-test (`TestRegionRunGeneratorsHonest`) asserting each value-level region
  run's generator emits only `regionPred`-accepted tuples — §3.1 honesty now ENFORCED (not convention) for
  `$range`. **Mechanism (the Structural-enforcement collapse — the pattern for every value-level run):** rather
  than parse the `$project` spec to recover the argument tuple (test machinery more complex than prod), the run
  generator's single SOURCE is a `[]value.Value` tuple (`genRangeValidTuple`/`genRangeInvalidTuple`); the
  conformance differential LOWERS it to a constant `$project` (`rangeArgsSpec`/`rangeArgConst`), the hermetic
  honesty test reads the SAME tuple and asserts `regionPred`. The differential's input and the region's Domain
  claim cannot drift. Consequence: the valid/invalid runs are now CONSTANT-only; field-path / runtime /
  over-large coverage stays in the agreement run (no §3.1 loss — `$range`'s eval and fold paths share `rangeInt`).
- **generator⊆Domain — extended to KIND families (spine + math pilot) — LANDED** (`test(mongotest): enforce
  generator⊆Domain for kind regions — spine + math pilot`): the §5 enforcement now spans the symmetric KIND
  (KindSet) region runs, not just value-level. **Same single-source restructure:** each kind run declares a
  hermetic operand SOURCE (`genMathNum`/`genTrigNum`/`genMathNullishV`/`genNonNumeric`/`genDecMathNum`, lifted out
  of the conformance files); the conformance genDoc is DERIVED from it via `regionFieldDoc({_id, field:source(t),
  …})` (so the corpus cannot emit an operand the source does not); the hermetic honesty test asserts
  `regionPred(region)([source(t)])` — a symmetric region confirmed by one representative operand. **Generic
  spine:** `expr_regions_honesty_test.go` unifies the value-level (`valueLevelRuns`, tuple/ClassifierToken) and
  kind (`kindRegionRuns`, operand/KindSet) registries under `honestyCases()`; `TestRegionRunSourcesTiedToSpine`
  pins each entry to a real region run of the matching Domain form. A new family adds an always-on sources file +
  `regionFieldDoc`-derived genDocs + `kindRegionRuns` entries — NO spine change. Also fixed
  `operandKind(value.Missing)→OperandNullish` (was `OperandOther`; honours the "null or a missing field"
  definition) so the null region's source can emit a dropped (missing) field. **Remaining:** roll the spine
  family-by-family across the other kind families.
- **generator⊆Domain — extended to VALUE-LEVEL splits (ts pilot) — LANDED** (`test(mongotest): split the ts
  family into honest value-level regions`): the FIRST per-outcome split of a *lumped* family using a value-level
  `ClassifierToken`. `ts` ($tsSecond/$tsIncrement) splits its dishonest single "timestamp" region into three —
  `timestamp` (ClassifierToken `isTimestamp`, byteExact) / `null` ({nullish}) / `non-timestamp error`
  (ClassifierToken `tsError` = ¬isTimestamp ∧ ¬nullish, errorCode) — disjoint by construction, each
  generator⊆Domain enforced. **Reusable value-level mechanism (the pattern for string/date/object):** catalogue
  `exprClassifierParityRegion`/`exprClassifierErrorRegion` helpers; `classifierPred` closures mirroring prod;
  the honesty registry generalized `kindRegionRun → singleOperandRun` (now admits a ClassifierToken Domain —
  `regionFieldDoc`+`regionPred` already handle it; the real fork is single-operand (doc field) vs tuple (spec
  constants), not kind vs value-level). **Insight (derisked from the prod impl):** atoms within a "family" can
  disagree on null handling — `$concat` returns null on nullish but `$strLen` ERRORS on it; so the lumped string
  partition (shared by `$concat`/`$strLen`/`$substr*`) must be split into per-atom partitions, not one. Most
  remaining lumped families (string/array/object/date) need this value-level closure split (success is a type
  *within* OperandOther), so they are substantive slices, not thin kind adds. The cheap symmetric kind families
  (math, bitwise) are done.
- **`roundTrunc` — LANDED** (`test(mongotest): split the roundTrunc family into honest per-outcome regions`):
  the value operand splits by result fidelity — `int/long/decimal` exact (logicalOrdered) / `double`
  **boundedDoubleApprox** (it rides the ericlagergren backend, ~1 ULP off Intel-BID at non-trivial precision;
  `docs/issues/decimal-math-ops.md`) / `null` / `non-numeric error` (51081); the Pos-1 precision-invalid space is
  a regions-⊥-agreement run (`TestDiffRoundTruncPrecisionError`, 51082/51083/16004), NOT a region (positional —
  the precision is value-level but the run holds a valid value, so a region would need the tuple path). The
  double bounded-approx declaration **un-flaked the gate** (the pre-existing rare `roundTrunc/numeric` flake; the
  `roundtrunc-double-precision` issue is closed-out — the rationale promoted inline + retargeted to the shared
  `decimal-math-ops.md` root). The arity row (28667) stays.
- **`stringConcat` ($concat/$strLenBytes/$strLenCP) — LANDED** (`test(mongotest): split the stringConcat family
  into honest per-outcome regions`): the first VALUE-LEVEL split with a per-atom-DIFFERING partition. The success
  is `ClassifierToken("isString")` (a string vs a bool/array is within OperandOther). The atoms DISAGREE on
  nullish — `$concat` null-propagates (string / null / non-string-error `concatNonString`=¬str∧¬nullish, 16702;
  variadic + order-dependent → a `TestDiffConcatMixedAgreement` agreement run), `$strLen*` ERROR on nullish
  (string / non-string-error `strLenNonString`=¬str incl. nullish, 34473/34471; unary, no null region) — so they
  carry separate partitions (`stringNullPropPartition` vs `strLenPartition`). The lumped `stringConcatPartition`
  is RETAINED for the still-unsplit coercing $substr* cluster + regex.
  **Pattern for the remaining string families:** derisk each atom's null handling from the prod impl (comments
  lie) — atoms that look alike can split differently.
- **`stringStrict` ($split/$trim/$ltrim/$rtrim/$replaceOne/$replaceAll/$indexOfBytes/$indexOfCP) — LANDED**
  (`test(mongotest): split the null-propagating string-strict cluster into honest per-outcome regions`): the
  null-PROPAGATING string-strict cluster. Derisked from the prod impl (`internal/expr/string.go`): each rejects a
  non-string non-nullish INPUT with a per-op code (40085/50699/40091/40093/51746), returns null on a nullish
  input (checked BEFORE the other-arg type checks), succeeds byteExact on a string — the EXACT three-region shape
  $concat already carries, so the cluster reuses $concat's partition (`concatPartition`→renamed
  `stringNullPropPartition`, shared) and its operand sources (`genStringV`/`genStrNullishV`/`genConcatNonStringV`)
  verbatim. The new `stringStrict` region family drives all 8 ops through three honest runs (string/null/
  non-string error); `genStrictStringSpec` holds the OTHER args (separator/token/find/replacement) at valid
  constants so the INPUT operand alone drives the outcome. The positional / arg-shape space (a non-string
  separator/token, an out-of-range index, a missing/unknown object field) is a regions-⊥-agreement run
  (`TestDiffStringClusterAgreement`, §6) reusing the old mixed gens verbatim — zero coverage loss. The coercing
  $substr* trio stays lumped (it coerces its input: null→"" success, bool/array→16007, date/timestamp
  loud-unimplemented — a genuinely different split, its own slice). generator⊆Domain enforced (the 7th family).
- **`regex` ($regexFind/$regexFindAll/$regexMatch) — LANDED** (`test(mongotest): split the regex family into
  honest per-outcome regions`): the FIRST family where **nullish folds INTO the success region** (not
  null-propagation, not error). Derisked from the prod impl (`validateRegexInput`, 51104): a string OR nullish
  input is a SUCCESS — a string yields the match result, a nullish input the defined "no-match" result (null /
  [] / false per atom); only a non-string non-nullish input rejects (51104). The success strength (logicalOrdered
  — match-document field order is server-constructed) genuinely holds on every string-or-nullish input, so the
  honest cover is TWO regions: `string-or-nullish` (ClassifierToken `stringOrNullish` = isString ∨ nullish,
  logicalOrdered) + `non-string error` (the shared `concatNonString` token). **A separate nullish region is
  rejected by design:** the no-match value is heterogeneous (null/[]/false) so no shared byteExact constant works
  and `nullResultRegion` (byteExact-null) would be wrong for two of three atoms — folding is the strongest honest
  single-region claim (the fresh-eyes review confirmed §3.1-honesty + rejected a nullish-region spec-amend). The
  pattern/options/arg-shape space (51103/31022-31024, 51105-51111) is two regions-⊥-agreement runs
  (`TestDiffRegexFind/MatchAgreement`, §6) reusing the old mixed gens verbatim. The lumped `stringConcatPartition`
  now serves $substr* only. generator⊆Domain enforced (the 8th family).
  **New pattern for date/array/object families:** where a nullish input produces a DEFINED comparable result (not
  a distinct null/error outcome), fold it into the success region via a `stringOrNullish`-style closure — do NOT
  force a separate nullish region whose outcome value would be heterogeneous across the family's atoms.
- **`arrayOp` ($reverseArray/$slice/$indexOfArray) — LANDED** (`test(mongotest): split the arrayOp family into
  honest per-outcome regions`): the FIRST array family, the `isString` shape with `isArray`. Derisked from the
  prod impl (`internal/expr/array.go`): an array INPUT → byteExact result, a nullish input → null (checked before
  the type/position checks), a non-array non-nullish input → eval error (per-op 34435/28724/40090). An array is
  within OperandOther (like a string), so the success/error boundary is value-level (`ClassifierToken` `isArray`
  / `nonArray`). The positional index/count/search args are held valid in the region runs; their error space is a
  `TestDiffArrayOpAgreement` run (§6). **DISCOVERY (shapes the remaining array slices):** `arrayOpPartition` was
  SHARED by `$sortArray`/`$zip`/setOps, so the split first over-widened to 4 families — the meta-test
  `TestRegionsCoverDeclaredRegionRows` caught it (`$setDifference region=null` driven by no run). Fixed by a new
  byte-identical `lumpedArrayPartition` for the still-unsplit array-VALUED families (each has its own shape to
  derisk: `$zip` options/defaults, `$setEquals`/`$setIsSubset` bool result, `$sortArray` sortBy). generator⊆Domain
  enforced (the 9th family). **Remaining array families** ($reduce, $map/$filter, $sortArray, $zip, setOps, and
  the asymmetric `arrayLogical` cluster — $size/$in/$anyElementTrue/$allElementsTrue ERROR on nullish while
  $arrayElemAt/$first/$last/$concatArrays return null, a $concat/$strLen-style per-atom split) each on the proven
  pattern; some positional ($slice/$arrayElemAt/$indexOfArray index args → the agreement run).
- **`arrayLogical` ($size/$arrayElemAt/$first/$last/$concatArrays/$in/$anyElementTrue/$allElementsTrue) — LANDED**
  (`test(mongotest): split the arrayLogical family into honest per-outcome regions`): the $concat/$strLen
  asymmetry with `isArray`, the 11th enforced family. Derisked from `internal/expr/array.go`: the atoms DISAGREE on
  nullish, splitting by null-handling group (NOT the old accessor/setArray grouping, which crossed the boundary) —
  **null-propagating** ($arrayElemAt/$first/$last/$concatArrays: array→logicalOrdered success / nullish→null /
  non-array→error) and **null-erroring** ($size/$in/$any/$all: array→success / ANY non-array INCLUDING nullish→
  error 17124/40081/17040/17041, no null region). Success is the value-level `isArray` ClassifierToken compared
  logicalOrdered (an accessed/contained element may be a document). Single-operand $a (the $arrayElemAt index / $in
  search value held valid); the positional/variadic/arity space → `TestDiffArrayAccessor/SetAgreement` (§6).
  $map/$filter keep `mapFilterPartition` + the shared `genArrayAccessorDoc`. **Remaining array families**: $reduce,
  $map/$filter, $sortArray, $zip (the still-lumped array-VALUED families on `lumpedArrayPartition`/
  `mapFilterPartition`/`reducePartition`).
- **`setOp` ($setUnion/$setIntersection/$setDifference/$setEquals/$setIsSubset) — LANDED** (`test(mongotest):
  split the setOp family into honest per-outcome regions`): the $concat/$strLen asymmetry with isArray, the 12th
  enforced family. Derisked from `internal/expr/set.go`: NULL-PROPAGATING ($setUnion/$setIntersection/
  $setDifference: array→byteExact set / nullish→null / non-array→error, reuses `arrayOpPartition`) and
  NULL-ERRORING ($setEquals/$setIsSubset: array→byteExact bool / ANY non-array incl nullish→error,
  `setStrictPartition`, no null region). Single-operand $a (other operand a valid const array); variadic space →
  `TestDiffSetOpAgreement` (§6). $sortArray/$zip remain on `lumpedArrayPartition`. **Derisk findings for the
  remaining array-valued families** (all null-PROPAGATING — array/null/non-array-error, ready for the proven
  pattern): $map/$filter/$reduce (mapfilter.go: nullish input→null), $sortArray (sortarray.go: →null), $zip
  (zip.go: →null, but variadic inputs-of-arrays + options — its operand shape is unusual, derisk the spec form).
- **`mapFilter` ($map/$filter) — LANDED** (`test(mongotest): split the mapFilter family into honest per-outcome
  regions`): the 13th enforced family. Both null-propagate (mapfilter.go), so they REUSE
  `arrayLogicalNullPropPartition` (logicalOrdered isArray / null / non-array error) — no new partition. Single-
  operand $a with the element transform held at an identity ($map `in:$$this` / $filter `cond:true`); the
  transform / 'as' / limit / arg-shape parse space → `TestDiffMapFilterAgreement` (§6). Removed the now-unused
  `mapFilterPartition` + `genMapFilterOperand`. **Remaining array-valued**: $reduce, $sortArray, $zip.
- **`sortArray` ($sortArray) — LANDED** (`test(mongotest): split the sortArray family into honest per-outcome
  regions`): the 14th enforced family — a clean REUSE of `arrayOpPartition` (byteExact isArray / null / non-array
  error), the same shape as arrayOp/mapFilter. Derisked from `internal/expr/sortarray.go`: isNullish→Null,
  non-array→`CodeSortArrayInputNotArray`, array→byteExact sorted result. **byteExact-on-sort soundness:** mongod's
  std::sort is a stable insertion sort for ≤16 elements and the success source `genArrayV` draws ≤4-element arrays,
  so value-equal-but-byte-distinct ties (1 vs NumberLong(1)) keep input order on both backends — byteExact holds.
  The sortBy spec (direction / by-field / 2942505-07 parse errors) is held at the constant `1` in the region runs;
  its full space → the agreement run `TestDiffSortArrayAgreement` (§6), the old mixed gens relocated to
  `expr_sortarray_regions_diff_test.go`, compared **byteExact** (not Logical — $sortArray passes elements through
  unchanged, so document elements stay byte-stable, unlike $map which constructs them; the prior lumped-region
  byteExact strength is preserved, not weakened). `$zip` is the last array-valued op left lumped. **Remaining
  array-valued**: $reduce, $zip.
- **`reduce` ($reduce) — LANDED** (`test(mongotest): split the reduce family into honest per-outcome regions`):
  the 15th enforced family — a clean REUSE of `arrayOpPartition` (byteExact isArray / null / non-array error), the
  same shape as arrayOp/sortArray. Derisked from `internal/expr/mapfilter.go`: isNullish→Null (before
  initialValue/in are evaluated), non-array→`CodeReduceInputNotArray`, array→byteExact fold result. The fold logic
  is held at a **never-erroring rebuild fold** (initialValue `[]`, in: `$$value ++ [$$this]`) in the region runs —
  it accepts any element type (unlike `$add`, which errors on a string element), so `$a`'s kind alone drives the
  outcome and the success result (the rebuilt ≤4-element array) is byteExact on both backends. The full fold-logic
  / initialValue / input-shape space (identity/last/sum/collect/max folds incl. type-clash errors, varied
  accumulators, constant inputs) → the agreement run `TestDiffReduceAgreement` (§6), the old mixed gens compared
  **byteExact** (folds yield scalars or arrays-of-scalars, never constructed documents). The now-unused
  `reducePartition()` was deleted. **Remaining array-valued**: $zip (the last lumped one — its inputs-of-arrays
  operand + useLongestLength/defaults shape needs derisking before the partition is chosen).
- **`zip` ($zip) — LANDED** (`test(mongotest): split the zip family into honest per-outcome regions`): the 16th
  enforced family, completing the array-valued cluster (arrayOp/reduce/sortArray/zip). Derisked from
  `internal/expr/zip.go`: `$zip`'s operand is a LIST of arrays, but the **single-input reduction** (`inputs: [$a]`)
  collapses it to the proven `arrayOpPartition` shape — `$a` array → byteExact transpose `[[a0],[a1],…]`, nullish →
  null (the first nullish input short-circuits), non-array → `CodeZipInputNonArray` (34468). **This is the
  spec-prescribed factoring, not a shortcut**: per `domain-algebra.md §6` the multi-input order-dependent
  null-vs-error precedence (e.g. `[array, null, non-array]`→null vs `[non-array, null]`→error) is genuinely NOT a
  clean region — encoding evaluation order into a region predicate is a category error — so the
  multiple-inputs / min-vs-max length / useLongestLength / defaults / precedence space is the orthogonal agreement
  run `TestDiffZipAgreement` (the old mixed `genZipDoc`/`genZipSpec`, compared **byteExact** — transpose rows hold
  scalars, never constructed documents). Zero coverage loss. The now-unused `lumpedArrayPartition()` was deleted
  (`lumpedKinds` kept — `$dateFromParts` is its sole remaining user); `expr_arrayvalue_regions_diff_test.go`
  renamed → `expr_zip_regions_diff_test.go`. **The array-valued cluster is complete.** Remaining lumped families:
  `$dateFromParts` (and the other date families), `$substr*` (coercing), `typeOp` $binarySize/$bsonSize, the
  object families, and the structural-arity slice.
- **`dateExtract` (the 13 UTC component extractors $year/$month/…/$isoWeekYear) — LANDED** (`test(mongotest):
  split the dateExtract family into honest per-outcome regions`): the 17th enforced family, the first of the date
  cluster — a clean MIRROR of the `ts` value-level split (success/null/error). Derisked from
  `internal/expr/date.go`: a date-coercible operand (Datetime/Timestamp/ObjectID per `coerceToDateMillis` — all
  OperandOther, so a value-level `ClassifierToken isDateCoercible`, not a KindSet) → the byteExact component, a
  nullish operand → null (short-circuit before coercion), a non-date non-nullish → `CodeConvertToDate` (16006).
  The new `isDateCoercibleVal` test closure is a **faithful mirror** of `coerceToDateMillis`; `nonDateCoercible` is
  its non-nullish complement. byteExact carries no new exposure — the success source `genDateCoercibleV` draws the
  same per-type ranges the prior (green) lumped corpus did. The timezone argument is held at the bare-operand UTC
  default; its full arg-shape / parse-error space (40535/40539/40536) + the nullish-timezone→null path → the
  agreement run `TestDiffDateExtractAgreement`. The now-unused `dateExtractKinds` was deleted. **Remaining date
  families**: `$dateFromParts` (`lumpedKinds`' sole user), `dateValue` (dateToParts/dateMath), `dateToString`,
  `dateFromString` — derisk each (richer coercion + part-document constructors). Other remaining: `$substr*`
  (coercing), `typeOp` $binarySize/$bsonSize, object families, structural-arity.
- **`dateValue` ($dateToParts + the date arithmetic $dateAdd/$dateSubtract/$dateDiff/$dateTrunc) — LANDED**
  (`test(mongotest): split the dateValue family into honest per-outcome regions`): the 18th enforced family,
  REUSING dateExtract's `isDateCoercible`/`nonDateCoercible` closures. Derisked from `internal/expr/date.go` +
  `datemath.go`: all 5 coerce via `coerceToDateMillis` (= `coercibleToDate` = `isDateCoercible`), short-circuit a
  nullish operand to null, reject a non-date. **The load-bearing finding:** each atom evaluates its OTHER args
  BEFORE the date coercibility check, so the region runs hold every other arg (unit/amount/endDate/tz/binSize/
  iso8601/startOfWeek) valid — a nullish other-arg would short-circuit a non-date operand to null instead of the
  error. `$dateDiff`'s endDate is held at `{$toDate:0}`. The arg space → `TestDiffDateToPartsAgreement` /
  `TestDiffDateMathAgreement` (old gens moved verbatim). The now-unused `dateValueKinds` was deleted. **Mid-impl
  discovery (filed):** date ARITHMETIC overflows mongod's range on an extreme Datetime (int64 min + $dateSubtract →
  mongod 5166406, moncko silently wraps — a pre-existing moncko bug, `docs/issues/date-arith-overflow.md`). The old
  corpus already bounded its Datetime range around it; the success source `genDateValueDateV` restores that bound
  (the date-arithmetic success region's §3.1 true edge), while dateExtract keeps the full range (extraction never
  overflows). **Remaining date families**: `$dateFromParts` (`lumpedKinds`' sole user — a part-document
  constructor, trickiest), `dateToString` (onNull changes null handling), `dateFromString` (string operand /
  loud-unimplemented — see `docs/issues/datefromstring.md`).
- **`dateToString` ($dateToString) — LANDED** (`test(mongotest): split the dateToString family into honest
  per-outcome regions`): the 19th enforced family, REUSING dateExtract's `isDateCoercible`/`nonDateCoercible`
  closures + sources. Derisked from `internal/expr/datestr.go`: a date-coercible operand renders byteExact, a
  nullish operand → null (when `onNull` absent), a non-date → 16006. **The key insight:** `$dateToString`'s 18537
  out-of-range error fires only when a PADDED component exceeds [0,9999], which only `%Y`/`%G` (year) can — so the
  region runs hold `format` at a NON-YEAR format (`%H:%M:%S.%L`) and omit `onNull`/`timezone`, and then EVERY
  date-coercible operand renders byteExact. The success Domain is the full `isDateCoercible` (full-range source, no
  bound — `formatDate` extracts components, no arithmetic, unlike date math). The format (incl. `%Y` + its 18537) /
  onNull / timezone space is an operand×format interaction → `TestDiffDateToStringAgreement`. The now-unused
  `dateToStringKinds` + `genDateToStringOperand` (and its file) were deleted. **Remaining date families**:
  `$dateFromParts` (a part-document constructor — `lumpedKinds`' last user; not a single-operand shape, may surface
  a real design question), `$dateFromString` (loud-unimplemented 115 — likely vacuous/agreement-only, not a region).
- **`dateFromParts` ($dateFromParts) — LANDED** (`test(mongotest): split the dateFromParts family into honest
  per-outcome regions`): the 20th enforced family, the LAST lumped one — **`lumpedKinds` is now fully retired**
  (the §3.1-DISHONEST lumped-success mechanism is gone). The flagged design question (region vs agreement-only)
  RESOLVED via derisk to **region-able**: `$dateFromParts` is a part-document constructor whose multi-part joint /
  order-dependent / iso-vs-natural-mixing behaviour is the `$zip` case (agreement, per §6), but it collapses to a
  SINGLE proxy part (`{year: $a}`, others defaulted) whose VALUE-LEVEL Domain is a clean region — a `validYear`
  (an integer in [1,9999] per `value.Integral64`) → byteExact `Date(year,1,1)`, nullish → null, an `invalidYear`
  (non-integral or out-of-range, non-nullish) → the 40515/40523 error. The new `isValidYear`/`invalidYear` closures
  faithfully mirror `evalDatePart` + the `[1,9999]` check (the `$range` value-level precedent). The multi-part / iso
  / month-day-hour / tz / mixing / unknown-field space → `TestDiffDateFromPartsAgreement` (old gens moved verbatim).
  byteExact carries no overflow (year ≤ 9999). **The date cluster is complete** (`$dateFromString` stays
  loud-unimplemented 115, `docs/issues/datefromstring.md` — not a region). Remaining: `$substr*` (coercing), `typeOp`
  $binarySize/$bsonSize, object families, structural-arity slice.
- **`substr` ($substrBytes/$substr/$substrCP) — LANDED** (`test(mongotest): split the substr family into honest
  per-outcome regions`): the 21st enforced family — a VALUE-LEVEL **two-region** cover (string-coercible success /
  non-coercible error, **NO null region**). **Retires `stringConcatKinds` + `stringConcatPartition`, the last
  lumped-string mechanism.** Derisked from `internal/expr/string.go` `coerceToString`: the input is COERCED to a
  string, so string/number/**nullish** all succeed (null/missing → `""` is a SUCCESS, not null — hence no null
  region), a bool/array/object rejects (16007), and **Date/Timestamp are EXCLUDED** (mongod coerces them, moncko
  loud-fails 115 — a deliberate divergence, so they are in neither region nor the corpus). The new
  `stringCoercible`/`nonStringCoercible` closures faithfully mirror `coerceToString` (the latter subtracting
  date/timestamp). The held index/length (0, 1000) capture the whole coerced string for all 3 atoms byteExact; the
  index/length arg space → `TestDiffSubstrAgreement`. **Coverage gap filed** (`docs/issues/substr-numeric-coercion.md`):
  the success generator stays on the proven-byteExact subset (string/int/nullish) though `stringCoercible` includes
  double/decimal — the closure stays faithful (they coerce successfully, not 16007), so the fix is to prove + widen
  the generator, not shrink the Domain. **Remaining**: `typeOp` $binarySize/$bsonSize, object families, structural-arity.
- **`typeOp` size ops ($binarySize, $bsonSize) — LANDED** (`test(mongotest): split the typeOp size ops into honest
  per-outcome regions`): the 22nd/23rd enforced families — **two SEPARATE value-level three-region covers**, split
  OUT of the vacuous "any type" `typeOpPartition` (which still serves the genuinely-total $type/$isArray/$isNumber).
  Each mirrors the `ts` slice. Derisked from `internal/expr/typeops.go` (binarySizeOf/bsonSizeOf) + pinned mongod
  r8.0.23 (`expression.cpp` ExpressionBinarySize/BsonSize::evaluate): `$binarySize` — a string OR BinData operand →
  byteExact Int32 length, nullish → null, any other non-nullish → 51276 (ClassifierToken `binarySizeable`=Str∨Binary,
  NOT Symbol/Code); `$bsonSize` — a document operand → byteExact Int32 serialized size, nullish → null, any other
  non-nullish **incl. an array** (an array is NOT a document) → 31393 (ClassifierToken `bsonSizeable`=*Document). The
  success/error boundary is value-level (a BinData / a document are all OperandOther), so ClassifierTokens, not
  KindSets. **byteExact-on-$bsonSize soundness:** mongod re-appends each field's ORIGINAL element bytes verbatim
  (`Document::toBson().objsize()`), so the size equals the bytes moncko inserted — agreeing even where a byte-compare
  of a NaN-double / Decimal128-NaN payload would diverge (fixed-width), and `genDoc`'s plain field names are never
  rejected/normalized on read-back. Both ops are **unary/bare (no positional/arg-shape space), so NO agreement run**;
  the old `$$ROOT`/field-path coverage is subsumed (doc→success / doc→51276 ⊂ the new sources). The split retires the
  "errors ride free" rationalization the old `anyTypeKinds` comment carried; `value.Undefined` is deliberately kept
  out of all sources (`docs/issues/operandkind-undefined-nullish.md`). generator⊆Domain enforced for all 6 runs.
  **Remaining**: object families ($mergeObjects/$objectToArray/$arrayToObject), structural-arity slice.
- **object families ($mergeObjects, $objectToArray, $arrayToObject) — LANDED** (`test(mongotest): split the object
  families into honest per-outcome regions`): the 24th/25th/26th enforced families — **the lumped logicalOrdered
  "object" region (`mapFilterKinds`, dishonestly asserting logicalOrdered on an int operand that errors) retired.**
  Derisked from `internal/expr/object.go` + pinned mongod r8.0.23 (ExpressionMergeObjects/ObjectToArray/ArrayToObject
  + accumulator_merge_objects.cpp): the three atoms DISAGREE on null/error (the $concat/$strLen lesson), so they split
  into **two families**. **object family** — `$mergeObjects` (**2-region, NO null**: a nullish argument is SKIPPED, a
  lone nullish → `{}` SUCCESS, so nullish FOLDS into success — `isObjectOrNullish`; a non-object non-nullish → 40400)
  and `$objectToArray` (3-region: `isObject` success / null / non-object error 40390), sharing one document-input
  coverage gen. **arrayToObject family** — `$arrayToObject` (3-region: an ARRAY of well-formed pairs → the
  reconstructed document, nullish → null, a non-array OR an array of MALFORMED pairs → 40386/40391-40398). Its success
  is the value-level `validPairArray` ClassifierToken, a **faithful mirror of arrayToObjectPair** (the `$range`
  valid/invalid precedent — `isArray` would over-claim, since an array of bad pairs errors); the error region's Domain
  (¬validPairArray ∧ ¬nullish) is total, covering both non-arrays and bad-pair-arrays. All success regions compared
  **logicalOrdered** (server-constructed field order). The multi-arg merge / object-literal / `$$REMOVE` / round-trip /
  full malformation sweep → `TestDiffObjectAgreement` (regions ⊥ agreement), the old mixed gens relocated verbatim
  from `aggregate_reshape_diff_test.go` to a dedicated `expr_object_regions_diff_test.go`; the orphaned `mapFilterKinds`
  var (the lumped partition was its last user) removed. `value.Undefined` kept out of all sources
  (`docs/issues/operandkind-undefined-nullish.md`). generator⊆Domain enforced for all 8 runs; fresh-eyes review found
  no H/M. **Remaining**: the structural-arity slice ($bitNot/$pow/$log/$atan2 fixed-arity 16020, $range ranged-arity).
- **structural-arity slice — LANDED** (`test(mongotest): split expr arity into fixed and ranged parse-error
  cases`): the STRUCTURAL axis (parse-error rows), not an operand-kind region split. mongod splits the arity
  parse code by SHAPE — a **ranged** op (a declared [min,max]) raises 28667 (ExpressionRangedArity), a **fixed**
  op (exactly N args) raises 16020 (ExpressionFixedArity) — so the R2a single `EvidenceCaseExprArity`→28667
  (which conflated both) splits into `EvidenceCaseExprRangedArity` (28667) + `EvidenceCaseExprFixedArity` (16020),
  each mapping 1:1 to its code (`exprParseErrorExpectedCode`, the single source; the fixture carries no code).
  Arity rows declared via catalogue helpers `exprArityCase`/`exprRowsWithArity` (the single attachment point,
  wired through the math/bitwise/range/roundTrunc exprDecls loops; the roundTrunc bespoke append folded into the
  shared helper) for `$range` (ranged), `$bitNot`/`$pow`/`$log`/`$atan2` (fixed), + `$round`/`$trunc` retargeted
  ranged. Each row + a fixture (`exprArityPipelineN(op, n)` — n literal args past the count, so the parse
  rejection fires on an empty corpus). The arity row is **ADDITIONAL structural-axis attribution** alongside each
  atom's operand-kind region rows — NOT a §3.2 totality requirement on every fixed-arity atom (the broader sweep
  rides existing region rows). Derisked from `internal/expr` + pinned mongod r8.0.23. `docs/design/surface.md §3.2`
  amended to describe the two-code split. The case↔fixture consistency is mutation-confirmed hermetically, the
  case→code mapping against the live oracle; fresh-eyes review found no H/M; conformance green at CHECKS=1000.
  This completes the structural (arity) axis. **CORRECTION (post-landing derisk):** the earlier "vacuous SKIPPED"
  assessment of `stringCase`/`getSetField` was WRONG — both are still §3.1-DISHONEST lumped regions, so the chunk
  is NOT complete (see Remaining below). The genuinely-vacuous (total, never-error) families are
  `$type`/`$isArray`/`$isNumber`, `hashed`, `comparisonBoolean`, and `$getField` (a non-object input → missing,
  not an error); `convert` is coupled/multi-arm (separate assessment).
- **stringCase ($toLower/$toUpper/$strcasecmp) — LANDED** (`test(mongotest): split the stringCase family into
  honest per-outcome regions`): the 27th enforced family. All three COERCE their (first) operand via
  `coerceToString`, so they share the §3.1-honest **coerceToString cover** — `substrPartition` generalized to
  `coerceStringPartition` (string-coercible success / non-coercible 16007 error, **NO null region** — nullish → ""
  is a success; Date/Timestamp excluded loud-115), reusing the existing `stringCoercible`/`nonStringCoercible`
  ClassifierTokens. The dishonest single "string-coercible over `anyTypeKinds`" region (a bool → 16007 rode free)
  is retired. The success source `genStringCaseCoercibleV` draws the **FULL coercible set** (string/int/long/double
  incl. NaN/Inf/-0, decimal incl. NaN/Inf/-0/high-precision) — NOT $substr*'s int-only source — preserving the
  prior lumped corpus's coverage (no silent downscoping); this **PROVES `coerceToString(double/decimal)` byteExact
  at @1000** (the BID `Decimal128.String` = mongod's `Decimal128::toString`), the `substr-numeric-coercion`
  deferral's blocker (closing it now needs only widening $substr*'s generator). `$strcasecmp` is binary — the
  region runs hold its 2nd operand at a valid constant ("abc"); the two-operand / comparison space → the agreement
  run `TestDiffStringCaseAgreement`. generator⊆Domain enforced; fresh-eyes review found no H/M (one L + a nit
  fixed). **Remaining**: getSetField.
- **getSetField ($getField/$setField/$unsetField) — LANDED** (`test(mongotest): split the getSetField family into
  honest per-outcome regions`): the 28th enforced family — **the last lumped region; the per-outcome work of the
  region-outcome-split chunk is COMPLETE.** The $concat/$strLen asymmetry with isObject. Derisked from
  `internal/expr/field.go` + pinned mongod r8.0.23: `$getField` is genuinely TOTAL on its input (non-object →
  missing, never errors), so it stays a vacuous byteExact "any type" region (like $type/$isArray/hashed — no
  error/null sub-region, no honesty entry); `$setField`/`$unsetField` REJECT a non-object input (4161105 =
  `CodeSetFieldInputType` = mongod `uassert(4161105)`), so they get the isObject 3-region cover (object byteExact
  set/remove, field order preserved / null / non-object error), REUSING the object-family `isObject`/`nonObjectError`
  closures + sources. The lumped byteExact "object over anyTypeKinds" region (the $setField/$unsetField non-object
  error rode free) is retired. The field arg held at "a" + the $setField value at a constant isolate the input axis;
  the field-arg validation (3041704/4161106-4161108) / `$$REMOVE` / `$getField` shorthand / full input roam → the
  agreement run `TestDiffGetSetFieldAgreement`. generator⊆Domain enforced; fresh-eyes review found no H/M.
- **`$arrayElemAt`/`$slice`/`$indexOfArray`** (positional-kind + value-level), **`$convert`/`$toUUID`**
  (value-within-cell — likely regions ⊥ agreement, not a region). Each is a `ClassifierToken`→closure (value-level)
  and/or a `KindSet` (kind) region, with the closures mirroring prod.
- **structural-arity slice — LANDED** (see the "structural-arity slice" LANDED entry above): the R2a arity case
  generalized into `EvidenceCaseExprRangedArity` (28667) + `EvidenceCaseExprFixedArity` (16020), with arity rows +
  fixtures for `$bitNot`/`$pow`/`$log`/`$atan2` (fixed) and `$range` (ranged); `surface.md §3.2` amended.
- **`arith` — LANDED** (`test(mongotest): split the arith family into honest per-outcome regions (full domain)`):
  the FULL per-outcome split, the 10th enforced family. Two partition shapes via the single-operand-with-identity
  trick — **arithStrict** ($multiply/$divide/$mod, reject Date): `arithByteNumeric` byteExact | null | non-numeric
  error ({other}, incl Date); **arithDate** ($add/$subtract, accept Date): `arithByteNumericOrDate` byteExact
  (date±0→date) | null | non-numeric-non-date error. **DISCOVERY (mid-build, shapes future numeric slices):** the
  byteExact success must EXCLUDE non-finite doubles — `$mod:[+Inf,7]` → divergent NaN-payload bytes (the same
  non-contractual-NaN class as double⊕decimal). The honest fix is a `arithByteNumeric` ClassifierToken declaring
  the edge (finite double ∪ int/long ∪ decimal — decimal NaN/±Inf are canonical, byteExact), NOT a KindSet that
  would §3.1-over-claim; non-finite doubles are beyond the edge → the `TestDiffArithmeticRapid` agreement run
  (outcome-parity, NaN-byte-safe), the carve-out DECLARED at the coverage gen (surface.md §3.1 "until
  byte-exactness breaks" + §6). The old decimal byte-fidelity run is `TestDiffArithDecimalAgreement`. Derisked at
  3000 checks; fresh-eyes reviewed (2 stale-comment fixes); conformance green at CHECKS=1000.
  --- ORIGINAL FORK RECORD (kept for provenance) --- Its partition was
  DELIBERATELY PARTIAL: only the byteExact `{decimal,int,long}` region is declared; the full double/null/error
  parity lives in a SEPARATE `TestDiffArithmeticRapid`, not regions (catalogue `arithKinds` comment). The user
  chose to model **every outcome as a region** rather than keep the partial-region+separate-test as a documented
  §3.1 exception: decimal-cohort byteExact, a **double region** with a derisked compare, null, and type-error —
  plus a regions-⊥-agreement run **only** for the genuinely non-contractual `double⊕decimal` promotion mix
  (Intel-BID NaN payload — `decimal-math-ops.md`), which no byteExact region may honestly claim. **GATED FIRST
  STEP (prerequisite before any region is declared):** derisk the `double⊕double` compare mode against the live
  oracle — confirm whether homogeneous-double `$add/$subtract/$multiply/$divide/$mod` is `byteExact` (IEEE-754
  identical) or needs `boundedDoubleApprox`; the double region's declared compare is whatever that derisk proves.
  The bespoke `TestDiffArithmeticRapid` folds into the standard per-outcome-regions + agreement shape.
  **DERISK DONE (2026-06-09): double region compare = `byteExact`.** A direct-projection probe (`{op:[$a,$b]}`,
  not inside an `$expr` comparison) over homogeneous doubles — incl. 3-operand variadic fold, `1e300`→Inf
  overflow, the `9007199254740993` rounding boundary, `0.1/0.2/0.3`, signed zero, max double, and both-error
  divide-by-zero — was byte-identical at 2000 checks (correctly-rounded IEEE-754 binary64, matching left-to-right
  fold). So the `double` region declares `CompareByteExact`. **REMAINING DESIGN (the slice's real work):** the
  double region's Domain is multi-operand and value-level — operands in {int,long,double} with at least one
  double, NO decimal (the non-contractual mix goes to the agreement run), and no zero divisor for `$divide`/`$mod`
  (which goes to the error region). Carving this multi-operand promotion space into clean regions vs the
  agreement run is the slice's substantive design, to be done fresh.
  **DESIGN MAP (2026-06-09, from reading `internal/expr/arith.go`): arith is a CLUSTER of per-op splits, NOT one
  uniform partition** — the 5 ops diverge enough to need ~4 partition shapes:
  - *Result type*: `$divide` ALWAYS yields double (int/int → `2.0`) or decimal — it has NO int/long-cohort exact
    region; its numeric-success region is `numeric→double` byteExact. The other four preserve the operand cohort.
  - *Dates*: `$add`/`$subtract` accept a Date (date±ms→date, date−date→int64 ms; `$add` rejects two dates,
    `$subtract` rejects number−date) → a date region/agreement; `$multiply`/`$divide`/`$mod` treat Date as a
    non-numeric TypeMismatch (so their error region claims Date, the add/subtract error region does not).
  - *Null-vs-error order*: `$add`/`$multiply` variadic LTR — the FIRST nullish short-circuits to null but a
    non-numeric BEFORE it errors first (order-dependent, like `$concat`); `$subtract`/`$divide`/`$mod` binary —
    ANY nullish → null (null always wins). The null/error closures must mirror THIS per-op.
  - *Zero divisor*: `$divide`→`CodeBadValue`; `$mod`→`CodeModByZero` (or `CodeModByZeroDecimal` if decimal); a
    positional value-level error → the agreement/error space, not a kind region.
  - *Eval order*: `$subtract`/`$divide` RTL, `$mod` LTR (digest-pinned to the oracle's C++ arg-eval order) — the
    agreement runs must respect it for which sub-expression eval-error surfaces.
  Proposed decomposition (single varying operand `$a`, other operand a fixed op-appropriate identity so `$a`'s
  kind/value drives the outcome; messy multi-operand/date/zero/double⊕decimal space → per-op agreement runs):
  **(1) $add/$subtract** = cohort-exact {int,long,decimal} byteExact | double byteExact | date | null |
  non-numeric-non-date error, + agreement (double⊕decimal, two-dates/number−date, overflow). **(2) $multiply** =
  cohort-exact | double | null | non-numeric error (incl Date), + agreement (double⊕decimal). **(3) $divide** =
  numeric→double byteExact | decimal | null | non-numeric error (incl Date) | + agreement (double⊕decimal,
  zero-divisor). **(4) $mod** = cohort-exact | double | null | non-numeric error (incl Date) | + agreement
  (double⊕decimal, zero-divisor 16610/5733415). Shared infra: reuse the existing decimal-cohort region + the
  derisked double byteExact; new closures `arithNull`/`arithTypeError` (per-op order), `arithDate`. ~4 commits.
  **REFINEMENT (the single-operand-identity trick collapses this to ~2 SHAPES):** apply each op as `{op:[$a, K]}`
  with `K` a fixed op-appropriate IDENTITY (`$multiply`/`$divide`→`1`, `$add`/`$subtract`→`0`, `$mod`→a non-zero
  constant) — the identity never nulls/errors, so `$a`'s kind/value alone drives the outcome AND `$a op K` never
  forms the double⊕decimal mix (that needs a genuinely multi-operand tuple → agreement). The success region then
  spans ALL numeric kinds `{int,long,double,decimal}` byteExact (no separate double region needed for the
  single-operand runs — `$a op K` preserves `$a`'s type exactly). Two partition shapes:
  **A. `arithStrict` ($multiply/$divide/$mod)** = `{int,long,double,decimal}` byteExact | `{nullish}` null |
  `{other}` error (Date is an error operand here). A clean KindSet 3-region partition — same shape as the math
  family. **B. `arithDate` ($add/$subtract)** = numeric∨date byteExact (ClassifierToken — Date is success:
  `date±0→date`) | nullish null | other∧¬date∧¬nullish error (ClassifierToken). Each op also carries a
  regions-⊥-agreement run for its multi-operand space (double⊕decimal, zero-divisor, two-dates/date−date,
  overflow, the LTR/RTL order-dependent null-vs-error). **GATED DERISKS before building** (the identity claims):
  (i) `$divide`/`$mod` over int/long `$a` — `$a/1` and `$a mod K` convert int/long→double in mongod; confirm
  byteExact moncko-vs-oracle; (ii) `$add`/`$subtract` over a Date `$a` — `date±0 → date` byteExact. ~1-2 commits.
  **DERISKS DONE (2026-06-09): both green at 3000 checks — the design is VERIFIED, ready to build.** A
  single-operand probe (`{op:[$a, K]}`, `$a` roaming int/long/double/decimal/Date/null/missing/string/bool/array,
  identities `$add`/`$subtract`→0, `$multiply`/`$divide`→1, `$mod`→7) was byte-identical moncko-vs-oracle across
  all 5 ops: `$divide`/`$mod` int/long→double conversion exact; `date±0→date` exact; numeric→byteExact,
  nullish→null, non-numeric(incl Date for mul/div/mod)→error all matched. So `arithStrict` ($multiply/$divide/$mod)
  is a math-shaped KindSet 3-region partition and `arithDate` ($add/$subtract) is that + a Date-in-success
  ClassifierToken. **READY TO IMPLEMENT** (no open questions): reuse the existing decimal-cohort region's spine
  slot, widen the success KindSet to `{int,long,double,decimal}`, add null + error regions, the `arithDate` date
  ClassifierToken, and per-op agreement runs (the existing `TestDiffArithmeticRapid` folds in / supplements them
  for the multi-operand double⊕decimal / zero-divisor / two-dates / order-dependent space).
- **`typeOp` — `$binarySize`/`$bsonSize` split — LANDED** (see the "typeOp size ops" LANDED entry above): split
  out of the all-kinds `anyTypeKinds` region into two separate value-level success/null/error covers;
  `$type`/`$isArray`/`$isNumber` (genuinely total) left on the byteExact "any type" region.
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
