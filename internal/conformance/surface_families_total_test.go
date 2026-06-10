package conformance

import (
	"strings"
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
	"github.com/greatliontech/moncko/internal/surface"
)

// TestSurfaceFamiliesAreTotal is the global §3.1 totality net (docs/design/surface.md §3.1/§8): every
// declared atom of every dispatch family carries at least one attributed guarantee row — the converse of
// surface.Bind's binding⊆declaration panic. It subsumes the per-family totality tests; a bare declared atom
// in any family fails here. The command family keys some rows by DISPLAY name (failLoud/bothReject, e.g.
// serverStatus) while its atoms are the WIRE name, so its comparison lower-cases (wire == ToLower(display));
// the operator/stage families key rows by the declared name, so they compare as-is.
func TestSurfaceFamiliesAreTotal(t *testing.T) {
	families := []struct {
		name  string
		fc    surface.FamilyCatalogue
		lower bool
	}{
		{"command", catalogue.Commands(), true},
		{"query-path", catalogue.PathOps(), false},
		{"query-pathless", catalogue.PathlessOps(), false},
		{"expr", catalogue.Expressions(), false},
		{"stage", catalogue.Stages(), false},
	}
	for _, fam := range families {
		norm := func(s string) string {
			if fam.lower {
				return strings.ToLower(s)
			}
			return s
		}
		withRows := map[string]bool{}
		for _, row := range fam.fc.Guarantees() {
			withRows[norm(row.Atom.Name)] = true
		}
		for _, name := range fam.fc.Names() {
			if !withRows[norm(name)] {
				t.Errorf("%s atom %q is declared but carries no guarantee row (bare) — every dispatched atom must declare an attributed guarantee (docs/design/surface.md §3.1)", fam.name, name)
			}
		}
	}
}
