package conformance

import (
	"strings"
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
	"github.com/greatliontech/moncko/internal/surface"
)

// addCommandDifferentialEvidence binds each implemented command's EvidenceCommandDifferential row to the
// differential(s) that exercise its reply. There is no genXOps-style generator mirror for commands (no
// single inspectable generator like genExpr/genFilter), so this is a hand-mapped command→test(s) list; it
// is non-vacuous because a named command differential cannot stop issuing its command. The four cursor/
// diagnostic commands are evidenced by TestDiffCommandReplies; the rest by their existing rapid suites.
func addCommandDifferentialEvidence(m map[string][]string) {
	cite := func(wire, region string, tests ...string) {
		key := evidenceKey(surface.FamilyCommand, wire, region)
		m[key] = append(m[key], tests...)
	}
	cite("aggregate", "pipeline results", "TestDiffAggregateRapid")
	cite("bulkwrite", "bulk write result", "TestDiffBulkWriteRapid")
	cite("update", "write result", "TestDiffUpdateRapid")
	cite("findandmodify", "modify result", "TestDiffFindAndModifyRapid")
	cite("createindexes", "index reply", "TestDiffIndexes", "TestDiffUniqueIndexes")
	cite("getmore", "cursor batch", "TestDiffCommandReplies/getMore")
	cite("killcursors", "kill reply", "TestDiffCommandReplies/killCursors")
	cite("endsessions", "ok reply", "TestDiffCommandReplies/endSessions")
	cite("buildinfo", "version reporting", "TestDiffCommandReplies/buildInfo")
}

// TestCommandSurfaceIsTotal pins §3.1 totality for the command family: every declared command atom carries
// at least one command-atom guarantee row — a reply/outcome row, an errorCode row, a failLoud/bothReject
// row, or an EvidenceCommandDifferential row. Command rows key by a MIX of WIRE names (reply/errorCode/
// differential rows, defaulted from the AtomDecl) and DISPLAY names (failLoud/bothReject rows, e.g.
// serverStatus), while fc.Names() is the wire name (lower-case); since wire == ToLower(display) for every
// command, the comparison lower-cases the row name. The cross-family net is the global
// TestSurfaceFamiliesAreTotal (docs/design/surface.md §8).
func TestCommandSurfaceIsTotal(t *testing.T) {
	fc := catalogue.Commands()
	withRows := map[string]bool{}
	for _, row := range fc.Guarantees() {
		withRows[strings.ToLower(row.Atom.Name)] = true
	}
	for _, name := range fc.Names() {
		if !withRows[name] {
			t.Errorf("command atom %q is declared but carries no guarantee row (bare) — every dispatched command must declare an attributed guarantee (docs/design/surface.md §3.1)", name)
		}
	}
}
