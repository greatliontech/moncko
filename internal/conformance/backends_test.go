//go:build conformance

package conformance

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/greatliontech/moncko"
	"github.com/moby/moby/api/types/container"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/mongodb"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// oracleImage pins the oracle by digest — a trust-by-differential design is only as trustworthy as a
// fixed oracle (architecture §0). This is mongo:8.0.23 (public release tag r8.0.23, commit e1c5eb1c),
// so the oracle binary and the readable mongo source are the same version: every behaviour we model is
// grounded in the exact source that built this binary.
const oracleImage = "mongo@sha256:f93b9015613e393b76fdf4fb71f3435ece6a3b46cc56c62c08875ad08442aa4c"

// oracleSeccompProfile denies the rseq syscall (ENOSYS) and allows everything else. mongod 8.0.20+
// carries the SERVER-121912 startup guard, which aborts on Linux kernels ≥6.19 when tcmalloc's per-CPU
// caches are active. Those caches require rseq (restartable sequences); denying the syscall makes
// tcmalloc fall back to its slow path (per-CPU caches inactive), so the guard passes on any kernel.
// This is a memory-allocator performance feature only — results are bit-identical — and disabling it
// AVOIDS the very incompatibility the guard warns about, so the digest-pinned oracle stays a faithful
// anchor. Applied unconditionally so the oracle behaves identically on every host and in CI,
// independent of the host kernel version.
const oracleSeccompProfile = `{"defaultAction":"SCMP_ACT_ALLOW","syscalls":[{"names":["rseq"],"action":"SCMP_ACT_ERRNO","errnoRet":38}]}`

var oracleURI string

// TestMain stands up the oracle once for all conformance tests: a real mongo:8.0.23 (testcontainers,
// digest-pinned), or the server at MONCKO_MONGO_URI if set (override for an already-running oracle).
// It runs only under -tags conformance; the default hermetic suite has no TestMain.
func TestMain(m *testing.M) {
	ctx := context.Background()
	if uri := os.Getenv("MONCKO_MONGO_URI"); uri != "" {
		oracleURI = uri
		os.Exit(m.Run())
	}
	// MONCKO_ORACLE_GLIBC_TUNABLES lets a host with a broken glibc fast-path inject a
	// GLIBC_TUNABLES override into the oracle container. On kernel 7.0.9 glibc's AVX-512
	// string/memcpy routines GP-fault inside mongod (~30s in, SIGSEGV 139); setting
	// glibc.cpu.hwcaps=-AVX512F,-AVX512DQ,-AVX512VL,-AVX512BW steers glibc to its safe
	// variants. That selection is performance-only — results are bit-identical, so the
	// digest-pinned oracle stays a faithful trust anchor (architecture §0). Unset by
	// default, so healthy hosts and CI launch the image pristine.
	opts := []testcontainers.ContainerCustomizer{
		testcontainers.WithHostConfigModifier(func(hc *container.HostConfig) {
			hc.SecurityOpt = append(hc.SecurityOpt, "seccomp="+oracleSeccompProfile)
		}),
	}
	if tun := os.Getenv("MONCKO_ORACLE_GLIBC_TUNABLES"); tun != "" {
		opts = append(opts, testcontainers.WithEnv(map[string]string{"GLIBC_TUNABLES": tun}))
	}
	c, err := mongodb.Run(ctx, oracleImage, opts...)
	if err != nil {
		fmt.Fprintln(os.Stderr, "conformance: cannot start the oracle container:", err)
		os.Exit(1)
	}
	oracleURI, err = c.ConnectionString(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "conformance: oracle connection string:", err)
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
	// Bound server selection so a dead oracle surfaces in seconds, not the 30s default: the differential
	// helpers latch oracleDown on the first such infrastructure error and abort the run with a clear
	// message instead of stacking 30s timeouts into a -timeout hang. moncko is in-process, so only the
	// oracle client can incur this.
	oracle, err := mongo.Connect(options.Client().ApplyURI(oracleURI).SetServerSelectionTimeout(5 * time.Second))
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
