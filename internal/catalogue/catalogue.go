package catalogue

import "github.com/greatliontech/moncko/internal/surface"

// Guarantees returns every executable guarantee row the spine declares, across all families: the command
// atoms and their derived option/nested/index rows, the query path/pathless operators, the expression
// operators, and the pipeline stages. It is the single selector by which tests enumerate the surface — the
// catalogue IS the surface (docs/design/surface.md §8), so guarantee enumeration reads from the spine, not
// from a reconstructed union of per-family declarations. The owning family packages bind Exec against these
// same FamilyCatalogues; internal/conformance attaches executable evidence to these rows.
func Guarantees() []surface.Guarantee {
	var rows []surface.Guarantee
	rows = append(rows, Commands().Guarantees()...)
	rows = append(rows, CommandOptionGuarantees()...)
	rows = append(rows, PathOps().Guarantees()...)
	rows = append(rows, PathlessOps().Guarantees()...)
	rows = append(rows, Expressions().Guarantees()...)
	rows = append(rows, Stages().Guarantees()...)
	return rows
}

// failLoud is a parse-time fail-loud guarantee row for a recognized-but-unimplemented atom the oracle
// accepts while moncko returns a loud CommandNotSupported (architecture §0/§6). The oracle's acceptance
// may be client-facing behaviour needing an external engine moncko deliberately does not embed (e.g.
// $where javascript, $text search), or an operator mongod itself implements that moncko has simply not
// built a parser for (e.g. the recognized internal match operators); the contract is the same either way
// — oracle-OK, moncko-115. (Operators mongod ALSO rejects are bothReject, not failLoud.)
func failLoud(name, region string) surface.Guarantee {
	return failLoudAt(name, region, surface.PlacementParseTime, "")
}

// failLoudAt is failLoud with an explicit error placement (e.g. eval-time for a decimal transcendental)
// and an optional issue-doc note explaining why the row is weaker than parity. The atom's family is
// left empty and defaulted from the owning declaration when guarantees are collected.
func failLoudAt(name, region string, placement surface.Placement, issue string) surface.Guarantee {
	g := surface.RowAt(surface.EvidenceFailLoud, surface.Atom{Name: name}, region, surface.CompareOracleOKMonckoUnsupported, placement)
	g.Issue = issue
	return g
}

// bothReject is the guarantee for a recognized-but-unimplemented operator a client cannot meaningfully
// invoke (internal-only): both backends reject it (moncko loud Unimplemented, the oracle with its own code),
// neither silently succeeds. moncko's loud code is pinned; the oracle's is not matched.
func bothReject(name, region string) surface.Guarantee {
	return surface.RowAt(surface.EvidenceBothReject, surface.Atom{Name: name}, region, surface.CompareBothReject, surface.PlacementParseTime)
}
