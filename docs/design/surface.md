# surface — the scope ledger as a first-class spine (design)

> **Status: the implemented surface model (the registry transition is complete).** Companion to
> [`architecture.md`](architecture.md) §0 (the trichotomy), §1 (mongo owns the spec), §4 (package
> graph), §6 (scope ledger) and to [`testing.md`](testing.md) (evidence). This doc is the canonical
> ownership model for moncko's surface declarations: a single **definition spine**
> (`internal/catalogue`) that owns *what exists* and *what is promised*, with implementation (the typed
> `Exec` binding) and tests (evidence) as **attachments**. §9 records the ownership amendment it settled.

## 1. What this is — the ledger §6 already specified

`architecture.md` §6 already named this artifact and gave it its job:

> One scope ledger (the catalogue's real job): every command/operator/type/option is
> verified-parity | opted-partial | unimplemented, each row citing its differential test or its
> loud-fail. A meta-test binds the ledger to the parser dispatch tables (no drift) and to the tests.

The current implementation **dissolved that ledger into the family packages** — each of
`internal/{command,query,expr,pipeline}` declares its own atoms, its own dispatch, and its own
guarantee rows, bundled into one `surface.Entry[T]`. There is therefore no standalone artifact that
*is* "the whole MongoDB 8.0 surface"; the surface is **emergent**, reconstructed by unioning whatever
each implementation package happened to declare.

That emergence is a latent breach of §6's *"Define the whole surface up front; implement incrementally
— never narrow the definition to a subset."* When the definition lives inside the implementation, the
definition can silently narrow to "what we built," because the two are the same list. The
`implemented bool` / `knownStage`-vs-`implementedStage` split in `internal/pipeline` is the workaround
papering over the missing separation.

This doc re-centralizes the ledger as the first-class **spine** §6 always intended. It is also the
single-declaration source [D4] sanctions (§3.4/§5.3): *declare an atom once → drives parser + generator
+ catalogue*. There is no separate "operator-declaration facility" and catalogue; they are one thing.

## 2. The four concerns, and the inversion

Four concerns are fused today. Each family package's `surface.Entry[T]` welds three of them; the
fourth lives in `internal/mongotest`:

| Concern | What it is | Owner today | Owner in this model |
|---|---|---|---|
| **Definition** | *which atoms exist* — the family enumeration, every in-scope atom | family package | **the spine** |
| **Contract** | the `Guarantee` rows — expectation / compare / oracle / placement | family package | **the spine** |
| **Dispatch** | the routing: name → typed `Exec`, plus the unknown-name rule | family package | **split** — name-set + unknown-name rule on the spine; the typed `Exec` is *attached* (§5) |
| **Evidence** | executable proof the contract holds | `internal/mongotest` | **split** — the runner *contract* on the spine; the *proof* (payloads + differential) in `internal/mongotest` (§8.1) |

**The inversion:** the spine is the single source of truth for Definition + Contract + the dispatch
*contract*. Implementation and tests become **attachment layers** hung off it:

1. **Definition + Contract (the spine)** — one data-only artifact enumerates the *entire in-scope*
   surface, each atom a declared **slot** carrying its contract. An atom's name and its promise are
   spelled **once, here**.
2. **Implementation attaches `Exec`** to a slot, and must satisfy that slot's contract. A slot with no
   `Exec` bound is **unimplemented — structurally**, not via a flag.
3. **Evidence attaches** to a contract row (unchanged in spirit; the row now lives on the spine).

## 3. The trichotomy becomes structure

architecture.md §0's trichotomy stops being a property packages must remember to encode and becomes a
**structural consequence** of how Exec and contract sit on a slot (this is the structural-enforcement
move — make the illegal state unrepresentable rather than checked):

| Observable state (§0) | Structural condition on the slot |
|---|---|
| **verified-parity** | `Exec` bound + contract `expectation=parity` + evidence attached |
| **opted-partial** | `Exec` bound (or deliberately absent) + contract `expectation=fail-loud` + evidence attached |
| **unimplemented** | slot declared, **no `Exec` bound** → dispatch returns loud `Unimplemented` (115) |
| *(not a state)* **unknown name** | name **absent from the spine** → family's unknown-name error |

The `implemented bool` and the `knownStage` / `implementedStage` duality **dissolve**: "implemented"
*is* "an `Exec` is bound to this slot." The unknown-vs-unimplemented distinction the family packages
encode by hand becomes the structural distinction *declared-but-unbound* vs *undeclared* (§6).

Opted-partial and unimplemented both present as a **loud failure on contact**; what *discriminates*
them is the slot's **contract**, not its `Exec`. An opted-partial carries a `fail-loud` row with
`oracleOKMonckoUnsupported` evidence — deliberate, and *proven* against the oracle. A bare
unimplemented slot carries no such row — structurally loud (the §6 branch-2 `115`), en route to parity.
So "deliberately absent `Exec`" above is opted-partial only by virtue of that contract row; the finer
per-input-region form of all this is §3.1.

### 3.1 The guarantee is a total function over the input space

The trichotomy is finer than per-atom: it is per-**`(atom, input-region)`**. An atom's input space carries
a guarantee that **varies by region**, and a region graduates from a free-text *label* to **a guarantee of a
definite strength together with the inputs on which that strength holds** — `$sqrt` is logical-exact parity
on int/long/double, byte-exact on decimal, **bounded-approx** where only the low result bits diverge, a
**domain/type error** on a negative or non-numeric operand, **null** on null/missing, and (for some atoms)
**fail-loud** on a sub-region needing an external engine.

**Regions are strength-ordered and may overlap — deliberately.** A stronger guarantee (`byteExact`) holds on
a *narrower* input set than a weaker one (`boundedApprox`); the narrow set is **contained** in the wide one,
and the overlap is **consistent**, not a conflict, because the stronger guarantee *implies* the weaker
(byte-exact equality is trivially within tolerance). So an atom declares a **layered set of regions** of
decreasing strength — each claiming as much of the space as its strength survives — where the **weakest
region of each concern covers its whole sub-space**, so no input is left unguaranteed. This is **not** a flat
no-overlap tiling; it is a partial order by strength in which each input's **effective** guarantee is the
**strongest** region that claims it. (The per-*slot* trichotomy of §3 and the option trichotomy of §13 stay
clean disjoint partitions — the layering is specific to an input region's guarantee *strength*.)

This names the smell in the current tests: a rapid generator is **hand-narrowed** to one compare mode (the
byte-exact generator never emits a double) and the narrowing is **undeclared** — the surface says nothing
about where byte-exactness ends and approx begins, and the rest of the space is silently avoided. The
inversion — the same one as the spine, one level deeper — is: **the surface declares the layered regions**,
**each region carries its own generator and compare**, and the differential **runs them all**; because the
weakest region of each concern roams its whole sub-space, nothing is avoided. "Narrow the generator to fit
byteExact" stops being a hidden trick and becomes a **declared `byteExact` region whose generator is then
widened — a deliberate validation pass — until byte-exactness breaks: that boundary is the region's true
edge**, and the next-weaker region picks up beyond it.

**A region's realization is the third instance of the spine pattern.** `region : generator+compare :: row :
runner :: atom : Exec`. The spine declares the region as **definition** — its guarantee strength (`compare` /
`expectation` / `placement`) and the input kinds it claims (data, e.g. `operand kind ∈ {decimal}`). The
**generator+compare** — emitting inputs in the region and asserting its strength — is the typed attachment in
the test layer (mongotest), joined to the declared region by name. Same production↔test boundary as `Exec`
and the runner contracts.

**"Prove the full input space"** cannot mean enumerating all BSON; it means meta-properties over the regions
and a broad generator (§8): **coverage** — the regions claim every sampled input (no gaps in the type-domain,
rapid-shrunk); **consistency** — wherever regions overlap, the stronger guarantee implies the weaker, so no
input carries contradictory claims; and **region-coverage** — every declared region's generator actually
fires. The value-level boundary *within* a kind (which decimals are byte-exact) is not a static predicate; it
is established by the **widening discipline** — push each region's generator as wide as its strength survives.
Together these pin *regions = layered guarantees that cover the domain*: the achievable proof that no input
carries an undeclared or contradictory guarantee.

This subsumes the per-slot trichotomy of §3: verified-parity / opted-partial / unimplemented are properties
of a **region**, and "unsupported" is a region whose guarantee is fail-loud or error, validated like any
other. The surface is a **total guarantee function over the input space** — a strongest-wins overlay of
layered regions — and tests prove all of it. The only exemption is regions the oracle itself cannot exercise
(internal stages it rejects) — structural-only + the §8 backlog.

### 3.2 The attribution taxonomy — every dispatched atom carries one row

§3.1 makes the surface a total guarantee function over the input space; this is the **per-atom** corollary:
every *dispatched* atom of every family (command, query-path/-pathless, expr, stage) carries at least one
attributed guarantee row, so none is left **bare** (declared + dispatched, but unguaranteed). The
`TestSurfaceFamiliesAreTotal` net (§8) enforces it — the converse of `surface.Bind`'s binding⊆declaration
panic. An atom's row is one of:

- **Region rows** (§3.1) — an atom whose guarantee varies by **operand kind** (the math/array/string/date/…
  expressions) carries a layered `Partition` of per-region generator+compare rows; the **total** operators —
  comparison (`$eq`…`$cmp`) and boolean (`$and/$or/$not`), uniformly byteExact over the full BSON type-order
  with no kind to partition — are the degenerate case, a single "any type" region whose generator is a
  cross-type operand matrix.
- **Differential-covered rows** — an atom with **no operand-kind to partition** — its result kind is a
  sub-expression's (the expr combinators `$cond`/`$switch`/…), or it is a matcher (the query operators), a
  command, or a pipeline stage whose output is exercised whole — carries a single row on an *evidence-mapped*
  runner (`EvidenceExprTree`/`ExprRand`/`QueryTree`/`CommandDifferential`/`StageDifferential`) bound to the
  broad differential that already exercises it. Where the family has one inspectable generator (`genExpr`/
  `genFilter`), a `genXOps` mirror + a membership meta-test pin that the differential emits each atom; where
  it does not (commands, stages), the binding is a hand-mapped atom→test cite — non-vacuous because a named
  differential cannot stop issuing its atom (its one residual weakness: the cite is a string, so a test
  rename can silently orphan a row — a follow-up may resolve cites to test symbols). Each row's compare is
  the one its cited differential proves (byteExact / logicalOrdered / nonDeterministic for `$sample`/`$rand`).
- **fail-loud rows** (§3, `EvidenceFailLoud`) — a recognized-but-unimplemented atom the **oracle accepts**
  while moncko loud-fails `115` (opted-partial: client-facing behaviour needing an external engine, *or* an
  operator/command/stage mongod implements that moncko has not built). Contract: oracle-OK / moncko-115,
  proven against the oracle.
- **both-reject rows** (`EvidenceBothReject`) — a recognized-but-unimplemented atom the **oracle also
  rejects** with its own code (internal-only `$_internal*` operators/stages; Atlas/replica-only commands and
  stages on a standalone): both reject, moncko's loud code pinned, the oracle's not matched. Distinguished
  from fail-loud by **probing the oracle, never by name** (mongod recognizes and *runs* many `$_internal*`
  match operators — so most are fail-loud, not both-reject).
- **parse-error rows** (`EvidenceStageParseError`/`MetaParseError`/`CommandError`/`ExprParseError`)
  attribute an atom's input-validation surface (a declared error case → a probed code). `ExprParseError` is
  the expr family's member — an expression's **structural** malformation (a wrong argument COUNT), rejected at
  parse time, the axis orthogonal to a region's operand-kind axis: a region characterizes the operand, an
  arity error the expression shape. mongod splits the parse code by arity SHAPE, so this is two distinct
  evidence cases each mapping 1:1 to its code: a **ranged** operator (a declared `[min,max]` — `$round`/
  `$trunc`/`$range`) rejects a wrong count with `28667` (`EvidenceCaseExprRangedArity`); a **fixed** operator
  (exactly N args — `$bitNot`/`$pow`/`$log`/`$atan2`) with `16020` (`EvidenceCaseExprFixedArity`).

A region or differential-covered row is the §3 *verified-parity* state; a fail-loud row is *opted-partial*;
a both-reject row is *unimplemented made loud-and-proven* (the §6 branch-2 `115`, attributed rather than bare).

## 4. The spine is data-only

The spine holds only data — no behaviour, no functions — so it can be a single central artifact
without dragging every family's types into one package (§5, §7):

- **Atoms** — `surface.Atom` (family + name + owner), every in-scope element of every family
  (`command`, `option`, `nested-option`, `index-option`, `index-key`, `query-path`, `query-pathless`,
  `expr`, `stage`). The dispatchable families (`command`, `query-*`, `expr`, `stage`) are declared and
  bound; the guarantee-only option families (`option`, `nested-option`, `index-option`, `index-key`)
  are **not** declared loose — their atoms are the rows *derived* from structured command options (§13).
- **Contract** — the `surface.Guarantee` rows per atom+region (already a pure-data struct).
- **Definition-metadata** — the data-only properties of an atom *as mongo defines it*: stage
  constraints (`facetDisallowed`, `writeStage`, `collectionlessSource`, `updateAllowed`), expression
  arity/operand-shape, command option sets. This is the metadata §5.3 / `testing.md` §6 require the
  generator to read so generator and parser cannot drift — so it rides the spine, not a parallel
  facility. It is **family-typed but data-only** (`surface.StageMeta`, `surface.ExprMeta`, …).
- **The unknown-name rule** — per family, the data-only routing for a name absent from the spine (the
  `mongoerr` code + message template, e.g. `CodeUnknownStage` "Unrecognized pipeline stage name").
- **Evidence-runner contracts** — one `surface.RunnerDef` per runner token: the row-shape + case
  domain a row using that runner must satisfy (§8.1). Data-only; it joins the
  `EvidenceRunner.allowsCase` domain the spine already owns. The runner's *execution* (payloads, the
  differential) is mongotest's, not the spine's.

What the spine does **not** hold is the typed `Exec` (the parser/handler function), nor any runner
*execution*. Those are the things it structurally cannot hold (§5, §8.1).

## 5. The hard constraint, and the faithful collapse of "the definition owns dispatching"

The typed `Exec` — `stageParser`, `exprParser`, `pathParser`, … — is **family-specific** and must
live where its type lives. A central, data-only spine cannot hold a typed function without importing
every family, which would cycle the §4 acyclic graph. So *"the definition owns the dispatching"*
collapses precisely to:

- **The spine owns the dispatch *contract*** — the authoritative set of valid names and the
  unknown-name routing rule (data-only).
- **The family owns the typed *binding* to it** — it attaches `Exec` to a named slot, and the binding
  **fails loudly if the name is not a declared slot** (a programmer error: panic at construction, and
  a meta-test makes it visible, §8).

The spine owns *what dispatches and to what contract*; the family owns *the typed function that
satisfies it*. This is the faithful collapse — not finer (the spine gains no behaviour), not coarser
(the family gains no authority over what exists), not foreclosing (the graph and the typed registry
are unchanged in shape).

## 6. Dispatch semantics

`Dispatch(name)` is a three-way decision, and each branch is structural:

1. `name` has a **bound `Exec`** → return it (implemented).
2. `name` is a **declared slot with no `Exec`** → loud `Unimplemented` (115) — recognized, not built.
3. `name` is **undeclared** → the family's unknown-name error (not part of the declared surface).

Branches 2 and 3 are different errors for different facts, and the spine makes the fact structural:
*recognized-but-unbuilt* is "a slot exists" and *unrecognized* is "no slot exists." Today
`internal/pipeline` carries this as `implemented`/`known`/absent; the spine carries it as
bound/declared/undeclared.

## 7. Package shape & graph (§4 preserved)

```
internal/surface    — the VOCABULARY: Atom, Guarantee, Expectation, Compare, Oracle, Placement,
                      Evidence*, Registry[T], and the data-only family metadata types (StageMeta, …).
   │
internal/catalogue  — the SPINE / CONTENT: the single enumeration of every atom in every family,
   │                  each with its contract + definition-metadata + the family unknown-name rule.
   │                  Data-only. Depends on internal/surface and internal/mongoerr.
   │
internal/{command,query,expr,pipeline}
                    — bind typed Exec to catalogue slots → produce the dispatch Registry[T];
   │                  read catalogue definition-metadata for runtime behaviour (e.g. $facet rejects
   │                  facetDisallowed stages). Depend on internal/catalogue.
   │
internal/mongotest  — attach Evidence to catalogue contract rows; read the spine to select coverage.
                      Test-only.
```

`surface` (vocabulary) ← `catalogue` (content) ← families (bind `Exec`) ← `mongotest` (evidence).
Acyclic, and `command` remains the only package that knows wire shapes (architecture §4). The
catalogue is a shared **dependency hub**, which the families already nearly are with respect to
`internal/surface`.

## 8. The bridge — meta-tests that bind the three layers

The spine is only single-source-of-truth if drift is impossible. The meta-tests (hermetic, in
`internal/mongotest` and `internal/catalogue`) enforce:

- **Binding ⊆ definition** — every `Exec` a family binds names a declared catalogue slot; binding an
  undeclared name fails at construction. (No family can invent an atom outside the spine.)
- **Contract ⇒ evidence** — every contract row on the spine has executable evidence attached; every
  evidence key names a declared row. (The current `TestSurfaceGuaranteesHaveEvidence` /
  `*PayloadsMatchDeclaredSurfaceRows` tests move to selecting from the spine.)
- **Completeness (atoms)** — the catalogue *is* the surface: the meta-test that today reconstructs the
  surface from the union of family declarations instead asserts each family's bound names are a subset
  of the spine's declared names for that family, and surfaces the *declared-but-unbound* set as the
  live, countable "unimplemented" backlog (§3). Its **converse** — every *declared* atom carries at least
  one attributed guarantee row (§3.2), so none is bare — is `TestSurfaceFamiliesAreTotal`
  (`internal/mongotest/surface_families_total_test.go`), green across all five dispatch families. (The
  command family keys some rows by display name while its atoms are the wire name, so that family's check
  lower-cases; wire == ToLower(display).)
- **Completeness (input space)** — for each atom the declared regions are a **layered cover** of its
  domain (§3.1): a property test over a broad generator asserts every sampled input is claimed by **at
  least one** region (no gaps, rapid-shrunk — *coverage*); a *consistency* check asserts that wherever
  regions overlap the stronger guarantee implies the weaker (no contradictory claims); and every declared
  region's generator fires (*region-coverage*). Overlap is the strength nesting of §3.1, **not** a tiling
  fault. Value-level boundaries are tightened by the §3.1 widening discipline, not a static classifier.
  Together these are the achievable form of "prove the full input space."

### 8.1 Evidence runners — the test-side twin of `Exec`

A slot has **three** typed attachments, not two, and the third needs the same care as `Exec`.

**The asymmetry.** `Exec` is *production* behaviour: it lives in the family package, bound to the slot
by the atom **name** (a string). An **evidence runner** is *test* behaviour: it needs the two
backends, the driver, BSON payloads — so it lives in `internal/mongotest`, which is test-only and
*above* production in the §7 graph. The spine therefore **cannot** hold a runner the way a family
holds `Exec`; the runner binds to the row by a **runner token** (`surface.EvidenceRunner`, a string).
That token is not a wart — it is the test-side twin of the atom name: the data-only join key between a
slot and a typed attachment whose type the spine is forbidden to import.

**The line — what is a definition vs an implementation here.**

> A type belongs on the spine **iff ≥2 layers must agree on it** — it is a *contract*. A type used by
> **one** layer is that layer's *implementation of* the contract, even if it is "just a struct."
> Anything referencing the harness (`*backends`, `*testing.T`, the driver) **cannot** live on the
> spine at all (§7 leaf rule).

By that line, today's `internal/mongotest` mixes two kinds of private struct:

- **A contract, leaked.** Each runner's *row-shape* — the `(expectation, compare, oracle, placement)`
  a row using it must have — is asserted in *three* places: the production helper *sets* it
  (`internal/pipeline/surface.go` `stageParseError`), a private mongotest predicate *re-checks* it
  (`isStageParseErrorSurface`), and `surface.EvidenceRunner.allowsCase` already owns the *case half* of
  the same contract. One contract, three sources that must agree — a structural-enforcement violation.
- **Provider machinery, correctly private.** The payload schema (`{label, cmd, expectedCode}`), the
  typed driver, `*backends`, the setup enums, the rename state matrix, the `run` closures.
  Single-party, harness-touching; these are mongotest's *implementation* of the contract and stay
  private. Hoisting them to the spine would make `surface` accrete every provider's internals — the
  mirror-image failure of the emergent surface (§1).

**The fix: promote the runner *contract* to the spine; keep the runner *implementation* in mongotest.**
Join the row-shape to the case domain `allowsCase` already holds, as one data-only definition (it
lives in `surface`, the evidence vocabulary, beside the `EvidenceRunner` enum):

```go
// internal/surface — the runner DEFINITION (data-only). One record per runner token.
type RunnerDef struct {
    Name          EvidenceRunner
    Expectation   Expectation
    Oracle        Oracle
    Compare       []Compare      // PERMITTED set — one element for most runners (see wrinkle)
    Placement     []Placement    // PERMITTED set — one element for most runners; failLoud spans three
    AllowedCases  []EvidenceCase // subsumes allowsCase(); empty ⟺ the runner is caseless
    RequiredCases []EvidenceCase // the cases every row of this runner must include; empty for caseless and per-row runners
}
var Runners = map[EvidenceRunner]RunnerDef{ /* one record per runner token */ }
```

`Placement` is a permitted **set** for the same reason `Compare` is: the `failLoud` runner spans three
placements (`parseTime` for query/stage/expr loud-fails, `evalTime` for decimal transcendentals,
`commandError` for command/option loud-fails) — the test treats them identically (oracle-OK + moncko-`115`),
so it is one runner permitting a placement set, not three runners. A runner is **caseless iff
`AllowedCases` is empty**: that single rule replaces the per-runner "requires cases?" switch —
`Evidence.Valid` requires `len(Cases) > 0` exactly when `AllowedCases` is non-empty, every case ∈
`AllowedCases`, and every `RequiredCase` is present. **Fixed-set** runners (createCommandReply,
dropCommandReply, dropDatabaseOutcome, listDatabases/listCollections, renameCommandReply) set
`RequiredCases = AllowedCases` (a row must declare the whole set — this collapses the per-runner
`expectedCases` predicates mongotest used to hold); **per-row** runners (stageParseError, metaParseError)
leave `RequiredCases` empty (each row declares its own non-empty subset). The row-shape half is checked by
`Guarantee.RunnerConsistent` (expectation/oracle equal, compare/placement ∈ the permitted sets), which
replaces the per-runner `isXSurface` predicates.

The triplication then collapses to one source:

- **Production** builds rows *from* the def — the `stageParseError` / `failLoud` / `parity` helpers
  stop hand-setting the four fields and read them from `Runners[…]`, so they cannot drift.
- **mongotest** validates a row by comparing it to `Runners[row.Evidence.Runner]`;
  `isStageParseErrorSurface` and its siblings **delete**. `Evidence.Valid()` reads `AllowedCases` from
  the same record.

**The runner implementation stays in mongotest — typed, behind one driver.** Mirror the per-atom-`Exec`
move on the test side: each runner is a typed payload `P` behind a `P`-erasing interface, so one
registry and one generic meta-test replace the ~12 hand-rolled `TestX…PayloadsMatch…` clones:

```go
// internal/mongotest — the runner IMPLEMENTATION. P is the payload type; the generic logic lives once.
type runner[P any] struct {
    def      surface.RunnerDef                // the contract, read from the spine
    payloads map[string][]P                   // rowKey -> payloads
    caseOf   func(P) surface.EvidenceCase     // nil for caseless runners
    valid    func(*testing.T, surface.Guarantee, P)
    run      func(*testing.T, *backends, surface.Guarantee, P)
}
type evidenceRunner interface { // erases P so a heterogeneous registry + one meta-test drive them all
    name() surface.EvidenceRunner
    checkRows(t *testing.T, rows []surface.Guarantee) // shape (vs def) + payloads + case coverage, ONCE
    execute(t *testing.T, b *backends, byKey map[string]surface.Guarantee)
}
var evidenceRunners = []evidenceRunner{failLoudRunner, commandErrorRunner, stageParseRunner /* … */}
```

`(runner[P]).checkRows` is written once; the per-runner differences are now *data* (`def`, `valid`,
`run`). The completeness meta-test (§8) gains a clause: every `RunnerDef` has exactly one registered
`runner`, and every row's token names a known `RunnerDef`.

**As built — the runner collapse is *two* registries, not one (the build-tag fork).** The single
`runner[P]` above is the design intent, but `run`/`execute` references `*backends`, which is
`//go:build conformance`-only — so a single `run`-bearing registry would force `checkRows` (payload-shape
+ case-coverage validation) under the conformance tag too, moving it out of the hermetic suite (a
coverage regression). The faithful collapse therefore splits the one interface into two registries that
**share the payload builders**: a hermetic `payloadChecker[P]` (payloads + `valid` + coverage, in
`internal/mongotest/surface_checkers_test.go`) driving one `checkRows`/`TestSurfaceGuaranteesHaveEvidence`
pass, and a conformance `payloadExecutor[P]` (payloads + `run`, in `surface_executors_test.go`,
`//go:build conformance`) driving one `execute`/`TestDiffSurfaceGuarantees` pass. The completeness clause becomes a
bijection over **each** registry — `TestSurfaceCheckerRunnerBijection` (hermetic) and
`TestSurfaceExecutorRunnerBijection` (conformance) — so every `RunnerDef` has exactly one checker and
exactly one executor, restoring the per-runner deletion signal a single collapsed driver would lose. The
coverage check generalizes to coverage *keys* — `coverage func(P) any` (the key a payload covers) +
`expected func(row) []any` (the keys a row requires) — so case-aware runners (key = `EvidenceCase`,
expected = `row.Evidence.Cases`) and `renameCommandReply` (key = its reply-state) unify under one
`checkRows`; caseless runners set both nil. (A literal single registry remains possible; its cost is
payload-shape validation becoming conformance-only — a deliberate trade this fork declines.)

**The set-valued wrinkle — do not over-simplify.** The contract is not always a single shape.
`exprParity` rows are all `parity / standaloneOK / evalTime`, but their `Compare` varies by region
(`byteExact` for decimal, `boundedDoubleApprox` for trig). That is why `RunnerDef.Compare` is a
permitted **set**, not a scalar: most runners pin all four fields; a few permit a set on one. It stays
pure data — a `RunnerDef` is "the permitted projection(s)," not always a singleton. This is the §3.1
input-space partition seen from the runner side: one atom's regions carry different compares, so the
runner that serves them permits a set.

**What this does *not* move.** The expected error **code** for a parse-error case stays a payload
field, probed against the oracle — never a spine table. Restating mongo's codes hermetically is
exactly the prose-copy-of-the-spec anti-pattern architecture §1 forbids ("the differential *is* the
spec"); the live oracle owns the code, the payload carries the probed value (§12.5).

## 9. What this revises (the ownership amendment)

This model **changed a landed decision** explicitly rather than by drift. The transition originally
landed with production packages owning their surface declarations (atom names, regions, guarantee rows,
parser/dispatch metadata). The amendment this doc settled moved ownership onto the spine:
**atom names + guarantee rows + definition-metadata live on `internal/catalogue`, not the production
package.** The production package is left owning exactly one thing — the **typed `Exec` binding** (and
reading spine metadata for runtime behaviour). The other ownership decisions stood unchanged:

- `internal/surface` still owns the row schema and `Registry[T]` mechanics.
- `internal/mongotest` still owns executable evidence (BSON payloads, generators, oracle setup); test
  mechanics never move into production packages. The one evidence-related thing that joins the spine is
  the runner *contract* (`RunnerDef`, data) — the *execution* stays in mongotest (§8.1).
- No global mutable registration / no `init()` aggregation; the catalogue is a static value, families
  bind against it explicitly.

## 10. Spec-first collapse-check

`canonical = architecture.md §0 (trichotomy: three states, never silent-wrong), §1 (mongo owns the
spec / the differential is the spec), §4 (acyclic package graph; command the only wire-aware package),
§6 (one scope ledger binding ledger ↔ dispatch ↔ tests, whole surface defined up front); contract =
one ledger is the single source of truth for what exists and what is promised, the whole surface is
defined up front, every behaviour is exactly one of {verified-parity, opted-partial, unimplemented};
mechanism = a central data-only definition spine (internal/catalogue) owning atom enumeration +
contract + definition-metadata + unknown-name routing, with the typed Exec bound by family packages
and test evidence attached by mongotest, the trichotomy made structural (bound/declared-unbound/
undeclared); collapse-check = the spine is exactly the §6 ledger made first-class — not finer (it
gains no behaviour; typed Exec stays in family packages, graph unchanged), not coarser (families gain
no authority over what exists), not foreclosing (it is the artifact §6 already specified, and [D4]'s
single-declaration source).`

## 11. Transition / build order — define all, migrate incrementally

The spine is defined whole up front (every in-scope atom in every family) and the *migration off the
old bundled shape* is incremental and behind the existing meta-tests, family by family, so each step
is independently reviewable (one commit per family or tighter):

1. **`internal/catalogue` skeleton** — the data-only spine types/holders, depending only on `surface`
   + `mongoerr`. Add a **bind-against-catalogue** builder — a generic free function
   `surface.Bind[T](catalogue.Family(), name→Exec)` (a *method* can't add a type parameter in Go, so
   the typed binder is a free function); the catalogue carries the unknown-name and unimplemented
   routing rules, with the *binding ⊆ definition* panic and the three-way `Dispatch` (§6). Keep the old
   `NewRegistry` path compiling beside it during the move. *(Landed: `surface.FamilyCatalogue` +
   `surface.Bind` + `Registry.Bound`/`Unbound`, commit `feat(surface): add the definition-spine
   bind-against-catalogue mechanism`. The `internal/catalogue` content package lands with step 2 to
   avoid a dead empty package. The legacy `NewRegistry` constructor kept alongside during the move was
   removed once the migration completed — `Bind` is the sole Registry constructor.)*
2. **Stages first** — migrate `internal/pipeline`: move `stageSpecs` (names + constraints + guarantee
   rows, now as **input-space regions**, §3.1, fully realized as the explicit `Partition` at §11.5) into
   the catalogue; the package keeps only the parser bindings. This retires `implemented bool`,
   `knownStage`/`implementedStage`, and the `stageMap` flag-derivations in favour of spine metadata +
   bound/unbound. (Stages are the clearest win — they already enumerate the full set via `knownStage`.)
3. **Expr, query, command** — same move per family: enumeration + contract → catalogue; `Exec` binding
   stays. Expr and query are the straight collapse (done). **Command** is governed by §13: its option
   surface is redesigned into structured `CommandMeta` (the single source from which the field set,
   the unsupported-option list, and the option/nested/index guarantee rows all derive), so the
   option/nested-option/index families need no separate mechanism — their atoms are the derived rows.
   The command-dispatch migration (Bind + the three-way `Bound` guard of §6 — a recognized-but-unbound
   command returns a loud `CommandNotSupported`, never a nil-handler panic) rides on top.
4. **`mongotest` selects from the spine; runner contracts hoist to it** — promote each runner's
   row-shape to `surface.RunnerDef`, beside the `allowsCase` case domain the spine already owns (§8.1);
   the production helpers build rows from it and the per-runner `isXSurface` predicates delete. Collapse
   the ~12 `*PayloadsMatchDeclaredSurfaceRows` clones into one generic `runner[P]` driver over a typed
   registry. Repoint `allSurfaceGuarantees()` at `internal/catalogue`; add the **completeness**
   meta-test (§8) that surfaces the declared-but-unbound backlog. Remove the per-family
   `SurfaceGuarantees()` union once the spine is the selector and the meta-test proves equal coverage.
   *(Landed §11.4a–d. The runner[P] collapse is **two** registries — a hermetic `payloadChecker[P]` and a
   conformance `payloadExecutor[P]` sharing the payload builders — because `run` touches `*backends`
   (`//go:build conformance`); a single run-bearing registry would force payload-shape validation under the
   conformance tag. `catalogue.Guarantees()` is the selector; the declared-but-unbound backlog stays
   surfaced per family in-package (the family registries own the binding; the spine holds no `Exec`); the
   RunnerDef↔runner bijection is the completeness net. Full rationale promotes to §8.1 at the §11 close-out.)*
5. **Generators per region + run-them-all** — the `genExpr`/`genFilter`/`genPipeline` operator sets derive
   from spine definition-metadata (§4, [D4]); each declared region carries its own generator + compare and
   the differential **runs them all** (§3.1), the weakest region of each concern roaming its whole
   sub-space, replacing the hand-narrowed *undeclared* per-mode generators. The **coverage / consistency /
   region-coverage** meta-tests (§8) prove the layered cover; a follow-on **widening** pass pushes each
   generator to its strength boundary. This closes the last drift between generator and parser *and*
   between generator and the declared input-space partition.
   *(Landed. The migration first built one `TestDiffXRegions` driver per family (the deliberate
   intermediate); the end-state then collapsed all ~36 of them into a **single** generic spine-driven
   differential `TestDiffRegions` (`internal/mongotest/region_runs_diff_test.go`) over two registries —
   the build-tag split of §11.4c: a hermetic `regionFamilies()` (`region_runs_test.go`) binding each
   family's partition + coverage generator + per-region `(atom, region, ops)` data, and a conformance
   `regionRunGens()` attaching each run's corpus `genDoc`/`genSpec` (joined by `(family, label)`, pinned
   1:1 by `TestRegionRunGenBijection`). The driver reads each region from the spine, runs its bound
   generator over both backends, and applies the spine-declared compare; the coverage/consistency/
   region-coverage meta-tests collapse likewise to `TestRegionPartitionsConsistent` / `…Cover` /
   `TestRegionsCoverDeclaredParityRows`, and evidence to one `addAllRegionEvidence`. The generic driver
   collapses the families whose differential **fits its shape** — a single outcome-aware `$project` over an
   independent corpus + spec. **Three atoms keep bespoke drivers** because their differential does not:
   `$toHashedIndexKey` runs a dual-engine arm (an SBE `$project` plus a classic `find`/`$expr` over a random
   `int64` threshold, so the match set depends on the exact hash — engine-independence the single-`$project`
   shape can't express); `$convert` and `$toUUID` couple the corpus to the spec (the issue-deferred-cell
   skip `convDeferred(input, target)` depends on the *drawn* input, which the registry's independent
   `genDoc`/`genSpec` cannot share). Folding either would drop coverage, so keeping them bespoke is the
   faithful collapse — not all atoms unconditionally, only those whose differential is the common shape.)*

Each step landed with the adversarial review loop per chunk; the surface meta-tests stayed green at
every commit. The migration is complete: `internal/catalogue` is the single source of truth, every
family binds `Exec` against it, and the per-family bundled declarations are gone.

## 12. Resolved decisions

1. **Definition-metadata** — typed per-family structs (`surface.StageMeta` / `ExprMeta` / `CommandMeta`)
   in `surface` (vocabulary; the §8.1 ≥2-party rule), instances in `catalogue` — **not** a generic bag.
   Fields start from today's flags and **grow per-migration** as dispatch/generators consume them; no
   modeling of fields nothing reads. [§4, §7]
2. **Input-space guarantee** (was "unimplemented evidence policy") — subsumed by §3.1: the guarantee is
   a **total function over the input space**; regions are a layered strength-ordered cover of it; tests
   prove the whole space (run-them-all + coverage/consistency, §3.1). "Unsupported" is a region whose
   guarantee is loud. Only oracle-unexercisable regions (internal stages it rejects) are structural-only
   + the §8 backlog.
3. **Catalogue authoring** — per-family files under `internal/catalogue`, **data-only** builders.
   **Settled at §11.5 against the math family:** an atom's input regions are an **explicit
   `surface.Partition`** (not flat rows) — a strength-ordered, possibly-overlapping **layered cover**
   (§3.1). Each region declares its guarantee strength (data) and is realized by a **per-region generator
   + compare** in `mongotest` — the differential **runs them all** (no routing classifier). The §8
   **coverage / consistency** meta-tests enforce the layered cover; the **widening** pass tightens the
   value-level boundaries.
4. **Transition issue closed** — done: the migration landed and its lasting rationale was promoted into
   this doc (the runner-contract two-registry fork → §8.1; the ownership amendment → §9; the input-space
   region model → §3.1 and §12 item 7). The transition issue doc was then deleted per Issue triage; its
   history is in `git log --all -- docs/issues/surface-registry-transition.md`.
5. **Hermetic case→code switch** — **dropped.** The payload owns `expectedCode`, the live oracle proves
   it, and the recorded corpus (testing.md §8) is the proper hermetic pin when it lands. Removing the
   curated `stageParseErrorExpectedCode` switch deletes ~110 lines and the §1 spec-copy; code-
   correctness rides the live suite until the corpus subsumes it.

6. **Command option modeling** — **full collapse** (§13). Each command's option set is structured
   `CommandMeta` on the spine; the field set, the unsupported-option list, and the option/nested/index
   guarantee rows all derive from that single declaration. This replaces the three hand-maintained copies
   (`fieldSet` / `unsupportedCommandOptions` / guarantee rows) with one source; value-validation logic
   stays in `command` as the Exec analog. Chosen over the lighter "guarantee-only declaration only" and
   "disposition-only" variants because the redundancy is a structural-enforcement violation worth
   collapsing fully.

7. **Per-outcome region split (region-outcome-split)** — **landed.** §3.1's honest model is that a region's
   `Domain` is *exactly* the inputs its strength holds on, so **success / null / error are distinct declared
   regions** — never one success-region absorbing the null/error outcomes through `compareResults`'
   outcome-awareness. The §11.5 math pilot's deferred shortcut (a single success-region claiming its whole
   governed kind set, the null/error outcomes "riding free") is removed across every expr family. The operand-
   **kind** axis is a layered cover of `exprParity` (byteExact/logicalOrdered/boundedApprox success) /
   `nullResultRegion` (byte-exact null) / `exprEvalError` (errorCode) regions, with **`ClassifierToken`s**
   (test-side predicates that faithfully mirror prod — `domain-algebra.md` §0) for success/error boundaries
   *within* `OperandOther` (a string, a Timestamp, a date, a document, a valid-pair array). The orthogonal
   **structural** axis (wrong argument count) is `exprParseError` rows — ranged 28667 / fixed 16020 — declared
   *alongside*, never inside, the kind partition (§3.2). The multi-operand / positional / arg-shape space a
   single varying operand cannot reach rides a **regions-⊥-agreement** run per family (`domain-algebra.md` §6).
   Enforced by the generic run-them-all `TestDiffRegions` + the `TestRegionRunGeneratorsHonest` generator⊆Domain
   meta-test + the partition consistency/coverage/cover-declared-rows nets (§8). Genuinely **total** atoms — a
   strength that holds on every kind with no error/null sub-space ($type/$isArray/$isNumber, $getField,
   comparison/boolean, $toHashedIndexKey) — stay honestly single-region. This reconciles §3.1's "`Kinds` = the
   inputs on which the strength holds" with the runner set. (Promoted here at chunk close from the tracking doc
   that drove the migration; its history is in `git log --all -- docs/issues/region-outcome-split.md`.)

   **The agreement exception ($convert / the $to* shorthands / $toUUID).** These are the one family the kind
   split does *not* fit and that is *not* total. Their outcome — a byteExact converted value, a `ConversionFailure`
   241, or null — is a function of the **(input value × target type × onError/onNull presence)** *cell*, not of the
   input *kind*: the same kind (a string) is convertible to one target and a 241 to another, and an unconvertible
   cell is caught (→ onError, a success) only when `onError` is set (the `$to*` shorthands never set it, so they
   241). The split key is therefore value-within-cell, not kind — so success / null / error cannot be declared as
   separate kind regions (the §3.1 honest split has no kind boundary to cut on), and they are not total (they 241).
   They are a **regions-⊥-agreement** family (`domain-algebra.md` §6): the coupled `convertTrial`/`convertBinTrial`
   draws (input, target) together and the **outcome-aware `compareResults`** absorbs the success/241/null cells
   (both backends agree per cell). The spine keeps one partition per atom **for the surface declaration** (the
   guarantee rows), but that single region is the *agreement collapse* — NOT a per-outcome byteExact-success region
   (its consistency/coverage proofs are vacuous over the all-kinds domain, and it carries no generator⊆Domain
   honesty entry, exactly because there is no single-outcome kind region to be honest about). $toHashedIndexKey is
   adjacent on the coupled-trial driver but genuinely *total* (it hashes every value, never erroring), so it stays
   in the total bucket above; convert/$toUUID 241, so they are agreement, not total.

**Pinned at migration, not here:** the exact metadata fields per family (1) and the partition authoring
structure (3) — both finalized when stages migrate (§11.2) against real examples, per "design
holistically, build incrementally."

## 13. Structured command options — the option space tiles too

### 13.1 The three-way redundancy this replaces

`command` declares each option in **three disconnected places** that must agree. `find.collation`:

1. **`findFields`** (`command/command.go`) — a valid top-level field, so `validateFields` accepts it.
2. **`unsupportedCommandOptions["find"]`** (`command/validate.go`) — recognized-but-unimplemented, so
   `rejectUnsupportedCommandOptions` loud-fails it.
3. **`failLoud(FamilyOption, "find.collation", "simple collation")`** — the guarantee row mongotest
   proves.

One fact ("`find` accepts `collation` but loud-fails it"), three hand-maintained copies — a
structural-enforcement violation (the dual of §3's encoding ladder). The `errorCode` options
(`find.maxTimeMS` negative/non-numeric) are the same shape: the accepted-field/generic-arg set, the
validation logic, *and* the guarantee row. The option "families" (`option`, `nested-option`,
`index-option`, `index-key`) are not underdesigned because they are *guarantee-only* — they are
underdesigned because **an option's definition is shattered across validation, loud-fail, and contract,
with no single source.**

### 13.2 The model — an option is structured metadata of its command

> A command's **option space** is a clean disjoint **tiling** — each own option in exactly one trichotomy
> state (§3/§6), the disjoint special case of §3.1's per-`(atom,region)` guarantee (options carry a
> disposition, not a layered guarantee strength): the command declares its option set **once**, each
> option carries its disposition and any input-region contracts, and the field set (validation), the
> unsupported-option list (loud-fail), and the option guarantee rows (contract) all **derive** from that
> single declaration.

An own option is in exactly one of the **same trichotomy states** the atom dispatch carries (§6) — an
option is an input-region of its command (§3.1), so the per-`(atom,region)` trichotomy applies per option:

| Option state | Atom analog (§6) | In field set? | Unsupported (loud)? | Row? | Encoding |
|---|---|---|---|---|---|
| accepted / parity | bound | yes | no | no | `{Name}` |
| **opted-partial** (proven loud-fail) | declared + fail-loud contract | yes | yes | **yes** | `{Name, Loud:"region"}` |
| **unimplemented** (loud, en-route backlog) | declared-but-unbound (loud `115`) | yes | yes | **no** | `{Name, Unimplemented:true}` |
| unknown | undeclared | no | — (`40415`) | no | absent |
| generic arg | — | no | no | (contracts only) | `{Name, Generic:true}` |

`Loud`, `Unimplemented`, and `Generic` are pairwise exclusive, and `Contracts`/`Group` (reachable
sub-structure) attach only to a reachable option — an accepted own field or, for `Contracts`, a generic
arg — never to a loud-failing option, which is rejected wholesale on presence (all enforced by
`CommandMeta.Validate`). The **unimplemented** state is the load-bearing addition: moncko loud-fails many recognized options it has not
proven against the oracle (`find.tailable`, `update.runtimeConstants`, most `create` options), exactly as a
declared-but-unbound atom loud-fails `115`. Modeling it as opted-partial would falsely claim a proven
contract; omitting it would silently accept the option (a wrong result). The unsupported-option list
therefore derives from **both** loud states; only the proven (opted-partial) subset additionally carries a
row.

```go
// internal/surface — vocabulary (internal/surface/options.go)
type CommandMeta struct{ Options []OptionDecl }
type OptionDecl struct {
    Name          string           // the field name (e.g. "collation")
    Loud          string           // opted-partial: != "" → loud own field WITH a proven fail-loud row (the region)
    Unimplemented bool             // unimplemented backlog: loud own field with NO row (en route to parity)
    Generic       bool             // a generic arg (shared set): carries Contracts but is NOT a field-set entry
    Contracts     []OptionContract // errorCode / cursor-parity rows on this option
    Group         *OptionGroup     // nested sub-options (updates[], indexes[], aggregate.cursor)
}
type OptionContract struct {
    Kind   OptionContractKind  // OptionErrorCode | OptionCursorParity
    Region string
    Family Family              // row-family override for an irregular row (index "key" empty-pattern → IndexKey)
}
type OptionGroup struct {
    Family  Family             // the row family the sub-options take (FamilyNestedOption | FamilyIndexOption | …)
    Path    string             // "[]" for an array element, "" for a sub-document
    Options []OptionDecl
}
```

`CommandMeta` carries only the **option** surface. The command-atom guarantees (reply-parity rows, the
lenient fail-loud rows, and the command-level `errorCode` rows — strict "unknown top-level field" and
"missing collection") are declared **directly on the command `AtomDecl`** (like every other family's atom
guarantees), not in `CommandMeta`; whether a command is strict stays a `command`-side wrapper choice. Two
genuinely irregular rows that key to no single option — `find.min+max` (a min∧max *combination*) and the
standalone `text` index-key row — are **direct catalogue rows**, not derived. Instances live in
`internal/catalogue` (each command's `CommandMeta` rides its command `AtomDecl`).

### 13.3 What derives from the one declaration

From a command's `CommandMeta`, `internal/command` derives — no second hand-list:

- **the field set** (`validateFields`, `CommandMeta.FieldNames`) — the own (non-`Generic`) `Options`
  names (∪ the shared generic args, §13.5);
- **the unsupported-option list** (`rejectUnsupportedCommandOptions`, `CommandMeta.Unsupported`) — the
  `Options` that loud-fail: both opted-partial (`Loud != ""`) and unimplemented-backlog
  (`Unimplemented`). This is the single loud-fail mechanism — the ad-hoc per-command lists it replaces
  (`unsupportedCommandOptions`, `create`'s `createOptions`) are deleted;
- **the guarantee rows** (`CommandMeta.Rows`) — a `failLoud(FamilyOption, "cmd.opt", Loud)` for each
  `Loud` (opted-partial) option *only* (an `Unimplemented` option carries no row); an
  `errorCode`/`cursorParity` row for each option `Contract` (family from the enclosing group, or the
  contract's `Family` override); and nested rows for each `Group` (with its `Family` and `Path`). The
  command-atom `errorCode` rows (strict "unknown top-level field", "missing collection") are declared on
  the command `AtomDecl`, not derived here (§13.2).

The `find.collation` example collapses to a single line:
`{Name:"collation", Loud:"simple collation"}` — and the field set, the loud-fail, and the row all fall
out of it.

### 13.4 What stays in `command` — the Exec analog

The **value-validation logic** (is `maxTimeMS ≥ 0`? is `singleBatch` a bool?) is *behaviour*, not data —
it stays in `command`, the same way the typed `Exec` does (§5). An option's `Contracts` declare the
*contract* (which error regions exist and are proven); the handler implements the *check*. So an
`errorCode` contract is the contract→implementation split applied to a value rule: spine owns "there is a
`negative` error for `find.maxTimeMS`," `command` owns the comparison, mongotest owns the proof. The two
pieces of validation that are **purely structural** — unknown-field rejection and unimplemented-option
loud-fail — *do* collapse into derived code (they are `FieldNames`/`Unsupported` functions of the
declaration).

### 13.5 Family/path assignment and generic args

- **Family by position** (preserving today's row keys): top-level options → `FamilyOption`; an
  `update`/`delete` statement group (`updates[]`, `deletes[]`) → `FamilyNestedOption`; the
  `createIndexes` `indexes[]` group → `FamilyIndexOption`, with its `key` sub-option overridden to
  `FamilyIndexKey`. Each `OptionGroup` names its family; an option may override (the index `key`). The
  row name path is computed from the command + group paths (`update.updates[].collation`).
- **Generic args** (`apiVersion`, `$db`, `maxTimeMS`, …) stay a **single shared set** (they apply to
  every command — not duplicated per command). A command may still attach per-command `errorCode`
  contracts to a generic arg it value-checks (`find.maxTimeMS` negative) via an `OptionDecl` with
  `Generic: true` and non-empty `Contracts` — declaring the contract without adding a field-set entry.

### 13.6 Collapse-check & what it fulfills

This is the Structural-enforcement collapse (redundant representations → one source) applied to the
option surface, and it finally delivers surface.md §11.1's "command carries the most definition-metadata
(option sets)" — the field sets become spine `CommandMeta`, not `command`-local `fieldSet`s. It does not
make the spine *finer* (no behaviour moves onto it; value-checks stay in `command`) nor *coarser*
(every current row is still produced, with the same key) — it is the faithful collapse of the three
copies into one. The guarantee-only families need no separate dispatch mechanism: their atoms are the
**derived** rows of command option declarations, not loose lists.

### 13.7 Transition

Replaces the command step of §11.3:

1. Add `surface.CommandMeta`/`OptionDecl`/`OptionContract`/`OptionGroup` (vocabulary) + the derivation
   methods (`FieldNames`, `Unsupported`, `Rows(prefix)`) on `CommandMeta` in `internal/surface`. **Done**
   (`internal/surface/options.go`, unit-tested).
2. Author each command's `CommandMeta` in `internal/catalogue/command.go` (the single source). Verify the
   derived field set == today's `fieldSet`, the derived unsupported set == `unsupportedCommandOptions`,
   and the derived rows == today's `SurfaceGuarantees()` command/option/index rows (exact, both ways).
3. `command` consumes the derived field set / unsupported set (deleting the hand-lists) and binds the
   command handlers via `surface.Bind(catalogue.Commands(), …)` with the §6 three-way dispatch `Bound`
   guard (a recognized-but-unbound command returns a loud `CommandNotSupported` echoing the original-case
   name, never a nil-handler panic).
4. `SurfaceGuarantees()` returns the derived rows; mongotest selection is unchanged (same keys). *(§11.4d
   later folded this into the spine selector `catalogue.Guarantees()` and dropped the per-package wrapper.)*

Build the model + derivation first behind the existing meta-tests; migrate commands against the
exact-equality checks of step 2 so the collapse is provably behaviour-preserving.

## References
- [`architecture.md`](architecture.md) §0 (trichotomy), §1 (spec ownership), §3.4/§5.3 ([D4]
  single-declaration facility), §4 (package graph), §6 (scope ledger).
- [`testing.md`](testing.md) §6 (generators read operator-declaration metadata), §9 (coverage ↔
  ledger ↔ dispatch binding).
