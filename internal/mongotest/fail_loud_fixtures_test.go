package mongotest

import (
	"github.com/greatliontech/moncko/internal/catalogue"
	"github.com/greatliontech/moncko/internal/surface"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type surfaceRef struct {
	family surface.Family
	name   string
	region string
}

type failLoudCommandFixture struct {
	name     string
	db       string
	cmd      func(string) bson.D
	evidence []surfaceRef
}

func failLoudEvidenceLabel(name string) string { return "TestDiffFailLoudSurfaceGuarantees/" + name }

type failLoudSetup string

const (
	failLoudSetupNone       failLoudSetup = "none"
	failLoudSetupSeed       failLoudSetup = "seed"
	failLoudSetupFindBounds failLoudSetup = "find-bounds"
	// failLoudSetupGeoIndex / failLoudSetupTextIndex seed the collection and create the index the oracle
	// needs to ACCEPT a geo-near / $text query, ORACLE-SIDE ONLY: moncko loud-fails the recognized-but-
	// unimplemented operator at parse time (before any index lookup), so it needs no index — and may not
	// support the 2dsphere/text index type at all.
	failLoudSetupGeoIndex  failLoudSetup = "geo-index"
	failLoudSetupTextIndex failLoudSetup = "text-index"
)

type failLoudPayload struct {
	label string
	db    string
	setup failLoudSetup
	cmd   func(string) bson.D
}

func (p failLoudPayload) database() string {
	if p.db != "" {
		return p.db
	}
	return "d"
}

var failLoudRecognizedCommandFixtures = []failLoudCommandFixture{
	{name: "serverStatus", cmd: func(string) bson.D { return bD(bE("serverStatus", int32(1))) }, evidence: []surfaceRef{{surface.FamilyCommand, "serverStatus", "recognized command"}}},
	{name: "connectionStatus", cmd: func(string) bson.D { return bD(bE("connectionStatus", int32(1))) }, evidence: []surfaceRef{{surface.FamilyCommand, "connectionStatus", "recognized command"}}},
	{name: "dbStats", cmd: func(string) bson.D { return bD(bE("dbStats", int32(1))) }, evidence: []surfaceRef{{surface.FamilyCommand, "dbStats", "recognized command"}}},
	{name: "collStats", cmd: func(coll string) bson.D { return bD(bE("collStats", coll)) }, evidence: []surfaceRef{{surface.FamilyCommand, "collStats", "recognized command"}}},
	{name: "validate", cmd: func(coll string) bson.D { return bD(bE("validate", coll)) }, evidence: []surfaceRef{{surface.FamilyCommand, "validate", "recognized command"}}},
	{name: "listCommands", cmd: func(string) bson.D { return bD(bE("listCommands", int32(1))) }, evidence: []surfaceRef{{surface.FamilyCommand, "listCommands", "recognized command"}}},
	{name: "explain-find", cmd: func(coll string) bson.D { return bD(bE("explain", bD(bE("find", coll), bE("filter", bD())))) }, evidence: []surfaceRef{{surface.FamilyCommand, "explain", "find command"}}},
}

var failLoudAdminCommandFixtures = []failLoudCommandFixture{
	{name: "hostInfo", db: "admin", cmd: func(string) bson.D { return bD(bE("hostInfo", int32(1))) }, evidence: []surfaceRef{{surface.FamilyCommand, "hostInfo", "recognized admin command"}}},
	{name: "whatsmyuri", db: "admin", cmd: func(string) bson.D { return bD(bE("whatsmyuri", int32(1))) }, evidence: []surfaceRef{{surface.FamilyCommand, "whatsmyuri", "recognized admin command"}}},
	{name: "getLog", db: "admin", cmd: func(string) bson.D { return bD(bE("getLog", "startupWarnings")) }, evidence: []surfaceRef{{surface.FamilyCommand, "getLog", "recognized admin command"}}},
	{name: "getParameter", db: "admin", cmd: func(string) bson.D {
		return bD(bE("getParameter", int32(1)), bE("featureCompatibilityVersion", int32(1)))
	}, evidence: []surfaceRef{{surface.FamilyCommand, "getParameter", "recognized admin command"}}},
}

var failLoudUnsupportedCommandOptionFixtures = []failLoudCommandFixture{
	{name: "find-collation", cmd: func(coll string) bson.D {
		return bD(bE("find", coll), bE("filter", bD()), bE("collation", bD(bE("locale", "simple"))))
	}, evidence: []surfaceRef{{surface.FamilyOption, "find.collation", "simple collation"}}},
	{name: "find-let", cmd: func(coll string) bson.D {
		return bD(bE("find", coll), bE("filter", bD()), bE("let", bD(bE("x", int32(1)))))
	}, evidence: []surfaceRef{{surface.FamilyOption, "find.let", "command variables"}}},
	{name: "find-returnKey", cmd: func(coll string) bson.D { return bD(bE("find", coll), bE("filter", bD()), bE("returnKey", true)) }, evidence: []surfaceRef{{surface.FamilyOption, "find.returnKey", "metadata projection"}}},
	{name: "find-showRecordId", cmd: func(coll string) bson.D { return bD(bE("find", coll), bE("filter", bD()), bE("showRecordId", true)) }, evidence: []surfaceRef{{surface.FamilyOption, "find.showRecordId", "record id metadata"}}},
	{name: "count-collation", cmd: func(coll string) bson.D {
		return bD(bE("count", coll), bE("query", bD()), bE("collation", bD(bE("locale", "simple"))))
	}, evidence: []surfaceRef{{surface.FamilyOption, "count.collation", "simple collation"}}},
	{name: "distinct-collation", cmd: func(coll string) bson.D {
		return bD(bE("distinct", coll), bE("key", "s"), bE("query", bD()), bE("collation", bD(bE("locale", "simple"))))
	}, evidence: []surfaceRef{{surface.FamilyOption, "distinct.collation", "simple collation"}}},
	{name: "aggregate-collation", cmd: func(coll string) bson.D {
		return bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$match", bD()))}), bE("cursor", bD()), bE("collation", bD(bE("locale", "simple"))))
	}, evidence: []surfaceRef{{surface.FamilyOption, "aggregate.collation", "simple collation"}}},
	{name: "aggregate-let", cmd: func(coll string) bson.D {
		return bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$match", bD()))}), bE("cursor", bD()), bE("let", bD(bE("x", int32(1)))))
	}, evidence: []surfaceRef{{surface.FamilyOption, "aggregate.let", "command variables"}}},
	{name: "aggregate-explain", cmd: func(coll string) bson.D {
		return bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$match", bD()))}), bE("explain", true))
	}, evidence: []surfaceRef{{surface.FamilyOption, "aggregate.explain", "explain plan"}}},
	{name: "update-let", cmd: func(coll string) bson.D {
		return bD(bE("update", coll), bE("updates", bson.A{bD(bE("q", bD(bE("_id", int32(1)))), bE("u", bD(bE("$set", bD(bE("z", int32(1)))))))}), bE("let", bD(bE("x", int32(1)))))
	}, evidence: []surfaceRef{{surface.FamilyOption, "update.let", "command variables"}}},
	{name: "update-statement-collation", cmd: func(coll string) bson.D {
		return bD(bE("update", coll), bE("updates", bson.A{bD(bE("q", bD(bE("s", "ALPHA"))), bE("u", bD(bE("$set", bD(bE("z", int32(1)))))), bE("collation", bD(bE("locale", "en"), bE("strength", int32(2)))))}))
	}, evidence: []surfaceRef{{surface.FamilyNestedOption, "update.updates[].collation", "statement collation"}}},
	{name: "update-statement-sort", cmd: func(coll string) bson.D {
		return bD(bE("update", coll), bE("updates", bson.A{bD(bE("q", bD()), bE("u", bD(bE("$set", bD(bE("z", int32(1)))))), bE("sort", bD(bE("_id", int32(-1)))))}))
	}, evidence: []surfaceRef{{surface.FamilyNestedOption, "update.updates[].sort", "single-update sort"}}},
	{name: "delete-let", cmd: func(coll string) bson.D {
		return bD(bE("delete", coll), bE("deletes", bson.A{bD(bE("q", bD(bE("_id", int32(2)))), bE("limit", int32(1)))}), bE("let", bD(bE("x", int32(1)))))
	}, evidence: []surfaceRef{{surface.FamilyOption, "delete.let", "command variables"}}},
	{name: "delete-statement-collation", cmd: func(coll string) bson.D {
		return bD(bE("delete", coll), bE("deletes", bson.A{bD(bE("q", bD(bE("s", "ALPHA"))), bE("limit", int32(1)), bE("collation", bD(bE("locale", "en"), bE("strength", int32(2)))))}))
	}, evidence: []surfaceRef{{surface.FamilyNestedOption, "delete.deletes[].collation", "statement collation"}}},
	{name: "findAndModify-collation", cmd: func(coll string) bson.D {
		return bD(bE("findAndModify", coll), bE("query", bD(bE("s", "ALPHA"))), bE("update", bD(bE("$set", bD(bE("z", int32(1)))))), bE("collation", bD(bE("locale", "en"), bE("strength", int32(2)))))
	}, evidence: []surfaceRef{{surface.FamilyOption, "findAndModify.collation", "simple collation"}}},
	{name: "findAndModify-fields", cmd: func(coll string) bson.D {
		return bD(bE("findAndModify", coll), bE("query", bD(bE("_id", int32(1)))), bE("update", bD(bE("$set", bD(bE("z", int32(1)))))), bE("fields", bD(bE("s", int32(1)))))
	}, evidence: []surfaceRef{{surface.FamilyOption, "findAndModify.fields", "projection"}}},
	{name: "findAndModify-arrayFilters", cmd: func(coll string) bson.D {
		return bD(bE("findAndModify", coll), bE("query", bD(bE("_id", int32(1)))), bE("update", bD(bE("$set", bD(bE("arr.$[e]", int32(2)))))), bE("arrayFilters", bson.A{bD(bE("e", int32(1)))}))
	}, evidence: []surfaceRef{{surface.FamilyOption, "findAndModify.arrayFilters", "array filters"}}},
	{name: "findAndModify-let", cmd: func(coll string) bson.D {
		return bD(bE("findAndModify", coll), bE("query", bD(bE("_id", int32(1)))), bE("update", bD(bE("$set", bD(bE("z", int32(1)))))), bE("let", bD(bE("x", int32(1)))))
	}, evidence: []surfaceRef{{surface.FamilyOption, "findAndModify.let", "command variables"}}},
}

var failLoudFindBoundsFixtures = []failLoudCommandFixture{
	{name: "find-min", cmd: func(coll string) bson.D {
		return bD(bE("find", coll), bE("filter", bD()), bE("hint", "a_1"), bE("min", bD(bE("a", int32(1)))))
	}, evidence: []surfaceRef{{surface.FamilyOption, "find.min", "indexed bounds"}}},
	{name: "find-max", cmd: func(coll string) bson.D {
		return bD(bE("find", coll), bE("filter", bD()), bE("hint", "a_1"), bE("max", bD(bE("a", int32(2)))))
	}, evidence: []surfaceRef{{surface.FamilyOption, "find.max", "indexed bounds"}}},
	{name: "find-min-max", cmd: func(coll string) bson.D {
		return bD(bE("find", coll), bE("filter", bD()), bE("hint", "a_1"), bE("min", bD(bE("a", int32(1)))), bE("max", bD(bE("a", int32(3)))))
	}, evidence: []surfaceRef{{surface.FamilyOption, "find.min+max", "indexed bounds"}}},
}

var failLoudCreateOptionFixtures = []failLoudCommandFixture{
	{name: "create-capped", cmd: func(coll string) bson.D { return bD(bE("create", coll), bE("capped", true), bE("size", int32(4096))) }, evidence: []surfaceRef{{surface.FamilyOption, "create.capped", "collection option"}}},
	{name: "create-validator", cmd: func(coll string) bson.D {
		return bD(bE("create", coll), bE("validator", bD(bE("a", bD(bE("$type", "int"))))))
	}, evidence: []surfaceRef{{surface.FamilyOption, "create.validator", "collection option"}}},
	{name: "create-collation", cmd: func(coll string) bson.D { return bD(bE("create", coll), bE("collation", bD(bE("locale", "en")))) }, evidence: []surfaceRef{{surface.FamilyOption, "create.collation", "collection option"}}},
}

type failLoudIndexFixture struct {
	name     string
	idx      bson.D
	evidence []surfaceRef
}

var failLoudIndexOptionFixtures = []failLoudIndexFixture{
	{name: "index-sparse", idx: bD(bE("key", bD(bE("a", int32(1)))), bE("name", "a_sparse"), bE("sparse", true)), evidence: []surfaceRef{{surface.FamilyIndexOption, "createIndexes.indexes[].sparse", "index option"}}},
	{name: "index-partial-filter", idx: bD(bE("key", bD(bE("a", int32(1)))), bE("name", "a_partial"), bE("partialFilterExpression", bD(bE("a", bD(bE("$gt", int32(0))))))), evidence: []surfaceRef{{surface.FamilyIndexOption, "createIndexes.indexes[].partialFilterExpression", "index option"}}},
	{name: "index-collation", idx: bD(bE("key", bD(bE("s", int32(1)))), bE("name", "s_collation"), bE("collation", bD(bE("locale", "en")))), evidence: []surfaceRef{{surface.FamilyIndexOption, "createIndexes.indexes[].collation", "index option"}}},
	{name: "index-ttl", idx: bD(bE("key", bD(bE("expires", int32(1)))), bE("name", "expires_ttl"), bE("expireAfterSeconds", int32(60))), evidence: []surfaceRef{{surface.FamilyIndexOption, "createIndexes.indexes[].expireAfterSeconds", "index option"}}},
}

var failLoudCollectionCommandFixtures = []failLoudCommandFixture{
	{name: "collMod", cmd: func(coll string) bson.D { return bD(bE("collMod", coll), bE("validationLevel", "off")) }, evidence: []surfaceRef{{surface.FamilyCommand, "collMod", "recognized collection command"}}},
	{name: "convertToCapped", cmd: func(coll string) bson.D { return bD(bE("convertToCapped", coll), bE("size", int32(4096))) }, evidence: []surfaceRef{{surface.FamilyCommand, "convertToCapped", "recognized collection command"}}},
}

var failLoudExternalEngineFixtures = []failLoudCommandFixture{
	{name: "text-index", cmd: func(coll string) bson.D {
		return bD(bE("createIndexes", coll), bE("indexes", bson.A{bD(bE("key", bD(bE("s", "text"))), bE("name", "s_text"))}))
	}, evidence: []surfaceRef{{surface.FamilyIndexKey, "text", "external text engine"}}},
	{name: "query-where", cmd: func(coll string) bson.D {
		return bD(bE("find", coll), bE("filter", bD(bE("$where", "function() { return true; }"))))
	}, evidence: []surfaceRef{{surface.FamilyQueryPathless, "$where", "javascript runtime"}}},
	{name: "mapReduce", cmd: func(coll string) bson.D {
		return bD(
			bE("mapReduce", coll),
			bE("map", bson.JavaScript("function() { emit(this.s, 1); }")),
			bE("reduce", bson.JavaScript("function(k, vals) { return Array.sum(vals); }")),
			bE("out", bD(bE("inline", int32(1)))),
		)
	}, evidence: []surfaceRef{{surface.FamilyCommand, "mapReduce", "javascript runtime"}}},
}

var failLoudOperatorStageFixtures = []failLoudCommandFixture{
	{name: "query-jsonSchema", cmd: func(coll string) bson.D {
		return bD(bE("find", coll), bE("filter", bD(bE("$jsonSchema", bD(bE("bsonType", "object"))))))
	}, evidence: []surfaceRef{{surface.FamilyQueryPathless, "$jsonSchema", "schema query"}}},
	{name: "query-geoWithin", cmd: func(coll string) bson.D {
		return bD(bE("find", coll), bE("filter", bD(bE("loc", bD(bE("$geoWithin", bD(bE("$center", bson.A{bson.A{float64(0), float64(0)}, float64(10)}))))))))
	}, evidence: []surfaceRef{{surface.FamilyQueryPath, "$geoWithin", "geo query"}}},
	{name: "expression-accumulator-sum", cmd: func(coll string) bson.D {
		return bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$project", bD(bE("_id", int32(0)), bE("x", bD(bE("$sum", bson.A{int32(1), int32(2)}))))))}), bE("cursor", bD()))
	}, evidence: []surfaceRef{{surface.FamilyExpr, "$sum", "accumulator expression spelling"}}},
	{name: "expression-function", cmd: func(coll string) bson.D {
		fn := bD(bE("body", bson.JavaScript("function() { return 1; }")), bE("args", bson.A{}), bE("lang", "js"))
		return bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$project", bD(bE("_id", int32(0)), bE("x", bD(bE("$function", fn))))))}), bE("cursor", bD()))
	}, evidence: []surfaceRef{{surface.FamilyExpr, "$function", "javascript runtime"}}},
}

// failLoudExprCmd wraps an aggregation-expression document in an aggregate/$project command — the shape that
// evaluates a single expression and so triggers a recognized-but-unimplemented operator's loud failure.
func failLoudExprCmd(expr bson.D) func(string) bson.D {
	return func(coll string) bson.D {
		return bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$project", bD(bE("_id", int32(0)), bE("x", expr))))}), bE("cursor", bD()))
	}
}

// failLoudUnimplementedExprFixtures attribute the recognized-but-unimplemented expr operators that mongod
// ALSO accepts as aggregation expressions (so the oracle computes a value while moncko loud-fails) — the
// EvidenceFailLoud oracle-OK/moncko-unsupported contract. Constant args keep the oracle on the success path.
var failLoudUnimplementedExprFixtures = []failLoudCommandFixture{
	{name: "expr-avg", cmd: failLoudExprCmd(bD(bE("$avg", bson.A{int32(1), int32(2), int32(3)}))), evidence: []surfaceRef{{surface.FamilyExpr, "$avg", "accumulator expression spelling"}}},
	{name: "expr-min", cmd: failLoudExprCmd(bD(bE("$min", bson.A{int32(1), int32(2), int32(3)}))), evidence: []surfaceRef{{surface.FamilyExpr, "$min", "accumulator expression spelling"}}},
	{name: "expr-max", cmd: failLoudExprCmd(bD(bE("$max", bson.A{int32(1), int32(2), int32(3)}))), evidence: []surfaceRef{{surface.FamilyExpr, "$max", "accumulator expression spelling"}}},
	{name: "expr-stdDevPop", cmd: failLoudExprCmd(bD(bE("$stdDevPop", bson.A{int32(1), int32(2), int32(3)}))), evidence: []surfaceRef{{surface.FamilyExpr, "$stdDevPop", "accumulator expression spelling"}}},
	{name: "expr-stdDevSamp", cmd: failLoudExprCmd(bD(bE("$stdDevSamp", bson.A{int32(1), int32(2), int32(3)}))), evidence: []surfaceRef{{surface.FamilyExpr, "$stdDevSamp", "accumulator expression spelling"}}},
	{name: "expr-median", cmd: failLoudExprCmd(bD(bE("$median", bD(bE("input", bson.A{int32(1), int32(2), int32(3)}), bE("method", "approximate"))))), evidence: []surfaceRef{{surface.FamilyExpr, "$median", "accumulator expression spelling"}}},
	{name: "expr-percentile", cmd: failLoudExprCmd(bD(bE("$percentile", bD(bE("input", bson.A{int32(1), int32(2), int32(3)}), bE("p", bson.A{0.5}), bE("method", "approximate"))))), evidence: []surfaceRef{{surface.FamilyExpr, "$percentile", "accumulator expression spelling"}}},
	{name: "expr-firstN", cmd: failLoudExprCmd(bD(bE("$firstN", bD(bE("input", bson.A{int32(1), int32(2), int32(3)}), bE("n", int32(2)))))), evidence: []surfaceRef{{surface.FamilyExpr, "$firstN", "accumulator expression spelling"}}},
	{name: "expr-lastN", cmd: failLoudExprCmd(bD(bE("$lastN", bD(bE("input", bson.A{int32(1), int32(2), int32(3)}), bE("n", int32(2)))))), evidence: []surfaceRef{{surface.FamilyExpr, "$lastN", "accumulator expression spelling"}}},
	{name: "expr-maxN", cmd: failLoudExprCmd(bD(bE("$maxN", bD(bE("input", bson.A{int32(1), int32(2), int32(3)}), bE("n", int32(2)))))), evidence: []surfaceRef{{surface.FamilyExpr, "$maxN", "accumulator expression spelling"}}},
	{name: "expr-minN", cmd: failLoudExprCmd(bD(bE("$minN", bD(bE("input", bson.A{int32(1), int32(2), int32(3)}), bE("n", int32(2)))))), evidence: []surfaceRef{{surface.FamilyExpr, "$minN", "accumulator expression spelling"}}},
	{name: "expr-dateFromString", cmd: failLoudExprCmd(bD(bE("$dateFromString", bD(bE("dateString", "2024-01-01T00:00:00Z"))))), evidence: []surfaceRef{{surface.FamilyExpr, "$dateFromString", "free-form string parse"}}},
}

// bothRejectExprFixtures attribute the internal-only expr operators (a client cannot meaningfully invoke
// them): the oracle rejects each with its own code and moncko loud-fails — EvidenceBothReject verifies BOTH
// reject (neither silently succeeds), pinning moncko's loud code and not matching the oracle's.
var bothRejectExprFixtures = []failLoudCommandFixture{
	{name: "expr-internalFindAllValuesAtPath", cmd: failLoudExprCmd(bD(bE("$_internalFindAllValuesAtPath", int32(1)))), evidence: []surfaceRef{{surface.FamilyExpr, "$_internalFindAllValuesAtPath", "internal operator"}}},
	{name: "expr-internalFleBetween", cmd: failLoudExprCmd(bD(bE("$_internalFleBetween", int32(1)))), evidence: []surfaceRef{{surface.FamilyExpr, "$_internalFleBetween", "internal operator"}}},
	{name: "expr-internalFleEq", cmd: failLoudExprCmd(bD(bE("$_internalFleEq", int32(1)))), evidence: []surfaceRef{{surface.FamilyExpr, "$_internalFleEq", "internal operator"}}},
	{name: "expr-internalJsEmit", cmd: failLoudExprCmd(bD(bE("$_internalJsEmit", int32(1)))), evidence: []surfaceRef{{surface.FamilyExpr, "$_internalJsEmit", "internal operator"}}},
	{name: "expr-internalKeyStringValue", cmd: failLoudExprCmd(bD(bE("$_internalKeyStringValue", int32(1)))), evidence: []surfaceRef{{surface.FamilyExpr, "$_internalKeyStringValue", "internal operator"}}},
	{name: "expr-internalSortKey", cmd: failLoudExprCmd(bD(bE("$_internalSortKey", int32(1)))), evidence: []surfaceRef{{surface.FamilyExpr, "$_internalSortKey", "internal operator"}}},
}

// --- query-operator fail-loud / both-reject fixtures (docs/issues/catalogue-surface-totality.md) ---
//
// Each recognized-but-unimplemented query operator is evidenced by a find whose filter is the operator.
// The oracle posture was probed: client-facing / mongod-implemented operators carry failLoud (the oracle
// runs the match while moncko loud-fails 115 at parse); the internal-only operators mongod itself rejects
// carry bothReject. geo-near ($geoNear/$near/$nearSphere) and $text need a 2dsphere/text index the fixture
// creates oracle-side; the rest run by collection scan over the seeded corpus.

func geoNearPoint() bson.D {
	return bD(bE("$geometry", bD(bE("type", "Point"), bE("coordinates", bson.A{float64(0), float64(0)}))))
}

func geoPolygon() bson.D {
	return bD(bE("$geometry", bD(bE("type", "Polygon"), bE("coordinates", bson.A{
		bson.A{bson.A{float64(-1), float64(-1)}, bson.A{float64(-1), float64(3)}, bson.A{float64(3), float64(3)}, bson.A{float64(3), float64(-1)}, bson.A{float64(-1), float64(-1)}},
	}))))
}

func flQueryPath(op, field, region string, arg any) failLoudCommandFixture {
	return failLoudCommandFixture{
		name:     "query-" + op[1:],
		cmd:      func(coll string) bson.D { return bD(bE("find", coll), bE("filter", bD(bE(field, bD(bE(op, arg)))))) },
		evidence: []surfaceRef{{surface.FamilyQueryPath, op, region}},
	}
}

func flQueryPathless(op, region string, arg any) failLoudCommandFixture {
	return failLoudCommandFixture{
		name:     "query-" + op[1:],
		cmd:      func(coll string) bson.D { return bD(bE("find", coll), bE("filter", bD(bE(op, arg)))) },
		evidence: []surfaceRef{{surface.FamilyQueryPathless, op, region}},
	}
}

// failLoudQuerySeedFixtures: operators mongod accepts directly (collection scan over the seeded corpus).
var failLoudQuerySeedFixtures = []failLoudCommandFixture{
	flQueryPath("$geoIntersects", "loc", "geo query", geoNearPoint()),
	flQueryPath("$within", "loc", "geo query", bD(bE("$box", bson.A{bson.A{float64(-1), float64(-1)}, bson.A{float64(3), float64(3)}}))),
	flQueryPath("$_internalExprEq", "f", "internal operator", int32(5)),
	flQueryPath("$_internalExprGt", "f", "internal operator", int32(5)),
	flQueryPath("$_internalExprGte", "f", "internal operator", int32(5)),
	flQueryPath("$_internalExprLt", "f", "internal operator", int32(5)),
	flQueryPath("$_internalExprLte", "f", "internal operator", int32(5)),
	flQueryPath("$_internalSchemaAllElemMatchFromIndex", "f", "internal operator", bson.A{int32(0), bD(bE("f", int32(1)))}),
	flQueryPath("$_internalSchemaBinDataSubType", "f", "internal operator", int32(0)),
	flQueryPath("$_internalSchemaEq", "f", "internal operator", int32(1)),
	flQueryPath("$_internalSchemaFmod", "f", "internal operator", bson.A{int32(3), int32(0)}),
	flQueryPath("$_internalSchemaMatchArrayIndex", "f", "internal operator", bD(bE("index", int32(0)), bE("namePlaceholder", "i"), bE("expression", bD()))),
	flQueryPath("$_internalSchemaMaxItems", "f", "internal operator", int32(1)),
	flQueryPath("$_internalSchemaMaxLength", "f", "internal operator", int32(1)),
	flQueryPath("$_internalSchemaMinItems", "f", "internal operator", int32(1)),
	flQueryPath("$_internalSchemaMinLength", "f", "internal operator", int32(1)),
	flQueryPath("$_internalSchemaObjectMatch", "f", "internal operator", bD()),
	flQueryPath("$_internalSchemaType", "f", "internal operator", int32(2)),
	flQueryPath("$_internalSchemaUniqueItems", "f", "internal operator", true),
	flQueryPathless("$alwaysFalse", "constant predicate", int32(1)),
	flQueryPathless("$alwaysTrue", "constant predicate", int32(1)),
	flQueryPathless("$sampleRate", "sample rate", 0.5),
	flQueryPathless("$db", "dbref operator", "x"),
	flQueryPathless("$id", "dbref operator", int32(1)),
	flQueryPathless("$ref", "dbref operator", "c"),
	flQueryPathless("$_internalBucketGeoWithin", "internal operator", bD(bE("withinRegion", geoPolygon()), bE("field", "loc"))),
	flQueryPathless("$_internalSchemaAllowedProperties", "internal operator", bD(bE("properties", bson.A{}), bE("namePlaceholder", "i"), bE("patternProperties", bson.A{}), bE("otherwise", bD()))),
	flQueryPathless("$_internalSchemaCond", "internal operator", bson.A{bD(), bD(), bD()}),
	flQueryPathless("$_internalSchemaMaxProperties", "internal operator", int32(1)),
	flQueryPathless("$_internalSchemaMinProperties", "internal operator", int32(1)),
	flQueryPathless("$_internalSchemaRootDocEq", "internal operator", bD()),
	flQueryPathless("$_internalSchemaXor", "internal operator", bson.A{bD()}),
}

// failLoudQueryGeoIndexFixtures: geo-near operators mongod accepts only with a 2dsphere index.
var failLoudQueryGeoIndexFixtures = []failLoudCommandFixture{
	flQueryPath("$geoNear", "loc", "geo query", geoNearPoint()),
	flQueryPath("$near", "loc", "geo query", geoNearPoint()),
	flQueryPath("$nearSphere", "loc", "geo query", geoNearPoint()),
}

// failLoudQueryTextFixtures: $text needs a text index.
var failLoudQueryTextFixtures = []failLoudCommandFixture{
	flQueryPathless("$text", "text search", bD(bE("$search", "alpha"))),
}

// bothRejectQueryFixtures: internal-only query operators mongod itself rejects (BadValue / 10065) — both
// backends reject, moncko's loud code pinned, the oracle's not matched.
var bothRejectQueryFixtures = []failLoudCommandFixture{
	flQueryPath("$_internalEqHash", "f", "internal operator", int32(5)),
	flQueryPath("$_internalSchemaBinDataEncryptedType", "f", "internal operator", int32(0)),
	flQueryPathless("$_internalPath", "internal operator", "f"),
}

// failLoudCommandUnimplFixtures attribute the recognized-but-unimplemented COMMANDS mongod implements (the
// oracle runs them while moncko's stub loud-fails 115) — the EvidenceFailLoud contract at command-error
// placement. Each sends the command minimally over the seeded collection; oracle posture probed
// (docs/issues/catalogue-surface-totality.md). bulkWrite/killAllSessions run on the admin db.
var failLoudCommandUnimplFixtures = []failLoudCommandFixture{
	{name: "bulkWrite", db: "admin", cmd: func(coll string) bson.D {
		return bD(bE("bulkWrite", int32(1)), bE("ops", bson.A{bD(bE("insert", int32(0)), bE("document", bD(bE("x", int32(1)))))}), bE("nsInfo", bson.A{bD(bE("ns", "d."+coll))}))
	}, evidence: []surfaceRef{{surface.FamilyCommand, "bulkWrite", "recognized command"}}},
	{name: "compact", cmd: func(coll string) bson.D { return bD(bE("compact", coll)) }, evidence: []surfaceRef{{surface.FamilyCommand, "compact", "recognized collection command"}}},
	{name: "reIndex", cmd: func(coll string) bson.D { return bD(bE("reIndex", coll)) }, evidence: []surfaceRef{{surface.FamilyCommand, "reIndex", "recognized collection command"}}},
	{name: "dataSize", cmd: func(coll string) bson.D { return bD(bE("dataSize", "d."+coll)) }, evidence: []surfaceRef{{surface.FamilyCommand, "dataSize", "recognized command"}}},
	{name: "killSessions", cmd: func(string) bson.D { return bD(bE("killSessions", bson.A{})) }, evidence: []surfaceRef{{surface.FamilyCommand, "killSessions", "recognized command"}}},
	{name: "killAllSessions", db: "admin", cmd: func(string) bson.D { return bD(bE("killAllSessions", bson.A{})) }, evidence: []surfaceRef{{surface.FamilyCommand, "killAllSessions", "recognized admin command"}}},
	{name: "refreshSessions", cmd: func(string) bson.D { return bD(bE("refreshSessions", bson.A{})) }, evidence: []surfaceRef{{surface.FamilyCommand, "refreshSessions", "recognized command"}}},
}

// bothRejectCommandFixtures attribute the Atlas-only search-index commands: mongod recognizes them but
// rejects on a standalone (code 31082), and moncko loud-fails (115) — both reject, moncko's code pinned.
var bothRejectCommandFixtures = []failLoudCommandFixture{
	{name: "createSearchIndexes", cmd: func(coll string) bson.D {
		return bD(bE("createSearchIndexes", coll), bE("indexes", bson.A{bD(bE("definition", bD(bE("mappings", bD(bE("dynamic", true))))))}))
	}, evidence: []surfaceRef{{surface.FamilyCommand, "createSearchIndexes", "atlas search command"}}},
	{name: "dropSearchIndex", cmd: func(coll string) bson.D { return bD(bE("dropSearchIndex", coll), bE("name", "x")) }, evidence: []surfaceRef{{surface.FamilyCommand, "dropSearchIndex", "atlas search command"}}},
	{name: "updateSearchIndex", cmd: func(coll string) bson.D {
		return bD(bE("updateSearchIndex", coll), bE("name", "x"), bE("definition", bD(bE("mappings", bD(bE("dynamic", true))))))
	}, evidence: []surfaceRef{{surface.FamilyCommand, "updateSearchIndex", "atlas search command"}}},
	{name: "listSearchIndexes", cmd: func(coll string) bson.D { return bD(bE("listSearchIndexes", coll)) }, evidence: []surfaceRef{{surface.FamilyCommand, "listSearchIndexes", "atlas search command"}}},
}

// flStage builds an aggregate fixture whose pipeline is a single recognized-but-unimplemented stage, for the
// fail-loud / both-reject stage attribution (docs/issues/catalogue-surface-totality.md). An empty-doc
// argument is enough to reach the stage's recognition decision on both backends — a failLoud stage runs, a
// bothReject stage rejects regardless of the under-specified arg. The rows and these fixtures share the
// catalogue name lists (FailLoudStageNames/BothRejectStageNames), so the split cannot drift.
func flStage(name, region string) failLoudCommandFixture {
	return failLoudCommandFixture{
		name: "stage-" + name[1:],
		cmd: func(coll string) bson.D {
			return bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE(name, bD()))}), bE("cursor", bD()))
		},
		evidence: []surfaceRef{{surface.FamilyStage, name, region}},
	}
}

var failLoudStageFixtures = func() []failLoudCommandFixture {
	names := catalogue.FailLoudStageNames()
	out := make([]failLoudCommandFixture, 0, len(names))
	for _, n := range names {
		out = append(out, flStage(n, "recognized stage"))
	}
	return out
}()

var bothRejectStageFixtures = func() []failLoudCommandFixture {
	names := catalogue.BothRejectStageNames()
	out := make([]failLoudCommandFixture, 0, len(names))
	for _, n := range names {
		out = append(out, flStage(n, "unsupported stage"))
	}
	return out
}()

// bothRejectPayloadsBySurface maps each EvidenceBothReject row to its invocation payload (shared by the
// hermetic checker and the conformance executor, like failLoudPayloadsBySurface).
func bothRejectPayloadsBySurface() map[string][]failLoudPayload {
	m := map[string][]failLoudPayload{}
	addCommandPayloads(m, bothRejectExprFixtures, failLoudSetupSeed)
	addCommandPayloads(m, bothRejectQueryFixtures, failLoudSetupSeed)
	addCommandPayloads(m, bothRejectCommandFixtures, failLoudSetupSeed)
	addCommandPayloads(m, bothRejectStageFixtures, failLoudSetupSeed)
	return m
}

type failLoudExprFixture struct {
	name     string
	expr     bson.D
	evidence []surfaceRef
}

var failLoudDecimalMathFixtures = []failLoudExprFixture{
	{name: "$exp", expr: bD(bE("$exp", failLoudDecimal("0.5"))), evidence: []surfaceRef{{surface.FamilyExpr, "$exp", "decimal"}}},
	{name: "$ln", expr: bD(bE("$ln", failLoudDecimal("0.5"))), evidence: []surfaceRef{{surface.FamilyExpr, "$ln", "decimal"}}},
	{name: "$log10", expr: bD(bE("$log10", failLoudDecimal("0.5"))), evidence: []surfaceRef{{surface.FamilyExpr, "$log10", "decimal"}}},
	{name: "$log", expr: bD(bE("$log", bson.A{failLoudDecimal("8"), failLoudDecimal("2")})), evidence: []surfaceRef{{surface.FamilyExpr, "$log", "decimal"}}},
	{name: "$pow", expr: bD(bE("$pow", bson.A{failLoudDecimal("2"), failLoudDecimal("3")})), evidence: []surfaceRef{{surface.FamilyExpr, "$pow", "decimal"}}},
	{name: "$sin", expr: bD(bE("$sin", failLoudDecimal("0.5"))), evidence: []surfaceRef{{surface.FamilyExpr, "$sin", "decimal"}}},
	{name: "$cos", expr: bD(bE("$cos", failLoudDecimal("0.5"))), evidence: []surfaceRef{{surface.FamilyExpr, "$cos", "decimal"}}},
	{name: "$tan", expr: bD(bE("$tan", failLoudDecimal("0.5"))), evidence: []surfaceRef{{surface.FamilyExpr, "$tan", "decimal"}}},
	{name: "$asin", expr: bD(bE("$asin", failLoudDecimal("0.5"))), evidence: []surfaceRef{{surface.FamilyExpr, "$asin", "decimal"}}},
	{name: "$acos", expr: bD(bE("$acos", failLoudDecimal("0.5"))), evidence: []surfaceRef{{surface.FamilyExpr, "$acos", "decimal"}}},
	{name: "$atan", expr: bD(bE("$atan", failLoudDecimal("0.5"))), evidence: []surfaceRef{{surface.FamilyExpr, "$atan", "decimal"}}},
	{name: "$atanh", expr: bD(bE("$atanh", failLoudDecimal("0.5"))), evidence: []surfaceRef{{surface.FamilyExpr, "$atanh", "decimal"}}},
	{name: "$acosh", expr: bD(bE("$acosh", failLoudDecimal("2"))), evidence: []surfaceRef{{surface.FamilyExpr, "$acosh", "decimal"}}},
	{name: "$sinh", expr: bD(bE("$sinh", failLoudDecimal("0.5"))), evidence: []surfaceRef{{surface.FamilyExpr, "$sinh", "decimal"}}},
	{name: "$cosh", expr: bD(bE("$cosh", failLoudDecimal("0.5"))), evidence: []surfaceRef{{surface.FamilyExpr, "$cosh", "decimal"}}},
	{name: "$tanh", expr: bD(bE("$tanh", failLoudDecimal("0.5"))), evidence: []surfaceRef{{surface.FamilyExpr, "$tanh", "decimal"}}},
	{name: "$asinh", expr: bD(bE("$asinh", failLoudDecimal("0.5"))), evidence: []surfaceRef{{surface.FamilyExpr, "$asinh", "decimal"}}},
	{name: "$atan2", expr: bD(bE("$atan2", bson.A{failLoudDecimal("1"), failLoudDecimal("2")})), evidence: []surfaceRef{{surface.FamilyExpr, "$atan2", "decimal"}}},
	{name: "$degreesToRadians", expr: bD(bE("$degreesToRadians", failLoudDecimal("0.5"))), evidence: []surfaceRef{{surface.FamilyExpr, "$degreesToRadians", "decimal"}}},
	{name: "$radiansToDegrees", expr: bD(bE("$radiansToDegrees", failLoudDecimal("0.5"))), evidence: []surfaceRef{{surface.FamilyExpr, "$radiansToDegrees", "decimal"}}},
}

func failLoudDecimal(s string) bson.Decimal128 {
	d, err := bson.ParseDecimal128(s)
	if err != nil {
		panic("failLoudDecimal " + s)
	}
	return d
}

func addFailLoudFixtureEvidence(m map[string][]string) {
	for key, payloads := range failLoudPayloadsBySurface() {
		for _, payload := range payloads {
			m[key] = append(m[key], payload.label)
		}
	}
}

func addBothRejectFixtureEvidence(m map[string][]string) {
	for key, payloads := range bothRejectPayloadsBySurface() {
		for _, payload := range payloads {
			m[key] = append(m[key], payload.label)
		}
	}
}

func failLoudPayloadsBySurface() map[string][]failLoudPayload {
	m := map[string][]failLoudPayload{}
	addCommandPayloads(m, failLoudRecognizedCommandFixtures, failLoudSetupSeed)
	addCommandPayloads(m, failLoudAdminCommandFixtures, failLoudSetupNone)
	addCommandPayloads(m, failLoudUnsupportedCommandOptionFixtures, failLoudSetupSeed)
	addCommandPayloads(m, failLoudFindBoundsFixtures, failLoudSetupFindBounds)
	addCommandPayloads(m, failLoudCreateOptionFixtures, failLoudSetupNone)
	addIndexPayloads(m, failLoudIndexOptionFixtures)
	addCommandPayloads(m, failLoudCollectionCommandFixtures, failLoudSetupSeed)
	addCommandPayloads(m, failLoudExternalEngineFixtures, failLoudSetupSeed)
	addCommandPayloads(m, failLoudOperatorStageFixtures, failLoudSetupSeed)
	addCommandPayloads(m, failLoudUnimplementedExprFixtures, failLoudSetupSeed)
	addCommandPayloads(m, failLoudQuerySeedFixtures, failLoudSetupSeed)
	addCommandPayloads(m, failLoudQueryGeoIndexFixtures, failLoudSetupGeoIndex)
	addCommandPayloads(m, failLoudQueryTextFixtures, failLoudSetupTextIndex)
	addCommandPayloads(m, failLoudCommandUnimplFixtures, failLoudSetupSeed)
	addCommandPayloads(m, failLoudStageFixtures, failLoudSetupSeed)
	addExprPayloads(m, failLoudDecimalMathFixtures)
	return m
}

func addCommandPayloads(m map[string][]failLoudPayload, fixtures []failLoudCommandFixture, setup failLoudSetup) {
	for _, fixture := range fixtures {
		addFailLoudPayload(m, fixture.evidence, failLoudPayload{
			label: failLoudEvidenceLabel(fixture.name),
			db:    fixture.db,
			setup: setup,
			cmd:   fixture.cmd,
		})
	}
}

func addIndexPayloads(m map[string][]failLoudPayload, fixtures []failLoudIndexFixture) {
	for _, fixture := range fixtures {
		fixture := fixture
		addFailLoudPayload(m, fixture.evidence, failLoudPayload{
			label: failLoudEvidenceLabel(fixture.name),
			setup: failLoudSetupNone,
			cmd: func(coll string) bson.D {
				return bD(bE("createIndexes", coll), bE("indexes", bson.A{fixture.idx}))
			},
		})
	}
}

func addExprPayloads(m map[string][]failLoudPayload, fixtures []failLoudExprFixture) {
	for _, fixture := range fixtures {
		fixture := fixture
		addFailLoudPayload(m, fixture.evidence, failLoudPayload{
			label: failLoudEvidenceLabel(fixture.name),
			setup: failLoudSetupSeed,
			cmd: func(coll string) bson.D {
				pipeline := bson.A{bD(bE("$project", bD(bE("_id", int32(0)), bE("x", fixture.expr))))}
				return bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
			},
		})
	}
}

func addFailLoudPayload(m map[string][]failLoudPayload, refs []surfaceRef, payload failLoudPayload) {
	if len(refs) == 0 {
		panic("mongotest: fail-loud fixture without surface evidence: " + payload.label)
	}
	for _, ref := range refs {
		key := evidenceKey(ref.family, ref.name, ref.region)
		m[key] = append(m[key], payload)
	}
}
