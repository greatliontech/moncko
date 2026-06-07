# Catalogue surface totality — declared atoms with no guarantee row

Lands: when the catalogue is made a total guarantee function (every dispatched atom carries an attributed
guarantee row) and the `TestSurfaceFamiliesAreTotal` enforcement net (below) is added green

## The finding

`docs/design/surface.md` §3.1 says the surface is a **total guarantee function over the input space** —
every implemented atom carries a declared guarantee, and "unsupported is a region whose guarantee is loud"
(§12.2). In practice the catalogue is **far from total**: most declared atoms are *dispatched* (the family
binds or recognizes them) but carry **no guarantee row**, so they are tested only as incidental nodes of
broad differentials (or, for unimplemented ones, not declared loud at all) rather than *attributed* on the
catalogue surface. A census over the dispatch families (each family's `surface.Registry` — `Names`/`Unbound`/`Guarantees`)
splits the 190 bare declared atoms into the two sub-classes:

| family | total | bound | implemented-bare | unimplemented-bare |
|---|---|---|---|---|
| command | 49 | 49 | ~~30~~ **0** (DONE; was really 8, not 30 — the census predated the option-row work) | ~~0~~ **0** (DONE; was really 11 — every command is Bound, so unimplemented = a stub handler, not unbound) |
| query-path | 46 | 21 | ~~21~~ **0** (DONE) | ~~24~~ **0** (DONE) |
| query-pathless | 22 | 5 | ~~5~~ **0** (DONE) | ~~15~~ **0** (DONE) |
| stage | 83 | 28 | ~~24~~ **0** (DONE) | ~~53~~ **0** (DONE; really 55: 8 failLoud + 47 bothReject) |
| expr | 160 | 140 | **0** | ~~18~~ **0** (DONE) |
| **total** | | | **0 left — ALL FAMILIES TOTAL** | **0 left — ALL FAMILIES TOTAL** |

**ALL FIVE DISPATCH FAMILIES ARE §3.1-TOTAL.** The global acceptance net `TestSurfaceFamiliesAreTotal`
(internal/mongotest/surface_families_total_test.go) is green — every declared atom of every family carries an
attributed guarantee row. The remaining work is the **issue close-out** (Issue triage close-out gate): promote
the lasting rationale below into `docs/design/surface.md` (§3.1 the totality property + the EvidenceXTree/
Differential/failLoud/bothReject attribution mechanisms; §8/§12 the totality net), retarget the
`docs/issues/catalogue-surface-totality.md` cites in the catalogue/test files to the promoted §sections (the
No-cite invariant — production/spec cite only kept-current artifacts), then delete this issue + its README
entry. That sweep is wrap-aware (a `docs/issues/<file>.md` ref hyphen-wraps across comment-continuation lines)
and touches many files — do it as its own focused pass.

**Expr family is TOTAL** (pilot landed): the 12 client-facing unimplemented ops attributed via failLoud
(oracle-OK/moncko-loud) and the 6 internal-only via the bothReject runner; `TestExprSurfaceIsTotal`
enforces it.

**Query family is now TOTAL** (path + pathless): sub-class 1 (the 21 path + 5 pathless implemented ops)
attributed via the new evidence-mapped **EvidenceQueryTree** "matcher tree" runner — the matcher analogue of
EvidenceExprTree, byteExact/cursorReply, evidenced by the genFilter find differential (TestDiffFindRapid),
with a `genFilterOps`-mirror membership test (genFilter widened to emit `$comment`). Sub-class 2 (the 39
unimplemented ops) split by an oracle probe under the *seeded* fixture scenario: 36 failLoud (incl. all geo
and — confirming the §3.1 lesson again — most `$_internal*` match ops, which mongod ACCEPTS) and 3 bothReject
($_internalEqHash, $_internalPath, $_internalSchemaBinDataEncryptedType, which mongod rejects). The geo-near
($geoNear/$near/$nearSphere) and $text ops need an index, created oracle-side by the new
failLoudSetupGeoIndex/failLoudSetupTextIndex setup modes. `TestQuerySurfaceIsTotal` enforces it. (Also
tightened EvidenceExprTree's compare to byteExact to match its evidence, unifying the two tree runners.)

**Command family is now TOTAL.** Commands differ structurally: every command is *Bound*, so "unimplemented"
is a **stub handler returning 115** (command/unimplemented.go), not an unbound slot. Sub-class 2 (the 11
stubs): probed → 7 failLoud + 4 bothReject (the Atlas search-index commands, which mongod rejects 31082 on a
standalone); EvidenceBothReject's placement widened to commandError. Sub-class 1 (the 8 real impls): a new
evidence-mapped **EvidenceCommandDifferential** runner attributes each command atom to the broad differential
that already exercises its reply — there is **no genXOps generator mirror** for commands (the membership is a
hand-mapped command→test(s) cite list, thinner than expr/query but non-vacuous because a named command
differential cannot stop issuing its command). 4 commands cite existing rapid suites (aggregate/update/
findAndModify/createIndexes); the other 4 (endSessions/buildInfo/killCursors/getMore) get curated reply tests
(`TestDiffCommandReplies`). moncko's buildInfo now reports the emulated 8.0.23 (the version is a minimal
subset, so its row is the "version reporting" region, not full byteExact). `TestCommandSurfaceIsTotal`
enforces it — and must **lower-case** row names (command rows mix wire-named reply/differential rows and
display-named failLoud rows; wire == ToLower(display)).

So **80 implemented-bare** (sub-class 1: working, differential-tested, unattributed) and **110
unimplemented-bare** (sub-class 2: recognized-but-unimplemented, no loud row). The implemented expr surface
is already total (0). `surface.Bind` enforces binding ⊆ declaration; nothing enforces the converse (a
declared/bound atom carries a row), which is why this gap is silent. The expr **combinator/`$rand`** slice
was closed (commit `refactor(surface): attribute the combinator + $rand expr atoms on the catalogue (§3.1)`):
EvidenceExprTree (broad-tree-covered) and EvidenceExprRand (non-deterministic contract) are the pattern for
attributing "covered by a broad differential, not an operand-kind region" atoms.

The implemented-bare set (sub-class 1, the attribution work):
- **command (30):** aggregate, update, findandmodify, getmore, getlog, getparameter, killcursors,
  killsessions, listcommands, createindexes, collstats, dbstats, datasize, compact, reindex, mapreduce,
  buildinfo, hostinfo, serverstatus, … (every implemented command — all bound, none row-attributed)
- **query-path (21):** $eq $ne $gt $gte $lt $lte $in $nin $all $exists $type $size $mod $regex $options
  $elemMatch $not $bitsAllSet $bitsAllClear $bitsAnySet $bitsAnyClear
- **query-pathless (5):** $and $or $nor $expr $comment
- **stage (24):** $match $group $unwind $lookup $graphLookup $bucket $bucketAuto $facet $sample $redact
  $unionWith $addFields $set $unset $count $limit $skip $sortByCount $replaceRoot $replaceWith $documents
  $fill $densify $setWindowFields

## Two sub-classes

1. **Implemented-but-unattributed** — bound atoms exercised by a broad differential but with no row: e.g.
   stages `$unwind`/`$set`/`$unionWith`/`$skip`/`$sortByCount`/… (covered by `TestDiffUnwindRapid`/
   `TestDiffUnionWithRapid`/the aggregate-shape tests), the query path/pathless operators, and command
   options. Each needs a guarantee row bound to its existing differential — the EvidenceExprTree precedent
   generalizes (a per-family "differential-covered" runner, evidence-mapped like exprParity), or the atom
   gets a proper region/payload row.
2. **Unimplemented-without-a-loud-row** — recognized-but-unimplemented atoms that dispatch to loud 115 but
   declare no row. Probing the oracle (per the expr pilot) splits them by what mongod returns to a client:
   - **2a — client-facing** (mongod implements them, e.g. `$avg`/`$median`/`$dateFromString`): the oracle
     *succeeds* while moncko loud-fails → **EvidenceFailLoud** (`CompareOracleOKMonckoUnsupported`), a row +
     a per-atom payload fixture (`failLoudUnimplementedExprFixtures` is the template).
   - **2b — internal-only** (`$_internal*`): the oracle *rejects* with its own code (e.g. `$_internalSortKey`
     → 5491300), moncko loud-fails (115). NOT exempt (an earlier mistaken framing) — both reject. Attributed
     via the new **EvidenceBothReject** runner (`CompareBothReject`): verifies both reject, pins moncko's loud
     code, does not match the oracle's (`bothRejectExprFixtures` is the template).

## Enforcement net (the acceptance criterion)

Add this once the families are total; it is the converse of `surface.Bind` and prevents recurrence:

```go
func TestSurfaceFamiliesAreTotal(t *testing.T) {
	families := map[string]surface.FamilyCatalogue{
		"command": catalogue.Commands(), "query-path": catalogue.PathOps(),
		"query-pathless": catalogue.PathlessOps(), "expr": catalogue.Expressions(), "stage": catalogue.Stages(),
	}
	for fam, fc := range families {
		withRows := map[string]bool{}
		for _, row := range fc.Guarantees() {
			withRows[row.Atom.Name] = true
		}
		for _, name := range fc.Names() {
			if !withRows[name] {
				t.Errorf("%s atom %q is declared but carries no guarantee row (bare)", fam, name)
			}
		}
	}
}
```

## Resolution

Attribute every dispatched atom (sub-class 1 via differential-covered runners or proper region/payload rows;
sub-class 2 via failLoud rows from `unimplementedGuarantees`), then land `TestSurfaceFamiliesAreTotal` green;
promote the lasting rationale into `docs/design/surface.md` §3.1/§12 and delete this issue. Composes with the
generic-region-driver and region-outcome-split chunks (the expr-region machinery) but is broader — it spans
all five dispatch families and the unimplemented-loud-row gap, so it is its own track. A ratchet variant (an
allowlist of the current bare atoms that may only shrink) is an option if incremental landing is preferred
over a single sweep.

## Handoff — how to continue (delete with this issue)

**Recommended next step:** the **issue close-out** (above) — all five families are total. The per-family
mechanisms are all landed; nothing of the attribution remains. expr, query, command, and stage are done.

### DESIGN QUESTION (sub-class 1 — FULLY RESOLVED across all families)
`EvidenceExprTree` / `EvidenceQueryTree` work because `genExpr` / `genFilter` have an **inspectable operator
set** (the `genExprControlOps` / `genFilterOps` mirror), so a membership meta-test pins that the differential
exercises each declared atom. **Resolution adopted (query):** where a family has a single inspectable broad
generator, give it a per-family evidence-mapped tree runner + a hand-kept `genXOps` mirror + a membership
test (the EvidenceExprTree template ports verbatim) — **per-family runner now; a generic one is premature
until all families are total** (the user's call: see `generic-region-driver.md`, which is the home for that
generalization). The decisions (a)/(b)/(c) collapse to: (a) per-family runner; (b) the `genXOps` mirror +
membership test; (c) thin differential-covered row by default (a *proper* region/payload row only where a
real value surface exists — decided per-atom).

**Command resolved it without a generator:** commands have no single inspectable generator, so the
EvidenceCommandDifferential row carries a **hand-mapped command→test(s) cite list** (no membership mirror).
That is the accepted thin-tier form when no generator exists — non-vacuous because a named command
differential cannot stop issuing its command, with curated reply tests (`TestDiffCommandReplies`) for the
commands lacking a broad differential. **The one residual weakness:** the cite is a free STRING checked only
for non-emptiness, so a future test rename silently orphans the row (a follow-up could resolve cites to
registered test symbols — surfaced as a spec-amend candidate, repo-wide, not blocking).

**Still open for stage:** stage has **per-stage generators for ~15 stages, incidental coverage for the rest**
($match/$limit/$skip/$setWindowFields/$fill/$densify). Decide per the command precedent: a curated reply/
shape test or a differential cite for each implemented stage (sub-class 1), and an oracle probe →
failLoud/bothReject for the 53 unimplemented stages (sub-class 2) — most are internal `$_internal*`/Atlas
stages the oracle likely rejects. The §3.1 region machinery already covers the *parity* of the implemented
stages' output; sub-class 1 here is the **stage-atom** attribution, like the command atoms.

### Per-family workflow (the established loop)
1. **Census** the family with a TEMPORARY test in the family pkg (delete after): registries are
   `stagesRegistry()` / `expressionRegistry()` / `pathRegistry()`+`pathlessRegistry()` (internal/query) /
   `commandRegistry` (internal/command var); `Registry.Names()` (declared), `.Unbound()` (declared-unbound =
   unimplemented), `.Guarantees()` (rows). implemented-bare = bound∧no-rows; unimplemented-bare = unbound∧no-rows.
2. **sub-class 2** — PROBE the oracle with a temporary `//go:build conformance` `zz_*` test (send each
   unimplemented atom minimally, log oracle/moncko `failed`+`code`; delete after). Split: oracle-OK →
   **failLoud**; oracle-rejects → **bothReject**. Add rows (catalogue `unimplementedGuarantees` / the family's
   unimplemented path) + fixtures + wire evidence (an `addXFixtureEvidence` call inside `surfaceEvidence()`) +
   register the checker (surface_checkers_test.go) AND executor (surface_executors_test.go).
3. **sub-class 1** — the differential-covered mechanism (per the design decision).
4. Build + hermetic + `go vet` + conformance-compile.
5. Run new executors' conformance in the **background** (`-run 'TestDiffSurfaceGuarantees/<runner>'`).
6. Mutation-test new mechanisms (e.g. point a both-reject fixture at an implemented op → must fail).
7. Per-family totality passes; commit; update this doc.
8. After ALL families: replace per-family totality tests with the global `TestSurfaceFamiliesAreTotal` (body
   above), land green, then delete this issue (promote rationale to `surface.md`).

### Key files
- `internal/catalogue/{catalogue.go (failLoud/failLoudAt/bothReject helpers; Guarantees() aggregates all
  families), expr.go (unimplementedGuarantees switch), command.go, stages.go, query.go}`
- `internal/surface/surface.go` (Runners RunnerDef map; Compare/Expectation/Oracle enums;
  EvidenceExprTree/ExprRand/BothReject; CompareNonDeterministic/CompareBothReject; Row/RowAt)
- `internal/mongotest/surface_test.go` (`surfaceEvidence()` — wire per-family evidence here;
  `allSurfaceGuarantees()` = `catalogue.Guarantees()`)
- `internal/mongotest/surface_checkers_test.go` (`nonPayloadRunners`; payloadChecker registry;
  `assertRunnerBijection`); `surface_executors_test.go` (payloadExecutor registry; conformance-tagged)
- `internal/mongotest/fail_loud_fixtures_test.go` (fixtures + `addCommandPayloads`/`addExprPayloads` +
  `add{FailLoud,BothReject}FixtureEvidence`; shared/non-tagged);
  `fail_loud_diff_test.go` (conformance; `run*Payload`, `assert*` helpers, `runCmdOnDB`, `seedFailLoudCollection`)
- `internal/mongotest/expr_tree_regions_test.go` (`TestExprSurfaceIsTotal` + the tree membership test — the
  per-family totality + differential-covered templates)

### Lessons / gotchas (do not relearn the hard way)
- **Enforce totality TEST-TIME, never at runtime/dispatch.** Settled with the user: it is a
  test-ledger-completeness property; a runtime/init refusal would couple production availability to test
  metadata and reverse the §11 spine/family/test separation. `surface.Bind`'s binding⊆declaration panic is the
  only runtime guard, and it is about *dispatch correctness*, not ledger completeness.
- **Probe the oracle before assuming behavior.** "Exempt internal atoms (oracle can't exercise)" was wrong —
  the probe showed the oracle returns clean deterministic codes for `$_internal*`, so they get bothReject
  (both fail), not exemption.
- A payload runner needs BOTH a checker and an executor (bijection-enforced) PLUS its evidence merged into
  `surfaceEvidence()` (else `TestSurfaceGuaranteesHaveEvidence` fails "missing executable evidence").
  `nonPayloadRunners` (exprParity/exprTree/exprRand) are evidence-mapped — no payload twin.
- `evidenceKey(family, atom, region)` must EXACTLY equal the row's `Key()` — region strings identical between
  catalogue rows and fixture evidence refs.
- moncko's loud-unimplemented code is 115 == `mongoerr.CodeCommandNotSupported`.
- gofmt/linter rewrites files between Read and Edit (collapses double blanks) → re-Read on "File has been
  modified". Stage (`git add -A`) before sed/mutations; revert with `git restore <path>` only.
- Conformance ALWAYS in the background (mongod container, ~30–60s+). glibc workaround:
  `MONCKO_ORACLE_GLIBC_TUNABLES='glibc.cpu.hwcaps=-AVX512F,-AVX512DQ,-AVX512VL,-AVX512BW'`. Full sweep:
  `task conformance` (~3.5min).
- Harmless pre-existing diagnostics: `exprUnaryTrigOps` unused, `maps.Copy` hint, `database` unused, `forvar`
  copies, "No packages found (build tags)" on conformance files.
- **Probe under the SAME setup the fixtures use, not an empty collection.** The query empty-collection probe
  falsely showed the geo-near ops oracle-OK (an empty scan trivially "succeeds"). Under the *seeded* fixture
  scenario `$near`/`$nearSphere`/`$geoNear` need a 2dsphere index (reject 291 without) and `$text` needs a
  text index (reject 27) — a two-pass probe (seed-only / seed+index) gave the trustworthy split.
- **mongod ACCEPTS most internal MATCH operators** (`$_internalExprEq`, most `$_internalSchema*`) — unlike the
  internal *expr* ops in the pilot, which it rejected. So they are failLoud (oracle-OK), not bothReject. Only
  the three mongod itself rejects (`$_internalEqHash`/`$_internalPath`/`$_internalSchemaBinDataEncryptedType`)
  are bothReject. Re-confirms "probe, don't assume by name."
- **Oracle-only index setup.** `failLoudSetupGeoIndex`/`failLoudSetupTextIndex` create the index on the
  ORACLE only: moncko loud-fails the recognized-but-unimplemented operator at PARSE (115) before any index
  lookup, so it needs no index and may not support the 2dsphere/text index type at all. (Distinct from
  `find-bounds`, which creates the index on both because moncko must recognize the hint to reach the loud path.)
- **The `genXOps` mirror is hand-kept** (EvidenceExprTree/QueryTree): the membership test pins
  `genXOps == declared tree atoms`, NOT `genXOps == the generator's actual emission`. A future generator-switch
  edit could silently vacate a tree atom's evidence (the mirror stays honest only by discipline). A teeth-ful
  generator-emission coverage check is a follow-up that composes with `generic-region-driver.md` (§8
  region-coverage). Today the mirrors are verified honest by inspection.
- **Commands are structurally different: every command is *Bound*.** Unimplemented commands are STUB handlers
  returning 115 (command/unimplemented.go), not unbound slots — so `Registry.Bound`/`Unbound` does NOT split
  implemented from unimplemented for commands. Read the dispatch table + unimplemented.go to census them.
- **Command rows mix wire and display names.** Reply/errorCode/differential rows key by the WIRE name
  (empty atom → defaulted from the AtomDecl); failLoud/bothReject rows key by the DISPLAY name (serverStatus).
  `fc.Names()` is wire (lower-case), so `TestCommandSurfaceIsTotal` must **lower-case** the row name
  (wire == ToLower(display) for every command). A naive copy of the query/expr totality test false-reds.
- **Declare the runner Compare to MATCH the evidence (recurring).** EvidenceCommandDifferential first declared
  byteExact for all 8 — but only aggregate/getMore byte-compare the reply; update/findAndModify/createIndexes/
  killCursors/endSessions/buildInfo compare projected fields/shape/a subset (logicalOrdered). Same defect class
  as the exprTree byteExact fix: a runner whose Compare overclaims its evidence. Fixed by making Compare a
  permitted set and declaring each row's true compare.
- **buildInfo is a minimal subset reply** (4 of mongod's 14 fields). Matching the version (moncko now reports
  the emulated 8.0.23) makes version/versionArray byte-match, but the row is the **"version reporting" region**,
  not full reply parity — the region name scopes the guarantee honestly.

### Related follow-ups (deferred BELOW totality, per the user)
- `comparison-boolean-control-regions.md` — buckets 1+2 landed; bucket-3 (control attribution) is now
  effectively resolved (control/`$expr` got EvidenceExprTree rows). **Verify and likely close it.**
- `generic-region-driver.md` — collapse the ~22 per-family `TestDiffXRegions` drivers into one generic driver
  (§11.5 end-state). After totality.
- `region-outcome-split.md` — per-outcome region tightening (`exprEvalError`). After generic-region-driver.
