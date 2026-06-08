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

// --- cursors: the carried-state Seq (differential-core.md §4.3; the I5 consumer) ---
//
// A cursor differential threads each backend's OWN server cursor id across a find→getMore sequence. The id
// is per-backend (the two backends mint different ids) and is NEVER compared — it is envelope; only the
// open/closed state + the batch documents are. cursorOpenProbe stores st.cursorID; getMoreBatchProbe reads
// it. Because runSeq threads two seqStates and move.check feeds each backend its OWN st, a getMore can only
// read the id its own backend's open stored — I5 is structural (crossing is unrepresentable; pinned by
// TestSeqCarriesCursorID).

// cursorBatchCmp is the cursor-step relation: cross-backend (compareCursorCommandOutcome — failed parity,
// open/closed, byte-equal batch) + the per-backend expected open/docs (assertCursorBatchExpectation).
func cursorBatchCmp(want cursorBatchExpectation) func(t failer, oracle, moncko cursorCommandOutcome) {
	return func(t failer, oracle, moncko cursorCommandOutcome) {
		compareCursorCommandOutcome(t, want.batchField, oracle, moncko)
		assertCursorBatchExpectation(t, want.batchField, "oracle", oracle, want)
		assertCursorBatchExpectation(t, want.batchField, "moncko", moncko, want)
	}
}

// cursorCommandProbe is a SYMMETRIC cursor Probe (no carried state): run the same cursor command on both
// backends and compare the batch outcome.
func cursorCommandProbe(cmd bson.D, want cursorBatchExpectation) Check {
	return move[cursorCommandOutcome]{
		advance: func(t failer, c *mongo.Client, _ *seqState) cursorCommandOutcome {
			return runCursorCommand(t, c, cmd, want.batchField)
		},
		cmp: cursorBatchCmp(want),
	}
}

// cursorOpenProbe opens an empty find cursor (batchSize 0, sorted by _id) and CARRIES each backend's own
// server cursor id in its seqState (I5). The id is per-backend and never compared.
func cursorOpenProbe(coll string) Check {
	cmd := bD(bE("find", coll), bE("sort", bD(bE("_id", int32(1)))), bE("batchSize", int32(0)))
	want := cursorBatchExpectation{batchField: "firstBatch", open: true, docs: 0}
	return move[cursorCommandOutcome]{
		advance: func(t failer, c *mongo.Client, st *seqState) cursorCommandOutcome {
			out := runCursorCommand(t, c, cmd, "firstBatch")
			st.cursorID = out.id // carry THIS backend's own cursor id (I5)
			return out
		},
		cmp: cursorBatchCmp(want),
	}
}

// getMoreBatchProbe runs getMore against EACH backend's OWN carried cursor id (st.cursorID) and compares the
// batch outcome (I5: it reads only its own backend's state).
func getMoreBatchProbe(coll string, getMoreCmd func(string, int64) bson.D, want cursorBatchExpectation) Check {
	return move[cursorCommandOutcome]{
		advance: func(t failer, c *mongo.Client, st *seqState) cursorCommandOutcome {
			return runCursorCommand(t, c, getMoreCmd(coll, st.cursorID), want.batchField)
		},
		cmp: cursorBatchCmp(want),
	}
}

// runCursorBatchPayload drives the cursor-batch contract through the typed core. The initial case is a single
// symmetric cursor Probe; the open-find-cursor case is a 2-step carried-state Seq — cursorOpenProbe stores
// each backend's cursor id, getMoreBatchProbe reads it back (I5).
func runCursorBatchPayload(t *testing.T, b *backends, payload cursorBatchPayload) {
	t.Helper()
	coll := freshColl()
	defer dropColl(b, coll)
	docs := []bson.Raw{vdoc(1, value.Int32(1)), vdoc(2, value.Int32(2)), vdoc(3, value.Int32(3))}
	switch payload.setup {
	case cursorBatchSetupInitial:
		runSeq(t, b, coll, docs, []Check{cursorCommandProbe(payload.cmd(coll), payload.want)})
	case cursorBatchSetupOpenFindCursor:
		runSeq(t, b, coll, docs, []Check{
			cursorOpenProbe(coll),
			getMoreBatchProbe(coll, payload.getMoreCmd, payload.want),
		})
	default:
		t.Fatalf("%s: unknown cursor batch setup %q", payload.label, payload.setup)
	}
}

func assertCursorBatchExpectation(t failer, label, backend string, got cursorCommandOutcome, want cursorBatchExpectation) {
	t.Helper()
	if got.failed {
		t.Fatalf("%s %s failed; expected cursor reply with %s", label, backend, want.batchField)
	}
	if (got.id != 0) != want.open || len(got.docs) != want.docs {
		t.Fatalf("%s %s expected open=%v docs=%d; got id=%d docs=%d", label, backend, want.open, want.docs, got.id, len(got.docs))
	}
}

func runCommandErrorPayload(t *testing.T, b *backends, payload commandErrorPayload) {
	t.Helper()
	coll := freshColl()
	defer dropColl(b, coll)
	switch payload.setup {
	case commandErrorSetupNone:
		runCommandErrorCommand(t, b, payload.label, payload.cmd(coll))
	case commandErrorSetupSeed:
		withSeededColl(t, b, coll, []bson.Raw{vdoc(1, value.Int32(1)), vdoc(2, value.Int32(2))}, func() {
			runCommandErrorCommand(t, b, payload.label, payload.cmd(coll))
		})
	case commandErrorSetupCursor:
		withSeededColl(t, b, coll, []bson.Raw{vdoc(1, value.Int32(1)), vdoc(2, value.Int32(2))}, func() {
			runGetMoreCommandErrorPayload(t, b, coll, payload)
		})
	default:
		t.Fatalf("%s: unknown command error setup %q", payload.label, payload.setup)
	}
}

func runCommandErrorCommand(t *testing.T, b *backends, label string, cmd bson.D) {
	t.Helper()
	_, oc, ook := runCmd(t, b.oracle, cmd)
	_, mc, mok := runCmd(t, b.moncko, cmd)
	compareCommandFailureResult(t, label, oc, ook, mc, mok)
}

func runGetMoreCommandErrorPayload(t *testing.T, b *backends, coll string, payload commandErrorPayload) {
	t.Helper()
	of := runCursorCommand(t, b.oracle, bD(bE("find", coll), bE("batchSize", int32(0))), "firstBatch")
	mf := runCursorCommand(t, b.moncko, bD(bE("find", coll), bE("batchSize", int32(0))), "firstBatch")
	if of.failed || mf.failed || of.id == 0 || mf.id == 0 {
		t.Fatalf("%s: setup cursors failed: oracle=%+v moncko=%+v", payload.label, of, mf)
	}
	_, oc, ook := runCmd(t, b.oracle, payload.getMoreCmd(coll, of.id))
	_, mc, mok := runCmd(t, b.moncko, payload.getMoreCmd(coll, mf.id))
	compareCommandFailureResult(t, payload.label, oc, ook, mc, mok)
}
