//go:build conformance

package mongotest

import (
	"bytes"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

// TestDiffCommandReplies is the reply-parity differential for the implemented commands that have no broader
// rapid differential of their own (endSessions/buildInfo/killCursors/getMore) — the EvidenceCommandDifferential
// evidence for those command atoms (docs/issues/catalogue-surface-totality.md). aggregate/update/
// findAndModify/createIndexes are instead attributed to their existing rapid suites.
func TestDiffCommandReplies(t *testing.T) {
	b := dialBackends(t)

	// endSessions is a no-op acknowledgement: both backends return {ok:1} on a standalone.
	t.Run("endSessions", func(t *testing.T) {
		cmd := bD(bE("endSessions", bson.A{}))
		or, _, ook := runCmdOnDB(t, b.oracle, "d", cmd)
		mr, _, mok := runCmdOnDB(t, b.moncko, "d", cmd)
		if !ook || !mok {
			t.Fatalf("endSessions failed: oracle ok=%v moncko ok=%v", ook, mok)
		}
		ov, ovok := or.Lookup("ok").AsFloat64OK()
		mv, mvok := mr.Lookup("ok").AsFloat64OK()
		if !ovok || !mvok || ov != 1 || mv != 1 {
			t.Errorf("endSessions ok is not 1 on both: oracle=%v(ok=%v) moncko=%v(ok=%v)", ov, ovok, mv, mvok)
		}
		if !bytes.Equal(or.Lookup("ok").Value, mr.Lookup("ok").Value) {
			t.Errorf("endSessions ok differs:\n oracle: %s\n moncko: %s", or.String(), mr.String())
		}
	})

	// buildInfo: the version-reporting region — moncko returns a minimal subset, but the version it reports
	// must match the emulated release (8.0.23) byte-for-byte in version + versionArray.
	t.Run("buildInfo", func(t *testing.T) {
		cmd := bD(bE("buildInfo", int32(1)))
		or, _, ook := runCmdOnDB(t, b.oracle, "admin", cmd)
		mr, _, mok := runCmdOnDB(t, b.moncko, "admin", cmd)
		if !ook || !mok {
			t.Fatalf("buildInfo failed: oracle ok=%v moncko ok=%v", ook, mok)
		}
		if ov, mv := or.Lookup("version").StringValue(), mr.Lookup("version").StringValue(); ov != mv {
			t.Errorf("buildInfo version differs: oracle=%q moncko=%q", ov, mv)
		}
		if !bytes.Equal(or.Lookup("versionArray").Value, mr.Lookup("versionArray").Value) {
			t.Errorf("buildInfo versionArray differs:\n oracle: %s\n moncko: %s", or.Lookup("versionArray").String(), mr.Lookup("versionArray").String())
		}
	})

	// killCursors: killing an open cursor returns it in cursorsKilled with the other three arrays empty. The
	// cursor IDs differ between backends, so the contract is the array SHAPE (killed=1, notFound/alive/
	// unknown=0), not the id bytes.
	t.Run("killCursors", func(t *testing.T) {
		coll := freshColl()
		defer dropColl(b, coll)
		seedFailLoudCollection(t, b, coll)
		openOne := func(c *mongo.Client) int64 {
			out := runCursorCommand(t, c, bD(bE("find", coll), bE("sort", bD(bE("_id", int32(1)))), bE("batchSize", int32(1))), "firstBatch")
			if out.failed || out.id == 0 {
				t.Fatalf("killCursors setup cursor failed: %+v", out)
			}
			return out.id
		}
		kill := func(c *mongo.Client, id int64) (killed, notFound, alive, unknown int) {
			r, _, ok := runCmdOnDB(t, c, "d", bD(bE("killCursors", coll), bE("cursors", bson.A{id})))
			if !ok {
				t.Fatalf("killCursors failed: %s", r.String())
			}
			return arrLen(t, r, "cursorsKilled"), arrLen(t, r, "cursorsNotFound"), arrLen(t, r, "cursorsAlive"), arrLen(t, r, "cursorsUnknown")
		}
		ok, on, oa, ou := kill(b.oracle, openOne(b.oracle))
		mk, mn, ma, mu := kill(b.moncko, openOne(b.moncko))
		if ok != mk || on != mn || oa != ma || ou != mu {
			t.Errorf("killCursors reply shape differs: oracle killed=%d notFound=%d alive=%d unknown=%d; moncko killed=%d notFound=%d alive=%d unknown=%d", ok, on, oa, ou, mk, mn, ma, mu)
		}
		if ok != 1 || on != 0 || oa != 0 || ou != 0 {
			t.Errorf("killCursors unexpected oracle shape: killed=%d notFound=%d alive=%d unknown=%d", ok, on, oa, ou)
		}
	})

	// getMore drains an open cursor: the nextBatch documents must match byte-for-byte and the cursor must
	// close identically.
	t.Run("getMore", func(t *testing.T) {
		coll := freshColl()
		defer dropColl(b, coll)
		seedFailLoudCollection(t, b, coll)
		openZero := func(c *mongo.Client) int64 {
			out := runCursorCommand(t, c, bD(bE("find", coll), bE("sort", bD(bE("_id", int32(1)))), bE("batchSize", int32(0))), "firstBatch")
			if out.failed || out.id == 0 {
				t.Fatalf("getMore setup cursor failed: %+v", out)
			}
			return out.id
		}
		o := runCursorCommand(t, b.oracle, bD(bE("getMore", openZero(b.oracle)), bE("collection", coll)), "nextBatch")
		m := runCursorCommand(t, b.moncko, bD(bE("getMore", openZero(b.moncko)), bE("collection", coll)), "nextBatch")
		compareCursorCommandOutcome(t, "getMore", o, m)
	})
}

// arrLen returns the element count of a top-level array field in a reply.
func arrLen(t *testing.T, raw bson.Raw, field string) int {
	t.Helper()
	arr, ok := raw.Lookup(field).ArrayOK()
	if !ok {
		t.Fatalf("reply has no array field %q: %s", field, raw.String())
	}
	elems, err := bson.Raw(arr).Elements()
	if err != nil {
		t.Fatalf("decode %q: %v", field, err)
	}
	return len(elems)
}
