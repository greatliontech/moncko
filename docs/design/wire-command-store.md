# wire / command / store — the drivable boundary (shape-sketch)

> **Status: sketch, for discussion.** Companion to [`architecture.md`](architecture.md) §4. Grounded
> in the **mongo r8.0.23 source** (`src/mongo/rpc/`, `src/mongo/db/commands/`, `src/mongo/db/query/`) and
> the **mongo Go driver** (`mongo-driver/v2`), cross-checked against the POC pitfall-log (its
> `wire-codec.md` / `connection-handshake.md` / `commands-cursors.md` are driver-verified
> corner-maps, **re-verified not ported** per D6). The differential is the final authority.
>
> **Definition completeness:** this sketch defines the **whole** surface (every command, the full
> cursor/batching algorithm, the full store write-path) — implementation is incremental against that
> complete definition, never a re-scoped subset.

## 1. What it is — three sub-layers + the harness linchpin

The seam that makes the engine drivable by a MongoDB driver (architecture §4):
- **`wire`** — byte framing + the in-process transport.
- **`command`** — dispatch + per-command wire⇆engine translation + cursor lifecycle.
- **`store`** — in-memory dbs/collections, byte-faithful raw-BSON docs, the single write path.

**The linchpin:** `wire`'s transport is a `ContextDialer` returning one end of a `net.Pipe`, served
per-connection by a goroutine — **no real socket**. So the Cut C differential is two `*mongo.Client`s
over the *identical* driver: one dials real `mongo:8.0.23` (TCP), one dials moncko's pipe. The symmetric
two-client differential is the natural shape once this lands (it dissolves the turn-1 foreclosure
worry).

## 2. The contract — full parity with a `mongo:8.0.23` **standalone**

Our oracle is `mongo:8.0.23` run as a **standalone, no `--auth`** (`docker run mongo:8.0.23`). **That config
defines the surface.** This is the non-arbitrary scope boundary: behaviours a standalone-no-auth
mongod does not perform are *out because the oracle itself does not perform them* (the differential
would fail to even set them up), not because we chose to cap. Full parity, bounded by the oracle.

## 3. `wire` — framing + handshake + transport

**Framing.** 16-byte header (`messageLength, requestID, responseTo, opCode`) + body. Opcodes
(`rpc/message.h:53`): `dbMsg=2013` (OP_MSG, all post-handshake traffic), `dbQuery=2004`/OP_REPLY
(handshake only), `dbCompressed=2012`. OP_MSG (`rpc/op_msg.h`): flag bits `kChecksumPresent` (`:79`),
`kMoreToCome` (`:80`), `kExhaustAllowed`; sections kind-0 (body doc) + kind-1 (document sequence —
the batched `documents`/`updates`/`deletes` arrays of write commands).

**Handshake (driver-verified).** The **first** frame on every connection is a legacy **OP_QUERY
`hello`** → answered with OP_REPLY; every subsequent frame is OP_MSG↔OP_MSG. Hello reply must carry
`ok:1, helloOk:true, isWritablePrimary:true, minWireVersion:0, maxWireVersion:25` (overlap the
driver's `[8,25]`), `maxBsonObjectSize` (16 MiB), `maxMessageSizeBytes` (48 MB), `maxWriteBatchSize`
(100000), `logicalSessionTimeoutMinutes`, `localTime`.

**Transport (moncko-specific, architecture §1).** A `ContextDialer` whose `DialContext` returns one
end of a `net.Pipe`; moncko serves the other end in a per-connection goroutine. The driver's pool and
monitor each dial their own connection. **The serve loop is the single transport chokepoint** — the
one place connection-level fault injection attaches later.

**Faithful narrowing (negotiated-off, not caps).** Advertise no `compression` → never receive
OP_COMPRESSED. Checksum optional/negotiated-off → not produced. Omit `setName`/`hosts`/`msg` →
driver classifies **Standalone**; omit `topologyVersion` → polling monitor (no exhaust, `kExhaustAllowed`
moot).

## 4. The complete command surface (define ALL; implement incrementally)

Command = the **first key** of the OP_MSG body, dispatched through one `handleCommand(ctx, cmd) →
reply` chokepoint (mongo's `CommandRegistry`/`findCommand`, `db/commands.h:1494,1510`). The registry
defines the **whole** standalone surface up front; each command flips from `Planned`→`Implemented`
without redefining the set. Unknown command → loud **`CommandNotFound`**.

**4a. Standalone user commands — full-parity target (the defined set):**
- *Handshake/diagnostic:* `hello`/`isMaster`, `ping`, `buildInfo`, `serverStatus`, `hostInfo`,
  `connectionStatus`, `whatsmyuri`, `getParameter`, `getLog`, `listDatabases`, `dbStats`, `collStats`,
  `dataSize`, `explain`, `validate`.
- *Reads:* `find`, `getMore`, `killCursors`, `count`, `distinct`, `aggregate`, `listCollections`,
  `listIndexes`.
- *Writes:* `insert`, `update`, `delete`, `findAndModify`, `bulkWrite`.
- *DDL:* `create`, `drop`, `dropDatabase`, `createIndexes`, `dropIndexes`, `renameCollection`,
  `collMod`, `convertToCapped`, `reIndex`, `createSearchIndexes`†.
- *Session:* `endSessions`/`killSessions`/`refreshSessions` (single-node no-op acks where the oracle
  treats them so).

**4b. Not in the standalone-oracle surface (faithful N=1 collapse — the oracle rejects them too):**
multi-document transactions (`startTransaction`/`commit`/`abort` — require a replica set), change
streams (`$changeStream`/oplog), all `ReplSet*`/`ConfigSvr*`/`Cluster*`/`Shard*` and internal-cluster
commands. **Authentication** (`saslStart`/`saslContinue`/`authenticate`/`logout`/`createUser`…) is out
because the oracle runs **no `--auth`** and moncko issues **unauthenticated** connections — a matched
oracle posture, not a missing feature. A different oracle config (replica set / `--auth`) would be a
different contract, decided then.

**4c. External-engine deferrals (opted-partial, loud — architecture §6):** the **JavaScript runtime**
(`mapReduce`, `$where`, `$function`, `$accumulator`, `$_internalJsEmit`), **full-text** (`$text`,
text indexes), **geo** (`$near`/`$geo*`, `2dsphere`), **Atlas `$search`/`createSearchIndexes`†**
(external Lucene/`mongot`), **FLE** (`compactStructuredEncryptionData`…). Each loud-fails on contact.

**Implementation order (not a redefinition):** first the connect-and-round-trip vertical that *can't
fail* a driver session — `hello`/`isMaster`, `ping`, `buildInfo` (+ `endSessions` no-op) — then
`insert` and `find`. Everything else lands against the already-defined registry.

### 4d. Argument validation — the no-silent-field seam
Every command-document field is classified so no field is ever silently dropped. This is an
**outcome contract** of five buckets, realized **intrinsically** — each command parses and validates
its own arguments (architecture §3: parsing is validation), so an unknown field surfaces `40415`
because the command's own parser rejects it. It is **not** a separate up-front classification
registry: that bolted-on "second walker" is exactly the POC coupling §3 dissolves. Generic-field
skipping (bucket 1) is the one cross-command concern and may live in a small shared helper;
everything else is owned by the command, where its arguments are read. The five buckets:
1. **generic** (driver bookkeeping: `$db`, `lsid`, `$clusterTime`, `readConcern`, `writeConcern`,
   `maxTimeMS`, `comment`, `apiVersion`…) → accepted (oracle does too);
2. **honored** (the args the command acts on);
3. **ignored-benign** — *only* if ignoring cannot change an observable result;
4. **unsupported** — a field the oracle honors that changes results and we can't replicate faithfully
   (`collation`, `returnKey`, `showRecordId`, command-level `let`…) → **loud error** (the
   trichotomy: refuse, never silently wrong);
5. **unknown** → **`40415 IDLUnknownField`**, exactly as the oracle.

`hint` is the one bucket-3 exception worth calling out: it only selects a query plan, never which
documents match, so ignoring a *resolvable* hint cannot change a result. The single observable effect is
that the oracle rejects a hint that names **no existing index** (`BadValue`); moncko reproduces exactly
that — `validateHint` (`internal/command/hint.go`) resolves the hint against the collection's indexes
(name, key pattern, `{$natural:±1}`, `_id`) and errors only when it resolves to nothing, then ignores it.
The error is command-level for find/count/distinct/aggregate/findAndModify and a per-statement write
error for update/delete.

## 5. Cursors — the full batching algorithm (not single-batch)

A cursor registry maps `cursorId (int64) → cursor state {ns, remaining iterator, batchSize, createdAt}`.
- **`find`/`aggregate`** produce a result iterator, then emit the **first batch**: fill until
  `batchSize` docs (if given) else the default **101 documents** *or* the **16 MiB** message cap,
  whichever first. If the iterator is exhausted by the first batch (or `singleBatch:true`) →
  `cursor.id = 0` (closed inline); else register a non-zero `id`. Modern `find` command `limit` is
  parsed as a non-negative `safeInt64` by mongo 8.0.23 IDL; negative legacy-query limits are not accepted
  here.
  Reply: `{cursor:{id, ns, firstBatch:[…]}, ok:1}` (`db/query/cursor_response.h:169`).
- **`getMore {getMore:id, collection, batchSize?}`** → next batch (fill until `batchSize` else 16 MiB
  cap), `{cursor:{id, ns, nextBatch:[…]}}`; `id=0` when the iterator drains.
- **`killCursors {killCursors, cursors:[ids]}`** → frees them, reports `cursorsKilled`/`cursorsNotFound`.
- **Lifecycle:** idle cursors expire after `logicalSessionTimeoutMinutes` (or are freed on session
  end); a `getMore` on an unknown/expired id → `CursorNotFound (43)`. `tailable`/`awaitData` →
  unsupported-loud (require a capped-collection/oplog model the standalone surface may add later, but
  *defined* as their own behaviour, not silently ignored).

## 6. `store` — data structures, write-path, costs

**Structures.** `Store → map[db]→map[coll]→*collection`. A `collection` holds documents as
**byte-faithful raw BSON** (architecture §2.1 — insert bytes == find bytes; decode-on-demand for
matching/eval) in an **insertion-ordered slice** (natural order) plus an **`_id → slot` index**
(hash) for point lookup and duplicate detection. (Secondary indexes attach here when `createIndexes`
lands; the natural-order slice + `_id` index is the floor.)

**Write path (single chokepoint).**
- `insert`: per doc — generate `_id` (deterministic OID source) if absent; validate `_id` type
  (not array/regex; "the '_id' value cannot be of type X"); dup-key check via the `_id` index →
  `11000 DuplicateKey`; append + index. Cost: O(1) amortized/doc; dup-check O(1).
- `update`: scan to matched set (query AST), apply update (update AST — operator-doc or pipeline
  form), enforce `_id` immutability, conflicting-path rejection (`40`), `multi` semantics, `upsert`.
- `delete`: scan to matched set, remove (`limit:0|1`), reindex slots.
- `findAndModify`: single matched doc, update/remove, return pre/post image.
- Result shapes: `n`, `nModified`, `upserted`, `writeErrors[{index,code,errmsg}]`,
  `writeConcernError` (n/a single-node).
- Cost: `find`/`update`/`delete` scan O(n) with decode-on-demand (only touched fields decoded);
  `_id`-equality fast path uses the index. (Index-aware planning is a later refinement, *defined*
  here as where it slots in.)

**Result ordering & indexes (invariant).** An *unsorted* query returns the natural-order slice
(insertion order). An *explicit* `sort` is the contract: `sortLess` (`internal/pipeline/sort.go`)
reproduces mongod's SortKeyGenerator over the shared key generator (`value.KeyTuples`, the faithful
non-positional `BtreeKeyGenerator`) — an array-valued sort field contributes its MIN element (ascending)
/ MAX (descending), fields sharing one array prefix are *correlated* (the key is a whole tuple drawn
from one array element, not per-field minima), an empty array sorts as undefined (canonical rank 0,
below null) and a missing field as null, and a document whose sort fields reach two *distinct* arrays is
rejected with BadValue, "cannot sort with keys that are parallel arrays" (the same generator and rule
back the unique-index key set in `store`). mongod's *unsorted* order is **not** a contract: it is whatever the
query plan produced — a collection scan *or* an index scan, chosen by a cost model and not even
deterministic across runs. So moncko returning deterministic insertion order is a faithful lib choice,
**not** a divergence — an index never changes *which* documents match, only the unspecified order. The
"index-aware planning" refinement above is therefore *performance only*; it must never be pursued for
result-order parity, because the result set is already index-independent and the unsorted order is
unspecified. (This is the same reason a `hint` is validated then ignored — §4d.) Index *features* that DO
change the result (unique-key rejection; the `min`/`max` index-bound scan) are honored or loud-failed,
never silently ignored.

**moncko-specific (architecture §1):** deterministic **clock** + **ObjectID** sources (reproducible
runs), a `Reset` test hook, and the **command/transport fault hooks**.

## 7. Spec-first collapse-check

`canonical = MongoDB Wire Protocol + Handshake/SDAM + command reference; contract = framed messages,
OP_MSG post-handshake, first-key command dispatch, full cursor/getMore batching, a standalone
single-node server; mechanism = OP_MSG + handshake-only OP_QUERY over an in-process net.Pipe, single
in-memory store; collapse-check = faithful N=1 against the standalone-no-auth oracle — the oracle's
own config bounds the surface (replica-set/txn/sharding/auth absent because the oracle is absent of
them), compression/checksum negotiated-off. Not finer (advertise no capability we don't honor), not
coarser, not foreclosing (replica-set/auth would be a different oracle config + contract, additive).`

## 8. Cut C relationship + generated-value handling (decision #4)

This boundary makes the symmetric two-client differential real. One corner it surfaces:
**server-generated values diverge** between backends — split into (a) **protocol envelope** (cursor
`id`, `$clusterTime`, `operationTime`, `topologyVersion`) and (b) **generated payload** (omitted
`_id`→OID, `$$NOW`/`$currentDate`/`Timestamp()`). **Principle (pin now):** the byte-differential
**never** normalizes payload bytes generically (generic normalization can mask a real divergence —
the one forbidden outcome); instead it **controls inputs** (supply explicit `_id`; avoid
nondeterministic generators except where they are the behaviour under test) and **strips the
envelope** (transport/topology metadata, not under test). Where generation *is* under test, a
per-field **structural compare-mode** asserts shape (type/constraints), flagged explicitly. Mechanism
(the compare-mode plumbing) lands at Cut C; this layer only exposes the deterministic sources.

## 9. Open questions
1. **Decision #4 mechanism** — pin "control + strip + per-field structural mode" at Cut C (principle
   already fixed: no generic payload normalization).
2. **Per-command arg-validation bucketing** — the *registry shape* is defined here; each command's
   exact field classification is filled as that command lands (against the oracle).
3. **`explain`** parity depth — the oracle emits a planner/executor tree moncko has no equivalent for;
   define how much of `explain` is parity vs structurally-stubbed (it is a defined command, not
   skipped).

## References (mongo r8.0.23 + driver)
- `src/mongo/rpc/{message.h,op_msg.h,protocol.h}` — framing, OP_MSG, opcodes.
- `src/mongo/db/commands.h` — `Command`, `CommandRegistry`, `findCommand`.
- `src/mongo/db/query/cursor_response.h` — cursor reply shape.
- `mongo-driver/v2` — `options.ContextDialer`, handshake/`NewServerDescription` field expectations.
- POC corner-maps (old repo, re-verify not port): `docs/specs/{wire-codec,connection-handshake,commands-cursors}.md`, `internal/{wire,server,store}`.
