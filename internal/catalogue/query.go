package catalogue

import (
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/surface"
)

// PathOps returns the data-only path-operator spine ({path: {$op: arg}}): every recognized path
// operator and its guarantee rows. internal/query binds parsers to the implemented subset; the rest are
// recognized-but-unimplemented and dispatch to the loud unimplemented error (docs/design/surface.md §6).
func PathOps() surface.FamilyCatalogue {
	return surface.NewFamilyCatalogue(surface.FamilyQueryPath, unknownPathOp, unimplementedQueryOp, pathOpDecls)
}

// PathlessOps returns the data-only top-level-operator spine ({$op: ...}).
func PathlessOps() surface.FamilyCatalogue {
	return surface.NewFamilyCatalogue(surface.FamilyQueryPathless, unknownPathlessOp, unimplementedQueryOp, pathlessOpDecls)
}

func unknownPathOp(name string) error {
	return mongoerr.Newf(mongoerr.CodeBadValue, "unknown operator: %s", name)
}

func unknownPathlessOp(name string) error {
	return mongoerr.Newf(mongoerr.CodeBadValue, "unknown top level operator: %s", name)
}

func unimplementedQueryOp(name string) error { return mongoerr.Unimplemented(name) }

func queryAtom(name string, guarantees ...surface.Guarantee) surface.AtomDecl {
	return surface.AtomDecl{Atom: surface.Atom{Name: name}, Guarantees: guarantees}
}

var pathOpDecls = []surface.AtomDecl{
	// Implemented (internal/query binds a parser).
	queryAtom("$eq"),
	queryAtom("$gt"),
	queryAtom("$gte"),
	queryAtom("$lt"),
	queryAtom("$lte"),
	queryAtom("$ne"),
	queryAtom("$in"),
	queryAtom("$nin"),
	queryAtom("$exists"),
	queryAtom("$not"),
	queryAtom("$size"),
	queryAtom("$mod"),
	queryAtom("$type"),
	queryAtom("$all"),
	queryAtom("$elemMatch"),
	queryAtom("$bitsAllSet"),
	queryAtom("$bitsAnySet"),
	queryAtom("$bitsAllClear"),
	queryAtom("$bitsAnyClear"),
	queryAtom("$regex"),
	queryAtom("$options"),

	// Recognized-but-unimplemented (no parser bound → loud Unimplemented on dispatch).
	queryAtom("$geoWithin", failLoud("$geoWithin", "geo query")),
	queryAtom("$geoIntersects"),
	queryAtom("$geoNear"),
	queryAtom("$near"),
	queryAtom("$nearSphere"),
	queryAtom("$within"),
	queryAtom("$_internalEqHash"),
	queryAtom("$_internalExprEq"),
	queryAtom("$_internalExprGt"),
	queryAtom("$_internalExprGte"),
	queryAtom("$_internalExprLt"),
	queryAtom("$_internalExprLte"),
	queryAtom("$_internalSchemaAllElemMatchFromIndex"),
	queryAtom("$_internalSchemaBinDataEncryptedType"),
	queryAtom("$_internalSchemaBinDataSubType"),
	queryAtom("$_internalSchemaEq"),
	queryAtom("$_internalSchemaFmod"),
	queryAtom("$_internalSchemaMatchArrayIndex"),
	queryAtom("$_internalSchemaMaxItems"),
	queryAtom("$_internalSchemaMaxLength"),
	queryAtom("$_internalSchemaMinItems"),
	queryAtom("$_internalSchemaMinLength"),
	queryAtom("$_internalSchemaObjectMatch"),
	queryAtom("$_internalSchemaType"),
	queryAtom("$_internalSchemaUniqueItems"),
}

var pathlessOpDecls = []surface.AtomDecl{
	// Implemented (internal/query binds a parser).
	queryAtom("$and"),
	queryAtom("$or"),
	queryAtom("$nor"),
	queryAtom("$comment"),
	queryAtom("$expr"),

	// Recognized-but-unimplemented (no parser bound → loud Unimplemented on dispatch).
	queryAtom("$alwaysFalse"),
	queryAtom("$alwaysTrue"),
	queryAtom("$sampleRate"),
	queryAtom("$where", failLoud("$where", "javascript runtime")),
	queryAtom("$text"),
	queryAtom("$jsonSchema", failLoud("$jsonSchema", "schema query")),
	queryAtom("$db"),
	queryAtom("$id"),
	queryAtom("$ref"),
	queryAtom("$_internalBucketGeoWithin"),
	queryAtom("$_internalPath"),
	queryAtom("$_internalSchemaAllowedProperties"),
	queryAtom("$_internalSchemaCond"),
	queryAtom("$_internalSchemaMaxProperties"),
	queryAtom("$_internalSchemaMinProperties"),
	queryAtom("$_internalSchemaRootDocEq"),
	queryAtom("$_internalSchemaXor"),
}
