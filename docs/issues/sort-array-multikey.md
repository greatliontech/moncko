# Sort by an array (multikey) field — min/max-element semantics

Lands: when find/sort over a multikey (array-valued) sort field is implemented to mongod's sort-key rules

## Context

`internal/command/find.go` `sortLess` orders documents by comparing the sort field's value with
`value.Compare` (the canonical BSON total order). That is correct for scalar (and document) sort
fields, but NOT for a field whose value is an **array**.

mongod's sort generates a *sort key* per document: for an array-valued sort field it uses the array's
**minimum** element for an ascending sort and its **maximum** for a descending sort (the multikey sort
rule), and an empty array sorts below objects (closer to the bottom of the order) rather than at the
array type's canonical rank. So moncko and mongod disagree on the order whenever a sort field holds an
array.

## Demonstrated fault

`findAndModify({sort: {a: 1, _id: 1}, update: {}})` over a corpus with `{_id:1, a:[]}` and
`{_id:5, a:{}}`: mongod orders `a:[]` (empty array) BEFORE `a:{}` (empty document) and so modifies
`_id:1`; moncko, comparing the whole field with `value.Compare` (where an empty document outranks an
empty array per the canonical type order), orders `{}` first and modifies `_id:5`. The same divergence
is reachable through `find` with `sort: {a: 1}` over array-valued `a` — this is a `sortLess` bug, not a
findAndModify one. (Surfaced by TestDiffFindAndModifyRapid; not yet covered by a find-sort test because
the ordering/find rapid tests only sort by scalar fields / `_id`.)

## Current behavior

`sortLess` compares the field value directly. `TestDiffFindAndModifyRapid` therefore sorts only by
`_id` (a unique scalar) to stay off this path; the ordering/find rapid tests likewise sort by scalars.

The `$sortArray` expression (`internal/expr/sortarray.go`, `sortArrayKeyVal`) shares this gap for its
by-field form: it extracts a scalar/document key per element via `value.Compare` and does not apply the
multikey min/max rule to an array-valued sort key. `TestDiffSortArrayRapid` therefore keeps the sort-key
field values (`x`/`y`) scalar (whole-value `sortBy: 1/-1` over arbitrary elements is unaffected — it has
no per-field key extraction).

## When resolved

Implement mongod's sort-key generation for array (multikey) fields (min element ascending / max
descending, with the empty-array rule) in `sortLess` (and the analogous rule in `$sortArray`'s
`sortArrayKeyVal`), and add find-sort and `$sortArray` rapid differentials that sort by array-valued
fields. Promote the rationale into `query.md`/`testing.md` and delete this file.

## References

- `internal/command/find.go` (`sortLess`).
- mongo v8.0 `src/mongo/db/sorter` / `SortKeyGenerator` (multikey sort-key rules).
