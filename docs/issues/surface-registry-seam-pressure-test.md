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
covered by a weaker but still explicit projection, a fail-loud fixture, an error-code comparison, or a
tracked deferral. The registry shape must represent that directly instead of treating a surface atom as a
single status bit.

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
the excluded complement is visible and claimed as another guarantee, fail-loud, oracle error, or filed
deferral.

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
