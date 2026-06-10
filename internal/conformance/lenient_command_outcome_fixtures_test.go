package conformance

import (
	"github.com/greatliontech/moncko/internal/surface"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type lenientCommandOutcomeFixture struct {
	name     string
	cmd      bson.D
	evidence []surfaceRef
}

type lenientCommandOutcomePayload struct {
	label string
	cmd   bson.D
}

func lenientCommandOutcomeEvidenceLabel(name string) string {
	return "TestDiffLenientCommandOutcomeSurfaceGuarantees/" + name
}

var lenientCommandOutcomeFixtures = []lenientCommandOutcomeFixture{
	{name: "hello unknown field", cmd: bD(bE("hello", 1), bE("nosuchfield", 1)), evidence: []surfaceRef{{surface.FamilyCommand, "hello", "unknown top-level field tolerated"}}},
	{name: "isMaster unknown field", cmd: bD(bE("isMaster", 1), bE("nosuchfield", 1)), evidence: []surfaceRef{{surface.FamilyCommand, "ismaster", "unknown top-level field tolerated"}}},
}

func addLenientCommandOutcomeEvidence(m map[string][]string) {
	for key, payloads := range lenientCommandOutcomePayloadsBySurface() {
		for _, payload := range payloads {
			m[key] = append(m[key], payload.label)
		}
	}
}

func lenientCommandOutcomePayloadsBySurface() map[string][]lenientCommandOutcomePayload {
	m := map[string][]lenientCommandOutcomePayload{}
	for _, fixture := range lenientCommandOutcomeFixtures {
		addLenientCommandOutcomePayload(m, fixture.evidence, lenientCommandOutcomePayload{
			label: lenientCommandOutcomeEvidenceLabel(fixture.name),
			cmd:   fixture.cmd,
		})
	}
	return m
}

func addLenientCommandOutcomePayload(m map[string][]lenientCommandOutcomePayload, refs []surfaceRef, payload lenientCommandOutcomePayload) {
	if len(refs) == 0 {
		panic("conformance: lenient command outcome fixture without surface evidence: " + payload.label)
	}
	for _, ref := range refs {
		key := evidenceKey(ref.family, ref.name, ref.region)
		m[key] = append(m[key], payload)
	}
}
