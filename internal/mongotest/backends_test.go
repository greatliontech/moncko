//go:build conformance

package mongotest

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/greatliontech/moncko"
	"github.com/testcontainers/testcontainers-go/modules/mongodb"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// oracleImage pins the oracle by digest — a trust-by-differential design is only as trustworthy as a
// fixed oracle (architecture §0). This is mongo:8.0.
const oracleImage = "mongo@sha256:b3f7ad203b34c4519d235df0ba63834235f91ba8a9c23be67e22ecc861524173"

var oracleURI string

// TestMain stands up the oracle once for all conformance tests: a real mongo:8.0 (testcontainers,
// digest-pinned), or the server at MONCKO_MONGO_URI if set (override for an already-running oracle).
// It runs only under -tags conformance; the default hermetic suite has no TestMain.
func TestMain(m *testing.M) {
	ctx := context.Background()
	if uri := os.Getenv("MONCKO_MONGO_URI"); uri != "" {
		oracleURI = uri
		os.Exit(m.Run())
	}
	c, err := mongodb.Run(ctx, oracleImage)
	if err != nil {
		fmt.Fprintln(os.Stderr, "mongotest: cannot start the oracle container:", err)
		os.Exit(1)
	}
	oracleURI, err = c.ConnectionString(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "mongotest: oracle connection string:", err)
		os.Exit(1)
	}
	code := m.Run()
	_ = c.Terminate(ctx)
	os.Exit(code)
}

// backends holds a connected oracle (real mongo) and an in-process moncko, reached over the same
// driver — the symmetric two-client differential.
type backends struct {
	oracle *mongo.Client
	moncko *mongo.Client
}

func dialBackends(t *testing.T) *backends {
	t.Helper()
	ctx := context.Background()
	oracle, err := mongo.Connect(options.Client().ApplyURI(oracleURI))
	if err != nil {
		t.Fatalf("connect oracle: %v", err)
	}
	srv := moncko.New()
	mk, err := srv.Client()
	if err != nil {
		t.Fatalf("connect moncko: %v", err)
	}
	t.Cleanup(func() {
		_ = oracle.Disconnect(ctx)
		_ = mk.Disconnect(ctx)
		_ = srv.Close()
	})
	return &backends{oracle: oracle, moncko: mk}
}
