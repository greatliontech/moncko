package query

import (
	"errors"
	"testing"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestRecognizedUnimplementedQueryOperatorsAreLoud(t *testing.T) {
	for _, tc := range []struct {
		name   string
		filter bson.D
	}{
		{"path $geoNear", bson.D{{Key: "a", Value: bson.D{{Key: "$geoNear", Value: bson.D{}}}}}},
		{"path $within", bson.D{{Key: "a", Value: bson.D{{Key: "$within", Value: bson.D{}}}}}},
		{"top-level $sampleRate", bson.D{{Key: "$sampleRate", Value: 0.5}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse(rawFilter(t, tc.filter))
			assertQueryCode(t, err, mongoerr.CodeCommandNotSupported)
		})
	}
}

// TestAlwaysBooleanPredicates pins the $alwaysTrue/$alwaysFalse contract: $alwaysTrue matches every
// document and $alwaysFalse none, the sole accepted argument is a numeric equal to 1 (in any numeric
// type), and every other argument — value != 1, non-integral, or non-numeric — is FailedToParse at
// parse time (mongod parseAlwaysBoolean). The selection + error parity is also checked against the
// oracle by the matcher-tree differential (TestDiffFindRapid).
func TestAlwaysBooleanPredicates(t *testing.T) {
	doc := bson.D{{Key: "a", Value: int32(1)}}
	if !matchRawFilter(t, bson.D{{Key: "$alwaysTrue", Value: int32(1)}}, doc) {
		t.Error("$alwaysTrue: 1 must match every document")
	}
	if matchRawFilter(t, bson.D{{Key: "$alwaysFalse", Value: int32(1)}}, doc) {
		t.Error("$alwaysFalse: 1 must match no document")
	}
	// Accepted in any numeric type that equals the integer 1.
	for _, arg := range []any{int32(1), int64(1), 1.0} {
		if !matchRawFilter(t, bson.D{{Key: "$alwaysTrue", Value: arg}}, doc) {
			t.Errorf("$alwaysTrue with integral-1 arg %v (%T) must match", arg, arg)
		}
	}
	// Every other argument is FailedToParse (parse = validation, before any document is examined).
	for _, tc := range []struct {
		name string
		arg  any
	}{
		{"zero", int32(0)},
		{"two", int32(2)},
		{"nonintegral", 1.5},
		{"string", "x"},
		{"bool", true},
	} {
		t.Run("badarg/"+tc.name, func(t *testing.T) {
			_, err := Parse(rawFilter(t, bson.D{{Key: "$alwaysFalse", Value: tc.arg}}))
			assertQueryCode(t, err, mongoerr.CodeFailedToParse)
		})
	}
}

func TestUnknownQueryOperatorsRemainBadValue(t *testing.T) {
	for _, tc := range []struct {
		name   string
		filter bson.D
	}{
		{"path", bson.D{{Key: "a", Value: bson.D{{Key: "$nosuch", Value: 1}}}}},
		{"top-level", bson.D{{Key: "$nosuch", Value: 1}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse(rawFilter(t, tc.filter))
			assertQueryCode(t, err, mongoerr.CodeBadValue)
		})
	}
}

func rawFilter(t *testing.T, filter bson.D) bson.Raw {
	t.Helper()
	raw, err := bson.Marshal(filter)
	if err != nil {
		t.Fatal(err)
	}
	return bson.Raw(raw)
}

func assertQueryCode(t *testing.T, err error, code mongoerr.Code) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error code %d", code)
	}
	var ce *mongoerr.CommandError
	if !errors.As(err, &ce) {
		t.Fatalf("expected mongoerr.CommandError, got %T: %v", err, err)
	}
	if ce.Code != code {
		t.Fatalf("code = %d, want %d; err=%v", ce.Code, code, err)
	}
}
