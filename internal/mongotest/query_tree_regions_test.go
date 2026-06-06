package mongotest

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
	// pathless (genFilter logical clauses + $expr; $comment via genTopFilter)
	"$and", "$or", "$nor", "$expr", "$comment",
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
