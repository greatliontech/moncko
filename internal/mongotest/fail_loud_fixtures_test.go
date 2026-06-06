package mongotest

import (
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
	{name: "stage-collStats", cmd: func(coll string) bson.D {
		return bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$collStats", bD()))}), bE("cursor", bD()))
	}, evidence: []surfaceRef{{surface.FamilyStage, "$collStats", "recognized stage"}}},
	{name: "stage-indexStats", cmd: func(coll string) bson.D {
		return bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$indexStats", bD()))}), bE("cursor", bD()))
	}, evidence: []surfaceRef{{surface.FamilyStage, "$indexStats", "recognized stage"}}},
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

// bothRejectPayloadsBySurface maps each EvidenceBothReject row to its invocation payload (shared by the
// hermetic checker and the conformance executor, like failLoudPayloadsBySurface).
func bothRejectPayloadsBySurface() map[string][]failLoudPayload {
	m := map[string][]failLoudPayload{}
	addCommandPayloads(m, bothRejectExprFixtures, failLoudSetupSeed)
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
