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
