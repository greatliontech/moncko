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
