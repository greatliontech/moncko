# Domain as a predicate algebra — the region input-characterization, fixed at the root (design)

> **Status: IMPLEMENTING — encoding chosen (closures); the data-AST reverted.** The §1 diagnosis stands: a
> region's domain is a **predicate over the argument tuple**, and value-level/positional boundaries must be
> first-class. The §2–§5/§7 **data-AST encoding** (`KindAt`/`ValueAt`/`And`/`Selector` + a `satisfies`
> evaluator + a static structural-overlap engine) was built and **reverted** — it was *more complex than the
> production eval and needed its own test* (`TestDomainSatisfies` tested the evaluator; a SAT-lite would have
> been needed for consistency). **Chosen encoding (see the section below; it supersedes §2's data-AST):** the
> spine keeps the simple `KindSet | ClassifierToken | Wildcard` data, a region's predicate is a
> `func([]value.Value) bool` **test-side closure**, and consistency/coverage are **dynamic property tests** over
> those closures. **Landed:** that dynamic-closure refactor (behaviour-preserving — the static
> `Partition.Consistent`/`mightOverlap` deleted, `CompareImplies` supplies the strength order). §6's
> agreement-differential restoration also landed (bitwise). **Next:** `$range` declares its value-level
> success/error via a `ClassifierToken`→closure pair. The model promotes into `surface.md` §3.1 at close-out.

## 0. Chosen encoding — a test-side closure (supersedes the §2 data-AST)

A region's "which inputs" is a **predicate**, and a predicate is a **closure**, so encode it as one — test-side,
joined to the spine region by its `Domain` token, exactly as `Exec` and the runner tokens are. Concretely:

- **Spine stays simple data.** `Region.Domain` remains `KindSet | ClassifierToken | Wildcard`. `KindSet` is the
  honest kind-claim declared on the ledger (no AST). `ClassifierToken` names a **value-level** predicate
  (integral-int32 validity, valid-UUID …) bound test-side. `Wildcard` is the whole space. No `KindAt`/`ValueAt`/
  `And`/`Selector`/`ValueParam` — that was the over-build.
- **The predicate is a test-side closure.** `regionPred(r) → func([]value.Value) bool`: a `KindSet` → a
  one-line kind check; a `ClassifierToken` → `classifierPred(token)`, a closure that **mirrors the production
  eval** (e.g. `$range`'s `rangeInt` validity); `Wildcard` → `true`. There is **no AST to evaluate and no
  evaluator to separately test** — the smell the data-AST introduced is gone.
- **Consistency/coverage are dynamic property tests over the closures** (`internal/mongotest`): coverage = every
  sampled input satisfies some region's closure; consistency = no sampled input is claimed by two
  strength-**incomparable** regions (`surface.CompareImplies` is the strength order). The data-only spine
  reasons about neither — so no static structural-overlap engine, and a value-level region's overlap is decided
  by *evaluating its closure*, which is exactly what a property test does.
- **`$range` falls out trivially:** `success = ClassifierToken("rangeValid")` (byteExact), `error =
  ClassifierToken("rangeInvalid")` = its negation (errorCode). They are disjoint *by construction*, so the
  dynamic consistency passes with no SAT-engine, yet the value-level guarantee is **declared**.

The analysis below (§1 the recurring gap, §3 the demonstrated predicate shapes, §6 regions ⊥ agreement, and the
`$range` findings) stands; only the **encoding** changed from a data-AST to a closure. §2/§5/§7's data-AST
mechanics are retained for the record but are **not** the implementation.

## 1. The problem — a recurring abstraction gap, not a per-family quirk

§3.1 says a region is **a guarantee of a definite strength together with the inputs on which that strength
holds**, and the honesty invariant is: a region's `Domain` = *exactly* the inputs where its strength holds.

The current `Domain` encodes that as `KindSet | ClassifierToken | Wildcard` — and bakes in two false
assumptions that keep forcing escape hatches:

1. **The boundary is the operand's BSON-type-class.** False whenever validity is *value-level within a kind*:
   `$range`/`$round`-precision/array indices accept an **integral, int32-representable** number and reject a
   non-integral or out-of-range one — both `OperandDouble`/`OperandLong`. `$toUUID` accepts a *valid-UUID*
   string. `$convert` accepts a *convertible* `(input, to)` cell. No `KindSet` can say this; the model's only
   answer today is the **widening discipline** used as a dodge ("the generator avoids the bad values, and the
   error rides free through `compareResults`") — which is precisely the dishonest "claim a kind the strength
   doesn't hold on" that the per-outcome region split removed (`surface.md` §12.7).
2. **There is one operand.** False for every multi-arg atom: `$range(start, end, step)` constrains *step* (≠0)
   differently from start/end; `$arrayElemAt(array, index)` wants **different kinds per position** (array vs
   integral-number); `$convert`'s validity is a **joint** `(input, to)` predicate. `Domain` cannot even
   *mention* a position — this is not a widening case, it is an **unrepresentable** one.

This has recurred four times (math `lumpedKinds` lie; the `$convert`/`$toUUID` "rides free" comments; now
`$range`). A recurring need to escape-hatch is the demonstrated second-failing-case that, by the
Root-cause/escalation rule, justifies fixing the **abstraction**, not each call site. `ClassifierToken` was the
first bolt-on — and it is **unused in production** (even `$convert`/`$toUUID` still use the dishonest
`anyTypeKinds` KindSet). The root fix is to make `Domain` the thing it actually is: a predicate over the input.

## 2. The model — `Domain` is a predicate over the argument tuple

An atom's input is an **argument tuple** `(a₀ … aₙ₋₁)`. A region's `Domain` is a **predicate over that tuple**,
expressed as a small closed algebra. Leaves test a *selected* argument (or the whole tuple); combinators
compose. It stays **data-only**: a `Value` leaf names a test-side predicate (a token), exactly as `Exec`,
runner tokens, and the old `ClassifierToken` do.

```
Domain := KindAt(sel, KindSet)        // the selected arg(s)' BSON-type-class ∈ set            [statically decidable]
        | ValueAt(sel, token(params…)) // the selected arg(s) satisfy a named PARAMETERIZED predicate [dynamic, test-side]
        | And[Domain…] | Or[Domain…] | Not(Domain)
        | Wildcard                     // true — the whole input space (the weakest layer)

sel  := Pos(i)        // the argument at position i
      | AllArgs       // every argument           (∀ — variadic-symmetric)
      | AnyArg        // some argument            (∃)
      | WholeTuple    // the whole input tuple    (joint value predicates, e.g. $convert's (input,to))
```

A `KindSet` is finite and lives in the data-only enum, so `KindAt` is **statically decidable** on the spine.
A `Value` leaf names a **parameterized** predicate — a token *name* plus a small **data** payload of params
(`inRange(-20,100)`, `integral` (niladic), `convertibleTo(int)`, `validUUID` (niladic)). The params are data,
so the leaf stays spine-hostable; the *predicate* is a **function** → it cannot live on the data-only spine →
the token name binds test-side to a **predicate constructor** `name → func(params) func(arg) bool`
(`internal/mongotest`), and its truth is **confirmed dynamically**. Parameterization (chosen over flat tokens)
avoids a token explosion when the same shape recurs with different bounds (`$round` precision `[-20,100]`, array
indices int32-range, `convertibleTo(<each target>)`), and *opens the door* to smarter static reasoning later
(e.g. interval-disjointness of two `inRange`s) without requiring it — the baseline treats every `Value` leaf as
opaque. This is not new in kind: §3.1 already says token-region overlap "is value-dependent and confirmed
dynamically in mongotest." The algebra **generalizes that one mechanism compositionally** instead of adding new
ones.

### 2.1 It subsumes today's three variants exactly

| today | algebra |
|---|---|
| `KindSet(s)` (single/symmetric operand) | `KindAt(Pos 0, s)` (strictly unary) or `KindAt(AllArgs, s)` (variadic-symmetric) |
| `Wildcard` | `Wildcard` |
| `ClassifierToken(tok)` | `ValueAt(AllArgs, tok)` (or `ValueAt(WholeTuple, tok)`) |

So R1.5's sealed sum is not discarded — the algebra **completes** the trajectory it started ("a `Domain` is a
characterization of an input subset") by making that characterization *compositional and positional*.

## 3. It covers every demonstrated requirement

Grounded in the atoms that actually need it (not a speculative catalogue):

| atom (region) | honest `Domain` |
|---|---|
| math `$abs` success | `KindAt(Pos 0, {int,long,double})` |
| bitwise success / null / error | `KindAt(AllArgs,{int,long})` / `KindAt(AnyArg,{nullish})` / `KindAt(AnyArg,{double,other})` |
| `$range` success | `And[ KindAt(AllArgs,{int,long,double}), ValueAt(AllArgs, integralInt32), ValueAt(Pos 2, nonZero) ]` |
| `$range` error | `Or[ KindAt(AnyArg,{nullish,other}), ValueAt(AnyArg, ¬integralInt32), ValueAt(Pos 2, isZero) ]` |
| `$round` value / precision | `KindAt(Pos 0,{int,long,double,decimal})` … / `And[KindAt(Pos 1,{int,long}), ValueAt(Pos 1, inRange[-20,100])]` |
| `$arrayElemAt` success | `And[ KindAt(Pos 0,{array}), KindAt(Pos 1,{int,long,double}), ValueAt(Pos 1, integralInt32) ]` |
| `$convert` convertible / null | `ValueAt(WholeTuple, convertible)` / `KindAt(Pos 0,{nullish})` |
| `$toUUID` convertible | `And[ KindAt(Pos 0,{other}), ValueAt(Pos 0, validUUID) ]` |

Every shape is `Pos/AllArgs/AnyArg/WholeTuple × (KindIn ∨ Value) × booleans`. New atoms compose the same
leaves; nothing bolts on. This also **supersedes settled-decision-#2** (refine `OperandKind` *vs* add a
`Classifier`): they unify as `KindAt ∧ ValueAt` in one model — no either/or.

## 4. Spec-first collapse-check

`Spec-first: canonical=surface.md §3.1 (a region = strength + the inputs it holds on; value-level boundary =
widening discipline; token overlap confirmed dynamically) + §8/§8.1 (consistency/coverage/region-coverage
meta-tests; the data-only spine ⟂ test-side execution split). contract=Domain is exactly "the inputs on which
the strength holds," and the spine is data-only (no funcs; §4/§5). mechanism=Domain becomes a closed predicate
algebra over the argument tuple with statically-decidable KindIn leaves and test-side-token Value leaves.
collapse-check=faithful: it is **strictly more general** than KindSet|ClassifierToken|Wildcard and subsumes all
three; not finer (it gains no capability the spine cannot host — Value leaves stay test-side tokens, the exact
ClassifierToken/Exec boundary, so data-only is preserved); not coarser (it removes the lumped/ride-free lie,
the §3.1-honest direction); not foreclosing (it is the general predicate-over-tuple shape — any future atom's
region is one).`

**Inherent boundary (stated, not hidden):** a `Value` predicate is a function, so it cannot be made *static on
the spine* without relaxing data-only (→ import cycles, §4/§5). Thus the spine reasons statically about the
`KindIn` + boolean structure and treats `Value` leaves as opaque, **confirmed dynamically test-side**. "Model
everything *statically*" is bounded by the deliberate data-only choice; "model everything (statically where
kind-decidable, dynamically where value-decidable)" is what the algebra delivers — and it is the most that
boundary allows without a deeper (and costlier) architectural change.

## 5. Meta-test impact (the part that actually changes)

Today (`expr_regions_helpers_test.go`, `partition.go`): coverage maps **one sampled value → `OperandKind` →
claimed by some region**; consistency's `mightOverlap` is `sharesKind` for KindSet pairs, conservative-true
otherwise. Both assume a single operand and a kind-only domain. The algebra lifts both to the **tuple**:

- **A test-side `Domain` evaluator** — `satisfies(dom Domain, args []value.Value) bool`: `KindAt` computed from
  `operandKind` per the selector; `ValueAt` from a **`Value`-token → `func([]value.Value) bool` registry**
  (the test-side binding, joined by token, exactly like the runner registry). This is the one new mechanism.
- **Coverage** becomes: every sampled **tuple** satisfies ≥1 region's `Domain` (evaluate the predicate). KindIn
  parts stay static; Value parts use the registry. No gaps over the *generated* tuple space.
- **Consistency** (`Partition.Consistent`): two regions might-overlap iff their predicates can be jointly true
  — a **structural intersection over the AST**: per position, the `KindIn` constraints must intersect *and* the
  `ValueAt` constraints must not be provably disjoint (opaque ⇒ assume possible). This **generalizes** the
  current `mightOverlap` (it degrades to `sharesKind` for the all-KindSet case). True value-overlap stays
  dynamically confirmed (the runs + the differential), unchanged in spirit from the ClassifierToken caveat.
- **A new honesty check the algebra *enables* (structural-enforcement win):** with `satisfies`, a meta-test can
  assert **every input a region's run generates satisfies that region's `Domain`** (generator ⊆ Domain). Today
  the link "region claims K ⟺ the run emits K" is *by convention* (hand-written generators); the evaluator
  makes a generator that drifts from its claim a **test failure** — moving the §3.1 honesty invariant from
  convention to **enforced**. This is the payoff that justifies the abstraction beyond "it compiles."

## 6. Order-dependence — regions ⊥ agreement-differential

A mixed multi-arg tuple's outcome can be **order-dependent**: bitwise returns null on the *first* nullish but
errors on a *prior* non-int/long, so `[null, 1.5]` → null while `[1.5, null]` → error (same kinds, opposite
outcome); and a non-integer *constant* in a variadic merge errors at **parse** even when an earlier field
operand would be nullish at runtime (`bitwise.go` `Optimize`). For such a tuple the guarantee is *itself*
order-dependent, so it is genuinely **not a clean region** — encoding evaluation order into a region predicate
would be a **category error** (a region characterizes *which inputs get a guarantee*, not *how the engine
resolves a mixed one*).

The honest factoring is two orthogonal things, **not** one over-rich predicate:

- **Regions (the algebra)** declare clean guarantees on the **unambiguous** space (homogeneous / single-operand),
  honestly and statically-checkably. `AllArgs`/`Pos(i)` keep regions disjoint there; `AnyArg` is used only where
  it cannot create a strength-distinct overlap.
- **An agreement differential** covers the **messy** mixed/order-dependent space by asserting both backends
  *agree* on the outcome — *without declaring* what it is, so it needs no first-match model. (This is the old
  "ride-free" coverage, kept as an explicit, named net rather than smuggled inside a region's compare.)

This is already precedented: `arith` declares only the clean byte-exact region and pushes the full
double/null/error/mixed domain into a separate `TestDiffArithmeticRapid`. **Regions ⊥ agreement-differential.**
Modeling exact first-match temporal logic in the algebra is therefore *not* needed and would be
over-engineering — but the mixed space is **covered**, not abandoned.

> **NB (a debt this named — now PAID):** the per-outcome kind-splits (`surface.md` §12.7) narrow each run to
> clean operands, so the mixed multi-operand agreement the old single lumped run covered is **re-added as an
> agreement run** per multi-operand family (regions ⊥ agreement), or that coverage is silently lost. Every
> migrated family carries its agreement run — bitwise was the first; arith, the array-valued / set / string /
> date / object / field-access families and `$range` each restored theirs as they landed — so no coverage was
> lost to the splits.

## 7. Migration plan (each step a full-rigor slice)

1. **Spec** — amend `surface.md` §3.1 with §2's algebra; this doc becomes the rationale. *(no code)*
2. **Abstraction** — `partition.go`: replace `KindSet|ClassifierToken|Wildcard` with the algebra +
   constructors; keep a `kinds(Pos 0|AllArgs, …)` convenience so common rows stay terse. Update `Partition.Kinds`.
3. **Evaluator + registry + meta-tests** — the test-side `satisfies` + `Value`-token registry; rewrite
   `Consistent`'s overlap and `checkPartitionCoverage` over the AST; add the generator⊆Domain honesty check.
4. **Behavior-preserving migration of the landed families** — math + bitwise Domains become `KindAt` forms;
   conformance green, no differential change. This proves the abstraction on known-good ground *before* using it.
5. **The payoff** — give the value-level/positional families honest partitions on the algebra:
   `$range`, `$round`-precision, `$arrayElemAt`/`$slice`/`$indexOfArray`, `$convert`, `$toUUID` — each a slice.

## 8. Resolved decisions

1. **Doc home — design here, promote at close-out.** The model stays in this doc and promotes into
   `surface.md` §3.1 when the algebra lands and stabilizes (`differential-core.md` pattern); this doc remains
   the kept-current rationale.
2. **First slice = the foundation (steps 2–4).** The abstraction (`partition.go`) + the meta-test
   evaluator/registry + a **behavior-preserving** migration of the landed math/bitwise families, green at
   `CHECKS=1000` with no differential change. The value-level/positional families (step 5) follow one per
   slice — the new abstraction is never used for *new* honesty until it is proven on the *old*.
3. **`Value` leaves are PARAMETERIZED** (`inRange(-20,100)`, `convertibleTo(int)`), not flat. The token name +
   a data param payload live on the spine; the name binds test-side to a predicate *constructor* over the
   params. Avoids a token explosion as the same shape recurs with different bounds, and leaves room for static
   reasoning over params later without mandating it.
4. **Decision-#2 retired.** "Refine `OperandKind` vs add a `Classifier`" is superseded — kind-refinement and
   classifiers unify as `KindAt ∧ ValueAt` in this one model. The predicate model of §0 above (a region's
   `Domain` is a predicate over the argument tuple) IS the supersession: the question is moot, not deferred
   (the per-outcome region split that exercised it is `surface.md` §12.7).
