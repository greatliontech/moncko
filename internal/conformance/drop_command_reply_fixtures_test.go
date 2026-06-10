package conformance

import "github.com/greatliontech/moncko/internal/surface"

type dropCommandReplyFixture struct {
	name         string
	evidenceCase surface.EvidenceCase
	evidence     []surfaceRef
}

type dropCommandReplyPayload struct {
	label        string
	evidenceCase surface.EvidenceCase
}

func dropCommandReplyEvidenceLabel(name string) string {
	return "TestDiffDropCommandReplySurfaceGuarantees/" + name
}

var dropCommandReplyFixtures = []dropCommandReplyFixture{
	{name: "absent", evidenceCase: surface.EvidenceCaseAbsent, evidence: []surfaceRef{{surface.FamilyCommand, "drop", "target states ns/nIndexesWas reply and empty post-state"}}},
	{name: "empty", evidenceCase: surface.EvidenceCaseEmpty, evidence: []surfaceRef{{surface.FamilyCommand, "drop", "target states ns/nIndexesWas reply and empty post-state"}}},
	{name: "with docs", evidenceCase: surface.EvidenceCaseWithDocs, evidence: []surfaceRef{{surface.FamilyCommand, "drop", "target states ns/nIndexesWas reply and empty post-state"}}},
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
			label:        dropCommandReplyEvidenceLabel(fixture.name),
			evidenceCase: fixture.evidenceCase,
		})
	}
	return m
}

func addDropCommandReplyPayload(m map[string][]dropCommandReplyPayload, refs []surfaceRef, payload dropCommandReplyPayload) {
	if len(refs) == 0 {
		panic("conformance: drop command reply fixture without surface evidence: " + payload.label)
	}
	for _, ref := range refs {
		key := evidenceKey(ref.family, ref.name, ref.region)
		m[key] = append(m[key], payload)
	}
}
