package moncko_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/greatliontech/moncko"
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/wire"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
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
	err := cli.Database("test").RunCommand(ctx(t), bson.D{{Key: "find", Value: "c"}}).Err()
	if err == nil {
		t.Fatal("expected an error for an unimplemented command, got nil")
	}
	var ce mongo.CommandError
	if !errors.As(err, &ce) {
		t.Fatalf("expected mongo.CommandError, got %T: %v", err, err)
	}
	if ce.Code == int32(mongoerr.CodeCommandNotFound) {
		t.Errorf("recognized command 'find' returned CommandNotFound; want a distinct not-supported code")
	}
	if ce.Code != int32(mongoerr.CodeCommandNotSupported) {
		t.Errorf("code = %d, want %d (CommandNotSupported)", ce.Code, mongoerr.CodeCommandNotSupported)
	}
}
