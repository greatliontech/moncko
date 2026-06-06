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
- [ ] Migrate **expr, query, command** (incl. the option/nested-option families). (§11.3)
- [ ] mongotest selects from the spine; hoist each runner's row-shape to `surface.RunnerDef`; collapse
  the ~12 `*PayloadsMatchDeclaredSurfaceRows` clones into one generic `runner[P]` driver; add the
  completeness meta-test surfacing the declared-but-unbound backlog. (§11.4)
- [ ] Generators read spine definition-metadata, closing the last generator/parser drift. (§11.5)
- [ ] Resolve the `surface.md` §12 open questions as their steps land.
- [ ] Promote the lasting rationale into the kept-current design docs (chiefly `surface.md`), then delete
  this issue doc and its index entry.

## Command migration — working notes (handoff)

State: §11.1–§11.4 stages/query/expr are landed. The command-option **full-collapse** redesign
(`docs/design/surface.md` §13) is the active work. Foundation done: `surface.CommandMeta`/`OptionDecl`/
`OptionContract`/`OptionGroup` + `FieldNames`/`Unsupported`/`Rows(prefix)` (commit `feat(surface):
structured command-option vocabulary + derivation (§13)`), unit-tested, not yet consumed. `command` and
`catalogue/command.go` are at HEAD (the earlier draft was reverted for the redesign).

Remaining, in order (read `surface.md` §13 + §13.7 first):

1. **Author `internal/catalogue/command.go`** — for each command: its `AtomDecl` (FamilyCommand) with
   the command-atom guarantees (reply-parity, lenient fail-loud, the `errorCode` "unknown top-level
   field" / "missing collection" rows) **declared directly on the atom**; and its `CommandMeta` (option
   tree). Plus the 2 direct irregular rows: `find.min+max` (FamilyOption fail-loud, "indexed bounds")
   and `text` (FamilyIndexKey fail-loud, "external text engine"). Expose `Commands()` (FamilyCatalogue),
   `CommandMetas()` (or per-command accessors), and `CommandOptionGuarantees()` (= every command's
   `meta.Rows(displayName)` ∪ the 2 irregulars).
2. **Exact-equality net** — a `command` test (it sees both sides): for every command, derived field set
   (`meta.FieldNames`) == today's `fieldSet`; derived unsupported (`meta.Unsupported`) == today's
   `unsupportedCommandOptions[cmd]`; derived option rows == today's `SurfaceGuarantees()` option rows.
   Exact, both directions. **Author against this failing test until green** — it pins every nuance.
3. **Cut `command` over** — delete the `fieldSet`s + `unsupportedCommandOptions` + the option/command
   guarantee helpers; build `validateFields`/`rejectUnsupportedCommandOptions` from the derived sets;
   `commandRegistry = surface.Bind(catalogue.Commands(), commandHandlers())`; `SurfaceGuarantees()` =
   `Commands().Guarantees()` ∪ `CommandOptionGuarantees()`. Replace `dispatch`'s `Entry().Exec` with the
   **three-way Bound guard** (Entry → `!ok` CommandNotFound(req.Command); `!Bound` CommandNotSupported(
   req.Command); else Exec) — original-case errors, no nil-handler panic.
4. **Close `command-dispatch-unbound-exec`** (chunk close-out): the Bound guard resolves it — promote the
   rationale into the dispatch comment, delete the issue + its README row.

Triage at command.1: `command-dispatch-unbound-exec` folds here (step 4). `tailable-awaitdata-cursors`
stays deferred (condition "tailable/awaitData cursor semantics" is not met by this chunk); its
`getMore.maxTimeMS` "non-awaitData cursor" row migrates as an `errorCode` option contract.

Gotchas the net enforces, but worth knowing up front:
- **All commands stay bound.** Unimplemented commands keep their `CommandNotSupported` handlers
  (`unimplemented.go`); do NOT convert them to declared-unbound (it would drop the lenient generic-arg
  validation and change the error case). The Bound guard is forward-correct, currently always-true.
- **Option-row prefixes use the DISPLAY command name** (`findAndModify`, `getMore`, `buildInfo`,
  `createIndexes`), not the lower-cased wire name. The command `AtomDecl`/dispatch uses the wire name.
- **Family by position**: top-level → `FamilyOption`; `aggregate.cursor` sub-doc group → `FamilyOption`;
  `update.updates[]`/`delete.deletes[]` → `FamilyNestedOption`; `createIndexes.indexes[]` →
  `FamilyIndexOption`, with the `key` "empty key pattern" contract overridden to `FamilyIndexKey`.
- **Generic args** stay one shared set (`genericArgs` in `validate.go`); `maxTimeMS` per-command
  contracts (`find.maxTimeMS`, `ping.maxTimeMS`, `hello.maxTimeMS`, `buildInfo.maxTimeMS`) are
  `OptionDecl{Generic:true, Contracts:…}` — contract rows without a field-set entry.
- Author per command-group with a fresh-eyes review before committing (likely 2 commits: catalogue
  authoring + net, then command cut-over + issue close-out).

## Constraints

- No global mutable registration or `init()` aggregation.
- No universal executor in `internal/surface`; typed execution stays in the owning package.
- No unprobed guarantee rows. If a region is not probed, it is not declared as an executable guarantee.
