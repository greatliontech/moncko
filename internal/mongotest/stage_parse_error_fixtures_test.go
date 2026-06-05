package mongotest

import (
	"github.com/greatliontech/moncko/internal/surface"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type stageParseErrorFixture struct {
	name     string
	pipeline bson.A
	evidence []surfaceRef
}

type stageParseErrorPayload struct {
	label    string
	pipeline bson.A
}

func stageParseErrorEvidenceLabel(name string) string {
	return "TestDiffStageParseErrorSurfaceGuarantees/" + name
}

var stageParseErrorFixtures = []stageParseErrorFixture{
	{name: "sort empty", pipeline: bson.A{bD(bE("$sort", bD()))}, evidence: []surfaceRef{{surface.FamilyStage, "$sort", "empty sort spec"}}},
	{name: "sort duplicate key", pipeline: bson.A{bD(bE("$sort", bD(bE("a", int32(1)), bE("a", int32(-1)))))}, evidence: []surfaceRef{{surface.FamilyStage, "$sort", "duplicate sort key"}}},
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
			label:    stageParseErrorEvidenceLabel(fixture.name),
			pipeline: fixture.pipeline,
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
