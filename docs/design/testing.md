# testing — the differential harness (`internal/mongotest`) — shape-sketch / Cut C plan

> **Status: sketch, for discussion → first build.** The capstone of the design phase and the plan for
> **Cut C**. Companion to [`architecture.md`](architecture.md) §5 and the layer sketches. Grounded in
> the **mongo Go driver** (`mongo-driver/v2`), `pgregory.net/rapid`, testcontainers, and the POC's
> conformance pitfall-log (re-derived not ported). Defines the **whole** harness; implementation is
> incremental against it.

## 1. What it is

`internal/mongotest` (test-only, architecture §4): the machinery that **proves** moncko's fidelity by
running the same operations against real `mongo:8.0.23` and against moncko and comparing. It is a
*verification* context — it asserts the spec set, it does not define behaviour (the differential *is*
the spec, architecture §1).

**The payoff of the design detour:** every surface the harness must drive is now mapped, and the
drivable boundary (`wire-command-store.md`) makes the harness the **symmetric two-client
differential** — two `*mongo.Client`s over the *identical* driver, one dialing real mongo, one dialing
moncko's in-process `net.Pipe`. No value-layer-only collapse, no foreclosure.

## 2. Cut C scope — the harness + the minimal vertical it drives (co-built)

The harness can't be symmetric without a server, and the server can't be trusted without the harness —
so Cut C is **both, co-built and mutually verifying** (architecture §7 step 2 merged with the harness):

- **Minimal drivable vertical** (`wire-command-store.md`): the `net.Pipe`+`ContextDialer` transport,
  the handshake (`hello`/`isMaster`), `ping`/`buildInfo`/`endSessions`, **`insert`**, and **`find`**
  (match-all + `sort` + `_id`-equality fast path). This is the smallest moncko a driver can connect to
  and round-trip through.
- **The harness** (this doc) on top, which *is* how that vertical is verified.

`find`+`sort` over inserted values exercises `value.Compare` **through the server** and round-trips
stored bytes — so it **subsumes and replaces** the `numeric_diff_test.go` seed with the real symmetric
differential. Everything else (full `find` filters, `aggregate`, writes, cursors) lands behind this
harness as `query`/`expr`/`pipeline`/`command` are built.

## 3. Backends

Two `*mongo.Client`:
- **moncko** — `options.Client().SetDialer(monckoDialer)` where `monckoDialer.DialContext` returns one
  end of moncko's `net.Pipe` (served in-process). No socket.
- **oracle** — real `mongo:8.0.23`, **testcontainers pinned by image digest** (enforces architecture §0's
  pinned-oracle invariant — a floating tag silently moves the spec), with a `MONCKO_MONGO_URI`
  **override** for an already-running server (fast local iteration). *(This resolves the turn-1 oracle
  fork: testcontainers-digest-pinned by default, env-URI override.)*

## 4. The differential primitive

One parameterized core — architecture §5.1 — everything composes it:

```go
// illustrative
type Case struct {
    Seed    []bson.D                              // inserted into a fresh ns on BOTH backends
    Op      func(*mongo.Client, ns) (any, error) // the operation under test
    Compare CompareMode
}
func Differential(t, Case)  // seed both → run Op on both → compare per CompareMode
```

Fresh namespace per case (or symmetric reset, §7). `Op` is any driver call sequence (find, aggregate,
update, getMore…). The same `Op` runs on both clients; the **only** asymmetry permitted is the dialer.

**Realization (typed core).** [`differential-core.md`](differential-core.md) is the concrete, typed
realization of this primitive (and of §5 and §7): the illustrative `Case`/`Differential` above is a
`move[O]{advance, cmp}` over a per-backend `seqState`, run by `runSeq`/`runChecks`, with the compare
relations as typed builders over the closed `bsoncompare.Spec` (§5). The collapse is **total** (its chunk
5.8) — *every* differential in `internal/mongotest` runs through that core; no test body calls the
`compareResults`/`compareX` oracle directly (it survives only inside the relation builders and its own unit
test). That doc is authoritative for the core's shape; this section is the contract it collapses.

## 5. The compare oracle — the contract-relevant projection (trust-critical)

The POC's hardest lesson, adopted: **compare exactly the contract-relevant projection — no more, no
less.** *No more*: byte-exact everywhere is wrong — server `_id`s, timestamps, error text, the reply
envelope, and even server-*constructed* field order never match and **are not contractual**, so
byte-comparing them manufactures false divergences. *No less*: loose/unordered/numeric-fuzzy
comparison hides real divergences — the one forbidden outcome. Each relaxation is justified by a
**documented non-contract**, never by convenience.

Compare modes (refines `wire-command-store.md` §8 decision #4):
- **`byteExact`** — for the bytes the contract *does* guarantee: **client-sent / passthrough** documents
  (insert→find round-trip; `value` VM byte-fidelity). After envelope strip.
- **`logicalOrdered` / `logicalSet`** — field-order-**insensitive**, array-order-**sensitive**,
  value-exact: for documents containing **server-constructed fields** ($set/upsert/aggregation-computed),
  because mongod itself does not guarantee field order for constructed fields (intricate, version-
  specific — a documented non-contract, not a divergence). Same-type double NaN payload/sign is likewise
  a documented non-contract; finite values, +/-0, and +/-Inf remain byte-exact. Ordered vs set per the
  op's result contract.
- **`boundedDoubleApprox`** — `logicalOrdered` with a relative tolerance only for explicitly named,
  same-type `double` top-level scalar paths whose low bits are a documented non-contract (for example
  libm/transcendental or recurrence rounding differences). It still compares success/failure, document
  count, field presence, BSON type, unlisted finite double paths, non-double values, arrays, and all
  structural properties exactly. Every use must name the low-bit source it is accepting; it is never a
  generic fuzzy mode.
- **`commandOutcome`** — command success/failure parity plus the MongoDB command-error code on failure.
  It deliberately does not compare success reply fields or error text. Row regions name any additional
  command-specific state checks the runner performs (for example post-drop empty collections).
- **`shape`** — per-field structural (type/constraint): for genuinely **generated** values (omitted
  `_id`→ObjectID, `$$NOW`/timestamps) *when generation is the behaviour under test*. Flagged per field;
  never blanket.
- **`errorCode`** — both backends error → compare the **mongo error code** (extracted from the driver's
  `CommandError`/`WriteError`), not the message text (text is non-contractual).
- **`oracleOKMonckoUnsupported`** — the asymmetric fail-loud check: the oracle must succeed on the
  exact command, and moncko must return `CommandNotSupported` (`115`). This is not parity; it proves a
  MongoDB-valid surface is classified as explicitly unimplemented rather than silently succeeding or
  degrading to unknown/malformed. Use small deterministic fixtures unless a constrained valid-shape
  generator is needed for one unsupported family.
- **`property`** — for a **non-deterministic operator under test** (`$rand`, `$sample`), whose value is
  non-deterministic *by contract*: the two backends draw independently and do **not** match each other, so a
  cross-backend equality is meaningless. Instead each backend's outcome must independently satisfy a **named
  property** (a `$rand` result is a `double` in `[0,1)`; a non-folded `$rand` yields ≥2 distinct values over
  many documents; an N-doc `$sample` returns N distinct corpus docs). It is the **one non-equality relation**
  — it asserts the property on **both** backends and compares them to neither — never a relaxation of an
  equality compare (those stay `byteExact`/`logical`). It realizes the "nondeterministic generators … where
  they are under test" case noted below; in the harness it is `propertyCheck` (`differential-core.md` §4.2).
- **envelope strip** (always) — cursor `id`, `$clusterTime`, `operationTime`, `topologyVersion`.

**Never** generic payload normalization or blanket numeric fuzziness (it masks divergences). Inputs are
controlled where possible (supply explicit `_id`; avoid nondeterministic generators except where they are
under test).

## 6. Generators — `rapid`, co-designed with the ASTs

`pgregory.net/rapid` (the win is **shrinking** → minimal repros, not less code). The framework + the
**`genValue`/`genDocument`** seed (full BSON kind set incl. the §2.4 corners) land at Cut C; the AST
generators slot in as their layers build:
- `genExpr` (expr AST), `genFilter` (query AST), `genPipeline` (pipeline AST), `genFindCommand`/
  `genAggregateCommand` (full command shapes).
- Each reads the **operator-declaration facility** metadata (arity/operand-shape/traversal/
  `StageConstraints`) so the generator and the parser **cannot drift** — same source (architecture
  §5.3 / `expr.md` §7). Generators produce well-typed inputs spanning the supported surface **plus
  targeted invalid inputs** for the loud-fail paths.

## 7. Model-based / stateful differential

`rapid`'s state-machine support drives **sequences** (insert/update/delete/find/getMore) against both
backends as a model, comparing after each step — how we earn trust over **stateful** surfaces (cursors,
multi-op writes, write-result counts) that single-shot cases miss. **Symmetric reset** between cases:
the same wire primitive on both backends (`drop` once moncko has it) — never a Go-API side door on one
side (the POC's `conformance-reset-symmetric-drop` hazard); mind container resource limits (repeated
`drop` churns WiredTiger — fall back to `deleteMany` or fewer cases if the container chokes).

## 8. Live vs recorded, and the build-tag gate

- **Live** (testcontainers, digest-pinned) — the **source of truth**; can (re)record the corpus.
- **Recorded corpus** (design target; not landed in the current tree) — keyed by the **image digest**;
  stores `(input, mongo-observation)` pairs; a **hermetic replay** re-runs moncko over those exact
  inputs and compares to the recorded mongo answer. Regenerated on a digest bump or an explicit
  `-record` run.
- **Build-tag** (`//go:build conformance`): the tag turns on the live oracle. Default `go test ./...`
  is **hermetic, no Docker, no skips** — today that means unit + the **no-oracle property tests**
  (value total-order axioms, `Decode∘ToRaw` round-trip — need no oracle). Once the recorded corpus
  lands, its replay joins this default hermetic set.

## 9. Coverage discipline & the methodology rule

- **Grows one assertion-set per operation as it lands**; the scope-ledger meta-test binds the ledger ↔
  the parser dispatch tables ↔ the tests (every parity row has a case; no drift).
- **Methodology (record as a standing rule):** for any behavioural question — *is it observable from
  real mongod?* **Yes → probe and pin it with a differential case** (never assume/recall);
  **No → it is a lib choice, document it** (the loud-error contract, the in-process transport, the
  deterministic clock/OID, natural order, sort tie-break, hello values the driver merely accepts,
  server-constructed field order). Burden of proof: the null hypothesis is *mongod defines it and
  moncko reproduces it across the whole input space*.
- **Total-sort discipline (a hard rule, not a habit):** any differential case that compares result
  *order* must impose a **total** sort — a unique tiebreak, e.g. a trailing `_id: 1` — and *especially*
  must do so whenever the corpus carries an index. mongod does not guarantee order without a sort (it is
  the query plan's order, scan *or* index order — see wire-command-store §6's "Result ordering &
  indexes" invariant), so comparing moncko's insertion order against mongod's plan order would
  manufacture a false divergence on something neither engine guarantees. An *explicit* sort (incl.
  multikey min/max over array fields) **is** contractual and is compared order-sensitively; the tiebreak
  only pins what the sort leaves equal. (The "sort tie-break" lib-choice above is this rule.)

## 10. Spec-first collapse-check
`canonical = architecture §5 + the protocol-fidelity contract; contract = for the supported surface,
moncko's observable results equal real mongo's on the contract-relevant projection; mechanism = a
symmetric dual-backend differential (one driver, two dialers) + the contract-relevant-projection
oracle + rapid generators + live/recorded corpus behind a build tag; collapse-check = the oracle
compares the contract-relevant projection — no more (no false divergence from non-contractual _id/
timestamp/error-text/server-field-order), no less (no loosening that hides a real divergence).`

## 11. Implementation order (define ALL above; build incrementally)
1. Backends (two clients, testcontainers digest-pin + env override) + the minimal server vertical
   (handshake/`ping`/`buildInfo`/`insert`/`find`+`sort`).
2. The differential primitive + the compare oracle (`byteExact`/`logicalSet`/`errorCode` first;
   `shape` when generation is tested) + `genValue`/`genDocument` + the no-oracle property tests.
   This subsumes/retires `numeric_diff_test.go`.
3. The recorded corpus + digest-keying + hermetic replay; the build-tag split.
4. As `query`/`expr`/`pipeline`/`command` land: their `rapid` generators, per-operator assertion sets,
   and the model-based/stateful differential.

## 12. Open questions
1. **`shape`-mode field flagging** — how a case declares which fields are generated/under-test (a path
   set per case); pin when the first generation behaviour is tested.
2. **Corpus format** — the on-disk `(input, observation)` encoding + the digest-key layout; pin when
   step 3 lands.
3. **Build transition** — Cut C is the **first code**; the rhythm shifts from doc-commits to change-set
   commits, each with a brief plan + the adversarial review loop per chunk.

## References
- `mongo-driver/v2` — `options.Client().SetDialer`/`ContextDialer`, `CommandError`/`WriteError` (code extraction).
- `pgregory.net/rapid` — property generators + state machines (shrinking).
- testcontainers-go — `mongo:8.0.23` pinned by digest.
- POC pitfall-log (old repo, re-derive not port): conformance spec (contract-relevant projection,
  conformance-vs-lib-choice methodology) and conformance-reset symmetric-drop note (symmetric reset).
