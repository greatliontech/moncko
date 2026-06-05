# Surface registry seam pressure test

Lands: after compact, before committing the fail-loud coverage-ledger design

## Context

The fail-loud conformance work exposed a test-maintenance seam: fixture coverage needs to track the same
recognized surface that production dispatch/parsing uses. A first attempt considered parsing Go source
from tests to discover command dispatch entries, but that is heavier than the problem warrants and does
not generalize cleanly across command, query, expression, pipeline, and index-option surfaces.

The candidate direction is to make each owning package declare a small surface registry that is also the
implementation source of truth. Tests would validate registry coverage instead of maintaining an
independent catalogue.

## Candidate shape to pressure test

- A small `internal/surface` package defines data-only atoms such as `command:serverStatus`,
  `option:find.collation`, `query:$where`, `expr:$function`, `stage:$geoNear`, and
  `external:text-index`.
- Each owning package declares its own registry next to the implementation seam.
- Production dispatch/parsing is built from that registry where feasible, so registry and behavior cannot
  drift apart.
- Conformance tests consume the same registry and require every fail-loud atom to have either an
  `oracleOKMonckoUnsupported` fixture or an explicit non-oracle-reachable reason.
- Avoid global mutable `init()` registration unless there is a concrete reason; package-local registries
  and explicit aggregation are easier to audit.

## Pressure-test questions

- Command dispatch: can `command` replace the current `commands` map with a typed `commandSpec` slice
  without making dispatch less clear?
- Command options: can unsupported option lists like `find`'s `collation` / `let` / `min` / `max` be the
  same list used by runtime rejection and by the surface registry?
- Nested write options: can `updates[].collation`, `updates[].sort`, and `deletes[].collation` be
  represented without a separate second validation walker?
- Query operators: can path/pathless recognized-unimplemented operators expose atoms from the same parser
  dispatch sets used by `query.Parse`?
- Expression operators: can `unimplementedExprOps` and accumulator-as-expression names expose atoms
  without conflating true expressions with group/window accumulators?
- Pipeline stages: can `knownStages`, `implementedStages`, and placement-restriction sets expose atoms
  without losing distinct errors such as facet-disallowed versus unimplemented?
- Index key kinds/options: can external-engine key kinds (`text`, `2d`, `2dsphere`, `geoHaystack`) and
  unsupported index options share a registry with `parseIndexSpec` while preserving normal B-tree index
  parity?
- Oracle reachability: should non-oracle reasons live in the conformance package, in the registry atom,
  or in a separate fixture ledger?
- Scope: what is the smallest registry shape that fixes drift without introducing a generic framework?

## Current concern

AST/source parsing in tests will work, but it is likely the wrong seam: it couples tests to syntax and
does not make production code depend on the same source of truth. The registry approach is preferable if
it stays package-local, typed, and minimal.

## Parity-partition finding

A recognized surface is not one behavioral guarantee. Some rapid differentials deliberately use a narrow
input envelope because that envelope is byte-faithful, while the rest of the MongoDB-valid input space is
covered by a weaker but still explicit projection, a fail-loud fixture, or an error-code comparison. The
registry shape must represent that directly instead of treating a surface atom as a single status bit.

The useful unit is:

```text
surface atom + input region -> expectation + compare mode + evidence
```

Examples:

- `expr:$exp`, region `int/long/double` -> oracle OK, moncko OK, bounded double approximation, covered by
  `TestDiffMathRapid`.
- `expr:$exp`, region `decimal` -> oracle OK, moncko `CommandNotSupported(115)`, tracked by the decimal
  math issue and fail-loud coverage.
- Decimal arithmetic, region `decimal+int/long` -> oracle OK, moncko OK, byte-exact rapid coverage.
- Decimal arithmetic, region `decimal+double` -> oracle OK, moncko OK, value/logical coverage; byte-level
  NaN payload and cohort differences remain tracked in `decimal-update-bytes.md`.

The registry-ledger meta-test should therefore require either a whole-surface guarantee row or explicit
partition rows whose complement is accounted for. Narrow byte-faithful generators are acceptable only when
the excluded complement is visible and claimed as another executable guarantee: parity under another
compare mode, fail-loud, or error-code parity.

## Pressure-test result

The registry axis is not only `family`. The unit that must be covered is the product of several axes:

```text
surface family x atom x input region x expectation x compare mode x oracle reachability x error placement x evidence
```

Where:

| Axis | Examples | Why it matters |
|---|---|---|
| Family | command, option, nested write option, query path op, query pathless op, expression, pipeline stage, index spec field, index key kind, external engine | The same spelling can mean different things in different families, e.g. `expr:$sum`, group accumulator `$sum`, and window `$sum` |
| Atom | `command:serverStatus`, `option:find.collation`, `query-path:$geoWithin`, `expr:$function`, `stage:$geoNear`, `index-key:text` | Atoms bind to production recognition seams |
| Input region | `int/long/double`, `decimal`, `decimal+int/long`, `with collation`, `in $facet`, `update pipeline`, `standalone oracle` | One atom can have multiple behavioral guarantees |
| Expectation | oracle OK + moncko OK, oracle OK + moncko 115, same error code | A surface row is an executable guarantee claim, not just a recognized-name entry |
| Compare mode | `byteExact`, `logicalOrdered`, `logicalSet`, `boundedDoubleApprox`, `errorCode`, `oracleOKMonckoUnsupported` | Narrow byte-faithful tests must have visible complement rows |
| Oracle reachability | standalone OK, standalone rejects, separate oracle config required | The pinned standalone oracle bounds this ledger; a replica-set/auth/sharded oracle is a separate ledger/suite, not a placeholder row |
| Error placement | command error, write error, parse-time, eval-time, lite-parse, facet/update placement error | Moving a row across placement can change behavior even when the code is the same |
| Evidence | conformance fixture, rapid test, unit/meta-test | Every guarantee claim needs executable evidence |
| Implementation note | optional `docs/issues/<file>.md` | Tracks why the current executable guarantee is fail-loud or weaker than byte-exact; it is not a guarantee row |

This means the production registry and conformance ledger are related but not identical:

- Owning production packages expose atoms and static classification next to the dispatch/parser seam.
- `internal/mongotest` owns guarantee rows, oracle fixtures, compare modes, and evidence labels.
- A row key is `(atom, region)`, not only `atom`.
- A meta-test rejects duplicate rows and requires every claimed fail-loud atom to have either an
  `oracleOKMonckoUnsupported` fixture or a same-code standalone oracle rejection row.
- Parser/dispatch registries can land as metadata first; replacing parser switches is a later step only
  where it makes the production code simpler.

## Family pressure-test findings

| Family | Current seam | Registry pressure-test outcome |
|---|---|---|
| Command dispatch | `internal/command/command.go` `commands` map | Fits a package-local `commandSpec` slice that can build the dispatch map and expose command atoms; validate duplicate/lowercase names at build time |
| Command options | `findFields`, `aggregateFields`, handler-local `rejectUnsupportedOptions` calls | Needs option atoms with states such as parsed, accepted/ignored, and unsupported; do not fold generic args into every command |
| Nested write options | `updateStatementFields`, `deleteStatementFields`, statement parser checks | Fits nested atoms like `option:update.updates[].collation`, but must preserve error precedence such as `multi + sort` producing `FailedToParse` before loud unsupported |
| Query operators | `parsePathOp`, `parsePathless`, source catalogue tests | Fits `query-path` and `query-pathless` atom families; `$regex`/`$options` pairing and `$expr` seam need explicit special statuses |
| Expressions | `parseExprOp` switch plus `unimplementedExprOps` | Fits expression atoms, but guarantees need regions because parse-time implemented ops can still be runtime fail-loud for decimal inputs |
| Pipeline stages | `implementedStages`, `knownStages`, placement maps | Fits stage atoms with flags for implemented, known-unimplemented, facet-disallowed, write-stage, collectionless source, and update-allowed; preserve unknown vs unimplemented vs placement errors |
| Index spec / key kinds | `parseIndexSpec`, text key detection, unsupported index options | Fits index-field and index-key atoms; keep parsing/emitted-document ordering bespoke to avoid changing index reply parity |
| Guarantee ledger | `internal/mongotest/*_diff_test.go`, compare helpers, fail-loud fixtures | Ledger lives in conformance code and points at test evidence; it models guarantee rows and complement accounting rather than production dispatch |

## Shape decision

The smallest shape that survives the full matrix is:

```text
Atom:       family + name + optional owner/context
Region:     named input/context partition
Expectation: parity | fail-loud | error-code
Compare:    byteExact | logicalOrdered | logicalSet | boundedDoubleApprox | errorCode | oracleOKMonckoUnsupported
Oracle:     standaloneOK | standaloneRejects
Placement:  commandError | writeError | parseTime | evalTime | liteParse | containerRestriction
Evidence:   test/fixture label
Note:       optional docs/issues/<file>.md rationale for current non-byte/non-parity implementation state
```

`deferred` is not part of this guarantee model. It is an implementation-tracking state in issue docs. A
row in the test ledger always states the current executable guarantee and the compare mode under which the
test passes. If an implementation issue exists, it is a note attached to that row, not the row's
expectation or comparison. Likewise, an unprobed region is not a ledger row; either probe it and encode the
resulting executable guarantee, or keep it as an implementation/internal issue until it can be probed.

The shape covers mixed ranges by using multiple rows for the same atom, each with a named region. For
example:

| Atom | Region | Expectation | Compare | Evidence |
|---|---|---|---|---|
| `expr:$exp` | `int/long/double` | parity | `boundedDoubleApprox` | `TestDiffMathRapid` |
| `expr:$exp` | `decimal` | fail-loud | `oracleOKMonckoUnsupported` | decimal math fail-loud fixture; note `decimal-math-ops.md` |
| decimal arithmetic | `decimal+int/long` | parity | `byteExact` | `TestDiffDecimalArithBytesRapid` |
| decimal arithmetic | `decimal+double value` | parity | `logicalOrdered` | `TestDiffArithmeticRapid`; note `decimal-update-bytes.md` for the non-byte representation boundary |

Rows for one atom must be either a whole-surface row or a set of explicit regions whose complement is
accounted for by another row. That is how a byte-faithful rapid test can stay narrow without silently
claiming the full MongoDB-valid range.

The shape deliberately avoids global mutable registration. Package-local registries own atoms; explicit
aggregation in tests owns coverage.

## Implementation checklist from pressure test

- [ ] Define minimal data-only atom and guarantee-row types; keep evidence/test semantics out of
  production packages.
- [ ] Add package-local command atoms for dispatch, plus option/nested-option/index atoms where the
  existing lists already exist.
- [ ] Add query path/pathless atom views without replacing parser switches in the first cut.
- [ ] Add expression atom views and guarantee regions for known partitioned math/decimal cases.
- [ ] Add pipeline stage atom views for recognition and placement flags without replacing stage parser
  switches in the first cut.
- [ ] Move fail-loud fixtures into ledger rows keyed by `(atom, region)`, preserving current executable
  fixtures.
- [ ] Add a hermetic meta-test for duplicate rows, missing fail-loud fixtures or same-code oracle
  rejection rows, and bounded compare path constraints.
- [ ] Keep byte-faithful sibling tests and add explicit complement rows instead of widening their input
  envelopes beyond the byte-faithful region.
- [ ] After registry-backed meta-tests pass, delete or retarget this issue doc by promoting the rationale
  into the kept-current testing/surface docs.

## Immediate approximate-compare hardening

`approx` must not be a generic safety valve. It is acceptable only as a narrowly justified compare mode for
explicitly named top-level double-valued result paths whose last bits are not contractually reproducible
between MongoDB's implementation path and moncko's implementation path. It must still require exact
success/failure parity, document count, field shape, BSON type, unlisted finite double paths, non-double
values, arrays, and all structural properties. Same-type double NaN payload/sign remains the documented
logical-compare non-contract, not part of bounded approximation.

Next steps:

- [x] Rename `compareApprox` / `approxSpec()` as bounded double approximation, not general approximate
  parity.
- [x] Update `docs/design/testing.md` so the compare-mode contract includes this bounded mode and still
  forbids generic fuzzy normalization.
- [x] Add or tighten compare-harness tests proving the bounded mode relaxes only explicitly named
  top-level double scalar paths and does not relax BSON type, document shape, array order, field presence,
  unlisted finite double paths, or non-double values; error-code comparison remains outside document
  compare modes.
- [x] Audit every bounded-double approximation call site and ensure its comment states the exact
  non-contractual low-bit source that justifies bounded double approximation.
- [ ] Keep byte-faithful sibling tests where a stronger subdomain exists; add explicit complement rows in
  the registry ledger instead of widening the byte test beyond its faithful envelope.
- [ ] Make the surface registry candidate support multiple guarantee rows per atom, keyed by named input
  region.

## Resolution target

Before committing the current fail-loud coverage-ledger design, pressure test the registry seam across
the command, option, query, expression, pipeline, and index surfaces. Then either:

- implement the smallest registry shape that binds production behavior to coverage accounting, or
- keep the explicit fixture ledger and record why a registry would be premature.
