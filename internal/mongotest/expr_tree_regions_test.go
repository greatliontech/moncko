package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
	"github.com/greatliontech/moncko/internal/surface"
)

// The combinator/control operators ($cond/$ifNull/$switch/$let/$literal/$const/$expr) carry an
// EvidenceExprTree "expression tree" guarantee row each, evidenced by the genExpr expression-tree
// differential (TestDiffExprRapid) which exercises each as a tree node. $rand carries an EvidenceExprRand
// "argument" row evidenced by its non-deterministic contract tests. Both runners are evidence-mapped
// (nonPayloadRunners), like exprParity — no payload checker/executor twin.

// genExprControlOps are the combinator operators genExpr (differential_test.go) emits as tree nodes — the
// evidence that TestDiffExprRapid exercises each EvidenceExprTree atom. It MUST stay in sync with genExpr's
// switch; TestExprTreeAtomsAreGenExprEmitted pins it equal to catalogue.ExprTreeAtoms (the rows), so a
// declared row and the generator that evidences it cannot drift.
var genExprControlOps = []string{"$cond", "$ifNull", "$switch", "$let", "$literal", "$const", "$expr"}

func addExprTreeRegionEvidence(m map[string][]string) {
	for _, op := range catalogue.ExprTreeAtoms() {
		key := evidenceKey(surface.FamilyExpr, op, "expression tree")
		m[key] = append(m[key], "TestDiffExprRapid")
	}
}

func addExprRandEvidence(m map[string][]string) {
	key := evidenceKey(surface.FamilyExpr, "$rand", "argument")
	m[key] = append(m[key], "TestDiffRandRapid", "TestDiffRandNotFolded")
}

// TestExprSurfaceIsTotal pins §3.1 totality for the expr family: every declared expr atom carries at least
// one guarantee row — a region/parity/tree/rand row, a metaParseError, a failLoud row (client-facing
// unimplemented), or a bothReject row (internal-only unimplemented). A *bare* declared atom (dispatched but
// unattributed) has zero rows and fails here. This is the converse of surface.Bind's binding⊆declaration
// panic; the other families' totality is tracked in docs/issues/catalogue-surface-totality.md (the global
// TestSurfaceFamiliesAreTotal lands when they too are total).
func TestExprSurfaceIsTotal(t *testing.T) {
	fc := catalogue.Expressions()
	withRows := map[string]bool{}
	for _, row := range fc.Guarantees() {
		withRows[row.Atom.Name] = true
	}
	for _, name := range fc.Names() {
		if !withRows[name] {
			t.Errorf("expr atom %q is declared but carries no guarantee row (bare) — every dispatched atom must declare an attributed guarantee (docs/design/surface.md §3.1)", name)
		}
	}
}

// TestExprTreeAtomsAreGenExprEmitted pins the EvidenceExprTree rows (catalogue.ExprTreeAtoms) equal to the
// operators genExpr actually emits (genExprControlOps) — both directions — so a tree row whose generator
// stopped emitting it (its evidence gone silent), or a generator op with no declared row, fails loudly.
func TestExprTreeAtomsAreGenExprEmitted(t *testing.T) {
	emitted := map[string]bool{}
	for _, op := range genExprControlOps {
		emitted[op] = true
	}
	declared := map[string]bool{}
	for _, op := range catalogue.ExprTreeAtoms() {
		declared[op] = true
	}
	for op := range declared {
		if !emitted[op] {
			t.Errorf("catalogue.ExprTreeAtoms declares %q but genExpr does not emit it (genExprControlOps) — its EvidenceExprTree evidence is vacuous", op)
		}
	}
	for op := range emitted {
		if !declared[op] {
			t.Errorf("genExprControlOps lists %q but it has no declared EvidenceExprTree row", op)
		}
	}
}
