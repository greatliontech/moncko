package conformance

import "github.com/greatliontech/moncko/internal/surface"

type listDatabasesOutcomeFixture struct {
	name         string
	evidenceCase surface.EvidenceCase
	nameOnly     bool
	evidence     []surfaceRef
}

type listDatabasesOutcomePayload struct {
	label        string
	evidenceCase surface.EvidenceCase
	nameOnly     bool
}

func listDatabasesOutcomeEvidenceLabel(name string) string {
	return "TestDiffListDatabasesOutcomeSurfaceGuarantees/" + name
}

var listDatabasesOutcomeRef = surfaceRef{surface.FamilyCommand, "listdatabases", "nameOnly/full command outcome and required/absent name membership"}

var listDatabasesOutcomeFixtures = []listDatabasesOutcomeFixture{
	{name: "nameOnly", evidenceCase: surface.EvidenceCaseListDatabasesNameOnly, nameOnly: true, evidence: []surfaceRef{listDatabasesOutcomeRef}},
	{name: "full", evidenceCase: surface.EvidenceCaseListDatabasesFull, nameOnly: false, evidence: []surfaceRef{listDatabasesOutcomeRef}},
}

func addListDatabasesOutcomeEvidence(m map[string][]string) {
	for key, payloads := range listDatabasesOutcomePayloadsBySurface() {
		for _, payload := range payloads {
			m[key] = append(m[key], payload.label)
		}
	}
}

func listDatabasesOutcomePayloadsBySurface() map[string][]listDatabasesOutcomePayload {
	m := map[string][]listDatabasesOutcomePayload{}
	for _, fixture := range listDatabasesOutcomeFixtures {
		addListDatabasesOutcomePayload(m, fixture.evidence, listDatabasesOutcomePayload{
			label:        listDatabasesOutcomeEvidenceLabel(fixture.name),
			evidenceCase: fixture.evidenceCase,
			nameOnly:     fixture.nameOnly,
		})
	}
	return m
}

func addListDatabasesOutcomePayload(m map[string][]listDatabasesOutcomePayload, refs []surfaceRef, payload listDatabasesOutcomePayload) {
	if len(refs) == 0 {
		panic("conformance: listDatabases outcome fixture without surface evidence: " + payload.label)
	}
	for _, ref := range refs {
		key := evidenceKey(ref.family, ref.name, ref.region)
		m[key] = append(m[key], payload)
	}
}
