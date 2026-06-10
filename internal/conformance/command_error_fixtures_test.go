package conformance

import (
	"github.com/greatliontech/moncko/internal/surface"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type commandErrorSetup string

const (
	commandErrorSetupNone   commandErrorSetup = "none"
	commandErrorSetupSeed   commandErrorSetup = "seed"
	commandErrorSetupCursor commandErrorSetup = "cursor"
)

type commandErrorFixture struct {
	name       string
	setup      commandErrorSetup
	cmd        func(string) bson.D
	getMoreCmd func(string, int64) bson.D
	evidence   []surfaceRef
}

type commandErrorPayload struct {
	label      string
	setup      commandErrorSetup
	cmd        func(string) bson.D
	getMoreCmd func(string, int64) bson.D
}

func commandErrorEvidenceLabel(name string) string {
	return "TestDiffCommandErrorSurfaceGuarantees/" + name
}

// deepAndFilter wraps inner in n levels of {$and:[ ... ]} — a partialFilterExpression nested deeper
// than MongoDB's internalPartialFilterExpressionMaxDepth (4) so both backends reject it with
// CannotCreateIndex. Shared by the depth error fixture and the TestDiffPartialIndexes depth sweep.
func deepAndFilter(n int, inner bson.D) bson.D {
	cur := inner
	for range n {
		cur = bD(bE("$and", bson.A{cur}))
	}
	return cur
}

var commandErrorFixtures = []commandErrorFixture{
	{name: "find unknown top-level field", setup: commandErrorSetupSeed, cmd: func(coll string) bson.D {
		return bD(bE("find", coll), bE("nosuchfield", int32(1)))
	}, evidence: []surfaceRef{{surface.FamilyCommand, "find", "unknown top-level field"}}},
	{name: "count unknown top-level field", setup: commandErrorSetupSeed, cmd: func(coll string) bson.D {
		return bD(bE("count", coll), bE("nosuchfield", int32(1)))
	}, evidence: []surfaceRef{{surface.FamilyCommand, "count", "unknown top-level field"}}},
	{name: "distinct unknown top-level field", setup: commandErrorSetupSeed, cmd: func(coll string) bson.D {
		return bD(bE("distinct", coll), bE("key", "a"), bE("nosuchfield", int32(1)))
	}, evidence: []surfaceRef{{surface.FamilyCommand, "distinct", "unknown top-level field"}}},
	{name: "insert unknown top-level field", setup: commandErrorSetupSeed, cmd: func(coll string) bson.D {
		return bD(bE("insert", coll), bE("nosuchfield", int32(1)), bE("documents", bson.A{bD(bE("x", int32(1)))}))
	}, evidence: []surfaceRef{{surface.FamilyCommand, "insert", "unknown top-level field"}}},
	{name: "delete unknown top-level field", setup: commandErrorSetupSeed, cmd: func(coll string) bson.D {
		return bD(bE("delete", coll), bE("nosuchfield", int32(1)), bE("deletes", bson.A{bD(bE("q", bD()), bE("limit", int32(1)))}))
	}, evidence: []surfaceRef{{surface.FamilyCommand, "delete", "unknown top-level field"}}},
	{name: "create unknown top-level field", setup: commandErrorSetupNone, cmd: func(coll string) bson.D {
		return bD(bE("create", coll), bE("nosuchfield", int32(1)))
	}, evidence: []surfaceRef{{surface.FamilyCommand, "create", "unknown top-level field"}}},
	{name: "drop unknown top-level field", setup: commandErrorSetupSeed, cmd: func(coll string) bson.D {
		return bD(bE("drop", coll), bE("nosuchfield", int32(1)))
	}, evidence: []surfaceRef{{surface.FamilyCommand, "drop", "unknown top-level field"}}},
	{name: "listIndexes missing collection", setup: commandErrorSetupNone, cmd: func(coll string) bson.D {
		return bD(bE("listIndexes", coll))
	}, evidence: []surfaceRef{{surface.FamilyCommand, "listindexes", "missing collection"}}},
	{name: "dropIndexes missing collection", setup: commandErrorSetupNone, cmd: func(coll string) bson.D {
		return bD(bE("dropIndexes", coll), bE("index", "*"))
	}, evidence: []surfaceRef{{surface.FamilyCommand, "dropindexes", "missing collection"}}},
	{name: "createIndexes index spec missing key", setup: commandErrorSetupSeed, cmd: func(coll string) bson.D {
		return bD(bE("createIndexes", coll), bE("indexes", bson.A{bD(bE("name", "k"))}))
	}, evidence: []surfaceRef{{surface.FamilyIndexOption, "createIndexes.indexes[].key", "missing"}}},
	{name: "createIndexes index spec missing name", setup: commandErrorSetupSeed, cmd: func(coll string) bson.D {
		return bD(bE("createIndexes", coll), bE("indexes", bson.A{bD(bE("key", bD(bE("a", int32(1)))))}))
	}, evidence: []surfaceRef{{surface.FamilyIndexOption, "createIndexes.indexes[].name", "missing"}}},
	{name: "createIndexes index spec empty key", setup: commandErrorSetupSeed, cmd: func(coll string) bson.D {
		return bD(bE("createIndexes", coll), bE("indexes", bson.A{bD(bE("key", bD()), bE("name", "e"))}))
	}, evidence: []surfaceRef{{surface.FamilyIndexKey, "createIndexes.indexes[].key", "empty key pattern"}}},
	// partialFilterExpression rejection surface: an operator MongoDB forbids in a partial index ($ne)
	// and a filter nested past the depth cap both fail with CannotCreateIndex (probed against the
	// oracle, not restated). The success path is TestDiffPartialIndexes.
	{name: "createIndexes partialFilterExpression unsupported operator", setup: commandErrorSetupSeed, cmd: func(coll string) bson.D {
		return bD(bE("createIndexes", coll), bE("indexes", bson.A{bD(
			bE("key", bD(bE("a", int32(1)))), bE("name", "a_bad_pfe"),
			bE("partialFilterExpression", bD(bE("a", bD(bE("$ne", int32(1)))))))}))
	}, evidence: []surfaceRef{{surface.FamilyIndexOption, "createIndexes.indexes[].partialFilterExpression", "unsupported expression"}}},
	{name: "createIndexes partialFilterExpression too deep", setup: commandErrorSetupSeed, cmd: func(coll string) bson.D {
		return bD(bE("createIndexes", coll), bE("indexes", bson.A{bD(
			bE("key", bD(bE("a", int32(1)))), bE("name", "a_deep_pfe"),
			bE("partialFilterExpression", deepAndFilter(6, bD(bE("a", int32(1))))))}))
	}, evidence: []surfaceRef{{surface.FamilyIndexOption, "createIndexes.indexes[].partialFilterExpression", "unsupported expression"}}},
	// The _id index pattern cannot carry a partialFilterExpression (index_catalog_impl.cpp:1052); the
	// filter itself is valid, isolating the _id-specific rejection. Gate is on the key, not the name.
	{name: "createIndexes partialFilterExpression on _id", setup: commandErrorSetupSeed, cmd: func(coll string) bson.D {
		return bD(bE("createIndexes", coll), bE("indexes", bson.A{bD(
			bE("key", bD(bE("_id", int32(1)))), bE("name", "id_partial"),
			bE("partialFilterExpression", bD(bE("a", bD(bE("$type", "string"))))))}))
	}, evidence: []surfaceRef{{surface.FamilyIndexOption, "createIndexes.indexes[].partialFilterExpression", "_id index"}}},
	{name: "ping unknown top-level field", setup: commandErrorSetupNone, cmd: func(string) bson.D {
		return bD(bE("ping", int32(1)), bE("nosuchfield", int32(1)))
	}, evidence: []surfaceRef{{surface.FamilyCommand, "ping", "unknown top-level field"}}},
	{name: "generic maxTimeMS negative", setup: commandErrorSetupSeed, cmd: func(coll string) bson.D {
		return bD(bE("find", coll), bE("maxTimeMS", int32(-1)))
	}, evidence: []surfaceRef{{surface.FamilyOption, "find.maxTimeMS", "negative"}}},
	{name: "generic maxTimeMS wrong type", setup: commandErrorSetupSeed, cmd: func(coll string) bson.D {
		return bD(bE("find", coll), bE("maxTimeMS", "bad"))
	}, evidence: []surfaceRef{{surface.FamilyOption, "find.maxTimeMS", "non-numeric"}}},
	{name: "strict ping maxTimeMS wrong type", setup: commandErrorSetupNone, cmd: func(string) bson.D {
		return bD(bE("ping", int32(1)), bE("maxTimeMS", "bad"))
	}, evidence: []surfaceRef{{surface.FamilyOption, "ping.maxTimeMS", "non-numeric"}}},
	{name: "strict ping maxTimeMS fractional", setup: commandErrorSetupNone, cmd: func(string) bson.D {
		return bD(bE("ping", int32(1)), bE("maxTimeMS", 1.25))
	}, evidence: []surfaceRef{{surface.FamilyOption, "ping.maxTimeMS", "fractional"}}},
	{name: "strict ping maxTimeMS too large", setup: commandErrorSetupNone, cmd: func(string) bson.D {
		return bD(bE("ping", int32(1)), bE("maxTimeMS", int64(2147483648)))
	}, evidence: []surfaceRef{{surface.FamilyOption, "ping.maxTimeMS", "int32 overflow"}}},
	{name: "lenient hello maxTimeMS negative", setup: commandErrorSetupNone, cmd: func(string) bson.D {
		return bD(bE("hello", int32(1)), bE("maxTimeMS", int32(-1)))
	}, evidence: []surfaceRef{{surface.FamilyOption, "hello.maxTimeMS", "negative"}}},
	{name: "lenient buildInfo maxTimeMS wrong type", setup: commandErrorSetupNone, cmd: func(string) bson.D {
		return bD(bE("buildInfo", int32(1)), bE("maxTimeMS", "bad"))
	}, evidence: []surfaceRef{{surface.FamilyOption, "buildInfo.maxTimeMS", "non-numeric"}}},
	{name: "lenient buildInfo maxTimeMS fractional", setup: commandErrorSetupNone, cmd: func(string) bson.D {
		return bD(bE("buildInfo", int32(1)), bE("maxTimeMS", 1.25))
	}, evidence: []surfaceRef{{surface.FamilyOption, "buildInfo.maxTimeMS", "fractional"}}},
	{name: "lenient buildInfo maxTimeMS too large", setup: commandErrorSetupNone, cmd: func(string) bson.D {
		return bD(bE("buildInfo", int32(1)), bE("maxTimeMS", int64(2147483648)))
	}, evidence: []surfaceRef{{surface.FamilyOption, "buildInfo.maxTimeMS", "int32 overflow"}}},
	{name: "find skip negative", setup: commandErrorSetupSeed, cmd: func(coll string) bson.D {
		return bD(bE("find", coll), bE("skip", int32(-1)))
	}, evidence: []surfaceRef{{surface.FamilyOption, "find.skip", "negative"}}},
	{name: "find limit negative", setup: commandErrorSetupSeed, cmd: func(coll string) bson.D {
		return bD(bE("find", coll), bE("limit", int32(-1)))
	}, evidence: []surfaceRef{{surface.FamilyOption, "find.limit", "negative"}}},
	{name: "find batchSize negative", setup: commandErrorSetupSeed, cmd: func(coll string) bson.D {
		return bD(bE("find", coll), bE("batchSize", int32(-1)))
	}, evidence: []surfaceRef{{surface.FamilyOption, "find.batchSize", "negative"}}},
	{name: "find singleBatch wrong type", setup: commandErrorSetupSeed, cmd: func(coll string) bson.D {
		return bD(bE("find", coll), bE("singleBatch", "yes"))
	}, evidence: []surfaceRef{{surface.FamilyOption, "find.singleBatch", "non-bool"}}},
	{name: "aggregate cursor wrong type", setup: commandErrorSetupSeed, cmd: func(coll string) bson.D {
		return bD(bE("aggregate", coll), bE("pipeline", bson.A{}), bE("cursor", "bad"))
	}, evidence: []surfaceRef{{surface.FamilyOption, "aggregate.cursor", "non-document"}}},
	{name: "aggregate cursor unknown field", setup: commandErrorSetupSeed, cmd: func(coll string) bson.D {
		return bD(bE("aggregate", coll), bE("pipeline", bson.A{}), bE("cursor", bD(bE("notAField", int32(1)))))
	}, evidence: []surfaceRef{{surface.FamilyOption, "aggregate.cursor.notAField", "unknown field"}}},
	{name: "aggregate cursor batchSize negative", setup: commandErrorSetupSeed, cmd: func(coll string) bson.D {
		return bD(bE("aggregate", coll), bE("pipeline", bson.A{}), bE("cursor", bD(bE("batchSize", int32(-1)))))
	}, evidence: []surfaceRef{{surface.FamilyOption, "aggregate.cursor.batchSize", "negative"}}},
	{name: "aggregate hint unknown index", setup: commandErrorSetupSeed, cmd: func(coll string) bson.D {
		return bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$sort", bD(bE("_id", int32(1)))))}), bE("cursor", bD()), bE("hint", "nope"))
	}, evidence: []surfaceRef{{surface.FamilyOption, "aggregate.hint", "unknown index"}}},
	{name: "count skip negative", setup: commandErrorSetupSeed, cmd: func(coll string) bson.D {
		return bD(bE("count", coll), bE("skip", int32(-1)))
	}, evidence: []surfaceRef{{surface.FamilyOption, "count.skip", "negative"}}},
	{name: "count hint unknown index", setup: commandErrorSetupSeed, cmd: func(coll string) bson.D {
		return bD(bE("count", coll), bE("query", bD()), bE("hint", "nope"))
	}, evidence: []surfaceRef{{surface.FamilyOption, "count.hint", "unknown index"}}},
	{name: "findAndModify hint unknown index", setup: commandErrorSetupSeed, cmd: func(coll string) bson.D {
		return bD(bE("findAndModify", coll), bE("query", bD()), bE("sort", bD(bE("_id", int32(1)))), bE("update", bD(bE("$set", bD(bE("z", int32(1)))))), bE("hint", "nope"))
	}, evidence: []surfaceRef{{surface.FamilyOption, "findAndModify.hint", "unknown index"}}},
	{name: "getMore batchSize negative", setup: commandErrorSetupCursor, getMoreCmd: func(coll string, id int64) bson.D {
		return bD(bE("getMore", id), bE("collection", coll), bE("batchSize", int32(-1)))
	}, evidence: []surfaceRef{{surface.FamilyOption, "getMore.batchSize", "negative"}}},
	{name: "getMore maxTimeMS non-awaitData", setup: commandErrorSetupCursor, getMoreCmd: func(coll string, id int64) bson.D {
		return bD(bE("getMore", id), bE("collection", coll), bE("maxTimeMS", int32(1)))
	}, evidence: []surfaceRef{{surface.FamilyOption, "getMore.maxTimeMS", "non-awaitData cursor"}}},
	{name: "update statement unknown field", setup: commandErrorSetupNone, cmd: func(coll string) bson.D {
		updates := bson.A{bD(bE("q", bD()), bE("u", bD(bE("$set", bD(bE("a", int32(1)))))), bE("notAField", int32(1)))}
		return bD(bE("update", coll), bE("updates", updates))
	}, evidence: []surfaceRef{{surface.FamilyNestedOption, "update.updates[].notAField", "unknown field"}}},
	{name: "delete statement unknown field", setup: commandErrorSetupNone, cmd: func(coll string) bson.D {
		deletes := bson.A{bD(bE("q", bD()), bE("limit", int32(1)), bE("notAField", int32(1)))}
		return bD(bE("delete", coll), bE("deletes", deletes), bE("ordered", true))
	}, evidence: []surfaceRef{{surface.FamilyNestedOption, "delete.deletes[].notAField", "unknown field"}}},
}

func addCommandErrorEvidence(m map[string][]string) {
	for key, payloads := range commandErrorPayloadsBySurface() {
		for _, payload := range payloads {
			m[key] = append(m[key], payload.label)
		}
	}
}

func commandErrorPayloadsBySurface() map[string][]commandErrorPayload {
	m := map[string][]commandErrorPayload{}
	for _, fixture := range commandErrorFixtures {
		addCommandErrorPayload(m, fixture.evidence, commandErrorPayload{
			label:      commandErrorEvidenceLabel(fixture.name),
			setup:      fixture.setup,
			cmd:        fixture.cmd,
			getMoreCmd: fixture.getMoreCmd,
		})
	}
	return m
}

func addCommandErrorPayload(m map[string][]commandErrorPayload, refs []surfaceRef, payload commandErrorPayload) {
	if len(refs) == 0 {
		panic("conformance: command error fixture without surface evidence: " + payload.label)
	}
	for _, ref := range refs {
		key := evidenceKey(ref.family, ref.name, ref.region)
		m[key] = append(m[key], payload)
	}
}
