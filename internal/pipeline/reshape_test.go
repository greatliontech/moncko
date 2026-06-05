package pipeline

import (
	"testing"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestProjectRejectsExpressionLookingSubprojection(t *testing.T) {
	raw, err := bson.Marshal(bson.D{{Key: "pipeline", Value: bson.A{bson.D{{Key: "$project", Value: bson.D{
		{Key: "a", Value: bson.D{{Key: "$add", Value: bson.A{int32(1), int32(2)}}, {Key: "b", Value: int32(1)}}},
	}}}}}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = Parse(Context{}, bson.Raw(raw).Lookup("pipeline"))
	assertPipelineCode(t, err, mongoerr.CodeFieldPathDollar)
}
