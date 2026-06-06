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
// compositionally by the genFilter matcher-tree differential (mongotest), with no operand-kind partition
// (the matcher analogue of EvidenceExprTree). The atom's family defaults from the owning declaration
// (query-path or query-pathless) when guarantees are collected.
func queryTreeRow(name string) surface.Guarantee {
	return surface.Row(surface.EvidenceQueryTree, surface.Atom{Name: name}, "matcher tree")
}

// queryPathTreeAtoms are the implemented path operators ({path: {$op: arg}}) — each carries a single
// EvidenceQueryTree row evidenced by the matcher-tree differential. Kept in catalogue declaration order;
// pinned to genFilter's emission by mongotest's TestQueryTreeAtomsAreGenFilterEmitted, so a declared row
// and the generator that evidences it cannot drift.
var queryPathTreeAtoms = []string{
	"$eq", "$gt", "$gte", "$lt", "$lte", "$ne", "$in", "$nin", "$exists", "$not",
	"$size", "$mod", "$type", "$all", "$elemMatch",
	"$bitsAllSet", "$bitsAnySet", "$bitsAllClear", "$bitsAnyClear", "$regex", "$options",
}

// queryPathlessTreeAtoms are the implemented top-level operators ({$op: …}) — the logical combinators
// ($and/$or/$nor), the metadata no-op ($comment → matchAll), and the expression bridge ($expr) — likewise
// matcher-tree-covered.
var queryPathlessTreeAtoms = []string{"$and", "$or", "$nor", "$comment", "$expr"}

// QueryPathTreeAtoms / QueryPathlessTreeAtoms are the spine source of the matcher-tree-covered query
// operators, read by mongotest to bind their evidence to the matcher-tree differential and to pin
// (membership) that genFilter emits each one.
func QueryPathTreeAtoms() []string     { return queryPathTreeAtoms }
func QueryPathlessTreeAtoms() []string { return queryPathlessTreeAtoms }

var pathOpDecls = func() []surface.AtomDecl {
	decls := make([]surface.AtomDecl, 0, len(queryPathTreeAtoms)+25)
	// Implemented (internal/query binds a parser) → matcher-tree row.
	for _, name := range queryPathTreeAtoms {
		decls = append(decls, queryAtom(name, queryTreeRow(name)))
	}
	// Recognized-but-unimplemented (no parser bound → loud Unimplemented on dispatch).
	return append(decls,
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
	)
}()

var pathlessOpDecls = func() []surface.AtomDecl {
	decls := make([]surface.AtomDecl, 0, len(queryPathlessTreeAtoms)+17)
	// Implemented (internal/query binds a parser) → matcher-tree row.
	for _, name := range queryPathlessTreeAtoms {
		decls = append(decls, queryAtom(name, queryTreeRow(name)))
	}
	// Recognized-but-unimplemented (no parser bound → loud Unimplemented on dispatch).
	return append(decls,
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
	)
}()
