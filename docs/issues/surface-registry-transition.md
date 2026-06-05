# Surface registry implementation and testing transition

Lands: when conformance coverage is selected from surface guarantee rows instead of test-local surface lists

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

## Landed shape

- `internal/surface` defines data-only declarations: `Family`, `Atom`, `Guarantee`, `Expectation`,
  `Compare`, `Oracle`, `Placement`, and a typed `Registry[T]` whose executable payload stays owned by the
  family package.
- Command dispatch is built from `commandSpec` declarations and a typed command registry. Command option
  fail-loud rows live next to the command package's validation source.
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

## Open transition checks

- [x] Create `internal/surface` and typed package-local registries.
- [x] Move command, query, expression, and pipeline production seams to package-owned surface
  declarations where this is the smallest correct shape.
- [x] Attach fail-loud fixture evidence and rapid-test labels to family-declared guarantee rows.
- [x] Add hermetic meta-tests for duplicate family declarations, missing evidence, stale evidence, enum
  values, issue-path notes, and bounded-double path constraints.
- [x] Add a row-driven fail-loud conformance path in parallel with the existing fixture-driven tests.
- [ ] Remove fail-loud fixture-driven selector loops once the row-driven path and the transition meta-test
  have run together and no longer need the duplicate regression net.
- [ ] Derive or validate the math/trig/decimal parity rapid operator sets from the declared surface rows
  they cite as evidence.
- [ ] Extend the same declaration-driven evidence pattern to the remaining parity/error-code conformance
  families whose current tests enumerate their own command, stage, operator, or option sets.
- [ ] Promote the lasting rationale into kept-current design docs, then delete this issue doc and its
  index entry.

## Constraints

- No global mutable registration or `init()` aggregation.
- No universal executor in `internal/surface`; typed execution stays in the owning package.
- No unprobed guarantee rows. If a region is not probed, it is not declared as an executable guarantee.
