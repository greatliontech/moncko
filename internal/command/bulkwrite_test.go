package command

import (
	"testing"

	"github.com/greatliontech/moncko/internal/store"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func newBulkDispatcher() *Dispatcher {
	return &Dispatcher{
		store:   store.New(bson.NewObjectID, func() value.Timestamp { return value.Timestamp{} }, func() value.Binary { return value.Binary{} }),
		cursors: newCursorRegistry(),
	}
}

// bulkResult is the contract projection of a bulkWrite reply for the hermetic tests.
type bulkResult struct {
	counts map[string]int32
	items  []bson.Raw
}

func runBulk(t *testing.T, d *Dispatcher, ops bson.A, nsInfo bson.A, ordered bool) bulkResult {
	t.Helper()
	cmd := bson.D{
		{Key: "bulkWrite", Value: int32(1)},
		{Key: "ops", Value: ops},
		{Key: "nsInfo", Value: nsInfo},
		{Key: "ordered", Value: ordered},
		{Key: "$db", Value: "admin"},
	}
	reply, err := d.bulkWrite(testRequest(t, cmd))
	if err != nil {
		t.Fatalf("bulkWrite: %v", err)
	}
	raw, err := bson.Marshal(reply)
	if err != nil {
		t.Fatal(err)
	}
	rr := bson.Raw(raw)
	res := bulkResult{counts: map[string]int32{}}
	for _, k := range []string{"nErrors", "nInserted", "nMatched", "nModified", "nUpserted", "nDeleted"} {
		res.counts[k] = rr.Lookup(k).Int32()
	}
	cur, _ := rr.Lookup("cursor").DocumentOK()
	arr, _ := bson.Raw(cur).Lookup("firstBatch").ArrayOK()
	elems, _ := bson.Raw(arr).Elements()
	for _, e := range elems {
		doc, _ := e.Value().DocumentOK()
		res.items = append(res.items, bson.Raw(doc))
	}
	return res
}

func nsInfoOf(ns ...string) bson.A {
	out := bson.A{}
	for _, n := range ns {
		out = append(out, bson.D{{Key: "ns", Value: n}})
	}
	return out
}

func insertOp(nsIdx int32, id int32) bson.D {
	return bson.D{{Key: "insert", Value: nsIdx}, {Key: "document", Value: bson.D{{Key: "_id", Value: id}, {Key: "a", Value: id * 10}}}}
}

func itemInt(item bson.Raw, key string) (int32, bool) {
	rv, err := item.LookupErr(key)
	if err != nil {
		return 0, false
	}
	switch rv.Type {
	case bson.TypeInt32:
		return rv.Int32(), true
	case bson.TypeInt64:
		return int32(rv.Int64()), true
	case bson.TypeDouble:
		return int32(rv.Double()), true
	}
	return 0, true
}

// TestBulkWriteOrderedStopsAtFirstError: an ordered batch stops at the first failing op (a duplicate-key
// insert); an unordered batch runs every op. The summary counts and the per-op items reflect exactly what
// ran, and the ordered run leaves the trailing op unapplied.
func TestBulkWriteOrderedStopsAtFirstError(t *testing.T) {
	nsInfo := nsInfoOf("d.c")
	// ops: insert _id:2 (ok), insert _id:1 (dup of the seed → error), insert _id:3 (ok-or-skipped)
	ops := bson.A{insertOp(0, 2), insertOp(0, 1), insertOp(0, 3)}

	for _, tc := range []struct {
		name        string
		ordered     bool
		wantItems   int
		wantInsert  int32
		wantErrors  int32
		wantThirdID bool // whether _id:3 ended up inserted
	}{
		{"ordered", true, 2, 1, 1, false},
		{"unordered", false, 3, 2, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := newBulkDispatcher()
			if _, werrs := d.store.Insert("d.c", []bson.Raw{mustRaw(t, bson.D{{Key: "_id", Value: int32(1)}})}, true); len(werrs) > 0 {
				t.Fatalf("seed: %v", werrs)
			}
			res := runBulk(t, d, ops, nsInfo, tc.ordered)
			if len(res.items) != tc.wantItems {
				t.Errorf("items = %d, want %d", len(res.items), tc.wantItems)
			}
			if res.counts["nInserted"] != tc.wantInsert {
				t.Errorf("nInserted = %d, want %d", res.counts["nInserted"], tc.wantInsert)
			}
			if res.counts["nErrors"] != tc.wantErrors {
				t.Errorf("nErrors = %d, want %d", res.counts["nErrors"], tc.wantErrors)
			}
			// The failing item (idx 1) is an error item: ok:0 with a code, n:0.
			if ok, _ := itemInt(res.items[1], "ok"); ok != 0 {
				t.Errorf("item[1].ok = %d, want 0 (error item)", ok)
			}
			if _, has := itemInt(res.items[1], "code"); !has {
				t.Error("item[1] (error) has no code")
			}
		})
	}
}

// TestBulkWriteMixedAccounting: a mixed batch (insert/update/upsert/delete) reports each operation's
// outcome in its item and rolls the effects into the right summary counts.
func TestBulkWriteMixedAccounting(t *testing.T) {
	d := newBulkDispatcher()
	for _, id := range []int32{1, 2} {
		if _, werrs := d.store.Insert("d.c", []bson.Raw{mustRaw(t, bson.D{{Key: "_id", Value: id}, {Key: "a", Value: int32(0)}})}, true); len(werrs) > 0 {
			t.Fatalf("seed: %v", werrs)
		}
	}
	ops := bson.A{
		insertOp(0, 5), // insert new _id:5
		bson.D{{Key: "update", Value: int32(0)}, {Key: "filter", Value: bson.D{{Key: "_id", Value: int32(1)}}}, {Key: "updateMods", Value: bson.D{{Key: "$set", Value: bson.D{{Key: "a", Value: int32(9)}}}}}},                               // match+modify _id:1
		bson.D{{Key: "update", Value: int32(0)}, {Key: "filter", Value: bson.D{{Key: "_id", Value: int32(7)}}}, {Key: "updateMods", Value: bson.D{{Key: "$set", Value: bson.D{{Key: "a", Value: int32(1)}}}}}, {Key: "upsert", Value: true}}, // upsert-insert _id:7
		bson.D{{Key: "delete", Value: int32(0)}, {Key: "filter", Value: bson.D{{Key: "_id", Value: int32(2)}}}, {Key: "multi", Value: false}},                                                                                                // delete _id:2
	}
	res := runBulk(t, d, ops, nsInfoOf("d.c"), true)

	want := map[string]int32{"nErrors": 0, "nInserted": 1, "nMatched": 1, "nModified": 1, "nUpserted": 1, "nDeleted": 1}
	for k, v := range want {
		if res.counts[k] != v {
			t.Errorf("%s = %d, want %d", k, res.counts[k], v)
		}
	}
	if len(res.items) != 4 {
		t.Fatalf("items = %d, want 4", len(res.items))
	}
	// The insert item carries n:1, no nModified.
	if n, _ := itemInt(res.items[0], "n"); n != 1 {
		t.Errorf("insert item n = %d, want 1", n)
	}
	if _, has := itemInt(res.items[0], "nModified"); has {
		t.Error("insert item must not carry nModified")
	}
	// The matched update item: n:1, nModified:1.
	if n, _ := itemInt(res.items[1], "n"); n != 1 {
		t.Errorf("update item n = %d, want 1", n)
	}
	if nm, has := itemInt(res.items[1], "nModified"); !has || nm != 1 {
		t.Errorf("update item nModified = %d (has=%v), want 1", nm, has)
	}
	// The upsert item: n:1, nModified:0, and an `upserted` sub-document with _id:7.
	if n, _ := itemInt(res.items[2], "n"); n != 1 {
		t.Errorf("upsert item n = %d, want 1", n)
	}
	if nm, has := itemInt(res.items[2], "nModified"); !has || nm != 0 {
		t.Errorf("upsert item nModified = %d (has=%v), want 0", nm, has)
	}
	if _, err := res.items[2].LookupErr("upserted"); err != nil {
		t.Error("upsert item has no `upserted`")
	}
	// The delete item: n:1 (one document removed).
	if n, _ := itemInt(res.items[3], "n"); n != 1 {
		t.Errorf("delete item n = %d, want 1", n)
	}
}
