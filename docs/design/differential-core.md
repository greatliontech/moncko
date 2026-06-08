# differential-core — the typed differential core (`internal/bsoncompare` + `internal/mongotest`)

> **Status: spec (authoritative). Implemented (chunks 1–6).** The concrete, typed realization of
> [`testing.md`](testing.md) §4 (the differential primitive), §5 (the compare oracle), and §7
> (model-based/stateful) — unifying every differential in `internal/mongotest` under one shape. Grounded
> in an inventory of every differential in the suite (the recovered shape classes are §6). Code conforms
> to this doc; this doc is a faithful collapse of `testing.md`, not a competing contract.
>
> This design was reached through two abandoned attempts (§10 records them so they are not re-attempted).
> The short version: the comparison relation is **already** closed data (`compareSpec` is a closed enum),
> so I1 needs no seal and no source scan; the only thing worth extracting into its own package is the
> **pure, hermetic compare oracle**; and the carried-state case (cursors) is settled up front so the core
> shape does not foreclose it.

## 1. What this closes

`testing.md` §4 specified *one* differential primitive — "seed both, run Op on both, compare per Compare."
The suite grew ~56 differential family-shapes, and three (`$convert`, `$toHashedIndexKey`, `$rand`) became
**bespoke drivers** because the region driver (`TestDiffRegions`) hardcoded a single shape (one `$project`,
independent corpus + spec). An inventory of all ~56 family-shapes showed the truth: **~84% of all
differentials are one algebra** (`Seed + Probe + Skip`), three already-shipped helpers *were* that algebra
(the find-parity `seedAndCompareIn` — now retired onto `findProbe`, `TestDiffRegions`, `payloadExecutor`),
and the algebra breaks at exactly **one** seam
— **carried state** (9 stateful families, of which only cursors carry a per-backend *handle*).

This core re-states §4's `Op`/`Compare` as typed values so the variation §4 always permitted — *coupling*,
*arity*, *carried state*, *non-equality compare* — is expressible without a bespoke driver, and so the
run↔compare linkage is checked by the compiler. It does **not** introduce a new contract; it makes §4
concrete and type-safe.

The collapse is **total** (completed in chunk 5.8): not only the 3 bespoke drivers but *every* differential
in the suite now runs through the typed core. No test body calls the `compareResults`/`compareX` oracle
directly — each differential is a `move[O]` whose relation is a typed builder (I4 everywhere), so the
run↔compare linkage and the closed compare-spec hold uniformly. The shared `compareResults` survives only
*inside* the relation builders (`findCmp`, `parseError`, the command-/index-/group-set relations) and its
own unit test.

## 2. The algebra (recap; the recovered shape classes are §6)

Four operations over a backend pair generate every differential:

```
Seed(b, coll, corpus)            establish state              = clearColl + insertBoth
move[O]{advance, cmp}            advance EACH backend from     the atomic step (run-and-compare)
                                 its own state → O; compare
Skip                             a step list may be empty      convert deferred cell; rand invalid arm
Seq([]Check)                     ordered steps; the driver     cursors carry a per-backend handle;
                                 threads per-backend state     the others are just Probe sequences
```

A **Probe** is the `move` whose `advance` *ignores* state (identical command on both backends). A
non-stateful **Trial** is a `Seq` whose every step is a Probe. So Trial and Seq are **one** shape — the
carried-state generalization *subsumes* the symmetric case rather than bolting onto it.

## 3. The packages (the separation of concerns)

Three concerns with sharply different dependency footprints; only one separates cleanly into its own
package, and it is the one that is *already* hermetic.

- **`internal/bsoncompare` (hermetic, the one extraction).** The pure §5 compare oracle: the closed
  `compareSpec` mode lattice + `docsEqualBySpec`/`rawCompare`/`docLogicalEqual`/`boundedDoubleApproxEqual`.
  Imports only `bson` + the stdlib (`bytes`/`math`/`strings`) — **no driver, no rapid, no testing**. It is already the only
  non-`conformance` file in this area and is unit-tested in the default hermetic suite. Extracting it is
  *real* separation: the contract-relevant document relation is genuinely independent of backends and
  families. (Optional sibling `internal/bsongen` for the generic value generators — same hermetic
  character; defer unless it earns its keep.)
- **`internal/mongotest` (test-only).** `Backends` + the run helpers (`runFind`/`runAggregate`/… +
  `guardOracle` and the oracle-down latch — see I3), the typed core (`move`/`Check`/`runSeq` + the probe
  and step builders), and the family specs. Imports `bsoncompare`. This stays one (test) package because
  the run machinery is **irreducibly test-bound**: the oracle lifecycle (`TestMain` + testcontainers),
  `rapid`, and the per-operation projection policy all live here.
- **Why not a single "engine" package.** Extracting the run machinery would (a) drag the hermetic compare
  oracle behind the driver + rapid, (b) force MongoDB operator knowledge (`constructedDocPaths*`, which
  parses `$set`/`$project`/…) into the "engine", and (c) need a package-global oracle-down latch. The seal
  it would buy guards a hole that does not exist (I1 is already closed; §10). So the boundary is *compare
  oracle ⊥ test machinery*, not *engine ⊥ specs*.

## 4. The typed core (settled shape)

### 4.1 `Check` / `move[O]` / `runSeq` — proven (a compile-proof mixed a Probe + cursor Steps in one Seq)

```go
// seqState carries ONE backend's handles across a sequence (a cursor id; grows as families need). The
// driver threads TWO — oracle's and moncko's — and never crosses them: invariant I5 is structural (two
// values, by construction).
type seqState struct {
	cursorID int64
}

// move[O] is the UNIVERSAL step: advance each backend from THAT backend's state to an outcome O, then
// compare the two outcomes by cmp. A symmetric Probe is the move whose advance ignores st (identical
// command on both backends — I2); a cursor getMore is the move whose advance reads st.cursorID (a
// different command per backend — the case a "one run, both backends" Probe could not express). The
// fields are unexported, so a trial builds a move only via the typed builders below (§4.2).
type move[O any] struct {
	advance func(t failer, c *mongo.Client, st *seqState) O
	cmp     func(t failer, oracle, moncko O) // produced by a §5 relation builder from a CLOSED compareSpec
}

// Check is the erased move, so one Seq holds steps of differing outcome type O.
type Check interface {
	check(t failer, b backends, oracle, moncko *seqState)
}

func (m move[O]) check(t failer, b backends, os, ms *seqState) {
	t.Helper()
	guardOracle(t) // I3: assert only when the oracle is up — reads the process-wide oracle-down latch (§5 I3)
	m.cmp(t, m.advance(t, b.oracle, os), m.advance(t, b.moncko, ms))
}

// runSeq is the SINGLE driver for both the symmetric and carried-state cases: seed the corpus once, then
// thread two per-backend states through the steps. A non-stateful Trial is the case where every step's
// advance ignores state.
func runSeq(t *rapid.T, b backends, coll string, corpus []bson.Raw, steps []Check) {
	clearColl(t, b, coll)
	if len(corpus) > 0 {
		insertBoth(t, b, coll, corpus)
	}
	var oracle, moncko seqState
	for _, s := range steps {
		s.check(t, b, &oracle, &moncko)
	}
}
```

A `Seq` is produced as data by a closure (so the corpus draw and the step draws share one `*rapid.T` —
coupling and skip are free): `func(t *rapid.T, coll string) (corpus []bson.Raw, steps []Check)`.

### 4.2 The compare relations — closed `compareSpec`, typed builders (I1 + I4)

The §5 modes stay a **closed enum** (`bsoncompare.Spec`), *not* a closure and *not* a sealed interface.
**I1 is structural by closure of the enum**: a trial cannot express an ad-hoc comparison because the
framework's compare entry points (`compareResults`, the builders) accept only a `bsoncompare.Spec`, whose
modes are a fixed `iota` set — adding a relaxation means adding an enum value + its documented
non-contract, exactly as visible as any other API change. (Go cannot prevent a determined author from
writing `bytes.Equal` inline in a trial; no single-package design can, and the suite never did. That is
the baseline, unchanged. What I1 guarantees is that *the framework offers no ad-hoc-comparator seam* — and
the closed enum already delivers that. §10 records why the seal that tried to "improve" on this was a
non-fix.)

**I4 is the typed builders.** Each builder ties a run's output type to its relation's input type:

```go
// findResult relations (the doc-bearing §5 modes) — compareResults stays in mongotest (it is findResult-
// bound), delegating the document relation to bsoncompare.DocsEqual/SeqEqual. findCmp wraps it from a closed
// bsoncompare.Spec; parseError composes it with a per-backend expected-code ground truth (both reject).
func findCmp(spec bsoncompare.Spec) func(t failer, o, m findResult)
func parseError(expected int32) func(t failer, o, m findResult)

// aggProbe ties an aggregate (→ findResult) to a findResult relation. A command relation here is a COMPILE
// error (I4). aggProbe CANNOT inject the tiebreak — the sort's position depends on the pipeline's stages (a
// $group must sort AFTER it) — so for an ordered spec the CALLER's pipeline must impose a total sort
// (projectPipeline does); only findProbe injects (its sort is unambiguous). The per-probe constructed-path
// policy (§4.4) rides the spec (spec.WithConstructed). (I6)
func aggProbe(coll string, pipeline bson.A, spec bsoncompare.Spec) Check
func findProbe(coll string, filter, sort bson.D, spec bsoncompare.Spec) Check

// command-outcome relations — a command's outcome is the (reply, code, ok) envelope the findResult arm
// cannot express. They are NAMED closed relations over cmdOutcome (NOT bsoncompare.Spec values): the
// reply-DOCUMENT part, where a mode needs one, delegates to a closed bsoncompare.Spec, while the OK/code
// envelope and moncko's loud-code policy stay in the test machinery (the §3 boundary). A findResult relation
// on a command probe is a COMPILE error (I4). Likewise the name-set relations over nameSetOutcome, where
// only the projected name set is contractual (listCollections/listDatabases — the full reply docs differ).
func cmdReply(spec bsoncompare.Spec) func(t failer, o, m cmdOutcome) // parity + on-success reply by spec
func compareCmdBothOK / compareCmdBothReject / compareCmdOracleOKMonckoUnsupported func(failer, o, m cmdOutcome)
func nameSetEquals(want []string) / nameSetContains(must []string, absent string) func(failer, o, m nameSetOutcome)
// ... one named relation + probe per (run verb × outcome type); the verb set is closed (§2).
```

| §5 mode (`testing.md` §5) | realization |
|---|---|
| `byteExact` | `bsoncompare.ByteExact()` |
| `logicalOrdered` / `logicalSet` | `bsoncompare.Logical()` / `LogicalSet()` |
| `boundedDoubleApprox` | `bsoncompare.BoundedDouble(paths…)` |
| `commandOutcome` / `errorCode` | named `cmdOutcome` relations (`cmdReply(spec)`, `compareCmdBothOK`, the parity+code projection); reply-doc rides a closed `bsoncompare.Spec` |
| `oracleOKMonckoUnsupported` / both-reject | `compareCmdOracleOKMonckoUnsupported` / `compareCmdBothReject` (the loud-code policy is test-machinery, not bsoncompare) |
| name-set (listCollections/listDatabases) | `nameSetEquals(want)` / `nameSetContains(must, absent)` over `nameSetOutcome` |

(`testing.md` §5 `shape` is **not** realized: no class-iv runner needed per-field type/constraint comparison — the reply-subset cases, e.g. `drop`, are byte-stable and use `ByteExact` — so `bsoncompare.Shape` was not built.)

**`propertyCheck(pred)` — the one non-equality compare** (realizes `testing.md` §5 `property`)**.** `$rand`/`$sample` are non-deterministic: the
backends do not match each other; each must independently satisfy a property (value ∈ [0,1), the right
cardinality). `propertyCheck(pred func(t failer, label string, out O))` is a named builder whose `cmp`
runs `pred` on each backend's outcome — the single sanctioned predicate-bearing relation. It is named and
justified, not an open hatch. (And `$rand`'s *validity* branch — valid input → property; invalid input →
cross-backend `Code()` equality — is a property of the **Trial**, which is a closure that branches on the
drawn input and returns the appropriate `Check`; it is not one relation, and the trial-as-data shape
expresses it directly.)

### 4.3 Carried state — `Seq` (realizes `testing.md` §7)

The 9 stateful families:
- **Identical-command (8 of 9): indexes, `$merge`/`$out`, rename, the DDL replies, dropDatabase.** These
  issue the *same* command on both backends and mutate the *shared* server-side collection/db state in
  lockstep. They are simply **Probe sequences** — `runSeq` with steps whose `advance` ignores `seqState`.
  No per-backend handle.
- **Per-backend handle (1 of 9): cursors (`find`→`getMore`→`killCursors`).** `getMore` needs *each
  backend's own* server-generated cursor id. The step's `advance` reads/writes `st.cursorID` — a different
  command per backend, structurally identical logic. The cursor id is per-backend and **never compared**
  (it is envelope, non-contractual). This is the case `Probe[O]`'s "one Run, both backends" could not
  express, and the `move[O]`-with-`seqState` shape does (proven, §4.1).

`testing.md` §7's "rapid state-machine" is the *generator* of step sequences for the genuinely-generated
cases (cursor open/drain/kill, write sequences); the *fixed* matrices (the 14-state rename, the index
scenarios) are enumerated step lists. Both are `[]Check` over one `runSeq` — the state-machine is one way
to produce the sequence, not a second driver. `seqState` starts as `{cursorID}` and grows per family; if a
family ever needs a richer carried type, the `Seq` generalizes to `Seq[S]` over the state type (the shape
admits it — `move`/`check` are already parameterized by the per-backend `*seqState`).

### 4.4 Projection policy — `constructedDocPaths` is supplied per probe, not derived by the engine

Today `runAggregate` parses the pipeline (`$set`/`$project`/`$replaceRoot`/`$replaceWith`) to compute which
document paths are *server-constructed* (so byte field-order on them is a documented non-contract). That is
**MongoDB operator knowledge** and must not live in the run helper as `$`-operator dispatch. Instead the
**builder/family supplies the constructed-path set per probe** (the spec knows the stage it built), and the
run helper takes it as data. `bsoncompare.DocsEqual`/`SeqEqual` consume the path set (carried on the `Spec`);
they never inspect an operator.
This keeps operator knowledge in the family specs and the compare oracle operator-agnostic — the boundary
the package split (§3) depends on.

## 5. Project invariants (the correctness contract)

Each invariant's `Lands:` is the chunk that first enables its enforcement. As of chunk 5: **all six (I1–I6)
are enforced.** The typed core + every arm landed through chunk 4 with its oracle-free self-tests: the closed
`bsoncompare.Spec`/`propertyCheck` relations + the `move[O]`/Probe shape + the `_id` tiebreak (chunks 1–2),
then the command-outcome arm (`cmdOutcome` + `cmdReply`/`compareCmdBothOK`/`compareCmdBothReject`/
`compareCmdOracleOKMonckoUnsupported`), the name-set relations, and `parseError` (chunk 4) — so I1's
no-ad-hoc-comparator and I4's typed linkage hold across the whole class-iv command surface. **I5**'s
two-`seqState` provenance is structural in `runSeq`, and its carried-state consumers — the cursors — landed
in chunk 5 (`cursorOpenProbe` stores each backend's own cursor id, `getMoreBatchProbe`/`getMoreErrorProbe`
read it; pinned by `TestSeqCarriesCursorID`). **I3**'s protection is enforced (`guardOracle` gates every
verdict); its oracle-down latch is a **process-wide package global** — the correct home for a process-wide
shared oracle (see I3; the chunk-5 plan to move it onto per-test `Backends` was dropped as a regression).

- **I1 — contract-relevant projection** *(clause-explicit, §5)*. A divergence is reported iff the
  contract-relevant projection differs — no more, no less. *violation:* byte-comparing a server-constructed
  field (false divergence) **or** a relaxation hiding a real value difference. *enforce:* the §5 relations
  are a **closed `compareSpec` enum** in `bsoncompare`; the framework's compare entry points accept only a
  `Spec`; a new relaxation is a new enum value + its documented non-contract. **Lands: chunk 1.**
- **I2 — symmetric execution** *(clause-explicit, §3/§4)*. A Probe's `advance` ignores `seqState` → an
  identical command on both backends; a carried Step differs only by *each backend's own* handle. The only
  asymmetry is the dialer + per-backend handles, never the logic (one `advance` function). **Lands: ch.1.**
- **I3 — infrastructure boundary** *(entailed)*. A verdict is asserted only when both backends genuinely
  replied. *enforce:* `guardOracle` rides `move.check` and the run helpers — the core gates every verdict on
  oracle-up (`move.check` calls `guardOracle` before any `cmp`). The oracle-down latch (`oracleDown
  atomic.Bool`) is a **process-wide package global, and that is the correct home**: there is exactly one
  oracle container per process (via `TestMain`, never reset), while `backends` is **per-test** (a fresh
  oracle client per `dialBackends`, ~111 instances). A process-wide global latches once on the first
  infrastructure error, and every later test's `guardOracle` then aborts in ~0 time; a per-`backends` latch
  would re-discover a dead oracle once per test (~5s server-selection each, ~111×), reintroducing exactly the
  stacked timeouts the latch exists to prevent. I3's *enforcement* is invariant to the latch's home (the
  global gates every verdict either way), so moving it onto per-test `backends` would regress cross-test
  fast-fail with **no** enforcement gain. The earlier plan to "cut the latch onto `Backends` in chunk 5" rested
  on a flawed premise (`backends` ≠ the oracle session) and is **dropped**; the global stays.
  **Enforced (chunk 1; the global is the correct home).**
- **I4 — run↔compare type linkage** *(entailed; the structural win)*. A probe's run-output type *is* its
  compare-input type. *enforce:* `move[O]` + the typed builders (`aggProbe` → `findResult`); a mismatched
  `O` is a **compile error**. **Lands: ch.1.**
- **I5 — carried-state provenance** *(entailed, §7)*. In a `Seq`, a step's input comes only from *its own
  backend's* prior steps. *enforce:* `runSeq` threads **two separate `seqState` values**; an `advance`
  receives only its backend's state — crossing is unrepresentable. **Lands: the carried-state chunk.**
- **I6 — total-sort discipline** *(clause-explicit, §9)*. Any order-comparing probe imposes a unique
  tiebreak. *enforce:* `findProbe` injects a trailing `_id:1`; `aggProbe` cannot (the sort's position
  depends on the pipeline), so an ordered-spec caller must impose a total sort in its pipeline
  (`projectPipeline` does, leading `$sort{_id:1}` before an order-preserving `$project`). **Lands: chunk 1.**

## 6. Family → core mapping (the migration target)

| Class (recovered from the suite inventory) | Count | Lowering |
|---|---|---|
| (i) single-probe independent | ~30 | `Seq` of one Probe via a `projectTrial`/`findTrial` builder (this is `TestDiffRegions` today) |
| (ii) coupled / multi-arm | 3 | a Trial closure — convert draws `in` once (coupling); hashed returns 2 Probes; rand branches + `propertyCheck` |
| (iv) fixed-fixture (payload runners) | 13 | a Trial whose corpus+steps are table-driven, run via `runChecks` over the bespoke fixture — migrated in chunk 4 (see the carve note below) |
| (v) mutation + post-state | 4 | a Seq of 2 Probes (reply + `runFindAllByID`) — no carry |
| (iii) stateful sequence | 9 | a `Seq` — 8 are Probe sequences; cursors carry `seqState.cursorID` |

The 3 bespoke region drivers and `$rand` collapse into class (ii)/(iii): **zero exiles.**

**Chunk-4 carve (refined during implementation).** Of the 13 class-(iv) runners, chunk 4 migrated **10** onto
the command-outcome / name-set / `parseError` arms via `runChecks` — failLoud, bothReject, lenient, create,
rename, drop, listCollections, listDatabases, and stage/metaParseError. **3 deferred to chunk 5:**
`dropDatabaseOutcome` (its post-state is a cross-database collection-count, a class-(iii) stateful-family
concern, not the command-reply model) and the two cursor-carried runners `cursorBatch` and `commandError`
(their getMore arms read each backend's own server cursor id — the `seqState.cursorID` carried-handle case).
The structural seam is **carried handle / cross-resource state**, not operation name: the §4.3 prose grouped
"the DDL replies, dropDatabase, rename" together, but rename/create/drop are single-command reply differentials
with no carried state (chunk 4), while dropDatabase's cross-db post-state and the cursors are class (iii). All
three deferred runners landed in chunk 5: the two cursor runners as a `seqState.cursorID` Seq (5.2), and
`dropDatabaseOutcome` as a `cmdParityProbe` plus the cross-db post-state read via `findProbeOnDB` (5.4).

## 7. Migration plan (chunked; checkpoint each — decision D3)

- **Chunk 0 — spec + invariants (this doc).** Land `differential-core.md` and the exploration spike that
  grounded it (the empirical inventory + seam bake-off; its findings are promoted into §2/§6 and §8/§10, and
  the spike was deleted in chunk 6).
- **Chunk 1 — `bsoncompare` + the typed core.** Extract `internal/bsoncompare` (the pure compare oracle;
  re-point `compareSpec`/`docsEqualBySpec` usages — hermetic, behavior-preserving, suite green). Add the
  `move`/`Check`/`runSeq` core + the `findResult` probe builders in `mongotest` (cmp from a closed
  `bsoncompare.Spec`; I6 tiebreak). I3's protection already holds — `move.check` gates every verdict via
  `guardOracle`; the latch-*home* upgrade onto `Backends` re-sequences to chunk 5 (see §5 I3). Make
  `constructedDocPaths` a per-probe argument (I1/§4.4). Encode I1, I2, I4, I6 (tests + `move[O]`); I3 stays
  enforced via `guardOracle`. Self-test: a `projectTrial` reproduces a `TestDiffRegions` run byte-for-byte.
- **Chunk 2 — region layer onto the core (subsumes the 3 exceptions + `$rand`).** Re-express
  `regionRunGens` as Trials; fold `$convert`/`$toUUID`/`$toHashedIndexKey` (Trials) and `$rand`
  (`propertyCheck` + a branching Trial) in; delete the bespoke drivers + their per-family meta-tests. A
  self-contained stopping point.
- **Chunk 3 — single-probe families (class i tail + v).** Migrate the rapid parity differentials and the
  mutation+post-state writes onto Trials; retire `seedAndCompareIn` (it becomes a `findTrial`).
- **Chunk 4 — fixed-fixture runners (class iv). _Done._** Re-expressed `payloadExecutor`/`payloadChecker` as
  the table-driven Trial family over `runChecks`, preserving the hermetic/conformance split + the `RunnerDef`
  contract. Built the command-outcome arm (`cmdOutcome` + the named relations) + the name-set relations +
  `parseError`, and migrated 10 of the 13 runners; `dropDatabaseOutcome` + the 2 cursor runners deferred to
  chunk 5 (the §6 carve note).
- **Chunk 5 — carried state (class iii). _Done._** Migrated every identical-command stateful family onto Probe
  sequences over `runChecks`/`runSeq`:
  - **5.2 — cursors** (find→getMore) as a `seqState.cursorID` Seq: `cursorOpenProbe` carries each backend's own
    server cursor id, `getMoreBatchProbe`/`getMoreErrorProbe` read it back (I5, pinned by
    `TestSeqCarriesCursorID`); this absorbed the two cursor-carried class-(iv) runners (`cursorBatch`,
    `commandError`) deferred from chunk 4.
  - **5.3 — I3.** The chunk-4-era plan to cut the oracle-down latch onto `Backends` is **dropped** — the
    process-wide package global is the correct home (a per-test `backends` latch regresses cross-test fast-fail
    with no I3-enforcement gain; see §5 I3).
  - **5.4 — `dropDatabaseOutcome`** (the third chunk-4 deferral): a `cmdParityProbe` (success/failure + code
    parity, reply non-contractual) over the cross-database seed, with the empty post-state read back via the
    db-parameterized `findProbeOnDB`.
  - **5.5 — the index DDL families** (`TestDiffIndexes`/`UniqueIndexes`/`PartialIndexes`/`Hint`;
    `NumericIndexPath` was already a `findProbe` Seq): a new index arm (`createIndexesProbe`/`listIndexesProbe`/
    `dropIndexesProbe` over closed projected-outcome relations) plus the `insertProbe`/`deleteProbe`/
    `findHintProbe`/`aggCmdProbe` write/hint probes. (A vacuous-assertion bug in the partial-index membership
    scenario, pre-existing and surfaced during the migration, was fixed in the same chunk.)
  - **5.6 — `$out`/`$merge`** (class v: mutation + post-state): the write stage via `aggCmdProbe`, the target
    read back via `collectionByIDProbe` (`aggProbe` with a leading `$sort{_id:1}`, Logical), the `$merge` 'on'
    index via `createIndexesProbe`.
  - **5.7 — close-out.** Recorded the full stateful-family collapse in `testing.md`: every class-(iii) family
    is a `Seq` over `runChecks`/`runSeq`, and the §6 mapping is fully realized.
- **Chunk 5.8 — full imperative-tail collapse (scope extension; user-requested). _Done._** Chunks 2–5
  migrated the bespoke drivers and the class (i)–(v) *families*; a robust package-wide scan then found a tail
  of **standalone imperative differentials** — individual tests (and their non-`Test` helpers) that called the
  shared `compareResults`/`compareX` oracle directly rather than through a bespoke driver, so they were outside
  the §6 family inventory. To make I4 total (no differential routes around the core), all were migrated onto the
  typed core in seven reviewed slices (window/group, aggregate-reshape, pipeline-stages, update/projection,
  command-CRUD, update-composites, and the scattered expr/query/expr-errors tail). New vocabulary added along
  the way: `graphLookupProbe` (per-backend closure-array normalization), `findProjProbe`, `fieldTypeProbe`,
  `updateCheckedProbe`/`findCheckedProbe` (the update/find twins of `aggCmdCheckedProbe`), and
  `findBothFailProbe` (both-reject with a data-dependent code). The imperative post-state helper
  `compareFindAllByID` and the one-use `withSeededColl` were promoted onto `findProbe`/`runSeq` and deleted.
  Two latent defects surfaced and were fixed in-band: a vacuous partial-index assertion (5.5, its own commit)
  and a `TestDiffGroupSetMergeRapid` partial-migration the original `func Test` scan had masked. End state:
  **zero imperative two-runner compare sites in the suite.**
- **Chunk 6 — close-out. _Done._** Promoted the lasting rationale into `testing.md` (the core *is* the §4/§5/§7
  realization, and the collapse is total); updated `architecture.md`'s package graph for `bsoncompare`; made
  this doc self-contained (the shape classes live in §6, the algebra in §2) and deleted the exploration spike
  that grounded chunk 0 — its findings are promoted here and into §8/§10; git holds the file.

## 8. Decisions (settled)

- **D1 — carried state** → **one `move`/`seqState` shape; rapid generates the sequences, fixed matrices are
  enumerated.** Settled up front (§4.3, proven §4.1) so the core shape does not foreclose it.
- **D2 — relations** → **keep `compareSpec` as a closed enum (in `bsoncompare`); type the builders for I4.**
  *Reversed from the earlier "fold into typed `Cmp` closures":* the fold manufactured an ad-hoc-comparator
  hole that the closed enum does not have (§10).
- **D3 — cadence** → **checkpoint each chunk** (implement + adversarial loop + commit + report; the user
  reviews between).
- **D4 — I1 enforcement** → **the closed `compareSpec` enum + `bsoncompare` ownership.** *Reversed from the
  earlier "meta-test/allowlist" and the "sealed package":* no source scan, no separate engine package —
  both guarded a non-hole at real cost (§10).
- **D5 — package boundary** → **extract only the hermetic compare oracle (`bsoncompare`); keep the run
  machinery + core + families in `mongotest`.** The boundary is *compare oracle ⊥ test machinery* (§3).
- **D6 — projection policy** → **the constructed-doc-paths set is supplied per probe by the family**, not
  derived by the run helper inspecting `$`-operators (§4.4).
- **D7 — outcome structs** → **keep fields package-private to `mongotest`, no exported accessors.** I4 comes
  from `move[O]`, not field privacy; accessors mainly inconvenience the comparator's own unit tests.

## 9. Spec-first collapse-check

`canonical = testing.md §4 (differential primitive), §5 (compare oracle / contract-relevant projection),
§7 (model-based/stateful); surface.md §8.1/§11.4c (the runner contract this subsumes). contract = a
symmetric dual-backend differential comparing exactly the contract-relevant projection. mechanism = a
hermetic compare-oracle package (bsoncompare, closed compareSpec) + a typed core in mongotest (move[O] over
per-backend seqState, run by runSeq; Probe = state-ignoring move, carried Step = state-using move; relations
are typed builders over the closed compareSpec). collapse-check = faithful: not finer (no asymmetry beyond
the dialer + each backend's own handles — I2; no capability the untyped §4 Op/Compare lacked, only narrower
types), not coarser (every §5 mode preserved as a closed compareSpec; I1 intact), not foreclosing (the
carried-state shape is settled and proven up front — §4.1/§4.3 — so cursors compose without a retrofit).`

## 10. Abandoned approaches (recorded so they are not re-attempted)

- **(a) Fold `compareSpec` into typed `Cmp` closures, same-package, + a `go/ast` scan to enforce I1.**
  Abandoned. `compareSpec` is *already* a closed enum, so I1 is *already* structural; the fold replaced
  closed data with an open closure, manufacturing an ad-hoc-comparator hole, then a source scan tried to
  re-forbid what the types now allowed. The scan was an escape hatch enforcing a guarantee no single-package
  design can or ever did make (a trial can always write `bytes.Equal`).
- **(b) A sealed `internal/diffcore` "engine" package** (Cmp's `relate` unexported across the boundary, so
  `mongotest` cannot forge a relation). The seal *worked* (compile-proven) but guarded the same non-hole as
  (a), at real cost confirmed in the tree: it forced operator knowledge (`constructedDocPaths*`) into the
  engine or stranded `runAggregate` outside it; welded the hermetic compare oracle to the driver + rapid;
  required a package-global oracle-down latch; and its `Probe[O]` ("one Run, both backends") **foreclosed**
  the carried-state cursor case. The corrected design (this doc) keeps the closed enum (I1), types the
  builders (I4), extracts only the genuinely-hermetic oracle (separation), and settles carried state up
  front (no foreclosure). Git holds both prototypes.
