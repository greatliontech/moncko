//go:build conformance

package mongotest

import (
	"context"
	"errors"
	"testing"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func assertOracleOKMonckoUnsupported(t *testing.T, b *backends, label string, cmd bson.D) {
	t.Helper()
	assertOracleOKMonckoUnsupportedOnDB(t, b, "d", label, cmd)
}

func assertOracleOKMonckoUnsupportedOnDB(t *testing.T, b *backends, db, label string, cmd bson.D) {
	t.Helper()
	_, oc, ook := runCmdOnDB(t, b.oracle, db, cmd)
	if !ook {
		t.Fatalf("%s: oracle rejected fail-loud fixture with code %d; command=%v", label, oc, cmd)
	}
	_, mc, mok := runCmdOnDB(t, b.moncko, db, cmd)
	if mok {
		t.Fatalf("%s: moncko succeeded; expected loud unimplemented code %d; command=%v", label, mongoerr.CodeCommandNotSupported, cmd)
	}
	if mc != int32(mongoerr.CodeCommandNotSupported) {
		t.Fatalf("%s: moncko error code=%d, want %d; command=%v", label, mc, mongoerr.CodeCommandNotSupported, cmd)
	}
}

func runCmdOnDB(t failer, c *mongo.Client, db string, cmd bson.D) (bson.Raw, int32, bool) {
	t.Helper()
	guardOracle(t)
	res, err := c.Database(db).RunCommand(context.Background(), cmd).Raw()
	if err != nil {
		var ce mongo.CommandError
		if errors.As(err, &ce) {
			return nil, ce.Code, false
		}
		fatalOp(t, "runCmdOnDB", err)
		return nil, 0, false
	}
	return res, 0, true
}

func seedFailLoudCollection(t failer, b *backends, coll string) {
	t.Helper()
	clearAndSeedColl(t, b, coll, []bson.Raw{
		docWithID(1, bE("s", "alpha"), bE("a", int32(1)), bE("arr", bson.A{int32(1), int32(2)}), bE("loc", bson.A{float64(0), float64(0)})),
		docWithID(2, bE("s", "beta"), bE("a", int32(2)), bE("loc", bson.A{float64(2), float64(2)})),
	})
}

func TestDiffFailLoudSurfaceGuarantees(t *testing.T) {
	b := dialBackends(t)
	payloads := failLoudPayloadsBySurface()
	for _, row := range failLoudSurfaceGuarantees() {
		row := row
		rowPayloads := payloads[row.Key()]
		t.Run(describeSurface(row), func(t *testing.T) {
			if len(rowPayloads) == 0 {
				t.Fatalf("%s: missing fail-loud payload", describeSurface(row))
			}
			for _, payload := range rowPayloads {
				payload := payload
				t.Run(payload.label, func(t *testing.T) {
					runFailLoudPayload(t, b, payload)
				})
			}
		})
	}
}

func runFailLoudPayload(t *testing.T, b *backends, payload failLoudPayload) {
	t.Helper()
	coll := freshColl()
	defer dropColl(b, coll)
	switch payload.setup {
	case failLoudSetupNone:
	case failLoudSetupSeed:
		seedFailLoudCollection(t, b, coll)
	case failLoudSetupFindBounds:
		seedFailLoudCollection(t, b, coll)
		idx := bson.A{bD(bE("key", bD(bE("a", int32(1)))), bE("name", "a_1"))}
		compareIndexCreate(t, runCreateIndexes(t, b.oracle, coll, idx), runCreateIndexes(t, b.moncko, coll, idx))
	default:
		t.Fatalf("%s: unknown fail-loud setup %q", payload.label, payload.setup)
	}
	assertOracleOKMonckoUnsupportedOnDB(t, b, payload.database(), payload.label, payload.cmd(coll))
}

func TestDiffFailLoudRecognizedCommands(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	seedFailLoudCollection(t, b, coll)

	for _, tc := range failLoudRecognizedCommandFixtures {
		t.Run(tc.name, func(t *testing.T) {
			assertOracleOKMonckoUnsupported(t, b, tc.name, tc.cmd(coll))
		})
	}
}

func TestDiffFailLoudAdminCommands(t *testing.T) {
	b := dialBackends(t)

	for _, tc := range failLoudAdminCommandFixtures {
		t.Run(tc.name, func(t *testing.T) {
			assertOracleOKMonckoUnsupportedOnDB(t, b, tc.db, tc.name, tc.cmd(""))
		})
	}
}

func TestDiffFailLoudUnsupportedCommandOptions(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)

	for _, tc := range failLoudUnsupportedCommandOptionFixtures {
		t.Run(tc.name, func(t *testing.T) {
			seedFailLoudCollection(t, b, coll)
			assertOracleOKMonckoUnsupported(t, b, tc.name, tc.cmd(coll))
		})
	}
}

func TestDiffFailLoudUnsupportedFindBoundsOptions(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	seedFailLoudCollection(t, b, coll)

	idx := bson.A{bD(bE("key", bD(bE("a", int32(1)))), bE("name", "a_1"))}
	compareIndexCreate(t, runCreateIndexes(t, b.oracle, coll, idx), runCreateIndexes(t, b.moncko, coll, idx))

	for _, tc := range failLoudFindBoundsFixtures {
		t.Run(tc.name, func(t *testing.T) {
			assertOracleOKMonckoUnsupported(t, b, tc.name, tc.cmd(coll))
		})
	}
}

func TestDiffFailLoudUnsupportedCreateOptions(t *testing.T) {
	b := dialBackends(t)

	for _, tc := range failLoudCreateOptionFixtures {
		t.Run(tc.name, func(t *testing.T) {
			coll := freshColl()
			defer dropColl(b, coll)
			assertOracleOKMonckoUnsupported(t, b, tc.name, tc.cmd(coll))
		})
	}
}

func TestDiffFailLoudUnsupportedIndexOptions(t *testing.T) {
	b := dialBackends(t)

	for _, tc := range failLoudIndexOptionFixtures {
		t.Run(tc.name, func(t *testing.T) {
			coll := freshColl()
			defer dropColl(b, coll)
			cmd := bD(bE("createIndexes", coll), bE("indexes", bson.A{tc.idx}))
			assertOracleOKMonckoUnsupported(t, b, tc.name, cmd)
		})
	}
}

func TestDiffFailLoudCollectionCommands(t *testing.T) {
	b := dialBackends(t)

	for _, tc := range failLoudCollectionCommandFixtures {
		t.Run(tc.name, func(t *testing.T) {
			coll := freshColl()
			defer dropColl(b, coll)
			seedFailLoudCollection(t, b, coll)
			assertOracleOKMonckoUnsupported(t, b, tc.name, tc.cmd(coll))
		})
	}
}

func TestDiffFailLoudExternalEngineSurfaces(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	seedFailLoudCollection(t, b, coll)

	for _, tc := range failLoudExternalEngineFixtures {
		t.Run(tc.name, func(t *testing.T) {
			assertOracleOKMonckoUnsupported(t, b, tc.name, tc.cmd(coll))
		})
	}
}

func TestDiffFailLoudUnsupportedOperatorsAndStages(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)

	for _, tc := range failLoudOperatorStageFixtures {
		t.Run(tc.name, func(t *testing.T) {
			seedFailLoudCollection(t, b, coll)
			assertOracleOKMonckoUnsupported(t, b, tc.name, tc.cmd(coll))
		})
	}
}

func TestDiffFailLoudDecimalMathOperators(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	seedFailLoudCollection(t, b, coll)

	for _, tc := range failLoudDecimalMathFixtures {
		t.Run(tc.name, func(t *testing.T) {
			cmd := bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$project", bD(bE("_id", int32(0)), bE("x", tc.expr))))}), bE("cursor", bD()))
			assertOracleOKMonckoUnsupported(t, b, "decimal math "+tc.name, cmd)
		})
	}
}
