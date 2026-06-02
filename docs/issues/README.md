# Issue docs — tracked follow-ups

Deferrals from the build, each with a `Lands:` trigger (a chunk number, or a condition).
The load-bearing rationale lives in the issue doc until it lands; on resolution the
rationale is promoted inline (into the spec or a kept-current artifact) and the issue file
is deleted (git holds the history). Authoritative docs and production code therefore never
cite an issue doc — only kept-current artifacts.

| Issue | Lands | Summary |
|---|---|---|
| [store-lock-granularity](store-lock-granularity.md) | when profiling shows store-lock contention | Revisit per-collection locking; today one global RWMutex (correctness-first — lock granularity is perf, not parity) |
| [decimal-arithmetic](decimal-arithmetic.md) | when a Decimal128 arithmetic impl is available | $add/$subtract/$multiply/$divide/$mod ($inc/$mul) over Decimal128; deferred (no stdlib decimal128 arithmetic) — decimal operands loud-fail, excluded from the generator |
| [date-arithmetic](date-arithmetic.md) | when $add/$subtract date semantics are implemented | Date arms of $add/$subtract (date±ms, Date−Date); deferred — date operands loud-fail on that path, excluded from the generator |
