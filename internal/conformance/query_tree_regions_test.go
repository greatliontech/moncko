package conformance

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
	"github.com/greatliontech/moncko/internal/surface"
)

// The implemented query operators (path: $eq/$gt/…/$bits*/$regex; pathless: $and/$or/$nor/$comment/$expr)
// carry an EvidenceQueryTree "matcher tree" guarantee row each, evidenced by the genFilter matcher-tree
// differential (TestDiffFindRapid) which exercises each as a filter node and byte-exactly compares the
// selected documents (ordered by _id). The runner is evidence-mapped (nonPayloadRunners), like exprTree —
// no payload checker/executor twin.

// genFilterOps are the query operators genFilter/genFieldPredicate (query_diff_test.go), plus the
// top-level genTopFilter wrapper, emit as matcher-tree nodes — the evidence that TestDiffFindRapid
// exercises each EvidenceQueryTree atom. It MUST stay in sync with those generators;
// TestQueryTreeAtomsAreGenFilterEmitted pins it equal to the declared query-tree atoms
// (catalogue.QueryPathTreeAtoms ∪ QueryPathlessTreeAtoms) — both directions — so a declared row whose
// generator stopped emitting it (its evidence gone silent), or a generator op with no declared row, fails
// loudly.
var genFilterOps = []string{
	// path predicates (genFieldPredicate)
	"$eq", "$ne", "$gt", "$gte", "$lt", "$lte", "$in", "$nin", "$exists", "$type", "$size", "$mod",
	"$all", "$elemMatch", "$not", "$regex", "$options",
	"$bitsAllSet", "$bitsAnySet", "$bitsAllClear", "$bitsAnyClear",
	// pathless (genFilter logical clauses + $expr + $alwaysTrue/$alwaysFalse via genAlwaysBool;
	// $comment via genTopFilter)
	"$and", "$or", "$nor", "$expr", "$comment", "$alwaysTrue", "$alwaysFalse",
}

func addQueryTreeRegionEvidence(m map[string][]string) {
	for _, op := range catalogue.QueryPathTreeAtoms() {
		key := evidenceKey(surface.FamilyQueryPath, op, "matcher tree")
		m[key] = append(m[key], "TestDiffFindRapid")
	}
	for _, op := range catalogue.QueryPathlessTreeAtoms() {
		key := evidenceKey(surface.FamilyQueryPathless, op, "matcher tree")
		m[key] = append(m[key], "TestDiffFindRapid")
	}
}

// addSampleRateEvidence attributes $sampleRate's EvidenceSampleRate "argument" row to its non-determinism
// contract tests (the query-family analogue of addExprRandEvidence): TestDiffSampleRateRapid lowers the
// parse contract (boundary determinism + 0<p<1 acceptance + invalid-arg error-code parity), and
// TestDiffSampleRateNotFolded pins the probabilistic case as a per-document selection.
func addSampleRateEvidence(m map[string][]string) {
	key := evidenceKey(surface.FamilyQueryPathless, "$sampleRate", "argument")
	m[key] = append(m[key], "TestDiffSampleRateRapid", "TestDiffSampleRateNotFolded")
}

// TestQueryTreeAtomsAreGenFilterEmitted pins the EvidenceQueryTree rows (catalogue.QueryPathTreeAtoms ∪
// QueryPathlessTreeAtoms) equal to the operators genFilter actually emits (genFilterOps) — both directions.
func TestQueryTreeAtomsAreGenFilterEmitted(t *testing.T) {
	emitted := map[string]bool{}
	for _, op := range genFilterOps {
		if emitted[op] {
			t.Errorf("genFilterOps lists %q more than once", op)
		}
		emitted[op] = true
	}
	declared := map[string]bool{}
	for _, op := range catalogue.QueryPathTreeAtoms() {
		declared[op] = true
	}
	for _, op := range catalogue.QueryPathlessTreeAtoms() {
		declared[op] = true
	}
	for op := range declared {
		if !emitted[op] {
			t.Errorf("query-tree atom %q is declared but genFilter does not emit it (genFilterOps) — its EvidenceQueryTree evidence is vacuous", op)
		}
	}
	for op := range emitted {
		if !declared[op] {
			t.Errorf("genFilterOps lists %q but it has no declared EvidenceQueryTree row", op)
		}
	}
}

// TestQuerySurfaceIsTotal pins §3.1 totality for the query families: every declared path and pathless
// operator carries at least one guarantee row — a matcher-tree row (implemented), a failLoud row
// (client-facing unimplemented), or a bothReject row (internal-only unimplemented mongod rejects). A bare
// declared atom (dispatched but unattributed) has zero rows and fails here. This is the converse of
// surface.Bind's binding⊆declaration panic; the cross-family net is the global TestSurfaceFamiliesAreTotal
// (docs/design/surface.md §8).
func TestQuerySurfaceIsTotal(t *testing.T) {
	for _, fc := range []surface.FamilyCatalogue{catalogue.PathOps(), catalogue.PathlessOps()} {
		withRows := map[string]bool{}
		for _, row := range fc.Guarantees() {
			withRows[row.Atom.Name] = true
		}
		for _, name := range fc.Names() {
			if !withRows[name] {
				t.Errorf("%s atom %q is declared but carries no guarantee row (bare) — every dispatched atom must declare an attributed guarantee (docs/design/surface.md §3.1)", fc.Family(), name)
			}
		}
	}
}
