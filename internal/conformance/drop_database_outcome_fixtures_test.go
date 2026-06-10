package conformance

import "github.com/greatliontech/moncko/internal/surface"

type dropDatabaseOutcomeFixture struct {
	name         string
	evidenceCase surface.EvidenceCase
	evidence     []surfaceRef
}

type dropDatabaseOutcomePayload struct {
	label        string
	evidenceCase surface.EvidenceCase
}

func dropDatabaseOutcomeEvidenceLabel(name string) string {
	return "TestDiffDropDatabaseOutcomeSurfaceGuarantees/" + name
}

var dropDatabaseOutcomeRef = surfaceRef{surface.FamilyCommand, "dropdatabase", "database states command outcome and empty seeded collections"}

var dropDatabaseOutcomeFixtures = []dropDatabaseOutcomeFixture{
	{name: "single-collection", evidenceCase: surface.EvidenceCaseDropDatabaseSingleCollection, evidence: []surfaceRef{dropDatabaseOutcomeRef}},
	{name: "multiple-collections", evidenceCase: surface.EvidenceCaseDropDatabaseMultipleCollections, evidence: []surfaceRef{dropDatabaseOutcomeRef}},
	{name: "absent-database", evidenceCase: surface.EvidenceCaseDropDatabaseAbsent, evidence: []surfaceRef{dropDatabaseOutcomeRef}},
	{name: "idempotent-redrop", evidenceCase: surface.EvidenceCaseDropDatabaseRedrop, evidence: []surfaceRef{dropDatabaseOutcomeRef}},
}

func addDropDatabaseOutcomeEvidence(m map[string][]string) {
	for key, payloads := range dropDatabaseOutcomePayloadsBySurface() {
		for _, payload := range payloads {
			m[key] = append(m[key], payload.label)
		}
	}
}

func dropDatabaseOutcomePayloadsBySurface() map[string][]dropDatabaseOutcomePayload {
	m := map[string][]dropDatabaseOutcomePayload{}
	for _, fixture := range dropDatabaseOutcomeFixtures {
		addDropDatabaseOutcomePayload(m, fixture.evidence, dropDatabaseOutcomePayload{
			label:        dropDatabaseOutcomeEvidenceLabel(fixture.name),
			evidenceCase: fixture.evidenceCase,
		})
	}
	return m
}

func addDropDatabaseOutcomePayload(m map[string][]dropDatabaseOutcomePayload, refs []surfaceRef, payload dropDatabaseOutcomePayload) {
	if len(refs) == 0 {
		panic("conformance: dropDatabase outcome fixture without surface evidence: " + payload.label)
	}
	for _, ref := range refs {
		key := evidenceKey(ref.family, ref.name, ref.region)
		m[key] = append(m[key], payload)
	}
}
