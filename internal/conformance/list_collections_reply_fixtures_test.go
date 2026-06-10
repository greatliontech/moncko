package conformance

import (
	"github.com/greatliontech/moncko/internal/surface"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type listCollectionsReplyFixture struct {
	name         string
	evidenceCase surface.EvidenceCase
	evidence     []surfaceRef
	cmd          bson.D
	wantNames    []string
}

type listCollectionsReplyPayload struct {
	label        string
	evidenceCase surface.EvidenceCase
	cmd          bson.D
	wantNames    []string
}

func listCollectionsReplyEvidenceLabel(name string) string {
	return "TestDiffListCollectionsReplySurfaceGuarantees/" + name
}

var listCollectionsReplyFixtures = []listCollectionsReplyFixture{
	{
		name:         "full",
		evidenceCase: surface.EvidenceCaseListCollectionsFull,
		evidence:     []surfaceRef{{surface.FamilyCommand, "listcollections", "full/nameOnly/filter collection name set"}},
		cmd:          bD(bE("listCollections", 1)),
		wantNames:    []string{"alpha", "beta", "gamma"},
	},
	{
		name:         "nameOnly",
		evidenceCase: surface.EvidenceCaseListCollectionsNameOnly,
		evidence:     []surfaceRef{{surface.FamilyCommand, "listcollections", "full/nameOnly/filter collection name set"}},
		cmd:          bD(bE("listCollections", 1), bE("nameOnly", true)),
		wantNames:    []string{"alpha", "beta", "gamma"},
	},
	{
		name:         "nameFilter",
		evidenceCase: surface.EvidenceCaseListCollectionsNameFilter,
		evidence:     []surfaceRef{{surface.FamilyCommand, "listcollections", "full/nameOnly/filter collection name set"}},
		cmd:          bD(bE("listCollections", 1), bE("filter", bD(bE("name", "beta"))), bE("nameOnly", true)),
		wantNames:    []string{"beta"},
	},
	{
		name:         "nameFilterNoMatch",
		evidenceCase: surface.EvidenceCaseListCollectionsNameFilterNoMatch,
		evidence:     []surfaceRef{{surface.FamilyCommand, "listcollections", "full/nameOnly/filter collection name set"}},
		cmd:          bD(bE("listCollections", 1), bE("filter", bD(bE("name", "nonesuch"))), bE("nameOnly", true)),
		wantNames:    nil,
	},
}

func addListCollectionsReplyEvidence(m map[string][]string) {
	for key, payloads := range listCollectionsReplyPayloadsBySurface() {
		for _, payload := range payloads {
			m[key] = append(m[key], payload.label)
		}
	}
}

func listCollectionsReplyPayloadsBySurface() map[string][]listCollectionsReplyPayload {
	m := map[string][]listCollectionsReplyPayload{}
	for _, fixture := range listCollectionsReplyFixtures {
		addListCollectionsReplyPayload(m, fixture.evidence, listCollectionsReplyPayload{
			label:        listCollectionsReplyEvidenceLabel(fixture.name),
			evidenceCase: fixture.evidenceCase,
			cmd:          fixture.cmd,
			wantNames:    append([]string(nil), fixture.wantNames...),
		})
	}
	return m
}

func addListCollectionsReplyPayload(m map[string][]listCollectionsReplyPayload, refs []surfaceRef, payload listCollectionsReplyPayload) {
	if len(refs) == 0 {
		panic("conformance: listCollections reply fixture without surface evidence: " + payload.label)
	}
	for _, ref := range refs {
		key := evidenceKey(ref.family, ref.name, ref.region)
		m[key] = append(m[key], payload)
	}
}
