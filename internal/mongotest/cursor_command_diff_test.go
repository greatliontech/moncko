//go:build conformance

package mongotest

import (
	"bytes"
	"testing"

	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

type cursorCommandOutcome struct {
	docs   []bson.Raw
	id     int64
	code   int32
	failed bool
}

func runCursorCommand(t failer, c *mongo.Client, cmd bson.D, batchField string) cursorCommandOutcome {
	t.Helper()
	res, code, ok := runCmd(t, c, cmd)
	if !ok {
		return cursorCommandOutcome{failed: true, code: code}
	}
	cur, ok := res.Lookup("cursor").DocumentOK()
	if !ok {
		t.Fatalf("cursor command %s returned no cursor: %s", cmd[0].Key, res.String())
	}
	cursor := bson.Raw(cur)
	id, ok := cursor.Lookup("id").Int64OK()
	if !ok {
		t.Fatalf("cursor command %s returned no int64 cursor id: %s", cmd[0].Key, cursor.String())
	}
	arr, ok := cursor.Lookup(batchField).ArrayOK()
	if !ok {
		t.Fatalf("cursor command %s returned no %s: %s", cmd[0].Key, batchField, cursor.String())
	}
	elems, err := bson.Raw(arr).Elements()
	if err != nil {
		t.Fatalf("decode %s: %v", batchField, err)
	}
	docs := make([]bson.Raw, 0, len(elems))
	for _, e := range elems {
		doc, ok := e.Value().DocumentOK()
		if !ok {
			t.Fatalf("%s element is not a document: %v", batchField, e.Value())
		}
		docs = append(docs, bson.Raw(doc))
	}
	return cursorCommandOutcome{id: id, docs: docs}
}

func compareCursorCommandOutcome(t failer, label string, oracle, moncko cursorCommandOutcome) {
	t.Helper()
	if compareCommandFailure(t, label, oracle.failed, oracle.code, moncko.failed, moncko.code) {
		return
	}
	if (oracle.id == 0) != (moncko.id == 0) {
		t.Errorf("%s cursor open/closed differs: oracle id=%d moncko id=%d", label, oracle.id, moncko.id)
	}
	if len(oracle.docs) != len(moncko.docs) {
		t.Errorf("%s batch length differs: oracle=%d moncko=%d", label, len(oracle.docs), len(moncko.docs))
		return
	}
	for i := range oracle.docs {
		if !bytes.Equal(oracle.docs[i], moncko.docs[i]) {
			t.Errorf("%s doc %d differs:\n oracle: %s\n moncko: %s", label, i, oracle.docs[i].String(), moncko.docs[i].String())
		}
	}
}

func compareCommandFailureResult(t failer, label string, oracleCode int32, oracleOK bool, monckoCode int32, monckoOK bool) {
	t.Helper()
	compareCommandFailure(t, label, !oracleOK, oracleCode, !monckoOK, monckoCode)
	if oracleOK || monckoOK {
		t.Errorf("%s succeeded; expected both backends to reject", label)
	}
}

func TestDiffCursorBatchControls(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	docs := []bson.Raw{vdoc(1, value.Int32(1)), vdoc(2, value.Int32(2)), vdoc(3, value.Int32(3))}
	withSeededColl(t, b, coll, docs, func() {
		single := bD(bE("find", coll), bE("sort", bD(bE("_id", int32(1)))), bE("batchSize", int32(1)), bE("singleBatch", true))
		os := runCursorCommand(t, b.oracle, single, "firstBatch")
		ms := runCursorCommand(t, b.moncko, single, "firstBatch")
		compareCursorCommandOutcome(t, "find singleBatch", os, ms)
		if !os.failed && (os.id != 0 || len(os.docs) != 1 || ms.id != 0 || len(ms.docs) != 1) {
			t.Fatalf("find singleBatch expected one closed firstBatch doc; oracle id=%d len=%d moncko id=%d len=%d", os.id, len(os.docs), ms.id, len(ms.docs))
		}

		agg := bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$sort", bD(bE("_id", int32(1)))))}), bE("cursor", bD(bE("batchSize", int32(1)))))
		oa := runCursorCommand(t, b.oracle, agg, "firstBatch")
		ma := runCursorCommand(t, b.moncko, agg, "firstBatch")
		compareCursorCommandOutcome(t, "aggregate cursor.batchSize", oa, ma)
		if !oa.failed && (oa.id == 0 || len(oa.docs) != 1 || ma.id == 0 || len(ma.docs) != 1) {
			t.Fatalf("aggregate batchSize expected one doc and a live cursor; oracle id=%d len=%d moncko id=%d len=%d", oa.id, len(oa.docs), ma.id, len(ma.docs))
		}

		zero := bD(bE("find", coll), bE("sort", bD(bE("_id", int32(1)))), bE("batchSize", int32(0)))
		of := runCursorCommand(t, b.oracle, zero, "firstBatch")
		mf := runCursorCommand(t, b.moncko, zero, "firstBatch")
		compareCursorCommandOutcome(t, "find batchSize zero", of, mf)
		if !of.failed && (of.id == 0 || len(of.docs) != 0 || mf.id == 0 || len(mf.docs) != 0) {
			t.Fatalf("find batchSize zero expected empty firstBatch and live cursor; oracle id=%d len=%d moncko id=%d len=%d", of.id, len(of.docs), mf.id, len(mf.docs))
		}

		oz := runCursorCommand(t, b.oracle, zero, "firstBatch")
		mz := runCursorCommand(t, b.moncko, zero, "firstBatch")
		compareCursorCommandOutcome(t, "find batchSize zero for getMore zero", oz, mz)
		ogz := runCursorCommand(t, b.oracle, bD(bE("getMore", oz.id), bE("collection", coll), bE("batchSize", int32(0))), "nextBatch")
		mgz := runCursorCommand(t, b.moncko, bD(bE("getMore", mz.id), bE("collection", coll), bE("batchSize", int32(0))), "nextBatch")
		compareCursorCommandOutcome(t, "getMore batchSize zero", ogz, mgz)
		if !ogz.failed && (ogz.id != 0 || len(ogz.docs) != 3 || mgz.id != 0 || len(mgz.docs) != 3) {
			t.Fatalf("getMore batchSize zero expected all remaining docs and a closed cursor; oracle id=%d len=%d moncko id=%d len=%d", ogz.id, len(ogz.docs), mgz.id, len(mgz.docs))
		}

		og := runCursorCommand(t, b.oracle, bD(bE("getMore", of.id), bE("collection", coll), bE("batchSize", int32(2))), "nextBatch")
		mg := runCursorCommand(t, b.moncko, bD(bE("getMore", mf.id), bE("collection", coll), bE("batchSize", int32(2))), "nextBatch")
		compareCursorCommandOutcome(t, "getMore batchSize", og, mg)
		if !og.failed && (og.id == 0 || len(og.docs) != 2 || mg.id == 0 || len(mg.docs) != 2) {
			t.Fatalf("getMore batchSize expected two docs and a live cursor; oracle id=%d len=%d moncko id=%d len=%d", og.id, len(og.docs), mg.id, len(mg.docs))
		}
	})
}

func TestDiffCursorNumericValidation(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	withSeededColl(t, b, coll, []bson.Raw{vdoc(1, value.Int32(1)), vdoc(2, value.Int32(2))}, func() {
		for _, tc := range []struct {
			name string
			cmd  bson.D
		}{
			{"generic maxTimeMS negative", bD(bE("find", coll), bE("maxTimeMS", int32(-1)))},
			{"generic maxTimeMS wrong type", bD(bE("find", coll), bE("maxTimeMS", "bad"))},
			{"strict ping maxTimeMS wrong type", bD(bE("ping", int32(1)), bE("maxTimeMS", "bad"))},
			{"strict ping maxTimeMS fractional", bD(bE("ping", int32(1)), bE("maxTimeMS", 1.25))},
			{"strict ping maxTimeMS too large", bD(bE("ping", int32(1)), bE("maxTimeMS", int64(2147483648)))},
			{"lenient hello maxTimeMS negative", bD(bE("hello", int32(1)), bE("maxTimeMS", int32(-1)))},
			{"lenient buildInfo maxTimeMS wrong type", bD(bE("buildInfo", int32(1)), bE("maxTimeMS", "bad"))},
			{"lenient buildInfo maxTimeMS fractional", bD(bE("buildInfo", int32(1)), bE("maxTimeMS", 1.25))},
			{"lenient buildInfo maxTimeMS too large", bD(bE("buildInfo", int32(1)), bE("maxTimeMS", int64(2147483648)))},
			{"find skip negative", bD(bE("find", coll), bE("skip", int32(-1)))},
			{"find limit negative", bD(bE("find", coll), bE("limit", int32(-1)))},
			{"find batchSize negative", bD(bE("find", coll), bE("batchSize", int32(-1)))},
			{"find singleBatch wrong type", bD(bE("find", coll), bE("singleBatch", "yes"))},
			{"aggregate cursor wrong type", bD(bE("aggregate", coll), bE("pipeline", bson.A{}), bE("cursor", "bad"))},
			{"aggregate cursor unknown field", bD(bE("aggregate", coll), bE("pipeline", bson.A{}), bE("cursor", bD(bE("notAField", int32(1)))))},
			{"aggregate cursor batchSize negative", bD(bE("aggregate", coll), bE("pipeline", bson.A{}), bE("cursor", bD(bE("batchSize", int32(-1)))))},
			{"count skip negative", bD(bE("count", coll), bE("skip", int32(-1)))},
		} {
			t.Run(tc.name, func(t *testing.T) {
				_, oc, ook := runCmd(t, b.oracle, tc.cmd)
				_, mc, mok := runCmd(t, b.moncko, tc.cmd)
				compareCommandFailureResult(t, tc.name, oc, ook, mc, mok)
			})
		}

		of := runCursorCommand(t, b.oracle, bD(bE("find", coll), bE("batchSize", int32(0))), "firstBatch")
		mf := runCursorCommand(t, b.moncko, bD(bE("find", coll), bE("batchSize", int32(0))), "firstBatch")
		if of.failed || mf.failed || of.id == 0 || mf.id == 0 {
			t.Fatalf("setup cursors failed: oracle=%+v moncko=%+v", of, mf)
		}
		_, oc, ook := runCmd(t, b.oracle, bD(bE("getMore", of.id), bE("collection", coll), bE("batchSize", int32(-1))))
		_, mc, mok := runCmd(t, b.moncko, bD(bE("getMore", mf.id), bE("collection", coll), bE("batchSize", int32(-1))))
		compareCommandFailureResult(t, "getMore batchSize negative", oc, ook, mc, mok)

		of = runCursorCommand(t, b.oracle, bD(bE("find", coll), bE("batchSize", int32(0))), "firstBatch")
		mf = runCursorCommand(t, b.moncko, bD(bE("find", coll), bE("batchSize", int32(0))), "firstBatch")
		if of.failed || mf.failed || of.id == 0 || mf.id == 0 {
			t.Fatalf("setup maxTimeMS cursors failed: oracle=%+v moncko=%+v", of, mf)
		}
		_, oc, ook = runCmd(t, b.oracle, bD(bE("getMore", of.id), bE("collection", coll), bE("maxTimeMS", int32(1))))
		_, mc, mok = runCmd(t, b.moncko, bD(bE("getMore", mf.id), bE("collection", coll), bE("maxTimeMS", int32(1))))
		compareCommandFailureResult(t, "getMore maxTimeMS non-awaitData", oc, ook, mc, mok)
	})
}
