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
		{"top-level $alwaysFalse", bson.D{{Key: "$alwaysFalse", Value: 1}}},
		{"top-level $alwaysTrue", bson.D{{Key: "$alwaysTrue", Value: 1}}},
		{"top-level $sampleRate", bson.D{{Key: "$sampleRate", Value: 0.5}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse(rawFilter(t, tc.filter))
			assertQueryCode(t, err, mongoerr.CodeCommandNotSupported)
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
