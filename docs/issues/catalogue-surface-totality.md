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
| command | 49 | 49 | **30** | 0 |
| query-path | 46 | 21 | **21** | 24 |
| query-pathless | 22 | 5 | **5** | 15 |
| stage | 83 | 28 | **24** | 53 |
| expr | 160 | 140 | **0** | ~~18~~ **0** (DONE) |
| **total** | | | **80** | **110 → 92 left** |

**Expr family is now TOTAL** (pilot landed): the 12 client-facing unimplemented ops attributed via failLoud
(oracle-OK/moncko-loud) and the 6 internal-only via the new bothReject runner; `TestExprSurfaceIsTotal`
enforces it. The two mechanisms below are the template for the remaining families.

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

**Recommended next step:** the **command** family (30 sub-class-1, 0 sub-class-2) — the cleanest pilot for the
sub-class-1 "differential-covered" mechanism (no oracle probing needed). But first resolve the OPEN DESIGN
QUESTION below; surface it to the user (they drive design calls and value honest scoping).

### OPEN DESIGN QUESTION (sub-class 1 — undesigned; do not barrel in)
`EvidenceExprTree` worked because `genExpr` has an inspectable operator set (`genExprControlOps`), so a
membership meta-test proves the differential exercises each atom. For command/query/stage, the broad
differentials (`TestDiffUnwindRapid`, the aggregate-shape tests, the command tests) may NOT expose an
inspectable atom set. Decide: (a) one generic "differential-covered" runner vs per-family; (b) the membership
check per family (what proves "TestDiffX exercises atom Y"); (c) whether some implemented atoms deserve a
*proper* region/payload row instead of a thin differential-covered attribution. This is the genuinely hard,
unsolved part.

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

### Related follow-ups (deferred BELOW totality, per the user)
- `comparison-boolean-control-regions.md` — buckets 1+2 landed; bucket-3 (control attribution) is now
  effectively resolved (control/`$expr` got EvidenceExprTree rows). **Verify and likely close it.**
- `generic-region-driver.md` — collapse the ~22 per-family `TestDiffXRegions` drivers into one generic driver
  (§11.5 end-state). After totality.
- `region-outcome-split.md` — per-outcome region tightening (`exprEvalError`). After generic-region-driver.
