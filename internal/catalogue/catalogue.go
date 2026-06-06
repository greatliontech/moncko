package catalogue

import "github.com/greatliontech/moncko/internal/surface"

// failLoud is a parse-time fail-loud guarantee row for a recognized-but-unimplemented atom whose
// divergence is an opted-partial — behaviour needing an external engine moncko deliberately does not
// embed (architecture §0/§6). The oracle accepts the input; moncko returns a loud CommandNotSupported.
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
