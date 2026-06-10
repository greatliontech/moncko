package conformance

import (
	"github.com/greatliontech/moncko/internal/surface"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// exprParseErrorFixture is one expr STRUCTURAL-parse-error case (docs/design/surface.md §3.2,
// region-outcome-split R2a): a malformed expression pipeline whose SHAPE — not operand kind — is rejected at
// parse time, paired with the surface row(s) it proves. The probed code is derived from the row's case
// (exprParseErrorExpectedCode), so a fixture carries only the malformed pipeline + its case, never a literal
// code (single source — the meta-runner discipline, not the stage-runner's redundant fixture code).
type exprParseErrorFixture struct {
	name         string
	pipeline     bson.A
	evidenceCase surface.EvidenceCase
	evidence     []surfaceRef
}

type exprParseErrorPayload struct {
	label        string
	pipeline     bson.A
	evidenceCase surface.EvidenceCase
}

func exprParseErrorEvidenceLabel(name string) string {
	return "TestDiffExprParseErrorSurfaceGuarantees/" + name
}

// exprArityPipelineN applies op to an n-element LITERAL argument array — a wrong argument count for op — so
// parsing the expression rejects with the arity code (16020 fixed / 28667 ranged) before any document flows.
// Literal args (no field reference) keep the failure purely structural: it fires on an empty corpus. n is
// chosen one past the op's max (or below its min) so it is unambiguously a wrong count.
func exprArityPipelineN(op string, n int) bson.A {
	args := make(bson.A, n)
	for i := range args {
		args[i] = int32(i + 1)
	}
	return bson.A{bD(bE("$project", bD(bE("r", bD(bE(op, args))))))}
}

var exprParseErrorFixtures = []exprParseErrorFixture{
	// Ranged-arity ($round/$trunc [1,2], $range [2,3]) → 28667. n past the max.
	{name: "round arity", pipeline: exprArityPipelineN("$round", 3), evidenceCase: surface.EvidenceCaseExprRangedArity, evidence: []surfaceRef{{surface.FamilyExpr, "$round", "arity"}}},
	{name: "trunc arity", pipeline: exprArityPipelineN("$trunc", 3), evidenceCase: surface.EvidenceCaseExprRangedArity, evidence: []surfaceRef{{surface.FamilyExpr, "$trunc", "arity"}}},
	{name: "range arity", pipeline: exprArityPipelineN("$range", 4), evidenceCase: surface.EvidenceCaseExprRangedArity, evidence: []surfaceRef{{surface.FamilyExpr, "$range", "arity"}}},
	// Fixed-arity ($bitNot exactly 1; $pow/$log/$atan2 exactly 2) → 16020. n past the exact count.
	{name: "bitNot arity", pipeline: exprArityPipelineN("$bitNot", 2), evidenceCase: surface.EvidenceCaseExprFixedArity, evidence: []surfaceRef{{surface.FamilyExpr, "$bitNot", "arity"}}},
	{name: "pow arity", pipeline: exprArityPipelineN("$pow", 3), evidenceCase: surface.EvidenceCaseExprFixedArity, evidence: []surfaceRef{{surface.FamilyExpr, "$pow", "arity"}}},
	{name: "log arity", pipeline: exprArityPipelineN("$log", 3), evidenceCase: surface.EvidenceCaseExprFixedArity, evidence: []surfaceRef{{surface.FamilyExpr, "$log", "arity"}}},
	{name: "atan2 arity", pipeline: exprArityPipelineN("$atan2", 3), evidenceCase: surface.EvidenceCaseExprFixedArity, evidence: []surfaceRef{{surface.FamilyExpr, "$atan2", "arity"}}},
}

func addExprParseErrorEvidence(m map[string][]string) {
	for key, payloads := range exprParseErrorPayloadsBySurface() {
		for _, payload := range payloads {
			m[key] = append(m[key], payload.label)
		}
	}
}

func exprParseErrorPayloadsBySurface() map[string][]exprParseErrorPayload {
	m := map[string][]exprParseErrorPayload{}
	for _, fixture := range exprParseErrorFixtures {
		addExprParseErrorPayload(m, fixture.evidence, exprParseErrorPayload{
			label:        exprParseErrorEvidenceLabel(fixture.name),
			pipeline:     fixture.pipeline,
			evidenceCase: fixture.evidenceCase,
		})
	}
	return m
}

func addExprParseErrorPayload(m map[string][]exprParseErrorPayload, refs []surfaceRef, payload exprParseErrorPayload) {
	if len(refs) == 0 {
		panic("conformance: expr parse error fixture without surface evidence: " + payload.label)
	}
	for _, ref := range refs {
		key := evidenceKey(ref.family, ref.name, ref.region)
		m[key] = append(m[key], payload)
	}
}
