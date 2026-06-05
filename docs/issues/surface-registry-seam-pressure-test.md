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

## Resolution target

Before committing the current fail-loud coverage-ledger design, pressure test the registry seam across
the command, option, query, expression, pipeline, and index surfaces. Then either:

- implement the smallest registry shape that binds production behavior to coverage accounting, or
- keep the explicit fixture ledger and record why a registry would be premature.
