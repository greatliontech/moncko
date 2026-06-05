package moncko_test

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/greatliontech/moncko"
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/wire"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// testClient spins an in-process moncko server, connects a driver to it, and registers cleanup.
func testClient(t *testing.T) *mongo.Client {
	t.Helper()
	srv := moncko.New()
	cli, err := srv.Client()
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = cli.Disconnect(ctx)
		_ = srv.Close()
	})
	return cli
}

func ctx(t *testing.T) context.Context {
	t.Helper()
	c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return c
}

// TestConnectAndPing proves the linchpin: a real driver connects to moncko in-process (handshake +
// transport) and Ping round-trips.
func TestConnectAndPing(t *testing.T) {
	cli := testClient(t)
	if err := cli.Ping(ctx(t), nil); err != nil {
		t.Fatalf("ping: %v", err)
	}
}

// TestHelloFields asserts the hello reply carries the field set the driver requires to accept moncko
// as a writable standalone with an overlapping wire-version range.
func TestHelloFields(t *testing.T) {
	cli := testClient(t)
	var reply bson.Raw
	if err := cli.Database("admin").RunCommand(ctx(t), bson.D{{Key: "hello", Value: 1}}).Decode(&reply); err != nil {
		t.Fatalf("hello: %v", err)
	}
	if v := reply.Lookup("maxWireVersion").Int32(); v != int32(wire.MaxWireVersion) {
		t.Errorf("maxWireVersion = %d, want %d", v, wire.MaxWireVersion)
	}
	if v, _ := reply.Lookup("minWireVersion").Int32OK(); v != int32(wire.MinWireVersion) {
		t.Errorf("minWireVersion = %d, want %d", v, wire.MinWireVersion)
	}
	if v, _ := reply.Lookup("isWritablePrimary").BooleanOK(); !v {
		t.Errorf("isWritablePrimary = false, want true")
	}
	if v, _ := reply.Lookup("helloOk").BooleanOK(); !v {
		t.Errorf("helloOk = false, want true")
	}
	if v, _ := reply.Lookup("ok").DoubleOK(); v != 1 {
		t.Errorf("ok = %v, want 1", v)
	}
}

// TestUnknownCommandIsLoud: a command absent from the dispatch table is CommandNotFound (59), never
// a silent {ok:1}.
func TestUnknownCommandIsLoud(t *testing.T) {
	cli := testClient(t)
	err := cli.Database("admin").RunCommand(ctx(t), bson.D{{Key: "totallyBogusCommand", Value: 1}}).Err()
	if err == nil {
		t.Fatal("expected an error for an unknown command, got nil")
	}
	var ce mongo.CommandError
	if !errors.As(err, &ce) {
		t.Fatalf("expected mongo.CommandError, got %T: %v", err, err)
	}
	if ce.Code != int32(mongoerr.CodeCommandNotFound) {
		t.Errorf("code = %d, want %d (CommandNotFound)", ce.Code, mongoerr.CodeCommandNotFound)
	}
}

// TestRecognizedCommandIsUnsupported: a real MongoDB command moncko recognizes but has not yet
// implemented errors loudly and *distinctly* from an unknown command — it must not claim the command
// doesn't exist (which would diverge from mongod), and must not silently succeed.
func TestRecognizedCommandIsUnsupported(t *testing.T) {
	cli := testClient(t)
	// serverStatus is a real MongoDB command moncko recognizes but has not implemented (a diagnostic
	// command outside the data/DDL surface). Any still-unimplemented recognized command works here.
	err := cli.Database("test").RunCommand(ctx(t), bson.D{{Key: "serverStatus", Value: 1}}).Err()
	if err == nil {
		t.Fatal("expected an error for an unimplemented command, got nil")
	}
	var ce mongo.CommandError
	if !errors.As(err, &ce) {
		t.Fatalf("expected mongo.CommandError, got %T: %v", err, err)
	}
	if ce.Code == int32(mongoerr.CodeCommandNotFound) {
		t.Errorf("recognized command returned CommandNotFound; want a distinct not-supported code")
	}
	if ce.Code != int32(mongoerr.CodeCommandNotSupported) {
		t.Errorf("code = %d, want %d (CommandNotSupported)", ce.Code, mongoerr.CodeCommandNotSupported)
	}
}

// TestInsertFindByteFaithful proves the §2.1 invariant: a document round-trips through insert→find
// byte-for-byte (stored bytes == inserted bytes).
func TestInsertFindByteFaithful(t *testing.T) {
	cli := testClient(t)
	doc := bson.D{{Key: "_id", Value: "k"}, {Key: "a", Value: int32(7)}, {Key: "b", Value: "hi"}}
	sent, err := bson.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	db := cli.Database("test")
	if err := db.RunCommand(ctx(t), bson.D{{Key: "insert", Value: "bf"}, {Key: "documents", Value: bson.A{doc}}}).Err(); err != nil {
		t.Fatalf("insert: %v", err)
	}
	var reply bson.Raw
	if err := db.RunCommand(ctx(t), bson.D{{Key: "find", Value: "bf"}}).Decode(&reply); err != nil {
		t.Fatalf("find: %v", err)
	}
	arr := reply.Lookup("cursor", "firstBatch").Array()
	el, err := bson.Raw(arr).IndexErr(0)
	if err != nil {
		t.Fatalf("firstBatch[0]: %v", err)
	}
	got, ok := el.Value().DocumentOK()
	if !ok {
		t.Fatal("firstBatch[0] is not a document")
	}
	if !bytes.Equal(got, sent) {
		t.Errorf("stored bytes != inserted bytes\n got: %x\nsent: %x", got, sent)
	}
}

// TestFindSort: find applies sort via value.Compare.
func TestFindSort(t *testing.T) {
	cli := testClient(t)
	coll := cli.Database("test").Collection("srt")
	_, err := coll.InsertMany(ctx(t), []any{
		bson.D{{Key: "_id", Value: int32(1)}, {Key: "v", Value: int32(3)}},
		bson.D{{Key: "_id", Value: int32(2)}, {Key: "v", Value: int32(1)}},
		bson.D{{Key: "_id", Value: int32(3)}, {Key: "v", Value: int32(2)}},
	})
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	cur, err := coll.Find(ctx(t), bson.D{}, options.Find().SetSort(bson.D{{Key: "v", Value: 1}}))
	if err != nil {
		t.Fatalf("find: %v", err)
	}
	var got []bson.Raw
	if err := cur.All(ctx(t), &got); err != nil {
		t.Fatalf("all: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("got %d docs, want 3", len(got))
	}
	for i, d := range got {
		if v := d.Lookup("v").Int32(); v != int32(i+1) {
			t.Errorf("doc %d v=%d, want %d (ascending)", i, v, i+1)
		}
	}
}

// TestFindCursorGetMore: a batched find returns all documents across getMore round-trips, and Close
// (killCursors) on a live cursor succeeds.
func TestFindCursorGetMore(t *testing.T) {
	cli := testClient(t)
	coll := cli.Database("test").Collection("cur")
	var docs []any
	for i := 0; i < 5; i++ {
		docs = append(docs, bson.D{{Key: "_id", Value: int32(i)}})
	}
	if _, err := coll.InsertMany(ctx(t), docs); err != nil {
		t.Fatalf("insert: %v", err)
	}
	cur, err := coll.Find(ctx(t), bson.D{}, options.Find().SetBatchSize(2).SetSort(bson.D{{Key: "_id", Value: 1}}))
	if err != nil {
		t.Fatalf("find: %v", err)
	}
	var got []bson.Raw
	if err := cur.All(ctx(t), &got); err != nil {
		t.Fatalf("all: %v", err)
	}
	if len(got) != 5 {
		t.Fatalf("got %d docs, want 5 (getMore should fetch all batches)", len(got))
	}
	for i, d := range got {
		if id := d.Lookup("_id").Int32(); id != int32(i) {
			t.Errorf("doc %d _id=%d, want %d", i, id, i)
		}
	}

	// killCursors: a live (unexhausted) cursor closed by the driver must succeed.
	cur2, err := coll.Find(ctx(t), bson.D{}, options.Find().SetBatchSize(2))
	if err != nil {
		t.Fatalf("find: %v", err)
	}
	cur2.Next(ctx(t)) // pull the first batch, leaving the cursor live (id != 0)
	if err := cur2.Close(ctx(t)); err != nil {
		t.Errorf("close (killCursors): %v", err)
	}
}

// TestInsertDuplicateKey: a duplicate _id is a write error with code 11000; the first document
// still inserts (ordered stops after the dup).
func TestInsertDuplicateKey(t *testing.T) {
	cli := testClient(t)
	db := cli.Database("test")
	err := db.RunCommand(ctx(t), bson.D{
		{Key: "insert", Value: "dup"},
		{Key: "documents", Value: bson.A{bson.D{{Key: "_id", Value: int32(1)}}, bson.D{{Key: "_id", Value: int32(1)}}}},
	}).Err()
	if err == nil {
		t.Fatal("expected a duplicate-key error, got nil")
	}
	var we mongo.WriteException
	if !errors.As(err, &we) {
		t.Fatalf("expected mongo.WriteException, got %T: %v", err, err)
	}
	if !we.HasErrorCode(int(mongoerr.CodeDuplicateKey)) {
		t.Errorf("want write error code %d (DuplicateKey), got %v", mongoerr.CodeDuplicateKey, we.WriteErrors)
	}
	cur, err := db.Collection("dup").Find(ctx(t), bson.D{})
	if err != nil {
		t.Fatalf("find: %v", err)
	}
	var got []bson.Raw
	if err := cur.All(ctx(t), &got); err != nil {
		t.Fatalf("all: %v", err)
	}
	if len(got) != 1 {
		t.Errorf("after dup insert, collection has %d docs, want 1 (first inserted)", len(got))
	}
}

// TestFindWithFilter: find applies a filter via the matcher.
func TestFindWithFilter(t *testing.T) {
	cli := testClient(t)
	coll := cli.Database("test").Collection("filt")
	_, err := coll.InsertMany(ctx(t), []any{
		bson.D{{Key: "_id", Value: int32(1)}, {Key: "n", Value: int32(1)}},
		bson.D{{Key: "_id", Value: int32(2)}, {Key: "n", Value: int32(2)}},
		bson.D{{Key: "_id", Value: int32(3)}, {Key: "n", Value: int32(3)}},
	})
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	cur, err := coll.Find(ctx(t),
		bson.D{{Key: "n", Value: bson.D{{Key: "$gte", Value: 2}}}},
		options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}))
	if err != nil {
		t.Fatalf("find: %v", err)
	}
	var got []bson.Raw
	if err := cur.All(ctx(t), &got); err != nil {
		t.Fatalf("all: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d docs, want 2 ($gte 2)", len(got))
	}
	for i, d := range got {
		if n := d.Lookup("n").Int32(); n != int32(i+2) {
			t.Errorf("doc %d n=%d, want %d", i, n, i+2)
		}
	}
}

// TestFindUnimplementedOperatorIsLoud: a recognized-but-unimplemented match operator errors loudly at
// parse (data-independent) — never silently ignored.
func TestFindUnimplementedOperatorIsLoud(t *testing.T) {
	cli := testClient(t)
	err := cli.Database("test").RunCommand(ctx(t), bson.D{
		{Key: "find", Value: "c"},
		{Key: "filter", Value: bson.D{{Key: "a", Value: bson.D{{Key: "$geoWithin", Value: bson.D{}}}}}},
	}).Err()
	if err == nil {
		t.Fatal("expected $geoWithin (unimplemented) to error")
	}
	var ce mongo.CommandError
	if !errors.As(err, &ce) {
		t.Fatalf("expected mongo.CommandError, got %T: %v", err, err)
	}
	if ce.Code != int32(mongoerr.CodeCommandNotSupported) {
		t.Errorf("code = %d, want %d (Unimplemented)", ce.Code, mongoerr.CodeCommandNotSupported)
	}
}

func TestMetaSourceBackedNamesAreLoud(t *testing.T) {
	cli := testClient(t)
	for _, name := range []string{"textScore", "geoNearDistance", "geoNearPoint", "sortKey", "recordId"} {
		t.Run(name, func(t *testing.T) {
			err := cli.Database("test").RunCommand(ctx(t), bson.D{
				{Key: "aggregate", Value: "meta_loud"},
				{Key: "pipeline", Value: bson.A{
					bson.D{{Key: "$project", Value: bson.D{{Key: "m", Value: bson.D{{Key: "$meta", Value: name}}}}}},
				}},
				{Key: "cursor", Value: bson.D{}},
			}).Err()
			if err == nil {
				t.Fatal("expected source-backed $meta to error")
			}
			var ce mongo.CommandError
			if !errors.As(err, &ce) {
				t.Fatalf("expected mongo.CommandError, got %T: %v", err, err)
			}
			if ce.Code != int32(mongoerr.CodeCommandNotSupported) {
				t.Errorf("code = %d, want %d (Unimplemented)", ce.Code, mongoerr.CodeCommandNotSupported)
			}
		})
	}
}

// TestConcurrentInsertFind exercises the store under concurrent connections (the RWMutex invariant);
// run with -race.
func TestConcurrentInsertFind(t *testing.T) {
	cli := testClient(t)
	c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	coll := cli.Database("test").Collection("conc")
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := coll.InsertOne(c, bson.D{{Key: "n", Value: int32(i)}}); err != nil {
				t.Errorf("insert: %v", err)
				return
			}
			cur, err := coll.Find(c, bson.D{})
			if err != nil {
				t.Errorf("find: %v", err)
				return
			}
			var out []bson.Raw
			if err := cur.All(c, &out); err != nil {
				t.Errorf("all: %v", err)
			}
		}(i)
	}
	wg.Wait()
}
