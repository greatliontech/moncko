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

// assertBothRejectOnDB pins the EvidenceBothReject contract: BOTH backends reject the command — moncko with
// the loud Unimplemented code (pinned), the oracle with its own code (logged, intentionally not matched).
// The guarantee is "neither silently succeeds" for an internal-only operator a client cannot invoke.
func assertBothRejectOnDB(t *testing.T, b *backends, db, label string, cmd bson.D) {
	t.Helper()
	_, oc, ook := runCmdOnDB(t, b.oracle, db, cmd)
	if ook {
		t.Fatalf("%s: oracle accepted both-reject fixture (expected rejection); command=%v", label, cmd)
	}
	_, mc, mok := runCmdOnDB(t, b.moncko, db, cmd)
	if mok {
		t.Fatalf("%s: moncko accepted both-reject fixture; expected loud %d; command=%v", label, mongoerr.CodeCommandNotSupported, cmd)
	}
	if mc != int32(mongoerr.CodeCommandNotSupported) {
		t.Fatalf("%s: moncko code=%d, want %d; command=%v (oracle rejected with code %d, not matched)", label, mc, mongoerr.CodeCommandNotSupported, cmd, oc)
	}
}

func runBothRejectPayload(t *testing.T, b *backends, payload failLoudPayload) {
	t.Helper()
	coll := freshColl()
	defer dropColl(b, coll)
	switch payload.setup {
	case failLoudSetupNone:
	case failLoudSetupSeed:
		seedFailLoudCollection(t, b, coll)
	default:
		t.Fatalf("%s: unknown both-reject setup %q", payload.label, payload.setup)
	}
	assertBothRejectOnDB(t, b, payload.database(), payload.label, payload.cmd(coll))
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
