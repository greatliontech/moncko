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
	{name: "merge non-string non-object spec", pipeline: bson.A{bD(bE("$merge", int32(5)))}, evidenceCase: surface.EvidenceCaseMergeSpecType, expectedCode: mongoerr.CodeTypeMismatch, evidence: []surfaceRef{{surface.FamilyStage, "$merge", "non-string/non-object spec"}}},
	{name: "merge empty string target", pipeline: bson.A{bD(bE("$merge", ""))}, evidenceCase: surface.EvidenceCaseMergeEmptyStringTarget, expectedCode: mongoerr.CodeInvalidNamespace, evidence: []surfaceRef{{surface.FamilyStage, "$merge", "empty string target"}}},
	{name: "merge into coll empty", pipeline: bson.A{bD(bE("$merge", bD(bE("into", bD(bE("coll", ""))))))}, evidenceCase: surface.EvidenceCaseMergeIntoCollEmpty, expectedCode: mongoerr.CodeMergeIntoCollEmpty, evidence: []surfaceRef{{surface.FamilyStage, "$merge", "into object empty coll"}}},
	{name: "merge object missing into", pipeline: bson.A{bD(bE("$merge", bD(bE("whenMatched", "merge"))))}, evidenceCase: surface.EvidenceCaseMergeObjectMissingInto, expectedCode: mongoerr.CodeIDLFailedToParse, evidence: []surfaceRef{{surface.FamilyStage, "$merge", "object spec missing into"}}},
	{name: "merge on type", pipeline: bson.A{bD(bE("$merge", bD(bE("into", "t"), bE("on", int32(5)))))}, evidenceCase: surface.EvidenceCaseMergeOnType, expectedCode: mongoerr.CodeMergeOnType, evidence: []surfaceRef{{surface.FamilyStage, "$merge", "on non-string/non-array"}}},
	{name: "merge on element type", pipeline: bson.A{bD(bE("$merge", bD(bE("into", "t"), bE("on", bson.A{int32(5)}))))}, evidenceCase: surface.EvidenceCaseMergeOnElementType, expectedCode: mongoerr.CodeMergeOnElem, evidence: []surfaceRef{{surface.FamilyStage, "$merge", "on array non-string element"}}},
	{name: "merge on empty array", pipeline: bson.A{bD(bE("$merge", bD(bE("into", "t"), bE("on", bson.A{}))))}, evidenceCase: surface.EvidenceCaseMergeOnEmptyArray, expectedCode: mongoerr.CodeMergeOnEmpty, evidence: []surfaceRef{{surface.FamilyStage, "$merge", "on empty array"}}},
	{name: "merge on duplicate field", pipeline: bson.A{bD(bE("$merge", bD(bE("into", "t"), bE("on", bson.A{"x", "x"}))))}, evidenceCase: surface.EvidenceCaseMergeOnDuplicateField, expectedCode: mongoerr.CodeMergeOnDuplicate, evidence: []surfaceRef{{surface.FamilyStage, "$merge", "on duplicate field"}}},
	{name: "merge on empty field path", pipeline: bson.A{bD(bE("$merge", bD(bE("into", "t"), bE("on", ""))))}, evidenceCase: surface.EvidenceCaseMergeOnEmptyFieldPath, expectedCode: mongoerr.CodeFieldPathEmptyPath, evidence: []surfaceRef{{surface.FamilyStage, "$merge", "on empty field path"}}},
	{name: "merge on trailing-dot field path", pipeline: bson.A{bD(bE("$merge", bD(bE("into", "t"), bE("on", "a."))))}, evidenceCase: surface.EvidenceCaseMergeOnTrailingDotFieldPath, expectedCode: mongoerr.CodeFieldPathEndDot, evidence: []surfaceRef{{surface.FamilyStage, "$merge", "on trailing-dot field path"}}},
	{name: "merge whenMatched type", pipeline: bson.A{bD(bE("$merge", bD(bE("into", "t"), bE("whenMatched", int32(5)))))}, evidenceCase: surface.EvidenceCaseMergeWhenMatchedType, expectedCode: mongoerr.CodeMergeWhenMatchedType, evidence: []surfaceRef{{surface.FamilyStage, "$merge", "whenMatched non-string/non-array"}}},
	{name: "merge whenMatched invalid mode", pipeline: bson.A{bD(bE("$merge", bD(bE("into", "t"), bE("whenMatched", "bogus"))))}, evidenceCase: surface.EvidenceCaseMergeWhenMatchedInvalidMode, expectedCode: mongoerr.CodeBadValue, evidence: []surfaceRef{{surface.FamilyStage, "$merge", "whenMatched invalid mode"}}},
	{name: "merge whenNotMatched invalid mode", pipeline: bson.A{bD(bE("$merge", bD(bE("into", "t"), bE("whenNotMatched", "bogus"))))}, evidenceCase: surface.EvidenceCaseMergeWhenNotMatchedInvalidMode, expectedCode: mongoerr.CodeBadValue, evidence: []surfaceRef{{surface.FamilyStage, "$merge", "whenNotMatched invalid mode"}}},
	{name: "merge let without pipeline", pipeline: bson.A{bD(bE("$merge", bD(bE("into", "t"), bE("let", bD(bE("v", int32(1)))))))}, evidenceCase: surface.EvidenceCaseMergeLetWithoutPipeline, expectedCode: mongoerr.CodeMergeLetNonPipeline, evidence: []surfaceRef{{surface.FamilyStage, "$merge", "let without pipeline whenMatched"}}},
	{name: "merge let reserved new", pipeline: bson.A{bD(bE("$merge", bD(bE("into", "t"), bE("whenMatched", bson.A{}), bE("let", bD(bE("new", "$x"))))))}, evidenceCase: surface.EvidenceCaseMergeLetReservedNew, expectedCode: mongoerr.CodeMergeLetReservedNew, evidence: []surfaceRef{{surface.FamilyStage, "$merge", "let reserved new variable"}}},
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
