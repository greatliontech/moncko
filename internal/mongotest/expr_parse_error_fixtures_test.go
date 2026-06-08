package mongotest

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

// exprArityPipeline applies op to a 3-element argument array — one past the [1,2] max arity of every
// roundTrunc atom — so parsing the expression rejects with the ranged-arity code (28667) before any document
// flows. Literal args (no field reference) keep the failure purely structural: it fires on an empty corpus.
func exprArityPipeline(op string) bson.A {
	return bson.A{bD(bE("$project", bD(bE("r", bD(bE(op, bson.A{int32(1), int32(2), int32(3)}))))))}
}

var exprParseErrorFixtures = []exprParseErrorFixture{
	{name: "round arity", pipeline: exprArityPipeline("$round"), evidenceCase: surface.EvidenceCaseExprArity, evidence: []surfaceRef{{surface.FamilyExpr, "$round", "arity"}}},
	{name: "trunc arity", pipeline: exprArityPipeline("$trunc"), evidenceCase: surface.EvidenceCaseExprArity, evidence: []surfaceRef{{surface.FamilyExpr, "$trunc", "arity"}}},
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
		panic("mongotest: expr parse error fixture without surface evidence: " + payload.label)
	}
	for _, ref := range refs {
		key := evidenceKey(ref.family, ref.name, ref.region)
		m[key] = append(m[key], payload)
	}
}
