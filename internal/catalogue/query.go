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

// queryTreeRow is the EvidenceQueryTree "matcher tree" guarantee for an implemented query operator: a
// matcher node whose guarantee is that moncko selects the same documents as the oracle, covered
// compositionally by the genFilter matcher-tree differential (conformance), with no operand-kind partition
// (the matcher analogue of EvidenceExprTree). The atom's family defaults from the owning declaration
// (query-path or query-pathless) when guarantees are collected.
func queryTreeRow(name string) surface.Guarantee {
	return surface.Row(surface.EvidenceQueryTree, surface.Atom{Name: name}, "matcher tree")
}

// queryPathTreeAtoms are the implemented path operators ({path: {$op: arg}}) — each carries a single
// EvidenceQueryTree row evidenced by the matcher-tree differential. Kept in catalogue declaration order;
// pinned to genFilter's emission by conformance's TestQueryTreeAtomsAreGenFilterEmitted, so a declared row
// and the generator that evidences it cannot drift.
var queryPathTreeAtoms = []string{
	"$eq", "$gt", "$gte", "$lt", "$lte", "$ne", "$in", "$nin", "$exists", "$not",
	"$size", "$mod", "$type", "$all", "$elemMatch",
	"$bitsAllSet", "$bitsAnySet", "$bitsAllClear", "$bitsAnyClear", "$regex", "$options",
}

// queryPathlessTreeAtoms are the implemented top-level operators ({$op: …}) — the logical combinators
// ($and/$or/$nor), the metadata no-op ($comment → matchAll), the expression bridge ($expr), and the
// constant predicates ($alwaysTrue/$alwaysFalse) — likewise matcher-tree-covered.
var queryPathlessTreeAtoms = []string{"$and", "$or", "$nor", "$comment", "$expr", "$alwaysTrue", "$alwaysFalse"}

// QueryPathTreeAtoms / QueryPathlessTreeAtoms are the spine source of the matcher-tree-covered query
// operators, read by conformance to bind their evidence to the matcher-tree differential and to pin
// (membership) that genFilter emits each one.
func QueryPathTreeAtoms() []string     { return queryPathTreeAtoms }
func QueryPathlessTreeAtoms() []string { return queryPathlessTreeAtoms }

var pathOpDecls = func() []surface.AtomDecl {
	decls := make([]surface.AtomDecl, 0, len(queryPathTreeAtoms)+25)
	// Implemented (internal/query binds a parser) → matcher-tree row.
	for _, name := range queryPathTreeAtoms {
		decls = append(decls, queryAtom(name, queryTreeRow(name)))
	}
	// Recognized-but-unimplemented (no parser bound → loud Unimplemented on dispatch). The oracle posture
	// is probed (docs/design/surface.md §3.2): client-facing / mongod-implemented
	// operators carry failLoud (oracle accepts, moncko loud-fails 115); the internal-only operators mongod
	// itself rejects carry bothReject (both reject — $_internalEqHash and $_internalSchemaBinDataEncryptedType,
	// which mongod rejects with BadValue even when properly indexed). The geo operators are evidenced via a
	// find: $geoWithin/$geoIntersects/$within run by collection scan, while $geoNear/$near/$nearSphere need a
	// 2dsphere index the fixture creates oracle-side.
	return append(decls,
		queryAtom("$geoWithin", failLoud("$geoWithin", "geo query")),
		queryAtom("$geoIntersects", failLoud("$geoIntersects", "geo query")),
		queryAtom("$geoNear", failLoud("$geoNear", "geo query")),
		queryAtom("$near", failLoud("$near", "geo query")),
		queryAtom("$nearSphere", failLoud("$nearSphere", "geo query")),
		queryAtom("$within", failLoud("$within", "geo query")),
		queryAtom("$_internalEqHash", bothReject("$_internalEqHash", "internal operator")),
		queryAtom("$_internalExprEq", failLoud("$_internalExprEq", "internal operator")),
		queryAtom("$_internalExprGt", failLoud("$_internalExprGt", "internal operator")),
		queryAtom("$_internalExprGte", failLoud("$_internalExprGte", "internal operator")),
		queryAtom("$_internalExprLt", failLoud("$_internalExprLt", "internal operator")),
		queryAtom("$_internalExprLte", failLoud("$_internalExprLte", "internal operator")),
		queryAtom("$_internalSchemaAllElemMatchFromIndex", failLoud("$_internalSchemaAllElemMatchFromIndex", "internal operator")),
		queryAtom("$_internalSchemaBinDataEncryptedType", bothReject("$_internalSchemaBinDataEncryptedType", "internal operator")),
		queryAtom("$_internalSchemaBinDataSubType", failLoud("$_internalSchemaBinDataSubType", "internal operator")),
		queryAtom("$_internalSchemaEq", failLoud("$_internalSchemaEq", "internal operator")),
		queryAtom("$_internalSchemaFmod", failLoud("$_internalSchemaFmod", "internal operator")),
		queryAtom("$_internalSchemaMatchArrayIndex", failLoud("$_internalSchemaMatchArrayIndex", "internal operator")),
		queryAtom("$_internalSchemaMaxItems", failLoud("$_internalSchemaMaxItems", "internal operator")),
		queryAtom("$_internalSchemaMaxLength", failLoud("$_internalSchemaMaxLength", "internal operator")),
		queryAtom("$_internalSchemaMinItems", failLoud("$_internalSchemaMinItems", "internal operator")),
		queryAtom("$_internalSchemaMinLength", failLoud("$_internalSchemaMinLength", "internal operator")),
		queryAtom("$_internalSchemaObjectMatch", failLoud("$_internalSchemaObjectMatch", "internal operator")),
		queryAtom("$_internalSchemaType", failLoud("$_internalSchemaType", "internal operator")),
		queryAtom("$_internalSchemaUniqueItems", failLoud("$_internalSchemaUniqueItems", "internal operator")),
	)
}()

var pathlessOpDecls = func() []surface.AtomDecl {
	decls := make([]surface.AtomDecl, 0, len(queryPathlessTreeAtoms)+15)
	// Implemented (internal/query binds a parser) → matcher-tree row.
	for _, name := range queryPathlessTreeAtoms {
		decls = append(decls, queryAtom(name, queryTreeRow(name)))
	}
	// $sampleRate is implemented but non-deterministic (it desugars to a per-document $rand draw), so it
	// carries an EvidenceSampleRate row rather than a byte-exact matcher-tree row — the query-family
	// analogue of $rand's EvidenceExprRand. The rest below are recognized-but-unimplemented (no parser
	// bound → loud Unimplemented on dispatch). Oracle posture probed (as for path ops): client-facing
	// operators carry failLoud; the internal-only $_internalPath, which mongod rejects (code 10065),
	// carries bothReject. $text needs a text index the fixture creates oracle-side; the rest run by scan.
	return append(decls,
		queryAtom("$sampleRate", surface.Row(surface.EvidenceSampleRate, surface.Atom{Name: "$sampleRate"}, "argument")),
		queryAtom("$where", failLoud("$where", "javascript runtime")),
		queryAtom("$text", failLoud("$text", "text search")),
		queryAtom("$jsonSchema", failLoud("$jsonSchema", "schema query")),
		queryAtom("$db", failLoud("$db", "dbref operator")),
		queryAtom("$id", failLoud("$id", "dbref operator")),
		queryAtom("$ref", failLoud("$ref", "dbref operator")),
		queryAtom("$_internalBucketGeoWithin", failLoud("$_internalBucketGeoWithin", "internal operator")),
		queryAtom("$_internalPath", bothReject("$_internalPath", "internal operator")),
		queryAtom("$_internalSchemaAllowedProperties", failLoud("$_internalSchemaAllowedProperties", "internal operator")),
		queryAtom("$_internalSchemaCond", failLoud("$_internalSchemaCond", "internal operator")),
		queryAtom("$_internalSchemaMaxProperties", failLoud("$_internalSchemaMaxProperties", "internal operator")),
		queryAtom("$_internalSchemaMinProperties", failLoud("$_internalSchemaMinProperties", "internal operator")),
		queryAtom("$_internalSchemaRootDocEq", failLoud("$_internalSchemaRootDocEq", "internal operator")),
		queryAtom("$_internalSchemaXor", failLoud("$_internalSchemaXor", "internal operator")),
	)
}()
