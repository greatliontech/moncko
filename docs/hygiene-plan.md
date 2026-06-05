# Hygiene Plan

This is the active hygiene roadmap. It tracks structural cleanup that should stay visible across
context compaction. Checkboxes are updated as slices land.

Authoritative contracts still live in `docs/design/`; this plan is not a spec override.

## Testing Harness

- [x] Split `internal/mongotest/differential_test.go` into context files along existing section seams.
- [x] Add narrow seeded-operation/post-state helpers for mutation-style differentials.
- [x] Introduce an explicit compare-mode/config type so call sites declare the contract-relevant
  projection as data, not by choosing similarly named helper functions.
- [x] Migrate existing compare helpers (`compareResults`, `compareResultsLogical`,
  `compareResultsApprox`, mutation post-state checks) onto the compare-mode/config type.
- [x] Keep passthrough documents byte-exact by construction in the compare config; require explicit
  constructed-path entries for any nested field-order relaxation.
- [x] Centralize common sorted post-state reads and seed/reset wrappers where they do not change rapid
  draw order or generated distributions.
- [x] Add small corpus/document builders for repeated raw-document construction (`docWithID`,
  `rawDoc`, distinct-key corpus helpers) without collapsing domain-specific generators prematurely.
- [x] Consolidate outcome projection helpers where command replies share shape: insert/delete/update
  counts, command-error code, write-error codes.
- [x] Revisit generator families after compare/config cleanup: numeric scalar families, date corpus
  shapes, and small value arrays are candidates; domain-specific generators stay local until repeated
  structure is demonstrated.

## Package Shape

- [x] Extract `internal/pipeline` only after a concrete repeated seam justifies movement; `command`
  remains the wire/reply adapter and `pipeline` owns stage parse/execute.
- [x] Evaluate extracting pipeline stage parsing/execution from `internal/command` into an
  `internal/pipeline` package once the shared aggregate/update-pipeline stage model stabilizes.
- [x] Before any pipeline package extraction, read `docs/design/pipeline.md` and preserve the contract:
  pipeline is an ordered stage AST/execution layer consumed by aggregate and update pipelines, while
  command owns wire/reply translation.
- [ ] Do not merge packages unless dependency direction or duplicated behavior demonstrates the merge;
  avoid cosmetic package churn.

## Command / Pipeline Code Hygiene

- [x] Identify and move the stable stage parse/exec seam from `command` into `pipeline`.
- [x] Centralize command-owned cursor first-batch and exhausted cursor reply helpers.
- [x] Centralize command-owned write request document-list helpers.
- [x] Centralize command-owned insert/update/delete write outcome reply helpers.
- [x] Keep command dispatch as the command-owned strict-field envelope plus handler table; avoid a
  separate validation registry.
- [x] Continue collapsing duplicate aggregation/update-pipeline behavior at parse/bind boundaries when
  the same stage semantics are consumed by both paths.
- [x] Keep window/group/densify helpers local unless a cross-stage abstraction has repeated real users;
  survey found existing narrow reuse at accumulator/parser seams, not a new extraction target.

## Guardrails

- [ ] Each hygiene slice must run `task verify`.
- [ ] Any conformance-tagged change must at least compile with `go test -c -tags conformance ...`.
- [ ] Any compare/generator/harness change should run `task conformance` unless the change is plainly
  outside the live differential path.
- [ ] Run the adversarial review loop per committed slice.
- [ ] Prefer small, behavior-preserving commits; if a hygiene change fixes a demonstrated comparison or
  harness bug, state the diagnosis in the review/commit context.
