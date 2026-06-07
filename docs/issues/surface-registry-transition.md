# Surface registry implementation and testing transition

Lands: when the surface-definition spine (`internal/catalogue`) is the single source of truth — every
family binds `Exec`/evidence against it and the per-family bundled declarations are gone (the migration
in `docs/design/surface.md` §11 is complete)

## Context

The pre-development pressure test answered the seam question: tests must not parse Go source or maintain a
parallel catalogue of recognized commands, operators, stages, options, or guarantee partitions. The shared
source of truth is the owning production package's surface declaration. The current issue tracks the
implementation and testing transition to that model.

The pressure-test result is now the contract:

```text
surface atom + input region -> expectation + compare mode + oracle posture + error placement + evidence
```

A row is an executable guarantee claim, not a recognized-name status bit. The row key is `(atom, region)`.
`deferred` is not a compare mode or expectation; implementation gaps are tracked by issue docs and may be
referenced as notes from rows that describe the current executable behavior.

## Re-plan — the spine inverts ownership (canonical: `docs/design/surface.md`)

The seam question above is settled; the full ownership model is now designed canonically in
[`docs/design/surface.md`](../design/surface.md). This issue is **retargeted** to track the migration
to that model (`surface.md` §11), not the original package-owned-declaration shape.

**The amendment** (`surface.md` §9): the single source of truth is the **definition spine**
(`internal/catalogue`), *not* the owning production package. Atom names, guarantee rows, and
definition-metadata move **onto** the spine; the production package keeps exactly one thing — the typed
`Exec` binding (and reading spine metadata for runtime behaviour). `internal/mongotest` still owns
executable evidence; the one evidence-related thing that also joins the spine is the runner *contract*
(`surface.RunnerDef`, data — `surface.md` §8.1). The trichotomy becomes structural: bound `Exec` =
implemented; declared-but-unbound = unimplemented (loud `115`); undeclared = unknown-name.

The sections below (Landed shape … Remaining evidence-shape decisions) are the **pre-amendment record**
— accurate for the row schema and the evidence-binding mechanics, which carry forward; their *ownership*
claims ("production packages own atom names / guarantee rows") are superseded by the amendment above.
Git holds the prior wording.

## Landed shape

- `internal/surface` defines data-only declarations: `Family`, `Atom`, `Guarantee`, `Expectation`,
  `Compare`, `Oracle`, `Placement`, and a typed `Registry[T]` whose executable payload stays owned by the
  family package.
- Command dispatch is built from `commandSpec` declarations and a typed command registry. Command option
  fail-loud, error-code, and cursor-reply parity rows live next to the command package's source.
- Query path/pathless parsing is registry-backed; query fail-loud rows are declared by the query package.
- Expression parsing is registry-backed; expression math/parity and fail-loud rows are declared by the
  expression package.
- Pipeline stage recognition and placement flags are derived from stage declarations; stage fail-loud rows
  are declared by the pipeline package.
- `internal/mongotest` aggregates family declarations and validates duplicate rows, missing executable
  evidence, stale evidence, enum values, issue-path notes, and bounded-double path constraints.

## Transition target

Tests consume declarations; they do not redefine the guarantee list.

- Conformance fixtures are executable payloads attached to declared rows. They may carry commands,
  setup requirements, and labels, but they are not the selector for what must be tested.
- Fail-loud live conformance iterates declared `fail-loud` / `oracleOKMonckoUnsupported` rows and runs the
  payloads attached to each row.
- Parity/error-code conformance uses declared rows to drive the operator/stage/command families it claims.
  A generator may still choose random values and random operators, but its operator set and evidence label
  must be derived from or checked against the declared rows it covers.
- Fixture-driven loops can remain beside row-driven loops during the transition while the new structure
  proves it catches selector regressions. Removal is allowed only after a meta-test proves the row-driven
  selector covers the same declared keys.

## Ownership decision

- `internal/surface` owns the row schema and typed production registry mechanics: atoms, regions,
  expectations, compare modes, oracle posture, placement, row keys, and `Registry[T]`.
- Production packages own declarations for the surfaces they implement: atom names, regions, guarantee
  rows, parser/dispatch metadata, and any data-only semantic boundaries needed to describe a row.
- `internal/mongotest` owns executable evidence: BSON payloads, rapid generators, oracle setup, seeded
  collections, index/database/cursor setup, compare helpers, bounded-double paths, and live execution.
- Meta-tests enforce the bridge: every declared row has evidence, every evidence key names a declared row,
  and row-driven live tests select rows from production declarations.

Do not move oracle/test mechanics into production packages. If a generator range is part of the semantic
contract, expose it as data-only metadata from the owning production package; if it is sampling strategy,
keep it in `internal/mongotest`.

## Evidence binding decision

Use production-declared, data-only evidence bindings plus concrete evidence specs in `internal/mongotest`,
not a universal executor interface in `internal/surface`. A `surface.Guarantee` row is the source of truth
for what must be proved; its evidence binding names the runner family and any required semantic cases.
`internal/mongotest` implements that runner and supplies BSON payloads, setup, live oracle execution, and
compare helpers.

The production-owned binding shape is:

```go
type Guarantee struct {
    Atom        Atom
    Region      string
    Expectation Expectation
    Compare     Compare
    Oracle      Oracle
    Placement   Placement
    Evidence    Evidence
}

type Evidence struct {
    Runner EvidenceRunner
    Cases  []EvidenceCase // optional semantic cases the runner must cover, for example absent/empty/withDocs
}

type EvidenceRunner string
type EvidenceCase string

const (
    EvidenceFailLoud             EvidenceRunner = "failLoud"
    EvidenceCommandError         EvidenceRunner = "commandError"
    EvidenceStageParseError      EvidenceRunner = "stageParseError"
    EvidenceCursorBatch          EvidenceRunner = "cursorBatch"
    EvidenceCreateCommandReply   EvidenceRunner = "createCommandReply"
    EvidenceDropCommandReply     EvidenceRunner = "dropCommandReply"
    EvidenceDropDatabaseOutcome  EvidenceRunner = "dropDatabaseOutcome"
    EvidenceLenientCommandOutcome EvidenceRunner = "lenientCommandOutcome"
    EvidenceListDatabasesOutcome EvidenceRunner = "listDatabasesOutcome"
    EvidenceListCollectionsReply EvidenceRunner = "listCollectionsReply"
    EvidenceMetaParseError       EvidenceRunner = "metaParseError"
    EvidenceRenameCommandReply   EvidenceRunner = "renameCommandReply"
    EvidenceExprParity           EvidenceRunner = "exprParity"
)

const (
    EvidenceCaseAbsent                           EvidenceCase = "absent"
    EvidenceCaseEmpty                            EvidenceCase = "empty"
    EvidenceCaseWithDocs                         EvidenceCase = "withDocs"
    EvidenceCaseDropDatabaseSingleCollection     EvidenceCase = "dropDatabaseSingleCollection"
    EvidenceCaseDropDatabaseMultipleCollections  EvidenceCase = "dropDatabaseMultipleCollections"
    EvidenceCaseDropDatabaseAbsent               EvidenceCase = "dropDatabaseAbsent"
    EvidenceCaseDropDatabaseRedrop               EvidenceCase = "dropDatabaseRedrop"
    EvidenceCaseSortEmptySpec                    EvidenceCase = "sortEmptySpec"
    EvidenceCaseSortDuplicateKey                 EvidenceCase = "sortDuplicateKey"
    EvidenceCaseListCollectionsFull              EvidenceCase = "listCollectionsFull"
    EvidenceCaseListCollectionsNameOnly          EvidenceCase = "listCollectionsNameOnly"
    EvidenceCaseListCollectionsNameFilter        EvidenceCase = "listCollectionsNameFilter"
    EvidenceCaseListCollectionsNameFilterNoMatch EvidenceCase = "listCollectionsNameFilterNoMatch"
    EvidenceCaseListDatabasesNameOnly            EvidenceCase = "listDatabasesNameOnly"
    EvidenceCaseListDatabasesFull                EvidenceCase = "listDatabasesFull"
    EvidenceCaseMetaNonString                    EvidenceCase = "metaNonString"
    EvidenceCaseMetaUnknownName                  EvidenceCase = "metaUnknownName"
    EvidenceCaseMetaScoreFeatureFlag             EvidenceCase = "metaScoreFeatureFlag"
    EvidenceCaseMetaScoreDetailsFeatureFlag      EvidenceCase = "metaScoreDetailsFeatureFlag"
    EvidenceCaseRenameStateMatrix                EvidenceCase = "renameStateMatrix"
)
```

`internal/surface` owns the runner/case enum domains and runner-scoped `Valid()` checks. Runners that do
not consume semantic cases reject non-empty `Cases`; case-aware runners require cases and accept only their
own case enum subset. Runner-specific case sets stay data-only; for example `EvidenceDropCommandReply` may
require `absent`, `empty`, and `withDocs`, while the BSON commands and target setup that realize those
cases remain in `internal/mongotest`.

The test-owned executable shape is:

```go
type evidence struct {
	key   string
	label string
	run   func(t *testing.T, b *backends, row surface.Guarantee)
}
```

Evidence specs attach to rows by `row.Evidence.Runner`, then validate any row-declared cases. They do not
reconstruct runner membership from atom names, regions, placements, or ad-hoc test predicates. Set-shaped
evidence derives keys from declared rows that name the same runner and compatible projection:

```go
type exprEvidence struct {
	label  string
	region string
	cmp    surface.Compare
	run    func(t *testing.T, b *backends, row surface.Guarantee)
}

func (e exprEvidence) keys(rows []surface.Guarantee) []string {
	var keys []string
	for _, row := range rows {
		if row.Atom.Family == surface.FamilyExpr &&
			row.Evidence.Runner == surface.EvidenceExprParity &&
			row.Region == e.region &&
			row.Expectation == surface.ExpectationParity &&
			row.Compare == e.cmp &&
			row.Oracle == surface.OracleStandaloneOK &&
			row.Placement == surface.PlacementEvalTime {
			keys = append(keys, row.Key())
		}
	}
	return keys
}
```

This keeps both the selector and the required case coverage authoritative in production-owned
`surface.Guarantee` rows while leaving executable test mechanics in `internal/mongotest`. A test-local
predicate may validate that a row is compatible with a runner, but it must not be the source of truth for
runner membership.

## Remaining evidence-shape decisions

Set-shaped evidence must select only rows whose runner shape and compare projection are homogeneous.
Selectors therefore include the row family, expectation, compare mode, oracle posture, placement, and
region. Do not use a broad placement as a proxy for a narrower runner; add a precise placement or make the
evidence one-to-one instead.

- Command error-code evidence uses a command-error runner with `expectation=error-code`,
  `compare=errorCode`, `oracle=standaloneRejects`, and `placement=commandError`. The evidence runner
  asserts both backends reject and compares the MongoDB error code only. Top-level and nested command
  validation rows may share this runner when their payloads are command-level failures.
- Cursor command reply evidence uses a cursor-reply runner with `placement=cursorReply`. The runner
  compares batch documents byte-exactly and compares cursor identity only as open/closed state;
  backend-specific cursor IDs are command-envelope data and are never compared literally. Non-cursor
  command replies do not use this placement.
- Non-cursor command reply parity uses `placement=commandReply` and one-to-one evidence runners until a
  homogeneous runner family exists. A row for a command reply must name the tested projection in its region
  (for example target state, name set, or admin command state), name the runner in `Evidence.Runner`, and
  declare any required target-state cases in `Evidence.Cases`. Do not add a generic command-reply selector
  that would pull list, DDL, rename, and scalar reply shapes into one runner.
- Command outcome evidence uses `compare=commandOutcome` when the reply projection is success/failure plus
  command error code only. Success reply fields are not compared unless the row uses a stricter compare mode;
  any command-specific post-state checks must be named in the row region.
- Query operator parity rows are keyed by the operator atom and by the command envelope that proves it,
  not by a global "query implemented" status. For generated filters, use regions such as `find generated
  filter`, `count generated filter`, `distinct generated filter`, and `$match generated filter`; the
  compare mode is the projection used by that evidence command. A generator may cover many operator rows,
  but its sampled operator set is derived from or checked against rows with the exact same region and
  compare mode. Invalid generated spellings such as `$nosuchop` are not rows for a recognized operator;
  they are evidence for the owning parser/registry fallback. Before a generator containing invalid
  spellings is counted as fully row-driven, the owning package must declare a fallback row for that family
  and envelope (for example query path/pathless unknown-operator or pipeline unknown-stage fallback), and
  the generator evidence must attach to that row as well as to recognized operator rows.
- Pipeline/stage parity rows follow the same envelope rule. A stage sampled by an aggregate first-batch
  generator uses a region naming that generator/envelope and `placement=cursorReply`; parse-time or
  container-restriction rows use their actual error placement. A stage row is declared only for a stage and
  region the evidence generator can force or validate; broad "implemented stage" rows are not evidence.

## Open transition checks

Landed before the re-plan (package-owned-declaration shape — still in the tree, migrated by the steps below):

- [x] Create `internal/surface` and typed package-local registries.
- [x] Move command, query, expression, and pipeline production seams to package-owned surface
  declarations where this is the smallest correct shape.
- [x] Attach fail-loud fixture evidence and rapid-test labels to family-declared guarantee rows.
- [x] Add hermetic meta-tests for duplicate family declarations, missing evidence, stale evidence, enum
  values, issue-path notes, and bounded-double path constraints.
- [x] Add a row-driven fail-loud conformance path in parallel with the existing fixture-driven tests.
- [x] Remove fail-loud fixture-driven selector loops once the row-driven path and the transition meta-test
  have run together and no longer need the duplicate regression net.
- [x] Derive or validate the math/trig/decimal parity rapid operator sets from the declared surface rows
  they cite as evidence.

Spine migration (`docs/design/surface.md` §11) — the remaining work:

- [x] `internal/catalogue` skeleton + the bind-against-catalogue registry (binding ⊆ definition panic,
  three-way `Dispatch`); keep the old `NewRegistry` path compiling beside it during the move. (§11.1)
- [x] Migrate **stages**: `stageSpecs` names/constraints/guarantee rows → catalogue; pipeline keeps only
  the parser bindings; retire `implemented bool` / `knownStage` / `implementedStage` / `stageMap`. (§11.2)
- [x] Migrate **expr, query, command** (incl. the option/nested-option families). (§11.3) — command
  landed via the §13 full collapse; see "Command migration — landed" below.
- [x] mongotest selects from the spine; hoist each runner's row-shape to `surface.RunnerDef`; collapse
  the ~12 `*PayloadsMatchDeclaredSurfaceRows` clones into one generic `runner[P]` driver; add the
  completeness meta-test surfacing the declared-but-unbound backlog. (§11.4) — **all of §11.4 landed**:
  11.4a/b (`RunnerDef`/`Runners` + `Evidence.Valid`/`Guarantee.RunnerConsistent`; production builds rows via
  `surface.Row`/`RowAt`), 11.4c (the `runner[P]` collapse, two registries), 11.4d (spine selector +
  bijection). See "Runner-contract migration — landed" below.
- [x] Generators read spine definition-metadata, closing the last generator/parser drift. (§11.5) —
  **landed**: every parity family got a `surface.Partition` + per-region differential, then all ~36
  per-family drivers collapsed into the single generic spine-driven `TestDiffRegions` + the
  `regionFamilies`/`regionRunGens` registries (`surface.md` §11 step 5). Three atoms keep bespoke drivers
  (`$toHashedIndexKey` dual-engine; `$convert`/`$toUUID` input↔target coupling). `region-outcome-split.md`
  remains as the per-outcome tightening. (The "§11.5 — partition-driven differential (handoff)" section
  below is the frozen as-built record of the per-family intermediate, now superseded by the generic driver.)
- [ ] Resolve the `surface.md` §12 open questions as their steps land.
- [ ] Promote the lasting rationale into the kept-current design docs (chiefly `surface.md`), then delete
  this issue doc and its index entry.

## Command migration — landed

The command family migrated via the `docs/design/surface.md` §13 full collapse. `internal/catalogue/
command.go` is now the single source: each command's `AtomDecl` carries its command-atom guarantee rows
(reply parity, lenient fail-loud, the strict "unknown top-level field" / "missing collection" errorCode
rows), and its `CommandMeta` carries the option tree. `internal/command` derives `validateFields` /
`rejectUnsupportedCommandOptions` from it, binds handlers via `surface.Bind(catalogue.Commands(), …)`, and
dispatches through the §6 three-way `Bound` guard; the per-command `fieldSet`s, `unsupportedCommandOptions`,
`createOptions`, and the option/command guarantee helpers are gone. The command-atom and option/nested/index
rows are enumerated straight from the spine — `catalogue.Commands().Guarantees()` ∪
`catalogue.CommandOptionGuarantees()`, folded into `catalogue.Guarantees()`, the single surface selector
(§11.4d) — not via a per-package `SurfaceGuarantees()` wrapper.

Two design points settled here (now recorded in `surface.md` §13.2/§13.3, where the rationale lives):

- **The option trichotomy.** `Loud` conflated two of the three states; an option is now exactly one of
  accepted / opted-partial (`Loud`, proven loud-fail + row) / unimplemented (`Unimplemented`, loud-fail
  with no proven row — the backlog) / generic. `Unsupported()` derives from both loud states, `Rows()`
  from `Loud` only, and `CommandMeta.Validate()` enforces the dispositions pairwise-exclusive.
- **`create` unified.** Its ad-hoc `createOptions` loud-fail folded into the one derived mechanism (clean
  break: the loud-fail message dropped its quotes to match every other command — the fail-loud contract is
  code `115` + oracle-OK, which the differential compares, not the message text).

`command-dispatch-unbound-exec` is **closed**: the §6 three-way `Bound` guard (a recognized-but-unbound
command returns a loud `CommandNotSupported` echoing the original-case name, never a nil-handler panic)
resolves it; its rationale is promoted into the `command.dispatch` comment. `tailable-awaitdata-cursors`
remains deferred — its condition ("tailable / awaitData cursor semantics") is not met by this work;
`find.tailable`/`awaitData` are modeled as `Unimplemented` options and `getMore.maxTimeMS` "non-awaitData
cursor" rides as an `errorCode` option contract.

Migration proof: a temporary exact-equality net asserted the derived field sets / unsupported sets / rows
were byte-identical to the old hand-lists (both directions, every command) before the cut-over deleted
them; it retired once the hand-lists were gone. The surviving kept-current pins are `scope_meta_test.go`
(derived field sets vs the authoritative MongoDB IDL), `TestCommandsFullyBound` (every spine command is
bound), and the mongotest evidence meta-tests (every derived row has executable evidence).

## Runner-contract migration — landed

All of §11.4 has landed. §11.4a/b (commits `refactor(surface): hoist evidence-runner contracts to RunnerDef`
and `refactor(surface): build guarantee rows from the runner contracts`): `surface.RunnerDef` + `Runners`
own each runner's row-shape (expectation/oracle scalar; compare/placement permitted **sets**) and case
domain (allowed/required); `Evidence.Valid` + `Guarantee.RunnerConsistent` read it; production builds every
row via `surface.Row`/`RowAt`. §11.4c (commits `refactor(surface): collapse the hermetic payload-checker
clones onto one driver` and `… the conformance executor clones …`): the per-runner test machinery collapsed
onto the two registries below. §11.4d (commit `refactor(surface): make the spine the guarantee selector +
runner bijection`): `allSurfaceGuarantees()` reads `catalogue.Guarantees()`, the per-family
`SurfaceGuarantees()` wrappers are gone, and the RunnerDef↔runner bijection pins both registries.

The as-built shape and the load-bearing decisions are recorded below; their lasting rationale promotes to
`surface.md` §8.1 at the §11 close-out (when §11.5 lands and this issue is deleted).

### §11.4c — the runner[P] collapse (landed)

Goal: replace the ~13 `isXSurface` predicates and the ~12 `*PayloadsMatch` + ~12 `TestDiffX...SurfaceGuarantees`
clones with generic drivers over a runner registry. The ~12 runners (failLoud, commandError, stageParseError,
cursorBatch, create/drop/dropDatabase/listDatabases/listCollections/rename reply, lenientCommandOutcome,
metaParseError) each have: a payload struct, an `XPayloadsBySurface()` builder, an `addXEvidence` label
aggregator (all **hermetic**, in `*_fixtures_test.go`), and a `runXPayload` executor + `TestDiffX` (all
**conformance**, `//go:build conformance`, in `*_diff_test.go`). `exprParity` is NOT a payload runner (at
§11.4c it was rapid-generator-driven and left as its own path; §11.5 since moved it to the spine-region
differentials `TestDiff{Math,Arith}Regions`).

**The build-tag fork (the load-bearing design decision).** §8.1 says "one registry" holding both `valid`
(hermetic) and `run` (conformance). But `run` references `*backends`, which is `//go:build conformance` —
so a single `run`-bearing registry forces `checkRows` under conformance too, moving payload-shape validation
out of the hermetic suite (a coverage regression). **Resolution: two registries** that share the payload
builders — a hermetic `checker[P]` (payloads + `valid` + coverage) driving one `checkRows` meta-test
(replacing the 12 `*PayloadsMatch` clones), and a conformance `executor[P]` (payloads + `run`) driving one
`execute` meta-test (replacing the 12 `TestDiffX`). This keeps payload validation hermetic and is the
faithful collapse respecting the build-tag split §8.1 omitted. (If a future maintainer prefers §8.1's literal
single registry, the cost is payload-shape validation becoming conformance-only — flag to the user first.)

**Coverage model.** Generalize the case-coverage check to coverage *keys* so case-runners and rename unify:
`coverage func(P) any` (the key a payload covers) + `expected func(row) []any` (the keys a row requires);
caseless runners set both nil. For case-aware runners coverage=the payload's `EvidenceCase`,
expected=`row.Evidence.Cases`; for **rename** coverage=the payload's `renameCommandReplyState`,
expected=`renameCommandReplyExpectedStates()`. `checkRows`: `RunnerConsistent(row)` for shape, payloads
non-empty + `valid`, and (when coverage set) each payload's key ∈ expected, no dups, all expected covered.

Each runner's `valid` closure is the per-payload shape check lifted verbatim from its current `*PayloadsMatch`
test (e.g. cursorBatch: `setup==initial ⟺ cmd!=nil,getMoreCmd==nil,want.batchField=="firstBatch"`); its
`run` closure is its current `runXPayload`. **Delete** the `isXSurface` predicates and the redundant
`XExpectedCases` shape-helpers (coverage now comes from `row.Evidence.Cases` + the def); **keep**
`stageParseErrorExpectedCode`/`metaParseErrorExpectedCode` (the executors probe these), `surfaceEvidence`/
`addXEvidence` (the hermetic label net), `TestSurfaceGuaranteesHaveEvidence`, and the exprParity path.
Suggested two commits: hermetic checker collapse (fully verifiable by `go test ./...`), then conformance
executor collapse (verify by `go build -tags conformance`; the user runs the differential against the oracle).

### §11.4d (landed)

`allSurfaceGuarantees()` now reads `catalogue.Guarantees()` (the spine is the selector); the per-family
`SurfaceGuarantees()` wrappers are deleted, completing the §9 ownership inversion (production owns only the
typed `Exec` binding). Equal coverage is pinned by the bidirectional `TestSurfaceGuaranteesHaveEvidence` over
the unchanged evidence fixtures (any row added or dropped breaks evidence binding). The declared-but-unbound
backlog stays surfaced per family, in-package, by the registries that own the binding (`command`
`TestCommandsFullyBound`; pipeline/query/expr `TestRecognizedUnimplemented…`) — `internal/catalogue` holds
no `Exec`, so a unified mongotest view would re-bind every family's parsers and violate the §7 graph. The
RunnerDef↔runner **bijection** (`TestSurfaceCheckerRunnerBijection` hermetic +
`TestSurfaceExecutorRunnerBijection` conformance) pins that every payload runner has exactly one checker and
one executor — restoring the per-runner deletion signal the collapse would otherwise lose.

## §11.5 — partition-driven differential (handoff)

State: the **math pilot + widening landed** (commits: `docs(surface): amend §3.1 to the layered-strength
region model`; `refactor(surface): add the explicit Partition type; derive math rows from it`; `… generalize
Region to Kinds xor Classifier xor wildcard`; `… drive the math differential per-region from the spine
(§11.5)`; `… widen the math coverage to the full input domain (§11.5)`), and the **arithmetic `$add` family
migrated** (`ArithPartitions` — a single `byteExact` `decimal+int/long` region per op + `TestDiffArithRegions`;
its full-domain value+error parity stays owned by the unchanged `TestDiffArithmeticRapid`, not modeled as a
region). The full differential passes at 1000 checks/region. **Per-family migration COMPLETE** — every expr
atom with a standalone parity differential now has a spine `Partition` + a `TestDiffXRegions` driver + the
three hermetic meta-tests, and `task conformance` is green at 1000 checks (math, arith, type-op, bitwise,
array-op, string-required, string-case, byteExact-string, date-extractors, `$reduce`, `$map`/`$filter`,
`$range`, `$sortArray`/`$zip`, set-ops, `$round`/`$trunc`, regex, field-access, array-input-logical, object,
the date cluster, ts, hashed, convert). The remaining bare atoms have **no standalone parity differential** to
migrate: the comparison/boolean/control ops + `$expr` are covered by the genExpr expression-tree differentials
(`TestDiffExprRapid`/`TestDiffExprErrorsRapid`), and `$rand` is non-deterministic (its tests pin the
parse-contract + `[0,1)` range, not value parity — no `EvidenceExprParity` row).

Three **§11.5 end-state** items remain, each its own issue and **ordered** (this issue stays open until all
land): (1) **author the last bare expr ops** — comparison (`$eq`…`$cmp`) + boolean (`$and/$or/$not`) as
single-region parity families (**landed**; control/`$expr` stay tree-covered, attributed via `EvidenceExprTree`);
(2) the **single generic spine-driven driver** collapsing the now-complete per-family set into one driver + a
`region→generator` registry (**landed**: `TestDiffRegions` + `regionFamilies`/`regionRunGens`, `surface.md`
§11 step 5; three atoms stay bespoke); (3) the **per-outcome region tightening**
(success/error/null as distinct regions via a new `exprEvalError` runner — the §3.1-faithful encoding the thin
migration deferred; `region-outcome-split.md`), built additively on top of the generic driver. Decision
recorded: per-family drivers were built first (mirror `TestDiffMathRegions`); comparison/boolean are the final
per-family additions, then generalize, then tighten.

### The model (canonical: `docs/design/surface.md` §3.1, §8, §12.3)

Regions are a **layered-strength cover** of an atom's input space, not a flat no-overlap tiling: a region is
a guarantee of a definite strength + the inputs it claims; a stronger guarantee (`byteExact`) holds on a
subset of a weaker one (`approx`); overlap is consistent because stronger ⟹ weaker. Each region carries its
own generator + compare and the differential **runs them all**; the weakest region of a concern covers its
whole sub-space. Proven by **coverage** (every sampled input claimed by ≥1 region) + **consistency**
(overlaps strength-comparable) + **region-coverage** (every region's generator fires); value-level
boundaries are tightened by the **widening discipline** (push each generator as wide as its strength holds).

`compareResults` is **universally outcome-aware** (same outcome required; success → the region's compare;
failure → matching error code). So a region's compare is its **success** strength; the null/error outcomes
ride free. This is why the math pilot's `int/long/double` region claims `{int,long,double,nullish,other}`
under one `logicalOrdered`/`approx` compare — null → null result, non-numeric → matching code, both handled
by `compareResults`. The decimal region is the `byteExact` strong layer alongside it.

### The as-built shape (the template to copy)

- **Spine, data-only** (no rapid): `surface.Partition` = `[]Region`. `Region` = `Name` + characterization
  (`Kinds []OperandKind` **xor** `Classifier` token bound in mongotest **xor** wildcard/neither = claims all)
  + runner contract (`Runner`/`Compare`/`Placement`/`Cases`/`Issue`). `Partition.Rows(atom)` derives one row
  per region via `RowAt` (so a region can't drift from its runner; byte-identical to hand-authored rows).
  `Partition.Consistent()` checks overlapping regions are strength-comparable (`mightOverlap` conservative;
  `guaranteeStrength` ranks `byteExact > logicalOrdered > boundedDoubleApprox`, others singleton). `catalogue.
  ExprPartitions()` is the spine source mapping each math atom → its partition; `exprDecls` derives the math
  rows from it.
- **mongotest, all generators/classifiers** (`internal/mongotest/expr_math_regions_test.go` hermetic +
  `expr_math_regions_diff_test.go` conformance): `operandKind(value)` (the generic type evaluator);
  `genMathOperand` (broad domain generator for coverage); `mathRegionBindings` (spine region → driver
  subtest, the join); `addMathRegionEvidence` + `mathRegionBoundedPaths` (evidence read from the spine);
  `mathRegionRuns` (binds operand+spec generators to each spine region); `compareSpecForRegion`
  (`region.Compare` → `compareSpec`); `TestDiffMathRegions` (the run-them-all driver — reads
  `ExprPartitions`, runs each region's generator, derives the compare from the spine). Meta-tests:
  `TestExprPartitionConsistency`, `TestExprPartitionCoverage`, `TestMathRegionsCoverDeclaredParityRows`.
- **arith mirror** (`expr_arith_regions_test.go` hermetic + `expr_arith_regions_diff_test.go` conformance):
  the same shapes one family over — `ArithPartitions`/`arithByteExactPartition`, `genArithByteOperand`
  (coverage), `arithRegionBindings`/`addArithRegionEvidence`, `arithRegionRuns`/`TestDiffArithRegions`,
  reusing the shared `regionByName`/`compareSpecForRegion`. Meta-tests `TestArithPartition{Consistency,
  Coverage}` + `TestArithRegionsCoverDeclaredParityRows`. The byteExact `decimal+int/long` region is the
  strong concern; the full-domain value+error parity is owned by `TestDiffArithmeticRapid` (not a region).
- **`surface_test.go`**: `surfaceEvidence()` aggregates `addMathRegionEvidence`/`mathRegionBoundedPaths`
  (math) and `addArithRegionEvidence` (arith). The former rapid-spec path (`exprParityEvidenceSpecs` +
  `TestExprParityEvidenceMatchesDeclaredSurfaceRows`) is **gone** — it emptied when `$add` migrated (every
  `exprParity` row is now spine-region-owned), so its two-way coverage is the per-family
  `Test{Math,Arith}RegionsCoverDeclaredParityRows` + `TestSurfaceGuaranteesHaveEvidence`.

### Migration plan (go full force)

1. **Single-region majority** — most `TestDiffXRapid` (`$map`/dates/`$convert`/strings/arrays/…) use one
   compare and a generator that roams, with `compareResults` outcome-aware. Each becomes a **single-region
   partition** (one full-kind or wildcard region) + a region run. Mechanical; many of these.
2. **Compare-narrowing / byte-fidelity** — math (done); arithmetic `$add` (**done**: a single `byteExact`
   `decimal+int/long` region — the broad value+error parity stays owned by `TestDiffArithmeticRapid`, since
   modeling it as a region would need a value-parity compare mode the result-type rendering can't yet
   satisfy); decimal ops, `$group $sum`, date-tz — strong `byteExact` subset + weaker/excluded layer, same
   shape as math (the issue-tracked divergences are the *excluded*, undeclared sub-space; the curated
   generator is the strong region widened to its faithful boundary).
3. **Structural-error regions** — parse errors / `$merge` modes / `$convert` matrix: either a `Classifier`
   token (the value/structural form, bound to a mongotest predicate) where coverage isn't type-decidable, or
   stay on the §11.4 **payload runners** (`failLoud`/`stageParseError`/the reply runners are payload-based
   regions — they compose with the partition model: a region names its runner).
4. **End-state** — **one generic spine-driven differential driver** over every atom's partition + a mongotest
   `region → generator` registry (and `classifier-token → predicate fn`). `TestDiffMathRegions` is the
   prototype; generalize it. New op = declare partition + register generator. This subsumes the
   `TestDiffXRapid` long tail.

### Gotchas / open decisions

- **`exprEvalError` runner (deferred)** — to declare *tight* error regions (non-numeric → a distinct
  declared error region rather than absorbed into the success region), add `EvidenceExprEvalError` to
  `surface.Runners` (`expectation=error`, `oracle=standaloneRejects`, `compare=[errorCode]`,
  `placement=[evalTime]`). The math pilot *absorbs* the error/null outcomes into the numeric region via
  `compareResults` (the 2-region model is honest and matches the differential semantics); the tight per-
  outcome split is the refinement. Decide per family whether finer regions earn their keep.
- The region **Name** is the row's `Region` string — renaming breaks byte-identity and the evidence join;
  **broaden `Kinds`**, don't rename.
- Coverage is a static proof only where the characterization is **decidable** (`Kinds`, or a classifier-token
  fn that can answer "is X in region R?"); purely structural regions fall back to generator-fires + the
  differential (honest; `surface.md` §8 says so).
- The generic driver must keep the **hermetic / `//go:build conformance` split** (payload-shape + coverage
  validation hermetic; the live run conformance), as §11.4c established.

## Constraints

- No global mutable registration or `init()` aggregation.
- No universal executor in `internal/surface`; typed execution stays in the owning package.
- No unprobed guarantee rows. If a region is not probed, it is not declared as an executable guarantee.
