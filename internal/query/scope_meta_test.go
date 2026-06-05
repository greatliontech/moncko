package query

import (
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestSourceDerivedQueryRegistryCatalogue(t *testing.T) {
	for _, op := range sourcePathQueryOps {
		t.Run("path "+op, func(t *testing.T) {
			_, err := parsePathOp(op, "a", rawValue(t, sourcePathOpArg(op)))
			if isUnknownQueryOpError(err) {
				t.Fatalf("source-registered path operator parsed as unknown: %v", err)
			}
		})
	}
	for _, op := range sourcePathlessQueryOps {
		t.Run("pathless "+op, func(t *testing.T) {
			_, err := parsePathless(op, rawValue(t, sourcePathlessOpArg(op)), nil, false)
			if isUnknownQueryOpError(err) {
				t.Fatalf("source-registered pathless operator parsed as unknown: %v", err)
			}
		})
	}
}

func isUnknownQueryOpError(err error) bool {
	return err != nil && strings.Contains(err.Error(), "unknown")
}

func rawValue(t *testing.T, v any) bson.RawValue {
	t.Helper()
	raw, err := bson.Marshal(bson.D{{Key: "v", Value: v}})
	if err != nil {
		t.Fatal(err)
	}
	return bson.Raw(raw).Lookup("v")
}

func sourcePathOpArg(op string) any {
	switch op {
	case "$in", "$nin":
		return bson.A{1}
	case "$mod":
		return bson.A{2, 0}
	case "$type":
		return "int"
	case "$all":
		return bson.A{1}
	case "$elemMatch":
		return bson.D{{Key: "x", Value: 1}}
	case "$bitsAllClear", "$bitsAllSet", "$bitsAnyClear", "$bitsAnySet":
		return 1
	case "$regex":
		return "x"
	case "$not":
		return bson.D{{Key: "$eq", Value: 1}}
	case "$exists":
		return true
	default:
		return 1
	}
}

func sourcePathlessOpArg(op string) any {
	switch op {
	case "$and", "$or", "$nor":
		return bson.A{bson.D{}}
	case "$comment":
		return "x"
	case "$expr":
		return true
	default:
		return 1
	}
}

var sourcePathQueryOps = []string{
	// Source-derived from MongoDB 8.0.23 expression_parser.cpp queryOperatorMap.
	"$all",
	"$bitsAllClear",
	"$bitsAllSet",
	"$bitsAnyClear",
	"$bitsAnySet",
	"$elemMatch",
	"$eq",
	"$exists",
	"$geoIntersects",
	"$geoNear",
	"$geoWithin",
	"$gt",
	"$gte",
	"$in",
	"$lt",
	"$lte",
	"$mod",
	"$ne",
	"$near",
	"$nearSphere",
	"$nin",
	"$options",
	"$regex",
	"$size",
	"$type",
	"$within",
	"$_internalEqHash",
	"$_internalExprEq",
	"$_internalExprGt",
	"$_internalExprGte",
	"$_internalExprLt",
	"$_internalExprLte",
	"$_internalSchemaAllElemMatchFromIndex",
	"$_internalSchemaBinDataEncryptedType",
	"$_internalSchemaBinDataSubType",
	"$_internalSchemaEq",
	"$_internalSchemaFmod",
	"$_internalSchemaMatchArrayIndex",
	"$_internalSchemaMaxItems",
	"$_internalSchemaMaxLength",
	"$_internalSchemaMinItems",
	"$_internalSchemaMinLength",
	"$_internalSchemaObjectMatch",
	"$_internalSchemaType",
	"$_internalSchemaUniqueItems",
}

var sourcePathlessQueryOps = []string{
	// Source-derived from MongoDB 8.0.23 expression_parser.cpp pathlessOperatorMap.
	"$alwaysFalse",
	"$alwaysTrue",
	"$and",
	"$comment",
	"$db",
	"$expr",
	"$id",
	"$jsonSchema",
	"$nor",
	"$or",
	"$ref",
	"$sampleRate",
	"$text",
	"$where",
	"$_internalBucketGeoWithin",
	"$_internalPath",
	"$_internalSchemaAllowedProperties",
	"$_internalSchemaCond",
	"$_internalSchemaMaxProperties",
	"$_internalSchemaMinProperties",
	"$_internalSchemaRootDocEq",
	"$_internalSchemaXor",
}
