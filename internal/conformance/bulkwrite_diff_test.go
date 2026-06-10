//go:build conformance

package conformance

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/greatliontech/moncko/internal/bsoncompare"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"pgregory.net/rapid"
)

// --- bulkWrite: the 8.0 unified write command. The differential drives random mixes of insert/update/
// delete operations over two namespaces, ordered and unordered, and checks (a) the reply summary counts +
// per-operation result items (code, not the message text), and (b) the resulting state of every namespace
// — both by agreement against the oracle. It runs on the admin database (bulkWrite's namespace is ignored;
// the operations target the namespaces named in nsInfo). ---

// runBulkWrite runs a bulkWrite on the admin db, returning the reply, the command-error code, and success.
func runBulkWrite(t failer, c *mongo.Client, cmd bson.D) (bson.Raw, int32, bool) {
	t.Helper()
	guardOracle(t)
	res, err := c.Database("admin").RunCommand(context.Background(), cmd).Raw()
	if err != nil {
		var ce mongo.CommandError
		if errors.As(err, &ce) {
			return nil, ce.Code, false
		}
		fatalOp(t, "bulkWrite", err)
		return nil, 0, false
	}
	return res, 0, true
}

// genBulkOp draws one operation over namespace index 0/1. Inserts pin an _id from a small range (so
// duplicate-key write errors occur against the seed and earlier inserts); upserts pin an _id filter (so an
// inserted document has a deterministic _id, not a synthesized ObjectID).
func genBulkOp(t *rapid.T) bson.D {
	nsIdx := int32(rapid.IntRange(0, 1).Draw(t, "nsidx"))
	switch rapid.IntRange(0, 3).Draw(t, "optype") {
	case 0:
		id := int32(rapid.IntRange(0, 9).Draw(t, "insid"))
		return bD(bE("insert", nsIdx), bE("document", bD(bE("_id", id), bE("a", genConst(t)))))
	case 1:
		return bD(bE("update", nsIdx), bE("filter", genFilter(t, 2)), bE("updateMods", genUpdate(t)),
			bE("multi", rapid.Bool().Draw(t, "umulti")))
	case 2:
		id := int32(rapid.IntRange(0, 12).Draw(t, "upid"))
		return bD(bE("update", nsIdx), bE("filter", bD(bE("_id", id))), bE("updateMods", genUpdate(t)), bE("upsert", true))
	default:
		return bD(bE("delete", nsIdx), bE("filter", genFilter(t, 2)), bE("multi", rapid.Bool().Draw(t, "dmulti")))
	}
}

// TestDiffBulkWriteRapid: random bulkWrite batches must agree with the oracle on the reply (summary counts
// + per-op item outcomes) and on the post-state of every namespace.
func TestDiffBulkWriteRapid(t *testing.T) {
	b := dialBackends(t)
	collA, collB := freshColl(), freshColl()
	defer dropColl(b, collA)
	defer dropColl(b, collB)
	colls := []string{collA, collB}
	nsInfo := bson.A{bD(bE("ns", "d."+collA)), bD(bE("ns", "d."+collB))}

	rapid.Check(t, func(t *rapid.T) {
		for _, coll := range colls {
			clearColl(t, b, coll)
			n := rapid.IntRange(0, 4).Draw(t, "ndocs_"+coll)
			if n > 0 {
				docs := make([]bson.Raw, n)
				for i := range docs {
					docs[i] = genExprDoc(t, i)
				}
				insertBoth(t, b, coll, docs)
			}
		}
		ops := bson.A{}
		for k := rapid.IntRange(1, 5).Draw(t, "nops"); k > 0; k-- {
			ops = append(ops, genBulkOp(t))
		}
		// Occasionally drive a whole-command parse error so its code parity is checked against the oracle:
		// an empty ops array (InvalidLength) or an op whose nsInfo index is out of range (BadValue).
		switch rapid.IntRange(0, 8).Draw(t, "malformed") {
		case 0:
			ops = bson.A{}
		case 1:
			ops = append(ops, bD(bE("insert", int32(9)), bE("document", bD(bE("x", int32(1))))))
		}
		cmd := bD(
			bE("bulkWrite", int32(1)),
			bE("ops", ops),
			bE("nsInfo", nsInfo),
			bE("ordered", rapid.Bool().Draw(t, "ordered")),
			bE("errorsOnly", rapid.IntRange(0, 3).Draw(t, "errorsOnly") == 0),
			bE("cursor", bD(bE("batchSize", int32(1000)))), // force a single firstBatch (cursor id 0)
		)
		oRes, oc, ook := runBulkWrite(t, b.oracle, cmd)
		mRes, mc, mok := runBulkWrite(t, b.moncko, cmd)
		if ook != mok || oc != mc {
			t.Fatalf("bulkWrite success/code differs: ops=%v oracle=(ok=%v,code=%d) moncko=(ok=%v,code=%d)", ops, ook, oc, mok, mc)
		}
		if ook {
			op, mp := projectBulkReply(t, oRes), projectBulkReply(t, mRes)
			if op != mp {
				t.Errorf("bulkWrite reply differs:\n ops=%v\n oracle=%+v\n moncko=%+v", ops, op, mp)
			}
		}
		// The resulting state of every namespace must match the oracle. Documents are compared logically
		// (field order within an upsert-constructed / updated document is not a byte-contract — the
		// standalone update differential compares post-update state logically for the same reason); this
		// verifies each operation applied the right content, while op-by-op field-order byte-stability is
		// the update applier's own contract, pinned by TestDiffUpdateRapid.
		checks := make([]Check, 0, len(colls))
		for _, coll := range colls {
			checks = append(checks, findProbe(coll, bD(), bD(bE("_id", int32(1))), bsoncompare.Logical()))
		}
		runChecks(t, b, checks)
	})
}

// bulkReplyProjection is the contract-relevant projection of a bulkWrite reply: the summary counts and the
// per-operation items (code, not the implementation-specific errmsg text). The cursor id/ns are excluded
// (the id is registry-relative; the ns is the constant admin.$cmd.bulkWrite).
type bulkReplyProjection struct {
	nErrors, nInserted, nMatched, nModified, nUpserted, nDeleted int32
	items                                                        string // rendered item tuples, order-sensitive
}

func projectBulkReply(t failer, raw bson.Raw) bulkReplyProjection {
	t.Helper()
	p := bulkReplyProjection{
		nErrors:   int32Field(raw, "nErrors"),
		nInserted: int32Field(raw, "nInserted"),
		nMatched:  int32Field(raw, "nMatched"),
		nModified: int32Field(raw, "nModified"),
		nUpserted: int32Field(raw, "nUpserted"),
		nDeleted:  int32Field(raw, "nDeleted"),
	}
	cur, ok := raw.Lookup("cursor").DocumentOK()
	if !ok {
		t.Fatalf("bulkWrite reply has no cursor: %s", raw.String())
	}
	arr, _ := bson.Raw(cur).Lookup("firstBatch").ArrayOK()
	elems, _ := bson.Raw(arr).Elements()
	for _, e := range elems {
		item, _ := e.Value().DocumentOK()
		p.items += renderBulkItem(bson.Raw(item)) + ";"
	}
	return p
}

// renderBulkItem renders the contract fields of one reply item: ok, idx, code (on failure), n, nModified
// (updates), and the upserted _id (upserts) — but not errmsg (message text is not contractual).
func renderBulkItem(item bson.Raw) string {
	s := fmt.Sprintf("ok=%v idx=%d n=%d", item.Lookup("ok"), int32Field(item, "idx"), int32Field(item, "n"))
	if c, err := item.LookupErr("code"); err == nil {
		s += fmt.Sprintf(" code=%d", int32OfValue(c))
	}
	if nm, err := item.LookupErr("nModified"); err == nil {
		s += fmt.Sprintf(" nModified=%d", int32OfValue(nm))
	}
	if up, err := item.LookupErr("upserted"); err == nil {
		if upd, ok := up.DocumentOK(); ok {
			s += " upserted._id=" + bson.Raw(upd).Lookup("_id").String()
		}
	}
	return s
}

func int32Field(raw bson.Raw, key string) int32 {
	rv, err := raw.LookupErr(key)
	if err != nil {
		return 0
	}
	return int32OfValue(rv)
}

func int32OfValue(rv bson.RawValue) int32 {
	switch rv.Type {
	case bson.TypeInt32:
		return rv.Int32()
	case bson.TypeInt64:
		return int32(rv.Int64())
	case bson.TypeDouble:
		return int32(rv.Double())
	default:
		return 0
	}
}
