//go:build conformance

package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func assertOracleOKMonckoUnsupported(t *testing.T, b *backends, label string, cmd bson.D) {
	t.Helper()
	_, oc, ook := runCmd(t, b.oracle, cmd)
	if !ook {
		t.Fatalf("%s: oracle rejected fail-loud fixture with code %d; command=%v", label, oc, cmd)
	}
	_, mc, mok := runCmd(t, b.moncko, cmd)
	if mok {
		t.Fatalf("%s: moncko succeeded; expected loud unimplemented code %d; command=%v", label, mongoerr.CodeCommandNotSupported, cmd)
	}
	if mc != int32(mongoerr.CodeCommandNotSupported) {
		t.Fatalf("%s: moncko error code=%d, want %d; command=%v", label, mc, mongoerr.CodeCommandNotSupported, cmd)
	}
}

func seedFailLoudCollection(t failer, b *backends, coll string) {
	t.Helper()
	clearAndSeedColl(t, b, coll, []bson.Raw{
		docWithID(1, bE("s", "alpha"), bE("a", int32(1)), bE("loc", bson.A{float64(0), float64(0)})),
		docWithID(2, bE("s", "beta"), bE("a", int32(2)), bE("loc", bson.A{float64(2), float64(2)})),
	})
}

func TestDiffFailLoudRecognizedCommands(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	seedFailLoudCollection(t, b, coll)

	for _, tc := range []struct {
		name string
		cmd  bson.D
	}{
		{name: "serverStatus", cmd: bD(bE("serverStatus", int32(1)))},
		{name: "connectionStatus", cmd: bD(bE("connectionStatus", int32(1)))},
		{name: "dbStats", cmd: bD(bE("dbStats", int32(1)))},
		{name: "collStats", cmd: bD(bE("collStats", coll))},
		{name: "validate", cmd: bD(bE("validate", coll))},
		{name: "listCommands", cmd: bD(bE("listCommands", int32(1)))},
		{name: "explain-find", cmd: bD(bE("explain", bD(bE("find", coll), bE("filter", bD()))))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertOracleOKMonckoUnsupported(t, b, tc.name, tc.cmd)
		})
	}
}

func TestDiffFailLoudUnsupportedCommandOptions(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)

	for _, tc := range []struct {
		name string
		cmd  func(string) bson.D
	}{
		{
			name: "find-collation",
			cmd: func(coll string) bson.D {
				return bD(bE("find", coll), bE("filter", bD()), bE("collation", bD(bE("locale", "simple"))))
			},
		},
		{
			name: "find-let",
			cmd: func(coll string) bson.D {
				return bD(bE("find", coll), bE("filter", bD()), bE("let", bD(bE("x", int32(1)))))
			},
		},
		{
			name: "find-returnKey",
			cmd: func(coll string) bson.D {
				return bD(bE("find", coll), bE("filter", bD()), bE("returnKey", true))
			},
		},
		{
			name: "find-showRecordId",
			cmd: func(coll string) bson.D {
				return bD(bE("find", coll), bE("filter", bD()), bE("showRecordId", true))
			},
		},
		{
			name: "count-collation",
			cmd: func(coll string) bson.D {
				return bD(bE("count", coll), bE("query", bD()), bE("collation", bD(bE("locale", "simple"))))
			},
		},
		{
			name: "distinct-collation",
			cmd: func(coll string) bson.D {
				return bD(bE("distinct", coll), bE("key", "s"), bE("query", bD()), bE("collation", bD(bE("locale", "simple"))))
			},
		},
		{
			name: "aggregate-collation",
			cmd: func(coll string) bson.D {
				return bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$match", bD()))}), bE("cursor", bD()), bE("collation", bD(bE("locale", "simple"))))
			},
		},
		{
			name: "aggregate-let",
			cmd: func(coll string) bson.D {
				return bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$match", bD()))}), bE("cursor", bD()), bE("let", bD(bE("x", int32(1)))))
			},
		},
		{
			name: "update-let",
			cmd: func(coll string) bson.D {
				return bD(bE("update", coll), bE("updates", bson.A{bD(bE("q", bD(bE("_id", int32(1)))), bE("u", bD(bE("$set", bD(bE("z", int32(1)))))))}), bE("let", bD(bE("x", int32(1)))))
			},
		},
		{
			name: "update-statement-collation",
			cmd: func(coll string) bson.D {
				return bD(bE("update", coll), bE("updates", bson.A{bD(bE("q", bD(bE("s", "ALPHA"))), bE("u", bD(bE("$set", bD(bE("z", int32(1)))))), bE("collation", bD(bE("locale", "en"), bE("strength", int32(2)))))}))
			},
		},
		{
			name: "update-statement-sort",
			cmd: func(coll string) bson.D {
				return bD(bE("update", coll), bE("updates", bson.A{bD(bE("q", bD()), bE("u", bD(bE("$set", bD(bE("z", int32(1)))))), bE("sort", bD(bE("_id", int32(-1)))))}))
			},
		},
		{
			name: "delete-let",
			cmd: func(coll string) bson.D {
				return bD(bE("delete", coll), bE("deletes", bson.A{bD(bE("q", bD(bE("_id", int32(2)))), bE("limit", int32(1)))}), bE("let", bD(bE("x", int32(1)))))
			},
		},
		{
			name: "delete-statement-collation",
			cmd: func(coll string) bson.D {
				return bD(bE("delete", coll), bE("deletes", bson.A{bD(bE("q", bD(bE("s", "ALPHA"))), bE("limit", int32(1)), bE("collation", bD(bE("locale", "en"), bE("strength", int32(2)))))}))
			},
		},
		{
			name: "findAndModify-collation",
			cmd: func(coll string) bson.D {
				return bD(bE("findAndModify", coll), bE("query", bD(bE("s", "ALPHA"))), bE("update", bD(bE("$set", bD(bE("z", int32(1)))))), bE("collation", bD(bE("locale", "en"), bE("strength", int32(2)))))
			},
		},
		{
			name: "findAndModify-let",
			cmd: func(coll string) bson.D {
				return bD(bE("findAndModify", coll), bE("query", bD(bE("_id", int32(1)))), bE("update", bD(bE("$set", bD(bE("z", int32(1)))))), bE("let", bD(bE("x", int32(1)))))
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seedFailLoudCollection(t, b, coll)
			assertOracleOKMonckoUnsupported(t, b, tc.name, tc.cmd(coll))
		})
	}
}

func TestDiffFailLoudUnsupportedOperatorsAndStages(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)

	for _, tc := range []struct {
		name string
		cmd  func(string) bson.D
	}{
		{
			name: "query-jsonSchema",
			cmd: func(coll string) bson.D {
				return bD(bE("find", coll), bE("filter", bD(bE("$jsonSchema", bD(bE("bsonType", "object"))))))
			},
		},
		{
			name: "query-geoWithin",
			cmd: func(coll string) bson.D {
				return bD(bE("find", coll), bE("filter", bD(bE("loc", bD(bE("$geoWithin", bD(bE("$center", bson.A{bson.A{float64(0), float64(0)}, float64(10)}))))))))
			},
		},
		{
			name: "expression-accumulator-sum",
			cmd: func(coll string) bson.D {
				return bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$project", bD(bE("_id", int32(0)), bE("x", bD(bE("$sum", bson.A{int32(1), int32(2)}))))))}), bE("cursor", bD()))
			},
		},
		{
			name: "expression-function",
			cmd: func(coll string) bson.D {
				fn := bD(bE("body", bson.JavaScript("function() { return 1; }")), bE("args", bson.A{}), bE("lang", "js"))
				return bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$project", bD(bE("_id", int32(0)), bE("x", bD(bE("$function", fn))))))}), bE("cursor", bD()))
			},
		},
		{
			name: "stage-collStats",
			cmd: func(coll string) bson.D {
				return bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$collStats", bD()))}), bE("cursor", bD()))
			},
		},
		{
			name: "stage-indexStats",
			cmd: func(coll string) bson.D {
				return bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$indexStats", bD()))}), bE("cursor", bD()))
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seedFailLoudCollection(t, b, coll)
			assertOracleOKMonckoUnsupported(t, b, tc.name, tc.cmd(coll))
		})
	}
}
