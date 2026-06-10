//go:build conformance

package conformance

import (
	"testing"

	"github.com/greatliontech/moncko/internal/bsoncompare"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// partialUniqueSpec is a unique index on `u` that indexes only documents whose `u` is a string — the
// canonical partial-unique shape ({field:{$type:"string"}}, unique). Only string-valued documents
// participate in the uniqueness check.
func partialUniqueSpec() bson.A {
	return bson.A{bD(
		bE("key", bD(bE("u", int32(1)))),
		bE("name", "u_partial"),
		bE("unique", true),
		bE("partialFilterExpression", bD(bE("u", bD(bE("$type", "string"))))),
	)}
}

// TestDiffPartialIndexes: partialFilterExpression parity (ENUMERATED, bounded DDL — index builds churn
// the oracle's WiredTiger files, testing.md §7). It proves the membership semantics of a partial unique
// index — only filter-matching documents are indexed, so only they collide — plus the listIndexes echo
// of partialFilterExpression and the exact depth boundary mongo enforces.
func TestDiffPartialIndexes(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	insertBoth(t, b, coll, []bson.Raw{uDoc(99, "seed")}) // materialize the collection (created=false)
	reset := func() {
		resetIndexes(t, b, coll)
		clearColl(t, b, coll)
	}
	// Each scenario is a Probe sequence over the reused collection: reset() + any bare index/seed setup
	// establishes the fixture, then the compared steps run as Probes via runChecks. findProbe imposes the
	// {_id:1} total sort (I6) the old explicit byID sort supplied.

	// 1. create + listIndexes echoes partialFilterExpression byte-for-byte.
	reset()
	runChecks(t, b, []Check{createIndexesProbe(coll, partialUniqueSpec()), listIndexesProbe(coll)})

	// 1b. echo of a richer filter (multi-operator field + $or + $exists/$type). Partial filters skip
	//     mongo's boolean simplifier (SERVER-81847), so the stored filter is the user BSON verbatim and
	//     listIndexes must echo it faithfully.
	reset()
	richSpec := bson.A{bD(bE("key", bD(bE("a", int32(1)))), bE("name", "a_rich_pfe"),
		bE("partialFilterExpression", bD(
			bE("a", bD(bE("$gt", int32(0)), bE("$lt", int32(100)))),
			bE("$or", bson.A{bD(bE("b", bD(bE("$exists", true)))), bD(bE("c", bD(bE("$type", "string"))))}))))}
	runChecks(t, b, []Check{createIndexesProbe(coll, richSpec), listIndexesProbe(coll)})

	// 2. membership: two MATCHING docs (string u) with the same value collide (11000); duplicate
	//    NON-matching docs (int u) are allowed because they are not in the index; a mixed pair is fine.
	//    Re-establish u_partial first: scenario 1b's reset() dropped it and built the non-unique a_rich_pfe
	//    (keyed on `a`), so without this the uDocs (field `u`) hit no unique index and the assertions below
	//    would be vacuous.
	reset()
	runCreateIndexes(t, b.oracle, coll, partialUniqueSpec())
	runCreateIndexes(t, b.moncko, coll, partialUniqueSpec())
	runChecks(t, b, []Check{
		insertProbe(coll, []bson.Raw{
			uDoc(0, "x"), uDoc(1, "x"), // matching duplicate → the 2nd is a 11000 write error
			uDoc(2, int32(7)), uDoc(3, int32(7)), // non-matching duplicate → both allowed
			uDoc(4, "y"), uDoc(5, int32(7)), // mixed → allowed
		}, false),
		findProbe(coll, bD(), bD(), bsoncompare.ByteExact()),
	})

	// 3. a missing field does not match {$type:"string"} → not indexed → many allowed.
	reset()
	runCreateIndexes(t, b.oracle, coll, partialUniqueSpec())
	runCreateIndexes(t, b.moncko, coll, partialUniqueSpec())
	runChecks(t, b, []Check{insertProbe(coll, []bson.Raw{noUDoc(0), noUDoc(1)}, false)})

	// 4. build over existing data: duplicates among MATCHING docs block the build (11000); duplicates
	//    that exist only among NON-matching docs do not.
	reset()
	insertBoth(t, b, coll, []bson.Raw{uDoc(0, "dup"), uDoc(1, "dup")})
	runChecks(t, b, []Check{createIndexesProbe(coll, partialUniqueSpec())})
	reset()
	insertBoth(t, b, coll, []bson.Raw{uDoc(0, int32(5)), uDoc(1, int32(5))})
	runChecks(t, b, []Check{createIndexesProbe(coll, partialUniqueSpec())})

	// 5. update must respect the partial filter: changing a non-matching doc into a matching duplicate
	//    collides; a non-matching update never does.
	reset()
	runCreateIndexes(t, b.oracle, coll, partialUniqueSpec())
	runCreateIndexes(t, b.moncko, coll, partialUniqueSpec())
	insertBoth(t, b, coll, []bson.Raw{uDoc(0, "taken"), uDoc(1, int32(1))})
	setStmt := func(v any) bson.A {
		return bson.A{bD(bE("q", bD(bE("_id", int32(1)))), bE("u", bD(bE("$set", bD(bE("u", v))))))}
	}
	runChecks(t, b, []Check{
		updateProbe(coll, setStmt("taken")),  // int→"taken" collides
		updateProbe(coll, setStmt(int32(2))), // int→int: not indexed, fine
		findProbe(coll, bD(), bD(), bsoncompare.ByteExact()),
	})

	// 6. filter field distinct from the key field — isolates BOTH sides of the membership gate, which a
	//    key==filter index cannot (there a non-matching doc always differs in the key value too):
	//      _id 1 — a NON-matching CANDIDATE sharing key k=1 with the matching stored _id 0 must be
	//              allowed (it is not indexed). Without the candidate-side gate it would wrongly collide.
	//      _id 5 — a matching CANDIDATE whose only same-key (k=3) stored doc (_id 4) is NON-matching must
	//              be allowed. Without the stored-side gate _id 4 would wrongly block it.
	//      _id 3 — two matching docs with the same key (k=2) still collide (the core uniqueness).
	reset()
	crossSpec := bson.A{bD(
		bE("key", bD(bE("k", int32(1)))), bE("name", "k_partial_flag"),
		bE("unique", true),
		bE("partialFilterExpression", bD(bE("flag", bD(bE("$type", "string"))))))}
	runCreateIndexes(t, b.oracle, coll, crossSpec)
	runCreateIndexes(t, b.moncko, coll, crossSpec)
	runChecks(t, b, []Check{
		insertProbe(coll, []bson.Raw{
			docWithID(0, bE("k", int32(1)), bE("flag", "s")),       // matching → indexed at k=1
			docWithID(1, bE("k", int32(1)), bE("flag", int32(9))),  // non-matching, shares k=1 → allowed (candidate gate)
			docWithID(2, bE("k", int32(2)), bE("flag", "x")),       // matching → indexed at k=2
			docWithID(3, bE("k", int32(2)), bE("flag", "y")),       // matching dup k=2 → 11000 (core uniqueness)
			docWithID(4, bE("k", int32(3)), bE("flag", int32(99))), // non-matching → not indexed
			docWithID(5, bE("k", int32(3)), bE("flag", "w")),       // matching; only same-key stored (_id 4) is non-matching → allowed (stored gate)
		}, false),
		findProbe(coll, bD(), bD(), bsoncompare.ByteExact()),
	})

	// 7. depth boundary: createIndexes accept/reject must match the oracle exactly across the
	//    internalPartialFilterExpressionMaxDepth cap (the leaf {a:1} is a permitted operator, so only
	//    nesting depth can trigger a rejection here).
	for n := 2; n <= 6; n++ {
		reset()
		spec := bson.A{bD(bE("key", bD(bE("a", int32(1)))), bE("name", "a_depth"),
			bE("partialFilterExpression", deepAndFilter(n, bD(bE("a", int32(1))))))}
		runChecks(t, b, []Check{createIndexesProbe(coll, spec)})
	}
}
