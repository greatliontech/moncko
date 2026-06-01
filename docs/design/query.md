# query — match-expression AST (shape-sketch)

> **Status: sketch, for discussion.** Companion to [`architecture.md`](architecture.md) §3.3 and
> [`expr.md`](expr.md). Grounded in the **mongo v8.0 source** (`src/mongo/db/matcher/`) and
> cross-checked against the POC pitfall-log — **not** a port. Behavioural claims cite `file:line`; the
> differential is the final authority. This layer reuses `expr.md`'s lifecycle and interface
> decisions — this doc records what is **different** in the matcher.

## 1. What this layer is

The query/filter AST: `{a: {$gt: 5}}`, `$and`/`$or`/`$nor`, `$elemMatch`, `$expr`. mongo's home is
`src/mongo/db/matcher/`, base `MatchExpression` (`expression.h:79`). Consumed by `find`/`update`/
`delete` and the pipeline's `$match`.

Dependency: `value ← expr ← query`. `$expr` embeds an `expr.Expr` node (§7), so `query` depends on
`expr`, closing the loop on the AST layer.

The defining difference from `expr`: a match node is **path-based and boolean** — it answers *does
this document match?* (`bool`), not *what value does this compute?*. And array traversal is
**explicit, per-operator, and different from agg field paths** (§5) — the headline corner.

## 2. Lifecycle — same three-op shape, matcher verbs

- **parse = validation** (`MatchExpressionParser`), same principle as `expr.md` §2: structure, arity,
  and unknown-operator are rejected at parse, before any document is examined. The POC's
  `docs/issues/parse-time-query-validation.md` is *the* query lesson — it validated lazily,
  per-document, so a malformed filter over an empty/zero-match collection wrongly returned empty
  instead of erroring. Our parse=validation eliminates that, uniformly across find/update/delete/
  `$match` (one validate-at-parse layer, not a find-only retrofit).
- **`Optimize()`** — per-node fold (and-flatten, single-child collapse, etc.). mongo uses a *static*
  `MatchExpression::optimize(unique_ptr)` driver (`expression.h:318`); that static form is a C++
  **ownership** artifact (the parent owns the child `unique_ptr`, and optimize may replace a node
  wholesale). Under Go's GC a per-node `Optimize() (MatchExpr, error)` returning a possibly-different
  node + caller-reassign is the faithful collapse — **the same A-vs-B resolution as `expr`** (§8).
- **`Matches(doc) → (bool, error)`** (mongo `matches(MatchableDocument*)`, `expression.h:443`); see
  §7 for why `error` is in the signature.

## 3. Parse: implicit `$and` + dual dispatch

`parse()` (`expression_parser.cpp:377`) builds an implicit root `AndMatchExpression`, then for each
top-level field:

- name starts with `$` → **pathless** dispatch via `retrievePathlessParser` (`:391`) — `$and`/`$or`/
  `$nor`/`$expr`/`$text`/`$where`/`$comment`/`$jsonSchema`. Unknown → **`BadValue` "unknown top
  level operator: $x"** (`:419`, with a hint nudging `$not` → `$nor`).
- else it is a **path**; the value is one of:
  - an expression-doc `{$op: …}` → `parseSub` → **path-accepting** dispatch (the *second* table:
    `$gt`/`$in`/`$elemMatch`/`$size`/`$regex`/`$mod`/`$exists`/`$type`/…) (`:431`);
  - a bare regex literal `/x/` → `$regex` (`:444`);
  - any other literal → **`$eq`** `EqualityMatchExpression` (`:452`).
- **Single-child unwrap**: a root `$and` with exactly one child returns that child bare (`:465`), so
  `{a:1}` parses to an `Eq`, not an `And`; `{a:1,b:2}` is an `And` of two.

So architecture §3.2's "dispatch table" is **two** tables here (pathless vs path-accepting) — the
natural shape of mongo's parser, and the scope-ledger / generator hook for `query`.

### Parse-time error codes (→ `mongoerr`)
`BadValue` (2) — unknown top-level operator (`:419`), illegal comparison operand (e.g. `{a:{$gt:/re/}}`,
`parseComparison` `:282`); `FailedToParse` (9); `5729100` — field path too long (`:428`). Context-
specific regex codes (`$regex` 51091 vs `$in` 2) per the POC's `regex-error-code-parity.md`.

## 4. Node taxonomy (mongo's `MatchCategory`, `expression.h:414`)

- **kLeaf** (`expression_leaf.h`) — path predicates: `$eq`/`$lt`/`$lte`/`$gt`/`$gte`
  (`ComparisonMatchExpression`, `:282`), `$regex` (`:550`), `$mod` (`:651`), `$exists` (`:728`),
  `$in` (`:771`), `$type`, `$bitsAll/AnySet/Clear` (`:963`+).
- **kLogical** (`expression_tree.h`) — `$and`/`$or`/`$nor` (`ListOfMatchExpression`, `:57`), `$not`
  (`:268`, single child). No path.
- **kArrayMatching** (`expression_array.h`) — `$elemMatch` object-form (`:89`) and value-form (`:153`)
  — **two distinct nodes** — and `$size` (`:217`).
- **kOther** — `$expr` (§7), `$where`, `$text`.

Go shape: a `MatchExpr` interface; path-bearing nodes (leaf + array) embed a `pathBase` carrying the
`ElementPath` (§5) and implement a per-node `matchesSingleElement(value.Value) (bool, error)`; the
shared `Matches(doc)` resolves the path with the node's traversal mode and ORs over the yielded
elements (mongo's `PathMatchExpression::matches`). Logical nodes implement `Matches` directly.

## 5. The array-traversal corner (the big one)

`ElementPath` (`path.h:46`) carries two behaviors, both defaulting to `kTraverse` (`:90`):

- **`LeafArrayBehavior`** (`:52`): `kTraverse` — match array *elements* **and** the array as a whole
  (default); `kNoTraversal` — the array as a whole only (`$size`); `kTraverseOmitArray` — elements
  only, not the whole array.
- **`NonLeafArrayBehavior`** (`:76`): `kTraverse` — span arrays in intermediate path components
  (default); `kNoTraversal`; `kMatchSubpath`.

So **`{a: 5}` matches `{a:5}`, `{a:[5]}`, and `{a:[1,5,2]}`** — implicit array traversal — and
`{"a.b":1}` traverses when `a` is an array of subdocuments. This is **not** the agg field-path
behavior (`expr.md` §3.1, which maps-and-*collects* into a new array). The *same* dotted path has two
different array semantics depending on whether it is a matcher path or an aggregation field path — a
corner only a cross-layer differential catches. The per-operator behavior table is load-bearing:
`$size` and `$elemMatch` opt out of leaf traversal (they handle the array themselves).

## 6. Comparison is type-bracketed

`ComparisonMatchExpression::matchesSingleElement` (`expression_leaf.cpp:165`): **mongo refuses to
compare elements of different canonical types** — `$gt`/`$lt`/`$gte`/`$lte` match only *within the
same canonical type bracket*, so `{a:{$gt:5}}` does **not** match `{a:"s"}`. MinKey/MaxKey are
special-cased (`:181`). This reuses our existing `value.CanonicalRank` + `value.Compare` directly:
the matcher is "same bracket? then `value.Compare`."

## 7. The `$expr` seam — and why `Matches` returns an error

`ExprMatchExpression` (`expression_expr.h:69`) holds a `boost::intrusive_ptr<Expression>` — an **agg
`expr` node** — `evaluateExpression(doc)` → `Value` (`:89`), and matches iff the result is truthy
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
marker, no free-function driver (mongo's static `optimize` is a C++ ownership artifact, N/A under GC).

## 9. Scope — full parity is the default

Implement the full matcher surface: comparison, logical, element (`$exists`, **`$type` — full
alias/number set**, parity target confirmed), evaluation (`$mod`, `$regex`, `$expr`, `$jsonSchema`),
array (`$elemMatch`, `$size`, `$all`), bitwise.

**Deferrals** (external-engine, loud — `unimplemented`/`opted-partial`):
- **`$where`** — JavaScript predicate (JS runtime).
- **`$text`** — full-text search.
- **geo** — `$near`/`$nearSphere`/`$geoWithin`/`$geoIntersects` (S2 geometry).
- **regex engine** — `$regex` here rides the *same* RE2-vs-PCRE2 fork as `expr`'s `$regexFind*`
  (`expr.md` §9); decided once for both layers.

## 10. Open questions (resolve at build start)

1. **Per-operator `ElementPath` behavior table** — how each operator declares its leaf/non-leaf
   traversal mode (§5). This is the **same cross-operator-metadata fork as `expr.md` §7** (the
   sharing mechanism: generic bases / helpers / declarative spec); resolved once for both layers.
2. **regex-engine fork** (RE2 vs PCRE2) — shared with `expr.md` §9, decided when `$regex*` lands.
3. First verified-parity operator slice to build behind the differential (comparison + logical is the
   natural seed; `$elemMatch`/array semantics next).

## References (mongo v8.0)

- `src/mongo/db/matcher/expression.h` — base `MatchExpression`, `MatchType`, `MatchCategory`, optimize.
- `src/mongo/db/matcher/expression_parser.cpp` — parse loop, dual dispatch, error codes.
- `src/mongo/db/matcher/expression_leaf.{h,cpp}` — comparison/type-bracketing, `$in`/`$regex`/`$mod`/`$exists`.
- `src/mongo/db/matcher/expression_tree.h` — `$and`/`$or`/`$nor`/`$not`.
- `src/mongo/db/matcher/expression_array.h` — `$elemMatch` (object/value), `$size`.
- `src/mongo/db/matcher/path.h` — `ElementPath`, leaf/non-leaf array-traversal behaviors.
- `src/mongo/db/matcher/expression_expr.h` — `$expr` → `expr` AST bridge.
- POC pitfall-log (old repo): `docs/issues/parse-time-query-validation.md`, `regex-error-code-parity.md`.
