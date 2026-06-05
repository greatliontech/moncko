package pipeline

import (
	"testing"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestLookupRejectsNumericPathComponents(t *testing.T) {
	for _, tc := range []struct {
		name string
		spec bson.D
	}{
		{"localField", bson.D{{Key: "from", Value: "foreign"}, {Key: "localField", Value: "a.0"}, {Key: "foreignField", Value: "x"}, {Key: "as", Value: "m"}}},
		{"foreignField", bson.D{{Key: "from", Value: "foreign"}, {Key: "localField", Value: "a"}, {Key: "foreignField", Value: "x.0"}, {Key: "as", Value: "m"}}},
		{"combined", bson.D{{Key: "from", Value: "foreign"}, {Key: "localField", Value: "a.1"}, {Key: "foreignField", Value: "x"}, {Key: "pipeline", Value: bson.A{}}, {Key: "as", Value: "m"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := bson.Marshal(bson.D{{Key: "pipeline", Value: bson.A{bson.D{{Key: "$lookup", Value: tc.spec}}}}})
			if err != nil {
				t.Fatal(err)
			}
			_, err = Parse(Context{DB: "d"}, bson.Raw(raw).Lookup("pipeline"))
			assertPipelineCode(t, err, mongoerr.CodeCommandNotSupported)
		})
	}
}

func TestLookupNumericPathDoesNotMaskMalformedPipeline(t *testing.T) {
	raw, err := bson.Marshal(bson.D{{Key: "pipeline", Value: bson.A{bson.D{{Key: "$lookup", Value: bson.D{
		{Key: "from", Value: "foreign"},
		{Key: "localField", Value: "a.0"},
		{Key: "foreignField", Value: "x"},
		{Key: "pipeline", Value: 1},
		{Key: "as", Value: "m"},
	}}}}}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = Parse(Context{DB: "d"}, bson.Raw(raw).Lookup("pipeline"))
	assertPipelineCode(t, err, mongoerr.CodeTypeMismatch)
}

func TestLookupNumericPathComponentStrictness(t *testing.T) {
	for _, tc := range []struct {
		path string
		want bool
	}{
		{"a.0", true},
		{"a.10.b", true},
		{"a.01", false},
		{"a.0b", false},
		{"a.b0", false},
		{"", false},
	} {
		if got := hasNumericPathComponent(tc.path); got != tc.want {
			t.Fatalf("hasNumericPathComponent(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}
