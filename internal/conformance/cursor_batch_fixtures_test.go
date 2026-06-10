package conformance

import (
	"github.com/greatliontech/moncko/internal/surface"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type cursorBatchSetup string

const (
	cursorBatchSetupInitial        cursorBatchSetup = "initial"
	cursorBatchSetupOpenFindCursor cursorBatchSetup = "open-find-cursor"
)

type cursorBatchExpectation struct {
	batchField string
	open       bool
	docs       int
}

type cursorBatchFixture struct {
	name       string
	setup      cursorBatchSetup
	cmd        func(string) bson.D
	getMoreCmd func(string, int64) bson.D
	want       cursorBatchExpectation
	evidence   []surfaceRef
}

type cursorBatchPayload struct {
	label      string
	setup      cursorBatchSetup
	cmd        func(string) bson.D
	getMoreCmd func(string, int64) bson.D
	want       cursorBatchExpectation
}

func cursorBatchEvidenceLabel(name string) string {
	return "TestDiffCursorBatchControlSurfaceGuarantees/" + name
}

var cursorBatchFixtures = []cursorBatchFixture{
	{name: "find singleBatch", setup: cursorBatchSetupInitial, cmd: func(coll string) bson.D {
		return bD(bE("find", coll), bE("sort", bD(bE("_id", int32(1)))), bE("batchSize", int32(1)), bE("singleBatch", true))
	}, want: cursorBatchExpectation{batchField: "firstBatch", open: false, docs: 1}, evidence: []surfaceRef{{surface.FamilyOption, "find.singleBatch", "batchSize 1 closes firstBatch"}}},
	{name: "aggregate cursor.batchSize", setup: cursorBatchSetupInitial, cmd: func(coll string) bson.D {
		return bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$sort", bD(bE("_id", int32(1)))))}), bE("cursor", bD(bE("batchSize", int32(1)))))
	}, want: cursorBatchExpectation{batchField: "firstBatch", open: true, docs: 1}, evidence: []surfaceRef{{surface.FamilyOption, "aggregate.cursor.batchSize", "one-doc firstBatch leaves cursor open"}}},
	{name: "find batchSize zero", setup: cursorBatchSetupInitial, cmd: func(coll string) bson.D {
		return bD(bE("find", coll), bE("sort", bD(bE("_id", int32(1)))), bE("batchSize", int32(0)))
	}, want: cursorBatchExpectation{batchField: "firstBatch", open: true, docs: 0}, evidence: []surfaceRef{{surface.FamilyOption, "find.batchSize", "zero opens empty firstBatch"}}},
	{name: "getMore batchSize zero", setup: cursorBatchSetupOpenFindCursor, getMoreCmd: func(coll string, id int64) bson.D {
		return bD(bE("getMore", id), bE("collection", coll), bE("batchSize", int32(0)))
	}, want: cursorBatchExpectation{batchField: "nextBatch", open: false, docs: 3}, evidence: []surfaceRef{{surface.FamilyOption, "getMore.batchSize", "zero drains cursor"}}},
	{name: "getMore batchSize", setup: cursorBatchSetupOpenFindCursor, getMoreCmd: func(coll string, id int64) bson.D {
		return bD(bE("getMore", id), bE("collection", coll), bE("batchSize", int32(2)))
	}, want: cursorBatchExpectation{batchField: "nextBatch", open: true, docs: 2}, evidence: []surfaceRef{{surface.FamilyOption, "getMore.batchSize", "positive leaves cursor open"}}},
}

func addCursorBatchEvidence(m map[string][]string) {
	for key, payloads := range cursorBatchPayloadsBySurface() {
		for _, payload := range payloads {
			m[key] = append(m[key], payload.label)
		}
	}
}

func cursorBatchPayloadsBySurface() map[string][]cursorBatchPayload {
	m := map[string][]cursorBatchPayload{}
	for _, fixture := range cursorBatchFixtures {
		addCursorBatchPayload(m, fixture.evidence, cursorBatchPayload{
			label:      cursorBatchEvidenceLabel(fixture.name),
			setup:      fixture.setup,
			cmd:        fixture.cmd,
			getMoreCmd: fixture.getMoreCmd,
			want:       fixture.want,
		})
	}
	return m
}

func addCursorBatchPayload(m map[string][]cursorBatchPayload, refs []surfaceRef, payload cursorBatchPayload) {
	if len(refs) == 0 {
		panic("conformance: cursor batch fixture without surface evidence: " + payload.label)
	}
	for _, ref := range refs {
		key := evidenceKey(ref.family, ref.name, ref.region)
		m[key] = append(m[key], payload)
	}
}
