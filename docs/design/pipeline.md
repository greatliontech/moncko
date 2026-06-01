# pipeline — aggregation-stage AST (shape-sketch)

> **Status: sketch, for discussion.** Companion to [`architecture.md`](architecture.md) §3.3 and
> [`expr.md`](expr.md)/[`query.md`](query.md). Grounded in the **mongo v8.0 source**
> (`src/mongo/db/pipeline/`) and cross-checked against the POC pitfall-log — **not** a port.
> Behavioural claims cite `file:line`; the differential is the authority. Per the project directive,
> this defines the **whole** stage surface (every stage, accumulator, window-function, and the
> optimizer); implementation is incremental against that complete definition.

## 1. What it is

The aggregation pipeline: an ordered list of **stages** transforming a stream of documents
(`{aggregate, pipeline:[{$match…},{$group…}], cursor:{}}`). mongo's home is
`src/mongo/db/pipeline/` (`DocumentSource`, `Pipeline`). Dependency: `value ← expr ← query ←
pipeline` — `$match` holds a `query` AST, computed fields/accumulators hold `expr` ASTs, `$sort`/
`$group` keys use `value.Compare`. Consumed by the `aggregate` command (and pipeline-form `update`).

Three sub-registries (each a name→parser dispatch table with metadata — all feeding the one
operator-declaration facility, `expr.md` §7): **stages**, **accumulators** (`$group`/`$bucket`/
`$setWindowFields`), **window functions** (`$setWindowFields`).

## 2. Execution model — a lazy pull stream of `Document`s

`Pipeline` is a `std::list<DocumentSource>` (`pipeline.h:114,116`), `stitch()`ed so each stage's
source is its predecessor (`:480`). `Pipeline::getNext()` (`:406`) pulls the **tail** stage; each
stage's `doGetNext()` pulls its child, transforms, and returns a `GetNextResult`
(`document_source.h:225`) with one of three states (`:227`): **`kAdvanced`** (a document),
**`kEOF`** (done), **`kPauseExecution`** (nothing yet, propagate without work). Pull, not push;
lazy; one document in flight per stage except where a stage must buffer (`$sort`, `$group`).

**Why `Document`, not `bson.Raw` (the tombstone reason).** Stages pass `value.Document`s, which carry
**tombstones** — a field set to Missing keeps its ordered slot, omitted only at serialization. This is
the fidelity `bson.Raw` structurally cannot give and closes the POC's `agg-missing-field-tombstone`
issue: `{$set:{a:"$$REMOVE"}}` then re-adding `a` later reserves the original position. `ToRaw` drops
tombstones at the cursor edge (already implemented in `value`).

## 3. Stage lifecycle — parse / optimize / constraints / getNext

- **parse** — `REGISTER_DOCUMENT_SOURCE(key, liteParser, fullParser, allowedWithApiStrict)`
  (`document_source.h:117`). Note **two** parsers: a **liteParser** (cheap — involved namespaces,
  allowedness, no full build, used for auth/validation/routing) and the **fullParser**. Parse =
  validation, as in `expr`/`query`. Computed fields run `expr.Optimize` at parse → **constant errors
  surface at parse-time** (the parity reason `{$project:{x:{$add:[1,"s"]}}}` errors on an empty
  collection).
- **`constraints()` → `StageConstraints`** (`document_source.h:411`) — the placement/requirements
  contract: `PositionRequirement` (kFirst: `$documents`/`$collStats`/`$indexStats`/`$changeStream`;
  kLast: `$out`/`$merge`; kCustom), `DiskUseRequirement` (spilling — `$group`/`$sort`),
  `FacetRequirement` (legal inside `$facet`?), `HostType`/`Transaction`/`Lookup`/`Union`/
  `ChangeStream` requirements. `Pipeline::validateCommon()` (`:531`) enforces placement (e.g. `$out`
  not last → error). This is the *stage* analog of expr-arity / query-traversal metadata — same
  operator-declaration facility.
- **`optimizeAt()`/`doOptimizeAt()`** (`document_source.h:634`) — per-stage optimizer hook (§6).
- **`getDependencies()`** — field-dependency analysis (projection pushdown, `$meta` validation).
- **`doGetNext()`** — the execution hook (§2).

## 4. The complete stage surface (define ALL; classify; implement incrementally)

**4a. Data stages — full-parity target:**
`$match` (→query), `$project`/`$addFields`/`$set`/`$unset` (→expr + projection), `$replaceRoot`/
`$replaceWith`, `$redact`, `$sort`/`$sortByCount` (→`value.Compare`, multi-key + `_id` tiebreak),
`$limit`, `$skip`, `$count`, `$sample`, `$group` (§5), `$bucket`/`$bucketAuto`, `$unwind`,
`$lookup`/`$graphLookup` (§7 sub-pipelines), `$facet`, `$unionWith`, `$documents`, `$densify`,
`$fill`, `$setWindowFields` (§5), `$out`/`$merge` (§8 write stages).

**4b. Diagnostic/catalog stages — parity where derivable, else structurally-stubbed or loud (defined,
not skipped):** `$collStats`, `$indexStats`, `$listCatalog`, `$listSessions`/`$listLocalSessions`,
`$planCacheStats` (no plan cache → loud/stub), `$currentOp`, `$operationMetrics`, `$queryStats`,
`$querySettings`, `$listSampledQueries`. These emit server-internal state; each gets an explicit
verdict (derive vs stub vs loud), never a silent `{}`.

**4c. Not in the standalone-oracle surface (N=1 collapse — the oracle rejects them too):**
`$changeStream`/`$changeStreamSplitLargeEvent` (replica-set oplog), `$shardedDataDistribution`,
`$listClusterCatalog` (sharding/cluster).

**4d. External-engine deferrals (opted-partial, loud):** `$search`/`$searchBeta`/`$searchMeta`/
`$vectorSearch`/`$rankFusion`/`$listSearchIndexes` (Atlas Search / `mongot`), `$geoNear` (geo/S2).
JS-backed reductions (`$accumulator`, `$function` in computed fields) ride the `expr` JS deferral.

**4e. Internal/test stages:** `$_internal*`, `$setMetadata`, `$setVariableFromSubPipeline`, `$queue`,
`foo`/`key` — internal plumbing, not user-facing; defined as internal (loud if a user sends them).

**Implementation order (not redefinition):** the natural seed is `$match`/`$project`/`$addFields`/
`$sort`/`$limit`/`$skip`/`$count` (single-collection reshape over the existing query+expr+value), then
`$group`+accumulators, then `$unwind`, then the sub-pipeline family (`$lookup`/`$facet`/`$unionWith`),
then `$out`/`$merge`, then `$setWindowFields`/`$bucket`/`$densify`/`$fill`.

## 5. Accumulators & window functions (sub-registries, define ALL)

**Accumulators** (`$group`/`$bucket`/`$bucketAuto`/`$setWindowFields`; also exposable as expr via
`ExpressionFromAccumulator`): `$sum`, `$avg`, `$min`, `$max`, `$first`, `$last`, `$push`, `$addToSet`,
`$mergeObjects`, `$stdDevPop`, `$stdDevSamp`, `$count`, `$top`/`$topN`, `$bottom`/`$bottomN`,
`$firstN`/`$lastN`/`$minN`/`$maxN`, `$median`/`$percentile`. `$accumulator` (JS) — deferred.
Grouping uses `value.Compare`/`Equal` on the `_id` key (canonical order).

**Window functions** (`$setWindowFields`): the accumulators above plus `$derivative`, `$integral`,
`$shift`, `$linearFill`, `$expMovingAvg`, `$rank`/`$denseRank`/`$documentNumber`,
`$covariancePop`/`$covarianceSamp`, with `documents`/`range` window bounds. Define the full set;
implement incrementally.

## 6. The optimizer — define fully; parity-critical vs result-preserving

`Pipeline::optimizePipeline()` (`pipeline.h:359`) runs each stage's `optimizeAt` so a stage can
rewrite itself + neighbours. The rewrite catalog (define all): `$match` pushdown past
reshape/`$project` when independent; `$sort`+`$limit` → bounded top-k; adjacent `$limit`/`$skip`
coalescing and `$skip` swaps; `$match` pushdown into `$lookup`; redundant-stage elimination;
per-stage constant-fold (via `expr.Optimize`).

**Parity split (the key insight):** rewrites are mostly **result-preserving**, so an *unoptimized*
moncko yields identical **results** to optimized mongo — the reordering/coalescing optimizer is a
**performance** concern, addable later without affecting result parity. The **parity-critical** part
is **constant-folding** (via `expr`/`query` `Optimize`, run at stage parse), which changes observable
**error-timing** (a constant error surfaces over an empty collection). That is already covered by the
node-level `Optimize` we defined — so result/error parity does **not** wait on the reordering
optimizer. (POC note, verified: mongod does **not** coalesce consecutive `$addFields`/`$set` —
`DocumentSourceSingleDocumentTransformation::doOptimizeAt` only swaps a following `$skip` — so don't
invent that coalescing.)

## 7. Sub-pipelines

`$lookup`/`$graphLookup`/`$unionWith`/`$facet` embed child `Pipeline`s (`Pipeline::parseFacetPipeline`
`pipeline.h:160`), parsed/optimized/executed recursively. `$facet` runs N sub-pipelines over the same
input stream and merges to one document (with `FacetRequirement` limiting which stages may appear
inside). `$lookup` correlates via `localField`/`foreignField` or a `let`+sub-pipeline; `$graphLookup`
does recursive traversal. All reuse this layer recursively — no new model.

## 8. Write stages

`$out` (replace a collection) and `$merge` (upsert/merge into a collection) are the pipeline's write
path — `PositionRequirement::kLast`, single-node in-scope (parity). They funnel through the `store`
single write path (`wire-command-store.md` §6), honoring `_id`/dup-key/merge semantics.

## 9. Spec-first collapse-check & scope

`canonical = MongoDB aggregation reference + DocumentSource/Pipeline model; contract = an ordered
pull-stream of Documents, stages with parse=validate + placement constraints + per-stage optimize,
sub-pipeline recursion; mechanism = a Go DocumentSource interface (getNext/optimize/constraints) over
value.Document, three sub-registries; collapse-check = faithful N=1 against the standalone oracle —
$changeStream/sharding stages out because the oracle is, Atlas-search/geo/JS deferred (external
engine), reorder-optimizer is perf not parity. Not finer/coarser; not foreclosing (a replica-set
oracle would add change-streams additively).`

Scope: full parity for the standalone data + (derivable) diagnostic stages, all accumulators and
window functions; deferrals are external-engine only (§4c/§4d).

## 10. The operator-declaration facility now spans four registries
`expr` operators (arity/operand shape), `query` operators (+ traversal mode), `pipeline` stages
(+ `StageConstraints`), and accumulators/window-functions. This reinforces `expr.md` §7's
*one shared facility* — start concrete, extract the declarative spec once the metadata across all four
proves the duplication.

## 11. Open questions
1. **Diagnostic-stage verdicts** (§4b) — per-stage decide derive/stub/loud (`$collStats` counts are
   derivable; `$planCacheStats`/`$queryStats` have no moncko equivalent → loud). Defined as a set;
   each verdict pinned when the stage lands.
2. **`$out`/`$merge` atomicity** — mongod's `$out` is rename-based/atomic-ish; define moncko's
   single-node equivalent (full-collection replace) and its observable semantics.
3. First stage slice — `$match`/`$project`/`$sort`/`$limit`/`$skip`/`$count` is the natural seed
   (reuses query+expr+value); confirm.

## References (mongo v8.0)
- `src/mongo/db/pipeline/document_source.h` — `DocumentSource`, `GetNextResult`, registration, `StageConstraints`, `optimizeAt`.
- `src/mongo/db/pipeline/pipeline.{h,cpp}` — `Pipeline`, `SourceContainer`, `optimizePipeline`, `stitch`, `validateCommon`.
- `src/mongo/db/pipeline/document_source_*.{h,cpp}` — the individual stages.
- `src/mongo/db/pipeline/accumulator*.{h,cpp}`, `window_function/` — accumulator & window-function registries.
- POC pitfall-log (old repo): `docs/issues/agg-missing-field-tombstone.md`, `parse-time-query-validation.md` (#3 coalescing misdiagnosis).
