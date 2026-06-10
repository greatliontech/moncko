package conformance

import "github.com/greatliontech/moncko/internal/surface"

type createCommandReplyFixture struct {
	name         string
	evidenceCase surface.EvidenceCase
	evidence     []surfaceRef
}

type createCommandReplyPayload struct {
	label        string
	evidenceCase surface.EvidenceCase
}

func createCommandReplyEvidenceLabel(name string) string {
	return "TestDiffCreateCommandReplySurfaceGuarantees/" + name
}

var createCommandReplyFixtures = []createCommandReplyFixture{
	{name: "absent", evidenceCase: surface.EvidenceCaseAbsent, evidence: []surfaceRef{{surface.FamilyCommand, "create", "target states byte-exact ok reply"}}},
	{name: "empty", evidenceCase: surface.EvidenceCaseEmpty, evidence: []surfaceRef{{surface.FamilyCommand, "create", "target states byte-exact ok reply"}}},
	{name: "with docs", evidenceCase: surface.EvidenceCaseWithDocs, evidence: []surfaceRef{{surface.FamilyCommand, "create", "target states byte-exact ok reply"}}},
}

func addCreateCommandReplyEvidence(m map[string][]string) {
	for key, payloads := range createCommandReplyPayloadsBySurface() {
		for _, payload := range payloads {
			m[key] = append(m[key], payload.label)
		}
	}
}

func createCommandReplyPayloadsBySurface() map[string][]createCommandReplyPayload {
	m := map[string][]createCommandReplyPayload{}
	for _, fixture := range createCommandReplyFixtures {
		addCreateCommandReplyPayload(m, fixture.evidence, createCommandReplyPayload{
			label:        createCommandReplyEvidenceLabel(fixture.name),
			evidenceCase: fixture.evidenceCase,
		})
	}
	return m
}

func addCreateCommandReplyPayload(m map[string][]createCommandReplyPayload, refs []surfaceRef, payload createCommandReplyPayload) {
	if len(refs) == 0 {
		panic("conformance: create command reply fixture without surface evidence: " + payload.label)
	}
	for _, ref := range refs {
		key := evidenceKey(ref.family, ref.name, ref.region)
		m[key] = append(m[key], payload)
	}
}
