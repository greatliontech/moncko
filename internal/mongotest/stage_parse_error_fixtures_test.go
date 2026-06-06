package mongotest

import (
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/surface"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type stageParseErrorFixture struct {
	name         string
	pipeline     bson.A
	evidenceCase surface.EvidenceCase
	expectedCode mongoerr.Code
	evidence     []surfaceRef
}

type stageParseErrorPayload struct {
	label        string
	pipeline     bson.A
	evidenceCase surface.EvidenceCase
	expectedCode mongoerr.Code
}

func stageParseErrorEvidenceLabel(name string) string {
	return "TestDiffStageParseErrorSurfaceGuarantees/" + name
}

var stageParseErrorFixtures = []stageParseErrorFixture{
	{name: "sort empty", pipeline: bson.A{bD(bE("$sort", bD()))}, evidenceCase: surface.EvidenceCaseSortEmptySpec, expectedCode: mongoerr.CodeSortStageEmpty, evidence: []surfaceRef{{surface.FamilyStage, "$sort", "empty sort spec"}}},
	{name: "sort duplicate key", pipeline: bson.A{bD(bE("$sort", bD(bE("a", int32(1)), bE("a", int32(-1)))))}, evidenceCase: surface.EvidenceCaseSortDuplicateKey, expectedCode: mongoerr.CodeSortKeyDuplicate, evidence: []surfaceRef{{surface.FamilyStage, "$sort", "duplicate sort key"}}},
	{name: "project expression-looking subprojection", pipeline: bson.A{bD(bE("$project", bD(bE("a", bD(bE("$add", bson.A{int32(1), int32(2)}), bE("b", int32(1)))))))}, evidenceCase: surface.EvidenceCaseProjectExpressionLookingSubprojection, expectedCode: mongoerr.CodeFieldPathDollar, evidence: []surfaceRef{{surface.FamilyStage, "$project", "expression-looking subprojection"}}},
	{name: "out non-final position", pipeline: bson.A{bD(bE("$out", "x")), bD(bE("$match", bD()))}, evidenceCase: surface.EvidenceCaseOutNonFinalPosition, expectedCode: mongoerr.CodeStageLastOnly, evidence: []surfaceRef{{surface.FamilyStage, "$out", "non-final position"}}},
	{name: "out non-string non-object spec", pipeline: bson.A{bD(bE("$out", int32(5)))}, evidenceCase: surface.EvidenceCaseOutSpecType, expectedCode: mongoerr.CodeOutSpecType, evidence: []surfaceRef{{surface.FamilyStage, "$out", "non-string/non-object spec"}}},
	{name: "out object missing db", pipeline: bson.A{bD(bE("$out", bD(bE("coll", "x"))))}, evidenceCase: surface.EvidenceCaseOutObjectMissingDB, expectedCode: mongoerr.CodeIDLFailedToParse, evidence: []surfaceRef{{surface.FamilyStage, "$out", "object spec missing db"}}},
	{name: "out object unknown field", pipeline: bson.A{bD(bE("$out", bD(bE("db", "d"), bE("coll", "x"), bE("bad", int32(1)))))}, evidenceCase: surface.EvidenceCaseOutObjectUnknownField, expectedCode: mongoerr.CodeIDLUnknownField, evidence: []surfaceRef{{surface.FamilyStage, "$out", "object spec unknown field"}}},
	{name: "merge non-final position", pipeline: bson.A{bD(bE("$merge", "t")), bD(bE("$match", bD()))}, evidenceCase: surface.EvidenceCaseMergeNonFinalPosition, expectedCode: mongoerr.CodeStageLastOnly, evidence: []surfaceRef{{surface.FamilyStage, "$merge", "non-final position"}}},
	{name: "merge object unknown field", pipeline: bson.A{bD(bE("$merge", bD(bE("into", "t"), bE("bad", int32(1)))))}, evidenceCase: surface.EvidenceCaseMergeObjectUnknownField, expectedCode: mongoerr.CodeIDLUnknownField, evidence: []surfaceRef{{surface.FamilyStage, "$merge", "object spec unknown field"}}},
}

func addStageParseErrorEvidence(m map[string][]string) {
	for key, payloads := range stageParseErrorPayloadsBySurface() {
		for _, payload := range payloads {
			m[key] = append(m[key], payload.label)
		}
	}
}

func stageParseErrorPayloadsBySurface() map[string][]stageParseErrorPayload {
	m := map[string][]stageParseErrorPayload{}
	for _, fixture := range stageParseErrorFixtures {
		addStageParseErrorPayload(m, fixture.evidence, stageParseErrorPayload{
			label:        stageParseErrorEvidenceLabel(fixture.name),
			pipeline:     fixture.pipeline,
			evidenceCase: fixture.evidenceCase,
			expectedCode: fixture.expectedCode,
		})
	}
	return m
}

func addStageParseErrorPayload(m map[string][]stageParseErrorPayload, refs []surfaceRef, payload stageParseErrorPayload) {
	if len(refs) == 0 {
		panic("mongotest: stage parse error fixture without surface evidence: " + payload.label)
	}
	for _, ref := range refs {
		key := evidenceKey(ref.family, ref.name, ref.region)
		m[key] = append(m[key], payload)
	}
}
