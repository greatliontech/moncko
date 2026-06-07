# differential-core — the typed differential core (`internal/mongotest`)

> **Status: spec (authoritative). Pre-implementation.** The concrete, typed realization of
> [`testing.md`](testing.md) §4 (the differential primitive), §5 (the compare oracle), and §7
> (model-based/stateful) — unifying every differential in `internal/mongotest` under one core.
> Grounded in the empirical algebra of [`differential-algebra.md`](differential-algebra.md). Code
> conforms to this doc; this doc is a faithful collapse of `testing.md`, not a competing contract.
> `testing.md` §4's `Case{Seed, Op, Compare}` is this doc's `Trial`/`Probe`/`Seq`; this doc only makes
> it concrete and type-safe.

## 1. Why a core exists (the problem this closes)

`testing.md` §4 specified *one* differential primitive — "seed both, run Op on both, compare per
Compare." In practice the suite grew ~56 differential family-shapes, and three of them (`$convert`,
`$toHashedIndexKey`, `$rand`) became **bespoke drivers** because the *region* driver
(`TestDiffRegions`) hardcoded a single shape (one `$project`, independent corpus + spec). The inventory
(`differential-algebra.md` §A) showed the real situation: **~84% of all differentials are one algebra**
(`Seed + Probe + Skip`), three already-shipped helpers *are* that algebra (`seedAndCompareIn`,
`TestDiffRegions`, `payloadExecutor`), and the algebra breaks at exactly **one** seam — **carried
state** (9 stateful families). The bespoke drivers are not special test *methods*; they are the cost of
a seam (`genDoc`/`genSpec`, driver owns the pipeline) that is narrower than `testing.md` §4's `Op`.

This core re-states §4's `Op`/`Compare` as a typed value so that the variation §4 always permitted —
*coupling*, *arity*, *carried state*, *non-equality compare* — is expressible without a bespoke driver,
and so the run↔compare linkage is checked by the compiler.

## 2. The algebra (recap; full inventory in `differential-algebra.md`)

Four operations over a backend pair generate every differential:

```
Seed(b, coll, corpus []bson.Raw)            // establish state           = clearColl + insertBoth
Probe[O](run func(*Client) O, cmp(O,O))     // the atomic differential   run on both, project to O, compare
Skip()                                       // a trial may decline       convert deferred cell, rand arm
Seq([]Step)                                  // ordered, carried state    cursors, DDL, $merge, rename
```

A non-stateful trial is `(Corpus, []Probe)`; the stateful generalization is `(Corpus, []Step)` where a
`Step` may consume a prior step's per-backend outcome. `Probe` is the `len==1`, no-carry degenerate
`Step`.

## 3. The typed core

### 3.1 `Probe[O]` — the atomic differential (lands first)

```go
// Probe runs ONE command on both backends and compares the two typed outcomes. O links the run's
// output type to the compare's input type — the type system forbids comparing mismatched outcomes
// (invariant I4). Run is applied to BOTH clients unchanged (invariant I2: the only asymmetry is the
// dialer).
type Probe[O any] struct {
	Run func(c *mongo.Client) O
	Cmp func(t *rapid.T, oracle, moncko O)   // a §5 relation, built from the relation library (§3.3)
}

// Check is the erased form, so one trial may hold probes of differing O (a heterogeneous []Check).
type Check interface{ check(t *rapid.T, b *backends) }

func (p Probe[O]) check(t *rapid.T, b *backends) {
	guardOracle(t, func() { p.Cmp(t, p.Run(b.oracle), p.Run(b.moncko)) })  // invariant I3
}
```

`guardOracle` (today's `isServerError`/`fatalOp` boundary) wraps every check: a verdict is asserted only
when both backends genuinely replied (I3).

### 3.2 `Trial` — corpus + checks, drawn together (lands first)

```go
// A Trial describes ONE property-test iteration as data: what to seed, then what to check. Because it
// is a single closure, the corpus draw and the check draw can SHARE a value (coupling is free); an
// empty []Check is a Skip.
type Trial func(t *rapid.T) (corpus []bson.Raw, checks []Check)

// The single driver. It owns Seed/execute/compare; a Trial cannot do arbitrary I/O — it returns data.
func runTrial(t *rapid.T, b *backends, coll string, trial Trial) {
	clearColl(t, b, coll)
	corpus, checks := trial(t)
	if len(corpus) > 0 { insertBoth(t, b, coll, corpus) }
	for _, c := range checks { c.check(t, b) }
}
```

Typed probe builders carry the run↔compare linkage and the total-sort tiebreak (I6):

```go
func aggProbe(coll string, pipeline bson.A, spec compareSpec) Probe[findResult]      // $sort injected
func findProbe(coll string, filter bson.D, sort bson.D, spec compareSpec) Probe[findResult]
func cmdProbe(db string, cmd bson.D, rel func(*rapid.T, cmdReply, cmdReply)) Probe[cmdReply]
func cursorProbe(cmd bson.D, batchField string) Probe[cursorCommandOutcome]
// ... one builder per (run verb × outcome type); the verb set is closed (differential-algebra.md §2).
```

### 3.3 The compare-relation library (typed `Cmp`; `testing.md` §5)

**Decision D2 (settled): fold `compareSpec` into typed `Cmp` closures.** The §5 modes are realized as
**typed constructors**, one family per outcome type — *not* a runtime `compareSpec` descriptor passed to
a monolithic comparator. Each constructor returns a `func(t *rapid.T, oracle, moncko O)` that applies the
mode's contract-relevant projection to outcomes of type `O`. The **trust-critical projection logic**
(envelope strip → failed-parity → error-code-on-failure → the per-mode document relation) is shared by a
single internal core (refactored out of today's `compareResults`, *preserved not rewritten*); the
constructors differ only in the document relation. `compareSpec` is **retired as families migrate** onto
the constructors — it survives internally only until the last caller is gone.

| §5 mode | outcome type `O` | typed constructor |
|---|---|---|
| `byteExact` | `findResult` | `findByteExact()` |
| `logicalOrdered` / `logicalSet` | `findResult` | `findLogical(order, paths…)` |
| `boundedDoubleApprox` | `findResult` | `findBoundedDouble(paths…)` |
| `commandOutcome` | `cmdReply` | `cmdOutcome()` |
| `errorCode` | `O` | `bothRejectCode()` |
| `shape` | `findResult` | `findShape(paths…)` |
| `oracleOKMonckoUnsupported` | `cmdReply` | `oracleOKMonckoUnsupported()` |
| `perBackendInvariant` (NEW, §5 extension) | `O` | `perBackendInvariant(pred)` — `$rand`: each backend independently satisfies a property; named + justified, not smuggled |
| envelope strip | — | inside the shared core, always |

The contract-relevant-projection invariant (I1) lives here: a trial's `Cmp` is **only** ever one of these
constructors. A new relaxation requires a new named constructor with its documented non-contract — never
an ad-hoc comparison inside a trial. **Decision D4 (settled): enforce structurally** — a hermetic
meta-test asserts every `Cmp` reaching a `Probe` originates from this constructor set (an allowlist;
`perBackendInvariant`/any future custom relation is an explicit, justified allowlist entry), so
inventing an inline comparison is a failing test, not a review miss.

### 3.4 `Seq` — carried state (lands last; realizes `testing.md` §7)

The 9 stateful families (cursors→`getMore`, `createIndexes`→`dropIndexes`, `$merge`/`$out`
write-then-read, the rename state matrix) carry per-backend state across steps. `testing.md` §7 mandates
**rapid's state-machine** with **symmetric reset** and **compare-after-each-step**. The `Seq` contract
(precise generics refined against rapid's API when this chunk lands):

```go
// seqState holds PER-BACKEND carried handles (cursor ids, created namespaces, index state). State NEVER
// crosses backends (invariant I5): each backend carries its own forward.
// A Step advances both backends one move and may emit Checks on the move's observable outcome.
type Step func(t *rapid.T, b *backends, st *seqState) []Check
type Seq  func(t *rapid.T) (corpus []bson.Raw, steps []Step)
```

Both the **generated** sequence (rapid state-machine over a command alphabet) and the **enumerated**
sequence (the rename 14-state matrix, the index scenarios) are `Seq`s — the enumerated case is a state
machine with a fixed command list. `Probe` is the `len(steps)==1, no-carry` collapse, so a single core
driver runs both `Trial` and `Seq` (a `Trial` lowers to a one-step `Seq`).

## 4. Project invariants (the correctness contract)

Each is **spec-tier** now (design stage); each `Lands: when code able to violate it is first written`
and promotes to the strongest artifact then (a test, or — for I4 — an unrepresentable type).

- **I1 — contract-relevant projection** *(clause-explicit, §5)*. Divergence is reported iff the
  contract-relevant projection differs — no more, no less. *violation:* byte-comparing a
  server-constructed field (false divergence) **or** a loosened `Cmp` masking a real value difference.
  *enforce:* every `Cmp` is a §3.3 library relation; a meta-test asserts no trial constructs an ad-hoc
  comparison (all `Cmp`s come from the builders). **Lands: chunk 1** (the relation library is the seam).
- **I2 — symmetric execution** *(clause-explicit, §3/§4)*. One `Run` applied to both backends; only the
  dialer differs. *violation:* a probe issuing different commands per backend. *enforce:* `Probe[O].Run`
  is structurally a single function the driver calls twice — illegal state largely unrepresentable;
  `Seq` steps likewise issue one move-builder per backend. **Lands: chunk 1.**
- **I3 — infrastructure boundary** *(entailed)*. A verdict is asserted only when both backends genuinely
  replied. *violation:* a transport error / oracle-down reported as a moncko divergence. *enforce:*
  `guardOracle` rides `Probe.check` and every `Seq` step (lifted verbatim from today's
  `isServerError`/`fatalOp`). **Lands: chunk 1.**
- **I4 — run↔compare type linkage** *(entailed; the structural win)*. A probe's run-output type *is* its
  compare-input type. *violation:* comparing a `findResult` as a `cursorOutcome` — a category error that
  silently asserts nothing. *enforce:* `Probe[O]` makes it **unrepresentable** (top of the
  Structural-enforcement ladder — a type, not a check). **Lands: chunk 1.**
- **I5 — carried-state provenance** *(entailed, §7)*. In a `Seq`, a step's input comes only from its own
  backend's prior steps (or the seed); state never crosses backends. *violation:* feeding oracle's
  cursor id to moncko's `getMore`. *enforce:* `seqState` holds per-backend handles; the driver advances
  each backend from its own state; a meta-test/type prevents a step reading the *other* backend's handle.
  **Lands: the `Seq` chunk.**
- **I6 — total-sort discipline** *(clause-explicit, §9)*. Any order-comparing probe imposes a unique
  tiebreak. *violation:* comparing plan-order without `_id:1` → false divergence on unguaranteed order.
  *enforce:* the ordered-compare probe builders (`aggProbe`, `findProbe` with an ordered `spec`) inject a
  trailing `_id:1` tiebreak; a meta-test asserts ordered specs carry one. **Lands: chunk 1.**

## 5. Family → core mapping (the migration target)

Every shape class (`differential-algebra.md` §A) lowers to the core with **no bespoke driver**:

| Class | Count | Lowering |
|---|---|---|
| (i) single-probe independent | ~30 | `Trial` via a `projectTrial`/`findTrial` builder (this is `TestDiffRegions` today) |
| (ii) coupled / multi-arm | 3 | `Trial` — convert draws `in` once (coupling); hashed returns 2 `Check`s; rand uses `perBackendInvariant` |
| (iv) fixed-fixture (payload runners) | 13 | a `Trial` whose corpus+checks are table-driven — **`payloadExecutor` already is this** |
| (v) mutation + post-state | 4 | `Trial` with 2 `Check`s (reply probe + `runFindAllByID` probe) — no carry |
| (iii) stateful sequence | 9 | `Seq` — the only class needing the carried-state primitive |

The three bespoke region drivers and `$rand` collapse into class (ii) registry rows: **zero exiles.**

## 6. What this subsumes (refactor-to-reveal, not invent)

These already *are* the core; migration reveals them, it does not add surface:

- `seedAndCompareIn` = `Seed + Probe(findProbe, byteExact)` — the 2-primitive core, named.
- `TestDiffRegions` + `regionRunGen` = the generic single-probe driver, parameterized by `(genDoc,
  genSpec, spec)` — becomes `runTrial` over `projectTrial` builders.
- `payloadExecutor[P]`/`payloadChecker[P]` + `surface.Runners`/`RowAt` (§11.4c) = the fixed-fixture
  sub-algebra reified as data — becomes the table-driven `Trial` family; the `RunnerDef.Compare` set is
  the `Cmp` relation per row. **The §11.4c hermetic/conformance build-tag split is preserved** (the core
  lives in conformance; the row-shape validation stays hermetic).
- `compareSpec` (the 2×3 mode lattice) = the §3.3 relation library — unchanged.

## 7. Migration plan (chunked; "define all, build incrementally" — `testing.md` §11)

Each chunk lands with the adversarial-review loop, hermetic green + conformance-compile at every commit,
and a mutation-tested delta. Phases are ordered so each is a clean stop and earlier ones de-risk later.

- **Chunk 0 — spec + invariants (this doc).** Land `differential-core.md` + `differential-algebra.md`;
  record I1–I6 spec-tier with their `Lands:` triggers.
- **Chunk 1 — the core + the relation library.** `Probe[O]`, `Check`, `Trial`, `runTrial`, the closed
  set of typed probe builders, and the typed `Cmp` constructors folding `compareSpec` (§3.3 — the
  trust-critical projection refactored into a shared core, `compareSpec` kept internally for the
  not-yet-migrated callers). Encode I1–I4, I6 (the D4 meta-test + the `Probe[O]` type). No family
  migrated yet; a self-test proves a `projectTrial` reproduces a `TestDiffRegions` run byte-for-byte.
- **Chunk 2 — region layer onto the core (subsumes the 3 exceptions).** Re-express `regionRunGens` as
  `Trial`s; fold `$convert`/`$toUUID`/`$toHashedIndexKey`/`$rand` in as registry rows; add the
  `perBackendInvariant` mode; delete the bespoke drivers + their per-family meta-tests. **This is the
  self-contained answer to the original "why bespoke" question** — a valid stopping point.
- **Chunk 3 — single-probe families (class i tail + v).** Migrate the rapid parity differentials
  (`seedAndCompareIn` users: ordering, expr, find/count/distinct, aggregate, stages) and the
  mutation+post-state writes onto `Trial`. Retire `seedAndCompareIn` (it becomes a `findTrial` builder).
- **Chunk 4 — fixed-fixture runners (class iv).** Re-express `payloadExecutor`/`payloadChecker` as the
  table-driven `Trial` family, preserving the hermetic/conformance split and the `RunnerDef` contract.
- **Chunk 5 — `Seq` + stateful families (class iii).** Build `Seq` against rapid's state-machine (§7),
  encode I5; migrate the 9 stateful families (cursors, indexes, `$merge`/`$out`, rename, DDL replies).
  This is the only chunk adding genuinely new surface.
- **Chunk 6 — close-out.** Promote the lasting rationale into `testing.md` (§4/§5/§7 point here); delete
  `differential-algebra.md` (its content promoted) and any superseded helpers; resolve the open
  decisions below into the spec.

## 8. Decisions (settled)

- **D1 — `Seq` encoding** → **rapid SM + enumerated.** rapid's `StateMachine`/`Commands` for genuinely
  *generated* sequences (cursors, write sequences — gives shrinking, the §7-blessed tool); the *fixed*
  matrices (rename 14-state, index scenarios) stay explicit enumerated step-lists. Two idiomatic
  mechanisms sharing one compare/carry plumbing (`seqState` + the per-step `Check` emission). Refined
  against rapid's API at chunk 5.
- **D2 — `compareSpec` fate** → **fold into typed `Cmp` closures** (§3.3). The §5 modes become typed
  constructors per outcome type; `compareSpec` is retired as families migrate; the trust-critical
  projection logic is preserved in a shared core, not rewritten.
- **D3 — cadence** → **checkpoint each chunk.** Implement + adversarial loop + commit + brief report at
  every chunk boundary; the user reviews/redirects between chunks. Rung-3 scope (chunks 1–5) is the goal;
  each chunk is still an independent stop.
- **D4 — I1 enforcement** → **meta-test + allowlist** (§3.3). A hermetic meta-test pins every `Cmp` to
  the §5 constructor set; `perBackendInvariant`/future custom relations are explicit allowlist entries.

## 9. Spec-first collapse-check

`canonical = testing.md §4 (differential primitive), §5 (compare oracle / contract-relevant projection),
§7 (model-based/stateful), §10 (collapse-check); surface.md §8.1/§11.4c (the runner contract this
subsumes). contract = a symmetric dual-backend differential comparing exactly the contract-relevant
projection. mechanism = the typed core Probe[O] (run↔compare linked) + Trial (corpus + []Check) + Seq
(carried-state, via rapid state-machine), with the §5 modes as the compare-relation library.
collapse-check = faithful: not finer (no asymmetry beyond the dialer — the typed core only narrows what
§4's untyped Op/Compare already permitted), not coarser (every §5 mode preserved; the projection
invariant I1 intact), not foreclosing (Seq realizes §7's state-machine contract, so the stateful
families compose additively without a retrofit; chunk 2 is a clean stop, chunk 5 the full collapse).`
