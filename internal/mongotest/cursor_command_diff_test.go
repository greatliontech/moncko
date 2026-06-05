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

func TestDiffCursorBatchControlSurfaceGuarantees(t *testing.T) {
	b := dialBackends(t)
	payloads := cursorBatchPayloadsBySurface()
	for _, row := range cursorBatchSurfaceGuarantees() {
		row := row
		rowPayloads := payloads[row.Key()]
		t.Run(describeSurface(row), func(t *testing.T) {
			if len(rowPayloads) == 0 {
				t.Fatalf("%s: missing cursor batch payload", describeSurface(row))
			}
			for _, payload := range rowPayloads {
				payload := payload
				t.Run(payload.label, func(t *testing.T) {
					runCursorBatchPayload(t, b, payload)
				})
			}
		})
	}
}

func runCursorBatchPayload(t *testing.T, b *backends, payload cursorBatchPayload) {
	t.Helper()
	coll := freshColl()
	defer dropColl(b, coll)
	docs := []bson.Raw{vdoc(1, value.Int32(1)), vdoc(2, value.Int32(2)), vdoc(3, value.Int32(3))}
	withSeededColl(t, b, coll, docs, func() {
		switch payload.setup {
		case cursorBatchSetupInitial:
			runCursorBatchCommand(t, b, payload.label, payload.cmd(coll), payload.want)
		case cursorBatchSetupOpenFindCursor:
			runGetMoreCursorBatchPayload(t, b, coll, payload)
		default:
			t.Fatalf("%s: unknown cursor batch setup %q", payload.label, payload.setup)
		}
	})
}

func runCursorBatchCommand(t *testing.T, b *backends, label string, cmd bson.D, want cursorBatchExpectation) {
	t.Helper()
	runCursorBatchCommands(t, b, label, cmd, cmd, want)
}

func runCursorBatchCommands(t *testing.T, b *backends, label string, oracleCmd, monckoCmd bson.D, want cursorBatchExpectation) {
	t.Helper()
	oracle := runCursorCommand(t, b.oracle, oracleCmd, want.batchField)
	moncko := runCursorCommand(t, b.moncko, monckoCmd, want.batchField)
	compareCursorCommandOutcome(t, label, oracle, moncko)
	assertCursorBatchExpectation(t, label, "oracle", oracle, want)
	assertCursorBatchExpectation(t, label, "moncko", moncko, want)
}

func runGetMoreCursorBatchPayload(t *testing.T, b *backends, coll string, payload cursorBatchPayload) {
	t.Helper()
	zero := bD(bE("find", coll), bE("sort", bD(bE("_id", int32(1)))), bE("batchSize", int32(0)))
	oracleSetup := runCursorCommand(t, b.oracle, zero, "firstBatch")
	monckoSetup := runCursorCommand(t, b.moncko, zero, "firstBatch")
	setupWant := cursorBatchExpectation{batchField: "firstBatch", open: true, docs: 0}
	compareCursorCommandOutcome(t, payload.label+" setup", oracleSetup, monckoSetup)
	assertCursorBatchExpectation(t, payload.label+" setup", "oracle", oracleSetup, setupWant)
	assertCursorBatchExpectation(t, payload.label+" setup", "moncko", monckoSetup, setupWant)
	runCursorBatchCommands(t, b, payload.label, payload.getMoreCmd(coll, oracleSetup.id), payload.getMoreCmd(coll, monckoSetup.id), payload.want)
}

func assertCursorBatchExpectation(t *testing.T, label, backend string, got cursorCommandOutcome, want cursorBatchExpectation) {
	t.Helper()
	if got.failed {
		t.Fatalf("%s %s failed; expected cursor reply with %s", label, backend, want.batchField)
	}
	if (got.id != 0) != want.open || len(got.docs) != want.docs {
		t.Fatalf("%s %s expected open=%v docs=%d; got id=%d docs=%d", label, backend, want.open, want.docs, got.id, len(got.docs))
	}
}

func TestDiffCommandErrorSurfaceGuarantees(t *testing.T) {
	b := dialBackends(t)
	payloads := commandErrorPayloadsBySurface()
	for _, row := range commandErrorSurfaceGuarantees() {
		row := row
		rowPayloads := payloads[row.Key()]
		t.Run(describeSurface(row), func(t *testing.T) {
			if len(rowPayloads) == 0 {
				t.Fatalf("%s: missing command error payload", describeSurface(row))
			}
			for _, payload := range rowPayloads {
				payload := payload
				t.Run(payload.label, func(t *testing.T) {
					runCommandErrorPayload(t, b, payload)
				})
			}
		})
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
