# Unique index over an array (multikey) field

**Lands:** when a unique index over an array-valued field is exercised

## Problem

A unique index on a field that holds an **array** is a *multikey* index: mongod generates one index
key per array element, and uniqueness is enforced across **all** of them — two documents collide if
they share *any* element (and a document with a repeated element within its own array is itself a
duplicate-key error at insert, depending on version). moncko's `indexKeyTuple`
(`internal/store/store.go`) takes an array field value as a **single** key (the whole array compared
by `value.Compare`), so it enforces uniqueness on the array-as-a-whole rather than element-wise.

This is the same family as find/sort's multikey sort keys (now implemented in `multikeySortKey`,
`internal/command/find.go`): the whole array compared by `value.Compare` vs mongod's per-element
semantics.

## Scope today

`TestDiffUniqueIndexes` keys unique indexes on **scalar** fields only (int/double/missing), which
exercises the full scalar contract: insert/update/build duplicate rejection (11000), null-key for a
missing field, and cross-type numeric collision (1 == 1.0). Array-valued indexed fields are not
generated.

## Resolution

Generate the per-element key set for an array-valued indexed field (multikey), enforce uniqueness
across the union of element keys (and the within-document repeated-element rule), and widen the
generator to array values. On landing, promote this rationale into the `indexKeyTuple` comment and
delete this file.
