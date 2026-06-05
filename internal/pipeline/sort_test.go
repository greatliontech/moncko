package pipeline

import (
	"errors"
	"testing"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func assertPipelineCode(t *testing.T, err error, want mongoerr.Code) {
	t.Helper()
	var ce *mongoerr.CommandError
	if !errors.As(err, &ce) {
		t.Fatalf("error = %T %v, want CommandError %s", err, err, want.Name())
	}
	if ce.Code != want {
		t.Fatalf("code = %s (%d), want %s (%d)", ce.Code.Name(), ce.Code, want.Name(), want)
	}
}

func TestSortStageRejectsEmptySpec(t *testing.T) {
	raw, err := bson.Marshal(bson.D{{Key: "pipeline", Value: bson.A{bson.D{{Key: "$sort", Value: bson.D{}}}}}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = Parse(Context{}, bson.Raw(raw).Lookup("pipeline"))
	assertPipelineCode(t, err, mongoerr.CodeSortStageEmpty)
}

func TestSortPatternRejectsDuplicateKeys(t *testing.T) {
	raw, err := bson.Marshal(bson.D{{Key: "a", Value: int32(1)}, {Key: "a", Value: int32(-1)}})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = SortLess(bson.Raw(raw))
	assertPipelineCode(t, err, mongoerr.CodeSortKeyDuplicate)
}
