//go:build conformance

package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// TestDiffObjectRegions drives the object operators ($mergeObjects/$objectToArray/$arrayToObject) per region
// from the spine (docs/design/surface.md §11.5): the single logicalOrdered "object" region. It replaces the
// deleted TestDiffObjectRapid (reusing genObjectDoc / genObjectSpec) — merge last-wins + missing-skip, {k,v}
// emission with tombstones skipped, key-value reconstruction with last-wins, round-trip, or the
// argument-error code (40390/40400/40386/40391-40398). A leading $sort fixes the stream.
func TestDiffObjectRegions(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	region, ok := regionByName(catalogue.ObjectPartitions()["$mergeObjects"], "object")
	if !ok {
		t.Fatal("object region \"object\" not declared")
	}
	spec := compareSpecForRegion(t, region)
	t.Run("object", func(t *testing.T) {
		rapid.Check(t, func(t *rapid.T) {
			clearColl(t, b, coll)
			n := rapid.IntRange(1, 8).Draw(t, "ndocs")
			docs := make([]bson.Raw, n)
			for i := range docs {
				docs[i] = genObjectDoc(t, i)
			}
			insertBoth(t, b, coll, docs)
			pipeline := bson.A{bD(bE("$sort", bD(bE("_id", 1)))), bD(bE("$project", genObjectSpec(t)))}
			cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
			compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), spec)
		})
	})
}
