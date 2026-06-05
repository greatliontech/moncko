package query

import (
	"sync"

	"github.com/greatliontech/moncko/internal/expr"
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/surface"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type pathlessParser func(bson.RawValue, *expr.Vars, bool) (MatchExpr, error)

var (
	pathOpRegistryOnce sync.Once
	pathOpRegistry     surface.Registry[pathParser]

	pathlessOpRegistryOnce sync.Once
	pathlessOpRegistry     surface.Registry[pathlessParser]
)

func pathRegistry() surface.Registry[pathParser] {
	pathOpRegistryOnce.Do(func() {
		pathOpRegistry = surface.NewRegistry[pathParser](surface.FamilyQueryPath, func(name string) error {
			return mongoerr.Newf(mongoerr.CodeBadValue, "unknown operator: %s", name)
		}, pathOpEntries())
	})
	return pathOpRegistry
}

func pathlessRegistry() surface.Registry[pathlessParser] {
	pathlessOpRegistryOnce.Do(func() {
		pathlessOpRegistry = surface.NewRegistry[pathlessParser](surface.FamilyQueryPathless, func(name string) error {
			return mongoerr.Newf(mongoerr.CodeBadValue, "unknown top level operator: %s", name)
		}, pathlessOpEntries())
	})
	return pathlessOpRegistry
}

func pathOpEntries() []surface.Entry[pathParser] {
	return []surface.Entry[pathParser]{
		pathOp("$eq", cmpParser(opEQ)),
		pathOp("$gt", cmpParser(opGT)),
		pathOp("$gte", cmpParser(opGTE)),
		pathOp("$lt", cmpParser(opLT)),
		pathOp("$lte", cmpParser(opLTE)),
		pathOp("$ne", neParser),
		pathOp("$in", inParser(false)),
		pathOp("$nin", inParser(true)),
		pathOp("$exists", existsParser),
		pathOp("$not", notParser),
		pathOp("$size", parseSize),
		pathOp("$mod", parseMod),
		pathOp("$type", parseType),
		pathOp("$all", parseAll),
		pathOp("$elemMatch", parseElemMatch),
		pathOp("$bitsAllSet", parseBits(bitsAllSet)),
		pathOp("$bitsAnySet", parseBits(bitsAnySet)),
		pathOp("$bitsAllClear", parseBits(bitsAllClear)),
		pathOp("$bitsAnyClear", parseBits(bitsAnyClear)),
		pathOp("$regex", func(path string, rv bson.RawValue) (MatchExpr, error) { return parseRegex(path, rv, bson.RawValue{}) }),
		pathOp("$options", func(string, bson.RawValue) (MatchExpr, error) {
			return nil, mongoerr.New(mongoerr.CodeBadValue, "$options needs a $regex")
		}),
		pathOpUnimplemented("$geoWithin", failLoud("$geoWithin", "geo query")),
		pathOpUnimplemented("$geoIntersects"),
		pathOpUnimplemented("$geoNear"),
		pathOpUnimplemented("$near"),
		pathOpUnimplemented("$nearSphere"),
		pathOpUnimplemented("$within"),
		pathOpUnimplemented("$_internalEqHash"),
		pathOpUnimplemented("$_internalExprEq"),
		pathOpUnimplemented("$_internalExprGt"),
		pathOpUnimplemented("$_internalExprGte"),
		pathOpUnimplemented("$_internalExprLt"),
		pathOpUnimplemented("$_internalExprLte"),
		pathOpUnimplemented("$_internalSchemaAllElemMatchFromIndex"),
		pathOpUnimplemented("$_internalSchemaBinDataEncryptedType"),
		pathOpUnimplemented("$_internalSchemaBinDataSubType"),
		pathOpUnimplemented("$_internalSchemaEq"),
		pathOpUnimplemented("$_internalSchemaFmod"),
		pathOpUnimplemented("$_internalSchemaMatchArrayIndex"),
		pathOpUnimplemented("$_internalSchemaMaxItems"),
		pathOpUnimplemented("$_internalSchemaMaxLength"),
		pathOpUnimplemented("$_internalSchemaMinItems"),
		pathOpUnimplemented("$_internalSchemaMinLength"),
		pathOpUnimplemented("$_internalSchemaObjectMatch"),
		pathOpUnimplemented("$_internalSchemaType"),
		pathOpUnimplemented("$_internalSchemaUniqueItems"),
	}
}

func pathlessOpEntries() []surface.Entry[pathlessParser] {
	return []surface.Entry[pathlessParser]{
		pathlessOp("$and", func(rv bson.RawValue, vars *expr.Vars, sbeExpr bool) (MatchExpr, error) {
			return listParser(kindAnd, rv, vars, sbeExpr)
		}),
		pathlessOp("$or", func(rv bson.RawValue, vars *expr.Vars, sbeExpr bool) (MatchExpr, error) {
			return listParser(kindOr, rv, vars, sbeExpr)
		}),
		pathlessOp("$nor", func(rv bson.RawValue, vars *expr.Vars, sbeExpr bool) (MatchExpr, error) {
			return listParser(kindNor, rv, vars, sbeExpr)
		}),
		pathlessOp("$comment", func(bson.RawValue, *expr.Vars, bool) (MatchExpr, error) { return matchAll(), nil }),
		pathlessOp("$expr", func(rv bson.RawValue, vars *expr.Vars, sbeExpr bool) (MatchExpr, error) {
			e, err := expr.ParseWith(rv, vars)
			if err != nil {
				return nil, err
			}
			return &exprMatch{e: e, vars: vars, sbeExpr: sbeExpr}, nil
		}),
		pathlessOpUnimplemented("$alwaysFalse"),
		pathlessOpUnimplemented("$alwaysTrue"),
		pathlessOpUnimplemented("$sampleRate"),
		pathlessOpUnimplemented("$where", failLoud("$where", "javascript runtime")),
		pathlessOpUnimplemented("$text"),
		pathlessOpUnimplemented("$jsonSchema", failLoud("$jsonSchema", "schema query")),
		pathlessOpUnimplemented("$db"),
		pathlessOpUnimplemented("$id"),
		pathlessOpUnimplemented("$ref"),
		pathlessOpUnimplemented("$_internalBucketGeoWithin"),
		pathlessOpUnimplemented("$_internalPath"),
		pathlessOpUnimplemented("$_internalSchemaAllowedProperties"),
		pathlessOpUnimplemented("$_internalSchemaCond"),
		pathlessOpUnimplemented("$_internalSchemaMaxProperties"),
		pathlessOpUnimplemented("$_internalSchemaMinProperties"),
		pathlessOpUnimplemented("$_internalSchemaRootDocEq"),
		pathlessOpUnimplemented("$_internalSchemaXor"),
	}
}

func pathOp(name string, parse pathParser, guarantees ...surface.Guarantee) surface.Entry[pathParser] {
	return surface.Entry[pathParser]{Name: name, Atom: surface.Atom{Family: surface.FamilyQueryPath, Name: name}, Exec: parse, Guarantees: guarantees}
}

func pathOpUnimplemented(name string, guarantees ...surface.Guarantee) surface.Entry[pathParser] {
	return pathOp(name, func(string, bson.RawValue) (MatchExpr, error) { return nil, mongoerr.Unimplemented(name) }, guarantees...)
}

func pathlessOp(name string, parse pathlessParser, guarantees ...surface.Guarantee) surface.Entry[pathlessParser] {
	return surface.Entry[pathlessParser]{Name: name, Atom: surface.Atom{Family: surface.FamilyQueryPathless, Name: name}, Exec: parse, Guarantees: guarantees}
}

func pathlessOpUnimplemented(name string, guarantees ...surface.Guarantee) surface.Entry[pathlessParser] {
	return pathlessOp(name, func(bson.RawValue, *expr.Vars, bool) (MatchExpr, error) { return nil, mongoerr.Unimplemented(name) }, guarantees...)
}

// SurfaceGuarantees returns query-family guarantee rows declared by this package. The parser registries
// own recognition; tests attach executable evidence to these rows.
func SurfaceGuarantees() []surface.Guarantee {
	rows := pathRegistry().Guarantees()
	rows = append(rows, pathlessRegistry().Guarantees()...)
	return append([]surface.Guarantee(nil), rows...)
}

func failLoud(name, region string) surface.Guarantee {
	return surface.Guarantee{
		Atom:        surface.Atom{Name: name},
		Region:      region,
		Expectation: surface.ExpectationFailLoud,
		Compare:     surface.CompareOracleOKMonckoUnsupported,
		Oracle:      surface.OracleStandaloneOK,
		Placement:   surface.PlacementParseTime,
		Evidence:    surface.Evidence{Runner: surface.EvidenceFailLoud},
	}
}
