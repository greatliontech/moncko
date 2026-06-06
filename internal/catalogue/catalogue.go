package catalogue

import "github.com/greatliontech/moncko/internal/surface"

// failLoud is a fail-loud guarantee row for a recognized-but-unimplemented atom whose divergence is an
// opted-partial — behaviour needing an external engine moncko deliberately does not embed (architecture
// §0/§6). The oracle accepts the input; moncko returns a loud CommandNotSupported. The atom's family is
// left empty here and defaulted from the owning declaration when guarantees are collected.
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
