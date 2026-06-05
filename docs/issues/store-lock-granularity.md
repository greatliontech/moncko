# Explore finer-grained store locking (performance-guided)

Lands: when profiling shows the store's single global RWMutex is a contention bottleneck under a realistic concurrent workload

## Context

`internal/store` serializes every read and write under one `sync.RWMutex` (`Store.mu`).
Correctness-first and deadlock-free. The question raised: should the store go finer —
per-database or per-collection?

## Decision (current): keep the single global RWMutex

Lock granularity here is a **performance** choice, not a parity/correctness one.

mongo's observable concurrency contract (standalone — our oracle config):

- **Single-document writes are atomic** (all-or-nothing, even across embedded fields); a
  concurrent reader never observes a half-applied document.
- **No multi-document atomicity and no snapshot isolation** outside a transaction: a
  multi-document write applies per-document atomically but not as a unit, and a
  multi-document read yields and may interleave with concurrent writes (default `local`
  read concern). Multi-document transactions require a **replica set** — out of scope for
  the standalone oracle.

mongo's database/collection locks are **intent locks** (IS/IX, `lock_manager_defs.h`): IX
is compatible with IX, so they do *not* serialize — real write concurrency is at the
**document level** (WiredTiger MVCC). The DB-level lock is an implementation detail, not a
client contract.

Implications:

- The contract moncko must preserve is single-document atomicity + no Go-level torn
  reads/data races. Global, per-database, and per-collection RWMutex all provide that
  equally.
- A global lock provides *more* isolation than mongo promises (multi-doc ops atomic, every
  read a snapshot). That is never a *wrong* single result — it only hides interleavings,
  and mongo's interleavings are non-deterministic, hence not byte-differentiable. The
  differential is sequential / model-based (architecture.md §5.4), where lock granularity
  is unobservable.
- Going finer now forces a lock-ordering discipline (deadlock avoidance) onto every
  cross-database / global operation: `listDatabases`, `renameCollection` (can move a
  collection across databases), `$lookup`/`$out`/`$merge`, the global cursor registry, and
  the deterministic ID/clock sources. Premature — over-engineering per the Quality bar.

## When/if revisited

- **Trigger:** a concrete contention bottleneck shown by profiling a realistic concurrent
  workload (or a stateful concurrent differential the global lock serializes too coarsely
  to exercise).
- **Target if pursued:** **per-collection** locking (matches WiredTiger's actual
  granularity) is more faithful than per-database. It needs a documented lock-ordering
  rule for cross-collection / cross-database operations and global state.
- **Independent of granularity:** encode the **single-document-atomicity** invariant as a
  stateful/concurrent differential test (hammer one document with concurrent writers +
  readers, assert no torn read). That is the real contract, and it should hold under any
  lock scheme.

## References

- mongo r8.0.23: `src/mongo/db/concurrency/lock_manager_defs.h` (the intent-lock
  compatibility matrix).
- `internal/store/store.go` (`Store.mu`).
- architecture.md §2.1 (correctness-first; "measure only if it ever proves to matter") and
  §5.4 (model-based / stateful differential).
