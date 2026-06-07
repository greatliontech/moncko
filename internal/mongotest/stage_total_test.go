package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
	"github.com/greatliontech/moncko/internal/surface"
)

// addStageDifferentialEvidence binds each implemented stage's EvidenceStageDifferential row to the broad
// differential that exercises its output. Like the command differential evidence, there is no generator
// mirror — it is a hand-mapped stage→test cite list, non-vacuous because each cited test emits the stage's
// spelling (verified: genPipeline emits $match/$limit/$skip/$count; TestDiffAddFieldsRapid emits $addFields
// and $set; TestDiffProjectRapid emits $unset; genReplaceRootStage emits $replaceRoot and $replaceWith; the
// rest have a dedicated TestDiff<Stage> suite).
func addStageDifferentialEvidence(m map[string][]string) {
	cite := func(stage, region string, tests ...string) {
		key := evidenceKey(surface.FamilyStage, stage, region)
		m[key] = append(m[key], tests...)
	}
	const out = "stage output"
	cite("$match", out, "TestDiffAggregateRapid")
	cite("$limit", out, "TestDiffAggregateRapid")
	cite("$skip", out, "TestDiffAggregateRapid")
	cite("$count", out, "TestDiffAggregateRapid")
	cite("$addFields", out, "TestDiffAddFieldsRapid")
	cite("$set", out, "TestDiffAddFieldsRapid")
	cite("$unset", out, "TestDiffProjectRapid")
	cite("$group", out, "TestDiffGroupRapid")
	cite("$unwind", out, "TestDiffUnwindRapid")
	cite("$replaceRoot", out, "TestDiffReplaceRootRapid")
	cite("$replaceWith", out, "TestDiffReplaceRootRapid")
	cite("$unionWith", out, "TestDiffUnionWithRapid")
	cite("$facet", out, "TestDiffFacetRapid")
	cite("$lookup", out, "TestDiffLookupRapid")
	cite("$graphLookup", out, "TestDiffGraphLookupRapid")
	cite("$bucket", out, "TestDiffBucketRapid")
	cite("$bucketAuto", out, "TestDiffBucketAutoRapid")
	cite("$sortByCount", out, "TestDiffSortByCountRapid")
	cite("$redact", out, "TestDiffRedactRapid")
	cite("$documents", out, "TestDiffDocumentsRapid")
	cite("$setWindowFields", out, "TestDiffWindowFields")
	cite("$fill", out, "TestDiffFill")
	cite("$densify", out, "TestDiffDensify")
	cite("$sample", "sample cardinality", "TestDiffSampleRapid")
}

// TestStageSurfaceIsTotal pins §3.1 totality for the stage family: every declared pipeline-stage atom carries
// at least one guarantee row — a parse-error row (implemented stage with declared error cases), an
// EvidenceStageDifferential output row (implemented stage), or a failLoud/bothReject row (unimplemented). A
// bare declared stage has zero rows and fails here. Stage names are uniformly $-prefixed (no wire/display
// split), so no case-normalization is needed. With expr/query/command already total, this is the last family;
// the global TestSurfaceFamiliesAreTotal follows (docs/issues/catalogue-surface-totality.md).
func TestStageSurfaceIsTotal(t *testing.T) {
	fc := catalogue.Stages()
	withRows := map[string]bool{}
	for _, row := range fc.Guarantees() {
		withRows[row.Atom.Name] = true
	}
	for _, name := range fc.Names() {
		if !withRows[name] {
			t.Errorf("stage atom %q is declared but carries no guarantee row (bare) — every dispatched stage must declare an attributed guarantee (docs/design/surface.md §3.1)", name)
		}
	}
}
