package conformance

import "github.com/greatliontech/moncko/internal/surface"

type renameCommandReplyState struct {
	srcExists  bool
	dstExists  bool
	sameNS     bool
	dropTarget bool
}

type renameCommandReplyFixture struct {
	name     string
	state    renameCommandReplyState
	evidence []surfaceRef
}

type renameCommandReplyPayload struct {
	label string
	state renameCommandReplyState
}

func renameCommandReplyEvidenceLabel(name string) string {
	return "TestDiffRenameCommandReplySurfaceGuarantees/" + name
}

var renameCommandReplySurfaceRef = surfaceRef{surface.FamilyCommand, "renamecollection", "state matrix ok/code reply and byte-exact post-state"}

var renameCommandReplyFixtures = []renameCommandReplyFixture{
	{name: "srcAbsent/dstAbsent/dropFalse", state: renameCommandReplyState{srcExists: false, dstExists: false, sameNS: false, dropTarget: false}, evidence: []surfaceRef{renameCommandReplySurfaceRef}},
	{name: "srcAbsent/dstAbsent/dropTrue", state: renameCommandReplyState{srcExists: false, dstExists: false, sameNS: false, dropTarget: true}, evidence: []surfaceRef{renameCommandReplySurfaceRef}},
	{name: "srcAbsent/dstExists/dropFalse", state: renameCommandReplyState{srcExists: false, dstExists: true, sameNS: false, dropTarget: false}, evidence: []surfaceRef{renameCommandReplySurfaceRef}},
	{name: "srcAbsent/dstExists/dropTrue", state: renameCommandReplyState{srcExists: false, dstExists: true, sameNS: false, dropTarget: true}, evidence: []surfaceRef{renameCommandReplySurfaceRef}},
	{name: "srcExists/dstAbsent/dropFalse", state: renameCommandReplyState{srcExists: true, dstExists: false, sameNS: false, dropTarget: false}, evidence: []surfaceRef{renameCommandReplySurfaceRef}},
	{name: "srcExists/dstAbsent/dropTrue", state: renameCommandReplyState{srcExists: true, dstExists: false, sameNS: false, dropTarget: true}, evidence: []surfaceRef{renameCommandReplySurfaceRef}},
	{name: "srcExists/dstExists/dropFalse", state: renameCommandReplyState{srcExists: true, dstExists: true, sameNS: false, dropTarget: false}, evidence: []surfaceRef{renameCommandReplySurfaceRef}},
	{name: "srcExists/dstExists/dropTrue", state: renameCommandReplyState{srcExists: true, dstExists: true, sameNS: false, dropTarget: true}, evidence: []surfaceRef{renameCommandReplySurfaceRef}},
	{name: "sameNS/srcAbsent/dropFalse", state: renameCommandReplyState{srcExists: false, dstExists: false, sameNS: true, dropTarget: false}, evidence: []surfaceRef{renameCommandReplySurfaceRef}},
	{name: "sameNS/srcAbsent/dropTrue", state: renameCommandReplyState{srcExists: false, dstExists: false, sameNS: true, dropTarget: true}, evidence: []surfaceRef{renameCommandReplySurfaceRef}},
	{name: "sameNS/srcExists/dropFalse", state: renameCommandReplyState{srcExists: true, dstExists: true, sameNS: true, dropTarget: false}, evidence: []surfaceRef{renameCommandReplySurfaceRef}},
	{name: "sameNS/srcExists/dropTrue", state: renameCommandReplyState{srcExists: true, dstExists: true, sameNS: true, dropTarget: true}, evidence: []surfaceRef{renameCommandReplySurfaceRef}},
}

func addRenameCommandReplyEvidence(m map[string][]string) {
	for key, payloads := range renameCommandReplyPayloadsBySurface() {
		for _, payload := range payloads {
			m[key] = append(m[key], payload.label)
		}
	}
}

func renameCommandReplyPayloadsBySurface() map[string][]renameCommandReplyPayload {
	m := map[string][]renameCommandReplyPayload{}
	for _, fixture := range renameCommandReplyFixtures {
		addRenameCommandReplyPayload(m, fixture.evidence, renameCommandReplyPayload{
			label: renameCommandReplyEvidenceLabel(fixture.name),
			state: fixture.state,
		})
	}
	return m
}

func addRenameCommandReplyPayload(m map[string][]renameCommandReplyPayload, refs []surfaceRef, payload renameCommandReplyPayload) {
	if len(refs) == 0 {
		panic("conformance: rename command reply fixture without surface evidence: " + payload.label)
	}
	for _, ref := range refs {
		key := evidenceKey(ref.family, ref.name, ref.region)
		m[key] = append(m[key], payload)
	}
}
