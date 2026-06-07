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

// runBothRejectPayload drives the EvidenceBothReject contract through the typed core: seed the fixture (if
// any), then a bothRejectProbe asserts BOTH backends reject the command — moncko with the loud
// CommandNotSupported (pinned), the oracle with its own code (logged, not matched) — via compareCmdBothReject.
func runBothRejectPayload(t *testing.T, b *backends, payload failLoudPayload) {
	t.Helper()
	coll := freshColl()
	defer dropColl(b, coll)
	var corpus []bson.Raw
	switch payload.setup {
	case failLoudSetupNone:
	case failLoudSetupSeed:
		corpus = failLoudSeedDocs()
	default:
		t.Fatalf("%s: unknown both-reject setup %q", payload.label, payload.setup)
	}
	runSeq(t, b, coll, corpus, []Check{bothRejectProbe(payload.database(), payload.cmd(coll))})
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

// failLoudSeedDocs is the shared fixture corpus for the fail-loud / both-reject runners: two documents with
// the string / array / geo fields the recognized-but-unimplemented operators query over.
func failLoudSeedDocs() []bson.Raw {
	return []bson.Raw{
		docWithID(1, bE("s", "alpha"), bE("a", int32(1)), bE("arr", bson.A{int32(1), int32(2)}), bE("loc", bson.A{float64(0), float64(0)})),
		docWithID(2, bE("s", "beta"), bE("a", int32(2)), bE("loc", bson.A{float64(2), float64(2)})),
	}
}

func seedFailLoudCollection(t failer, b *backends, coll string) {
	t.Helper()
	clearAndSeedColl(t, b, coll, failLoudSeedDocs())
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
	case failLoudSetupGeoIndex:
		seedFailLoudCollection(t, b, coll)
		createOracleIndex(t, b, payload.database(), coll, payload.label, bD(bE("key", bD(bE("loc", "2dsphere"))), bE("name", "loc_2dsphere")))
	case failLoudSetupTextIndex:
		seedFailLoudCollection(t, b, coll)
		createOracleIndex(t, b, payload.database(), coll, payload.label, bD(bE("key", bD(bE("s", "text"))), bE("name", "s_text")))
	default:
		t.Fatalf("%s: unknown fail-loud setup %q", payload.label, payload.setup)
	}
	assertOracleOKMonckoUnsupportedOnDB(t, b, payload.database(), payload.label, payload.cmd(coll))
}

// createOracleIndex creates an index on the ORACLE only — the index a geo-near / $text fail-loud fixture
// needs for the oracle to accept the query. moncko loud-fails the recognized-but-unimplemented operator at
// parse time (before any index lookup), so it needs no index and may not support the index type; creating
// it on moncko would be irrelevant noise (or a spurious failure).
func createOracleIndex(t *testing.T, b *backends, db, coll, label string, idx bson.D) {
	t.Helper()
	if _, code, ok := runCmdOnDB(t, b.oracle, db, bD(bE("createIndexes", coll), bE("indexes", bson.A{idx}))); !ok {
		t.Fatalf("%s: oracle createIndexes failed with code %d; index=%v", label, code, idx)
	}
}
