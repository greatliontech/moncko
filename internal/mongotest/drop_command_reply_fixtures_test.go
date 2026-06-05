package mongotest

import "github.com/greatliontech/moncko/internal/surface"

type dropCommandReplySetup string

const (
	dropCommandReplyAbsent   dropCommandReplySetup = "absent"
	dropCommandReplyEmpty    dropCommandReplySetup = "empty"
	dropCommandReplyWithDocs dropCommandReplySetup = "withDocs"
)

type dropCommandReplyFixture struct {
	name     string
	setup    dropCommandReplySetup
	evidence []surfaceRef
}

type dropCommandReplyPayload struct {
	label string
	setup dropCommandReplySetup
}

func dropCommandReplyEvidenceLabel(name string) string {
	return "TestDiffDropCommandReplySurfaceGuarantees/" + name
}

var dropCommandReplyFixtures = []dropCommandReplyFixture{
	{name: "absent", setup: dropCommandReplyAbsent, evidence: []surfaceRef{{surface.FamilyCommand, "drop", "target states ns/nIndexesWas reply and empty post-state"}}},
	{name: "empty", setup: dropCommandReplyEmpty, evidence: []surfaceRef{{surface.FamilyCommand, "drop", "target states ns/nIndexesWas reply and empty post-state"}}},
	{name: "with docs", setup: dropCommandReplyWithDocs, evidence: []surfaceRef{{surface.FamilyCommand, "drop", "target states ns/nIndexesWas reply and empty post-state"}}},
}

func addDropCommandReplyEvidence(m map[string][]string) {
	for key, payloads := range dropCommandReplyPayloadsBySurface() {
		for _, payload := range payloads {
			m[key] = append(m[key], payload.label)
		}
	}
}

func dropCommandReplyPayloadsBySurface() map[string][]dropCommandReplyPayload {
	m := map[string][]dropCommandReplyPayload{}
	for _, fixture := range dropCommandReplyFixtures {
		addDropCommandReplyPayload(m, fixture.evidence, dropCommandReplyPayload{
			label: dropCommandReplyEvidenceLabel(fixture.name),
			setup: fixture.setup,
		})
	}
	return m
}

func addDropCommandReplyPayload(m map[string][]dropCommandReplyPayload, refs []surfaceRef, payload dropCommandReplyPayload) {
	if len(refs) == 0 {
		panic("mongotest: drop command reply fixture without surface evidence: " + payload.label)
	}
	for _, ref := range refs {
		key := evidenceKey(ref.family, ref.name, ref.region)
		m[key] = append(m[key], payload)
	}
}
