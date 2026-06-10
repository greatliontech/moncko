# query — match-expression AST (shape-sketch)

> **Status: sketch, for discussion.** Companion to [`architecture.md`](architecture.md) §3.3 and
> [`expr.md`](expr.md). Grounded in the observable behavior of **MongoDB 8.0**'s matcher and
> verified by the differential. Behavioural claims are anchored to MongoDB 8.0; the
> differential is the final authority. This layer reuses `expr.md`'s lifecycle and interface
> decisions — this doc records what is **different** in the matcher.

## 1. What this layer is

The query/filter AST: `{a: {$gt: 5}}`, `$and`/`$or`/`$nor`, `$elemMatch`, `$expr`. This is the
matcher subsystem of **MongoDB 8.0**, whose nodes derive from a base `MatchExpression`. Consumed by
`find`/`update`/`delete` and the pipeline's `$match`.

Dependency: `value ← expr ← query`. `$expr` embeds an `expr.Expr` node (§7), so `query` depends on
`expr`, closing the loop on the AST layer.

The defining difference from `expr`: a match node is **path-based and boolean** — it answers *does
this document match?* (`bool`), not *what value does this compute?*. And array traversal is
**explicit, per-operator, and different from agg field paths** (§5) — the headline corner.

## 2. Lifecycle — same three-op shape, matcher verbs

- **parse = validation** (`MatchExpressionParser`), same principle as `expr.md` §2: structure, arity,
  and unknown-operator are rejected at parse, before any document is examined. A malformed filter over
  an empty or zero-match collection still errors before matching starts. This applies uniformly across
  find/update/delete/`$match`.
- **`Optimize()`** — per-node fold (and-flatten, single-child collapse, etc.). MongoDB 8.0 uses a *static*
  `MatchExpression::optimize(unique_ptr)` driver; that static form is a C++
  **ownership** artifact (the parent owns the child `unique_ptr`, and optimize may replace a node
  wholesale). Under Go's GC a per-node `Optimize() (MatchExpr, error)` returning a possibly-different
  node + caller-reassign is the faithful collapse — **the same A-vs-B resolution as `expr`** (§8).
- **`Matches(doc) → (bool, error)`** (MongoDB 8.0's `matches(MatchableDocument*)`); see
  §7 for why `error` is in the signature.

## 3. Parse: implicit `$and` + dual dispatch

MongoDB 8.0 builds an implicit root `AndMatchExpression`, then for each
top-level field:

- name starts with `$` → **pathless** dispatch — `$and`/`$or`/
  `$nor`/`$expr`/`$text`/`$where`/`$comment`/`$jsonSchema`. Unknown → **`BadValue` "unknown top
  level operator: $x"** (with a hint nudging `$not` → `$nor`).
- else it is a **path**; the value is one of:
  - an expression-doc `{$op: …}` → **path-accepting** dispatch (the *second* table:
    `$gt`/`$in`/`$elemMatch`/`$size`/`$regex`/`$mod`/`$exists`/`$type`/…);
  - a bare regex literal `/x/` → `$regex`;
  - any other literal → **`$eq`** `EqualityMatchExpression`.
- **Single-child unwrap**: a root `$and` with exactly one child returns that child bare, so
  `{a:1}` parses to an `Eq`, not an `And`; `{a:1,b:2}` is an `And` of two.

So architecture §3.2's "dispatch table" is **two** tables here (pathless vs path-accepting) — the
natural shape of MongoDB 8.0's parser, and the scope-ledger / generator hook for `query`.

### Parse-time error codes (→ `mongoerr`)
`BadValue` (2) — unknown top-level operator, illegal comparison operand (e.g. `{a:{$gt:/re/}}`);
`FailedToParse` (9); `5729100` — field path too long. Context-
specific regex codes (`$regex` 51091 vs `$in` 2) are verified against MongoDB.

## 4. Node taxonomy (MongoDB 8.0's `MatchCategory`)

- **kLeaf** — path predicates: `$eq`/`$lt`/`$lte`/`$gt`/`$gte`
  (`ComparisonMatchExpression`), `$regex`, `$mod`, `$exists`,
  `$in`, `$type`, `$bitsAll/AnySet/Clear`.
- **kLogical** — `$and`/`$or`/`$nor` (`ListOfMatchExpression`), `$not`
  (single child). No path.
- **kArrayMatching** — `$elemMatch` object-form and value-form
  — **two distinct nodes** — and `$size`.
- **kOther** — `$expr` (§7), `$where`, `$text`.

Go shape: a `MatchExpr` interface; path-bearing nodes (leaf + array) embed a `pathBase` carrying the
`ElementPath` (§5) and implement a per-node `matchesSingleElement(value.Value) (bool, error)`; the
shared `Matches(doc)` resolves the path with the node's traversal mode and ORs over the yielded
elements (MongoDB 8.0's `PathMatchExpression::matches`). Logical nodes implement `Matches` directly.

## 5. The array-traversal corner (the big one)

In MongoDB 8.0 an `ElementPath` carries two behaviors, both defaulting to `kTraverse`:

- **`LeafArrayBehavior`**: `kTraverse` — match array *elements* **and** the array as a whole
  (default); `kNoTraversal` — the array as a whole only (`$size`); `kTraverseOmitArray` — elements
  only, not the whole array.
- **`NonLeafArrayBehavior`**: `kTraverse` — span arrays in intermediate path components
  (default); `kNoTraversal`; `kMatchSubpath`.

So **`{a: 5}` matches `{a:5}`, `{a:[5]}`, and `{a:[1,5,2]}`** — implicit array traversal — and
`{"a.b":1}` traverses when `a` is an array of subdocuments. This is **not** the agg field-path
behavior (`expr.md` §3.1, which maps-and-*collects* into a new array). The *same* dotted path has two
different array semantics depending on whether it is a matcher path or an aggregation field path — a
corner only a cross-layer differential catches. The per-operator behavior table is load-bearing:
`$size` and `$elemMatch` opt out of leaf traversal (they handle the array themselves).

## 6. Comparison is type-bracketed

Comparison match in MongoDB 8.0: **the server refuses to
compare elements of different canonical types** — `$gt`/`$lt`/`$gte`/`$lte` match only *within the
same canonical type bracket*, so `{a:{$gt:5}}` does **not** match `{a:"s"}`. MinKey/MaxKey are
special-cased. This reuses our existing `value.CanonicalRank` + `value.Compare` directly:
the matcher is "same bracket? then `value.Compare`."

## 7. The `$expr` seam — and why `Matches` returns an error

In MongoDB 8.0, `ExprMatchExpression` holds a pointer to an **agg
`expr` node** — it evaluates the expression against the document → `Value`, and matches iff the result is truthy
(coerce-to-bool). So `$expr` is a thin `kOther` wrapper around an `expr.Expr`.

`$expr` is the matcher's one **runtime-error** source: an embedded expression can fail per-document
(e.g. a type error reachable only for some documents). Parse=validation catches structure up front,
but value errors are genuinely per-document. **Resolved: `Matches(*value.Document) (bool, error)`** —
the `error` carries `$expr` (and any future runtime) failures; the vast majority of nodes never
return one.

## 8. Interface (consistent with `expr` decision B)

```go
type MatchExpr interface {
    Matches(*value.Document) (bool, error) // boolean predicate; error carries $expr runtime failures
    Optimize() (MatchExpr, error)          // per-node fold; default on the shared base
    isMatchExpr()                          // seals the interface to package query (cf. value / expr)
}
// path-bearing nodes additionally implement: matchesSingleElement(value.Value) (bool, error)
```

Same A-vs-B resolution as `expr.md` §8: behaviour as exported methods, sealed by an unexported
marker, no free-function driver (MongoDB 8.0's static `optimize` is a C++ ownership artifact, N/A under GC).

## 9. Scope — full parity is the default

Implement the full matcher surface: comparison, logical, element (`$exists`, **`$type` — full
alias/number set**, parity target confirmed), evaluation (`$mod`, `$regex`, `$expr`, `$jsonSchema`),
array (`$elemMatch`, `$size`, `$all`), bitwise.

**Deferrals** (external-engine, loud — `unimplemented`/`opted-partial`):
- **`$where`** — JavaScript predicate (JS runtime).
- **`$text`** — full-text search.
- **geo** — `$near`/`$nearSphere`/`$geoWithin`/`$geoIntersects` (S2 geometry).

**Regex: RE2 (resolved, architecture.md §6).** `$regex` uses Go's stdlib `regexp` (RE2); PCRE-only
constructs — backreferences, lookaround, the `x` flag — are an accepted opted-partial and loud-fail.

## 10. Open questions (resolve at build start)

1. First verified-parity operator slice to build behind the differential (comparison + logical is the
   natural seed; `$elemMatch`/array semantics next).

*(Resolved: the per-operator `ElementPath`/metadata **declaration mechanism** is the same fork as
`expr.md` §7 — deferred-with-principle: one facility shared by `expr`+`query`, start concrete,
extract a declarative spec only when several real operators prove it.)*

## References (MongoDB 8.0)

- Base `MatchExpression` — `MatchType`, `MatchCategory`, optimize.
- Match-expression parser — parse loop, dual dispatch, error codes.
- Leaf expressions — comparison/type-bracketing, `$in`/`$regex`/`$mod`/`$exists`.
- Tree expressions — `$and`/`$or`/`$nor`/`$not`.
- Array expressions — `$elemMatch` (object/value), `$size`.
- `ElementPath` — leaf/non-leaf array-traversal behaviors.
- `$expr` → `expr` AST bridge.
