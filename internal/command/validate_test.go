package command

import (
	"errors"
	"testing"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/wire"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func testRequest(t *testing.T, cmd bson.D) *wire.Request {
	t.Helper()
	raw, err := bson.Marshal(cmd)
	if err != nil {
		t.Fatal(err)
	}
	return &wire.Request{Command: cmd[0].Key, Body: raw}
}

func assertCommandCode(t *testing.T, err error, want mongoerr.Code) {
	t.Helper()
	var ce *mongoerr.CommandError
	if !errors.As(err, &ce) {
		t.Fatalf("error = %T %v, want CommandError %s", err, err, want.Name())
	}
	if ce.Code != want {
		t.Fatalf("code = %s (%d), want %s (%d)", ce.Code.Name(), ce.Code, want.Name(), want)
	}
}

func TestDispatchListIndexesRejectsUnknown(t *testing.T) {
	req := testRequest(t, bson.D{{Key: "listIndexes", Value: "c"}, {Key: "bogus", Value: 1}, {Key: "$db", Value: "d"}})
	_, err := (&Dispatcher{}).dispatch(req)
	assertCommandCode(t, err, mongoerr.CodeIDLUnknownField)
}

func TestIntArgRejectsInvalidScalarShapes(t *testing.T) {
	for _, tc := range []struct {
		name string
		cmd  bson.D
		key  string
	}{
		{"wrong type", bson.D{{Key: "getMore", Value: "cursor"}}, "getMore"},
		{"non-integral double", bson.D{{Key: "skip", Value: 1.25}}, "skip"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := testRequest(t, tc.cmd)
			_, _, err := intArg(req.Body, tc.key)
			assertCommandCode(t, err, mongoerr.CodeTypeMismatch)
		})
	}
}

func TestGetMoreInvalidIDDoesNotBecomeCursorZero(t *testing.T) {
	d := &Dispatcher{cursors: newCursorRegistry()}
	req := testRequest(t, bson.D{{Key: "getMore", Value: "not-a-cursor"}, {Key: "collection", Value: "c"}, {Key: "$db", Value: "d"}})
	_, err := d.getMore(req)
	assertCommandCode(t, err, mongoerr.CodeTypeMismatch)
}

func TestValidateFieldsRejectsInvalidGenericMaxTimeMS(t *testing.T) {
	req := testRequest(t, bson.D{{Key: "ping", Value: 1}, {Key: "maxTimeMS", Value: int32(-1)}})
	err := validateFields(req, newFieldSet())
	assertCommandCode(t, err, mongoerr.CodeBadValue)
}

func TestLenientCommandRejectsInvalidGenericMaxTimeMS(t *testing.T) {
	req := testRequest(t, bson.D{{Key: "hello", Value: 1}, {Key: "maxTimeMS", Value: int32(-1)}})
	_, err := (&Dispatcher{}).dispatch(req)
	assertCommandCode(t, err, mongoerr.CodeBadValue)

	req = testRequest(t, bson.D{{Key: "buildInfo", Value: 1}, {Key: "maxTimeMS", Value: 1.25}})
	_, err = (&Dispatcher{}).dispatch(req)
	assertCommandCode(t, err, mongoerr.CodeBadValue)

	req = testRequest(t, bson.D{{Key: "buildInfo", Value: 1}, {Key: "maxTimeMS", Value: int64(2147483648)}})
	_, err = (&Dispatcher{}).dispatch(req)
	assertCommandCode(t, err, mongoerr.CodeBadValue)
}

func TestFindCursorOptionsValidateBatchAndSingleBatch(t *testing.T) {
	req := testRequest(t, bson.D{{Key: "find", Value: "c"}, {Key: "batchSize", Value: int32(0)}, {Key: "singleBatch", Value: true}})
	opts, err := findCursorOptions(req.Body)
	if err != nil {
		t.Fatalf("findCursorOptions: %v", err)
	}
	if opts.batchSize != 0 || !opts.closeAfterFirst {
		t.Fatalf("options = %+v, want batchSize 0 and closeAfterFirst", opts)
	}

	req = testRequest(t, bson.D{{Key: "find", Value: "c"}, {Key: "singleBatch", Value: "yes"}})
	_, err = findCursorOptions(req.Body)
	assertCommandCode(t, err, mongoerr.CodeTypeMismatch)
}

func TestAggregateCursorOptionsStrictNestedCursor(t *testing.T) {
	req := testRequest(t, bson.D{{Key: "aggregate", Value: "c"}, {Key: "cursor", Value: bson.D{{Key: "notAField", Value: int32(1)}}}})
	_, err := aggregateCursorOptions(req.Body)
	assertCommandCode(t, err, mongoerr.CodeIDLUnknownField)

	req = testRequest(t, bson.D{{Key: "aggregate", Value: "c"}, {Key: "cursor", Value: bson.D{{Key: "batchSize", Value: int32(-1)}}}})
	_, err = aggregateCursorOptions(req.Body)
	assertCommandCode(t, err, mongoerr.CodeBadValue)
}

func TestSplitBatchTreatsZeroAsExplicitEmptyBatch(t *testing.T) {
	a := mustRaw(t, bson.D{{Key: "_id", Value: int32(1)}})
	b := mustRaw(t, bson.D{{Key: "_id", Value: int32(2)}})
	batch, rest := splitBatch([]bson.Raw{a, b}, 0)
	if len(batch) != 0 || len(rest) != 2 {
		t.Fatalf("splitBatch limit 0 returned batch=%d rest=%d, want 0/2", len(batch), len(rest))
	}
}

func TestGetMoreBatchSizeZeroUsesByteCap(t *testing.T) {
	a := mustRaw(t, bson.D{{Key: "_id", Value: int32(1)}})
	b := mustRaw(t, bson.D{{Key: "_id", Value: int32(2)}})
	d := &Dispatcher{cursors: newCursorRegistry()}
	id := d.cursors.register("d.c", []bson.Raw{a, b})
	req := testRequest(t, bson.D{{Key: "getMore", Value: id}, {Key: "collection", Value: "c"}, {Key: "batchSize", Value: int32(0)}, {Key: "$db", Value: "d"}})
	reply, err := d.getMore(req)
	if err != nil {
		t.Fatalf("getMore: %v", err)
	}
	raw, err := bson.Marshal(reply)
	if err != nil {
		t.Fatal(err)
	}
	cursor, ok := bson.Raw(raw).Lookup("cursor").DocumentOK()
	if !ok {
		t.Fatalf("reply has no cursor document: %s", bson.Raw(raw).String())
	}
	cur := bson.Raw(cursor)
	got, ok := cur.Lookup("id").Int64OK()
	if !ok || got != 0 {
		t.Fatalf("cursor id = %v, want 0", got)
	}
	batch, ok := cur.Lookup("nextBatch").ArrayOK()
	if !ok {
		t.Fatalf("cursor has no nextBatch array: %s", cur.String())
	}
	elems, err := bson.Raw(batch).Elements()
	if err != nil {
		t.Fatal(err)
	}
	if len(elems) != 2 {
		t.Fatalf("nextBatch len = %d, want 2", len(elems))
	}
}

func TestGetMoreMaxTimeMSRequiresAwaitDataCursor(t *testing.T) {
	a := mustRaw(t, bson.D{{Key: "_id", Value: int32(1)}})
	b := mustRaw(t, bson.D{{Key: "_id", Value: int32(2)}})
	d := &Dispatcher{cursors: newCursorRegistry()}
	id := d.cursors.register("d.c", []bson.Raw{a, b})
	req := testRequest(t, bson.D{{Key: "getMore", Value: id}, {Key: "collection", Value: "c"}, {Key: "maxTimeMS", Value: int32(1)}, {Key: "$db", Value: "d"}})
	_, err := d.getMore(req)
	assertCommandCode(t, err, mongoerr.CodeBadValue)

	req = testRequest(t, bson.D{{Key: "getMore", Value: id}, {Key: "collection", Value: "c"}, {Key: "$db", Value: "d"}})
	reply, err := d.getMore(req)
	if err != nil {
		t.Fatalf("getMore after maxTimeMS reject: %v", err)
	}
	raw, err := bson.Marshal(reply)
	if err != nil {
		t.Fatal(err)
	}
	batch, ok := bson.Raw(raw).Lookup("cursor").Document().Lookup("nextBatch").ArrayOK()
	if !ok {
		t.Fatalf("reply has no nextBatch array: %s", bson.Raw(raw).String())
	}
	elems, err := bson.Raw(batch).Elements()
	if err != nil {
		t.Fatal(err)
	}
	if len(elems) != 2 {
		t.Fatalf("nextBatch len after maxTimeMS reject = %d, want 2", len(elems))
	}
}

func mustRaw(t *testing.T, doc bson.D) bson.Raw {
	t.Helper()
	raw, err := bson.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
