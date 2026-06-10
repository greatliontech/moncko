package conformance

import "github.com/greatliontech/moncko/internal/surface"

type metaParseErrorFixture struct {
	name         string
	evidenceCase surface.EvidenceCase
	arg          any
	evidence     []surfaceRef
}

type metaParseErrorPayload struct {
	label        string
	evidenceCase surface.EvidenceCase
	arg          any
}

func metaParseErrorEvidenceLabel(name string) string {
	return "TestDiffMetaParseErrorSurfaceGuarantees/" + name
}

var metaParseErrorFixtures = []metaParseErrorFixture{
	{name: "non-string", evidenceCase: surface.EvidenceCaseMetaNonString, arg: int32(1), evidence: []surfaceRef{{surface.FamilyExpr, "$meta", "project non-string argument"}}},
	{name: "unknown-name", evidenceCase: surface.EvidenceCaseMetaUnknownName, arg: "nosuchMeta", evidence: []surfaceRef{{surface.FamilyExpr, "$meta", "project unknown name"}}},
	{name: "score-feature-flag", evidenceCase: surface.EvidenceCaseMetaScoreFeatureFlag, arg: "score", evidence: []surfaceRef{{surface.FamilyExpr, "$meta", "project score feature flag"}}},
	{name: "score-details-feature-flag", evidenceCase: surface.EvidenceCaseMetaScoreDetailsFeatureFlag, arg: "scoreDetails", evidence: []surfaceRef{{surface.FamilyExpr, "$meta", "project scoreDetails feature flag"}}},
}

func addMetaParseErrorEvidence(m map[string][]string) {
	for key, payloads := range metaParseErrorPayloadsBySurface() {
		for _, payload := range payloads {
			m[key] = append(m[key], payload.label)
		}
	}
}

func metaParseErrorPayloadsBySurface() map[string][]metaParseErrorPayload {
	m := map[string][]metaParseErrorPayload{}
	for _, fixture := range metaParseErrorFixtures {
		addMetaParseErrorPayload(m, fixture.evidence, metaParseErrorPayload{
			label:        metaParseErrorEvidenceLabel(fixture.name),
			evidenceCase: fixture.evidenceCase,
			arg:          fixture.arg,
		})
	}
	return m
}

func addMetaParseErrorPayload(m map[string][]metaParseErrorPayload, refs []surfaceRef, payload metaParseErrorPayload) {
	if len(refs) == 0 {
		panic("conformance: meta parse error fixture without surface evidence: " + payload.label)
	}
	for _, ref := range refs {
		key := evidenceKey(ref.family, ref.name, ref.region)
		m[key] = append(m[key], payload)
	}
}
