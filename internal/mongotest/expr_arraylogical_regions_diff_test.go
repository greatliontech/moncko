//go:build conformance

package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// runArrayLogicalRegion is the cluster-local run-them-all driver for the array-input logical operators: it
// reads the shared "array" region from the spine and runs one family's corpus+spec generators over both
// backends. Each family below keeps its own named TestDiffXRegions entry point + its own generators (per the
// §11.5 per-family-driver decision); this only deduplicates the identical loop body.
func runArrayLogicalRegion(t *testing.T, lookupAtom, subtest string, genDoc func(*rapid.T, int) bson.Raw, genSpec func(*rapid.T) bson.D) {
	t.Helper()
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	region, ok := regionByName(catalogue.ArrayLogicalPartitions()[lookupAtom], "array")
	if !ok {
		t.Fatal("array-logical region \"array\" not declared")
	}
	spec := compareSpecForRegion(t, region)
	t.Run(subtest, func(t *testing.T) {
		rapid.Check(t, func(t *rapid.T) {
			clearColl(t, b, coll)
			n := rapid.IntRange(1, 8).Draw(t, "ndocs")
			docs := make([]bson.Raw, n)
			for i := range docs {
				docs[i] = genDoc(t, i)
			}
			insertBoth(t, b, coll, docs)
			pipeline := bson.A{bD(bE("$sort", bD(bE("_id", 1)))), bD(bE("$project", genSpec(t)))}
			cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
			compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), spec)
		})
	})
}

// TestDiffArrayAccessorRegions drives the array-accessor operators ($size/$arrayElemAt/$first/$last) per
// region from the spine (docs/design/surface.md §11.5): the single logicalOrdered "array" region. It replaces
// the deleted TestDiffArrayAccessorRapid (reusing genArrayAccessorDoc / genArrayAccessorSpec) — null/missing
// propagation, negative indexing, out-of-range → missing, or the argument-error code (17124/28689/28690/28691).
func TestDiffArrayAccessorRegions(t *testing.T) {
	runArrayLogicalRegion(t, "$size", "array", genArrayAccessorDoc, genArrayAccessorSpec)
}

// TestDiffSetArrayRegions drives $concatArrays/$in/$anyElementTrue/$allElementsTrue per region from the spine
// (§11.5): the same single logicalOrdered "array" region. It replaces the deleted TestDiffSetArrayRapid
// (reusing genSetArrayDoc / genSetArraySpec) — concatenation order, exact-equality membership, element
// truthiness, null/short-circuit propagation, or the argument-error code (28664/40081/17040/17041/16020).
func TestDiffSetArrayRegions(t *testing.T) {
	runArrayLogicalRegion(t, "$concatArrays", "array", genSetArrayDoc, genSetArraySpec)
}
