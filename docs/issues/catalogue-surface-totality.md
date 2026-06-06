# Catalogue surface totality — declared atoms with no guarantee row

Lands: when the catalogue is made a total guarantee function (every dispatched atom carries an attributed
guarantee row) and the `TestSurfaceFamiliesAreTotal` enforcement net (below) is added green

## The finding

`docs/design/surface.md` §3.1 says the surface is a **total guarantee function over the input space** —
every implemented atom carries a declared guarantee, and "unsupported is a region whose guarantee is loud"
(§12.2). In practice the catalogue is **far from total**: most declared atoms are *dispatched* (the family
binds or recognizes them) but carry **no guarantee row**, so they are tested only as incidental nodes of
broad differentials (or, for unimplemented ones, not declared loud at all) rather than *attributed* on the
catalogue surface. A census (the probe test below) over the dispatch families finds bare declared atoms:

| family | bare declared atoms |
|---|---|
| command | 30 |
| query-path | 45 |
| query-pathless | 20 |
| stage | 77 |
| expr | 18 (all recognized-but-unimplemented — the implemented expr surface is now total) |

`surface.Bind` enforces binding ⊆ declaration; nothing enforces the converse (a declared/bound atom carries
a row), which is why this gap is silent. The expr **combinator/`$rand`** slice of it was closed (commit
`refactor(surface): attribute the combinator + $rand expr atoms on the catalogue (§3.1)`): the EvidenceExprTree
(broad-tree-covered) and EvidenceExprRand (non-deterministic contract) runners are the pattern for attributing
"covered by a broad differential, not an operand-kind region" atoms.

## Two sub-classes

1. **Implemented-but-unattributed** — bound atoms exercised by a broad differential but with no row: e.g.
   stages `$unwind`/`$set`/`$unionWith`/`$skip`/`$sortByCount`/… (covered by `TestDiffUnwindRapid`/
   `TestDiffUnionWithRapid`/the aggregate-shape tests), the query path/pathless operators, and command
   options. Each needs a guarantee row bound to its existing differential — the EvidenceExprTree precedent
   generalizes (a per-family "differential-covered" runner, evidence-mapped like exprParity), or the atom
   gets a proper region/payload row.
2. **Unimplemented-without-a-loud-row** — recognized-but-unimplemented atoms that dispatch to loud 115 but
   declare no failLoud row: e.g. expr `$avg`/`$min`/`$max`/`$median`/`$percentile`/`$stdDev*`/`$firstN`/
   `$lastN`/`$dateFromString`/the `$_internal*` set. `catalogue.unimplementedGuarantees` returns a failLoud
   row only for `$sum`/`$function`; the rest return `nil`. §3.1/§12.2 want each to declare its loud guarantee
   (a failLoud row), so the surface states "recognized, loud-unimplemented" rather than going silent.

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
