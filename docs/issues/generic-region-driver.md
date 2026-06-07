# Generic spine-driven differential driver — collapse the per-family drivers

Lands: NOW — the precondition (per-family region authoring, incl. the final comparison/boolean families) is
complete and conformance-green, so the generic driver collapses the **complete** family set in
one pass: the ~23 per-family `TestDiffXRegions` drivers + their hermetic meta-tests into one generic
spine-driven driver over every atom's partition + a `region → generator` (and `classifier-token →
predicate`) registry

## State

The §11.5 partition-differential migration is **complete per family**: every expr atom that had a
standalone parity differential now has a spine `Partition` + a `TestDiffXRegions` conformance driver +
the three hermetic meta-tests (`…PartitionConsistency` / `…PartitionCoverage` /
`…RegionsCoverDeclaredParityRows`). Math, arith, type-op, bitwise, array-op, string-required,
string-case, byteExact-string, date-extractors, `$reduce`, `$map`/`$filter`, `$range`, `$sortArray`/
`$zip`, set-ops, `$round`/`$trunc`, regex, field-access, array-input-logical, object, date cluster,
ts, hashed, and convert all landed and pass `task conformance` at 1000 checks/region.

The §11.5 plan's **end-state** (`docs/design/surface.md` §11 step 5; §12.3) is a **single generic
driver**, not ~20 per-family ones. The per-family form was the deliberate intermediate ("per-family
drivers now, generalize at the end once every family's region run-kinds are known"); that condition is
now met.

## The work

1. **One generic driver** over `catalogue`'s full set of expr partitions: for each atom's partition,
   run each region's generator, derive the compare from the region (`compareSpecForRegion`), and
   `compareResults`. `TestDiffMathRegions` is the prototype; the per-family drivers (incl. the
   cluster-local `runStringByteExactRegion` / `runArrayLogicalRegion` helpers) collapse into it.
2. **A `region → generator` registry** in mongotest (and a `classifier-token → predicate fn` registry
   for any classifier-characterized region), joined to the spine region **by name** — the same
   production↔test boundary as `Exec`/runners. A new op then needs only: declare the partition + register
   its generator.
3. **Collapse the hermetic meta-tests** similarly — the three per-family meta-tests become generic
   passes over the full partition set (consistency / coverage / region-coverage), driven by the
   registry, replacing the per-family clones.
4. **Evidence wiring** — `surfaceEvidence()`'s ~per-family `addXRegionEvidence` calls collapse to one
   spine-driven derivation (each region's evidence label derived from its driver + binding uniformly).

## Constraints (carry forward)

- The region **Name** is the guarantee row's `Region` string and the evidence join key — byte-identical
  rows depend on it; broaden `Kinds`, never rename (§11.5 gotcha).
- Coverage stays a static proof only where the region characterization is **decidable** (`Kinds`, or a
  type-decidable classifier token); value-level boundaries stay the widening discipline.
- Composes with `region-outcome-split.md` (the per-outcome tightening): the generic driver must "run
  them all" over whatever regions a partition declares, so it works unchanged whether a family is thin
  (one success-region) or tight (success/error/null) — build the generic driver against the region
  *interface*, not the current thin shape.

## Resolution

Land the generic driver + registries; delete the per-family drivers/meta-tests; promote the lasting
end-state rationale into `docs/design/surface.md` §11/§12; then resolve the §11.5 portion of
`surface-registry-transition.md`. Delete this issue on completion (git holds history).
