// Package update is moncko's update AST (architecture §3): the modification language for the update
// and findAndModify commands. An update argument (`u`) is one of three forms in MongoDB 8.0:
// an operator update ({$set:…,$inc:…} — the default), a replacement document (no
// $-prefixed field), or an aggregation pipeline (an array). Parsing is validation; Apply mutates a
// value.Document. One Go type per operator, dispatched by a switch.
package update

import (
	"bytes"
	"strings"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// Update is a parsed update. Apply modifies doc in place and reports whether it changed; isInsert is
// true when the document is being created by an upsert (so $setOnInsert applies). The interface is
// sealed to this package.
type Update interface {
	// Apply modifies doc in place and reports whether it changed. isInsert is true for an upsert
	// insert ($setOnInsert applies). matchedField is the query's matched array index (mongo's
	// elemMatchKey) used to resolve a positional $ — empty when there was no array match, which makes a
	// positional update fail; it is ignored by updates with no positional $.
	Apply(doc *value.Document, isInsert bool, matchedField string) (bool, error)
	// IsReplacement reports whether this is a replacement-style update (a literal document) rather than
	// an operator update — mongod forbids multi:true for replacement-style updates.
	IsReplacement() bool
	// IsPositional reports whether any modifier path contains a positional $, so the caller must supply
	// the matched array index (recomputed per matched document) to Apply.
	IsPositional() bool
	isUpdate()
}

// PipelineApplier runs a compiled pipeline-style update against one document, returning the single
// transformed document. The pipeline package supplies the implementation, and command injects the
// builder, so update stays free of the pipeline engine (mirroring MongoDB 8.0's pipeline-style
// update execution).
type PipelineApplier interface {
	ApplyPipeline(doc *value.Document) (*value.Document, error)
}

// PipelineBuilder compiles the array form of an update (`u`) into a PipelineApplier, validating that
// every stage is allowed within an update (only $addFields/$set, $project/$unset, $replaceRoot/
// $replaceWith). The command layer injects it into Parse; a nil builder loud-fails the array form
// (the seam by which a caller that does not support pipeline updates keeps rejecting them).
type PipelineBuilder func(spec bson.RawValue) (PipelineApplier, error)

// Parse compiles the update argument with its declared array filters (nil when none). An array is a
// pipeline update (compiled by buildPipeline, or loud-fail if it is nil); an object whose first field
// starts with '$' is an operator update; any other object is a replacement.
func Parse(rv bson.RawValue, filters arrayFilterSet, buildPipeline PipelineBuilder) (Update, error) {
	switch rv.Type {
	case bson.TypeArray:
		if buildPipeline == nil {
			return nil, mongoerr.Unimplemented("pipeline-style update")
		}
		// A pipeline update uses no array filters (it has no $[<id>] paths), so any declared filter is
		// unused — mongod rejects that, exactly as for a replacement.
		for id := range filters {
			return nil, unusedFilterErr(id)
		}
		applier, err := buildPipeline(rv)
		if err != nil {
			return nil, err
		}
		return &pipelineUpdate{applier: applier}, nil
	case bson.TypeEmbeddedDocument:
		doc, _ := rv.DocumentOK()
		return parseObject(bson.Raw(doc), filters)
	default:
		return nil, mongoerr.New(mongoerr.CodeFailedToParse,
			"Update document must be either an object or an array")
	}
}

func parseObject(doc bson.Raw, filters arrayFilterSet) (Update, error) {
	elems, err := doc.Elements()
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed update document")
	}
	if len(elems) == 0 || !strings.HasPrefix(elems[0].Key(), "$") {
		// A replacement uses no array filters, so any declared filter is unused.
		for id := range filters {
			return nil, unusedFilterErr(id)
		}
		if len(elems) == 0 {
			return &replacement{doc: value.NewDocument()}, nil // {} replaces with an empty document (keeps _id)
		}
		return parseReplacement(elems)
	}
	return parseOperators(elems, filters)
}

// parseReplacement builds a whole-document replacement. mongod rejects $-prefixed fields and dotted
// field names in a replacement (it is a literal document).
func parseReplacement(elems []bson.RawElement) (Update, error) {
	d := value.NewDocument()
	for _, e := range elems {
		key := e.Key()
		if strings.HasPrefix(key, "$") {
			return nil, mongoerr.Newf(mongoerr.CodeFailedToParse,
				"Unknown modifier: %s. Expected a valid update modifier or pipeline-style update specified as an array", key)
		}
		if strings.Contains(key, ".") {
			return nil, mongoerr.Newf(mongoerr.CodeBadValue,
				"The dotted field '%s' in '%s' is not valid for storage.", key, key)
		}
		v, derr := value.Decode(e.Value())
		if derr != nil {
			return nil, mongoerr.New(mongoerr.CodeBadValue, "invalid value in replacement document")
		}
		d.Set(key, v)
	}
	return &replacement{doc: d}, nil
}

// parseOperators builds an operator update: every top-level field must be a $-operator whose value is
// a document of field-path → argument. Each modifier's path is checked against the declared array
// filters (a $[<id>] needs a matching filter and may not be first; the all-positional $[] needs none),
// and every declared filter must be used by some path.
func parseOperators(elems []bson.RawElement, filters arrayFilterSet) (Update, error) {
	u := &operatorUpdate{filters: filters}
	used := make(map[string]bool, len(filters))
	for _, e := range elems {
		op := e.Key()
		if !strings.HasPrefix(op, "$") {
			return nil, mongoerr.Newf(mongoerr.CodeFailedToParse,
				"Unknown modifier: %s. Expected a valid update modifier or pipeline-style update specified as an array", op)
		}
		argDoc, ok := e.Value().DocumentOK()
		if !ok {
			return nil, mongoerr.Newf(mongoerr.CodeFailedToParse, "Modifiers operate on fields but we found type %s instead. For example: {$mod: {<field>: ...}} not {%s: ...}", e.Value().Type.String(), op)
		}
		fields, ferr := bson.Raw(argDoc).Elements()
		if ferr != nil {
			return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed update operator argument")
		}
		for _, f := range fields {
			m, err := parseModifier(op, f.Key(), f.Value())
			if err != nil {
				return nil, err
			}
			if verr := validatePositional(m.path, filters, used); verr != nil {
				return nil, verr
			}
			u.mods = append(u.mods, m)
			if m.kind == modSetOnInsert {
				u.hasOnInsert = true
			}
			if positionalDollar(m.path) >= 0 {
				u.positional = true // a first-match $ needs the query's matched array index at apply time
			}
		}
	}
	if len(u.mods) == 0 {
		return nil, mongoerr.New(mongoerr.CodeFailedToParse, "'$' update operator must specify at least one field")
	}
	// No two modifier paths may touch conflicting positions — one a prefix of (or equal to) another
	// (MongoDB 8.0 ConflictingUpdateOperators), e.g. {$set:{a:1},$inc:{a:1}} or {$set:{a:1,"a.b":2}}.
	// Detected at parse, before any document is touched, so a conflicting update changes no state.
	for i := range u.mods {
		for j := i + 1; j < len(u.mods); j++ {
			if at, with, ok := pathConflict(u.mods[i].path, u.mods[j].path); ok {
				return nil, mongoerr.Newf(mongoerr.CodeConflictingUpdateOperators,
					"Updating the path '%s' would create a conflict at '%s'", with, at)
			}
		}
	}
	for id := range filters {
		if !used[id] {
			return nil, unusedFilterErr(id)
		}
	}
	return u, nil
}

// pathConflict reports whether two modifier paths conflict — one is a prefix of (or equal to) the other,
// component-wise (so siblings like a.b vs a.c do not conflict, but a vs a.b and a vs a do). It returns the
// shorter path (the conflict point `at`) and the longer (`with`).
func pathConflict(a, b []string) (at, with string, ok bool) {
	n := min(len(a), len(b))
	for k := 0; k < n; k++ {
		if a[k] != b[k] {
			return "", "", false // diverge before either ends → sibling paths, no conflict
		}
	}
	if len(a) <= len(b) {
		return strings.Join(a, "."), strings.Join(b, "."), true
	}
	return strings.Join(b, "."), strings.Join(a, "."), true
}

// validatePositional checks the array-filter placeholders in a path against the declared filters
// (MongoDB 8.0): a placeholder may not be first; a named $[<id>]
// needs a declared filter (recorded in used); the all-positional $[] needs none.
func validatePositional(p []string, filters arrayFilterSet, used map[string]bool) error {
	for i, seg := range p {
		if !isArrayFilterSeg(seg) {
			continue
		}
		if i == 0 {
			return mongoerr.Newf(mongoerr.CodeBadValue,
				"Cannot have array filter identifier (i.e. '$[<id>]') element in the first position in path '%s'", strings.Join(p, "."))
		}
		id := filterID(seg)
		if id == "" {
			continue // $[] applies to every element; no filter required
		}
		if _, ok := filters[id]; !ok {
			return mongoerr.Newf(mongoerr.CodeBadValue,
				"No array filter found for identifier '%s' in path '%s'", id, strings.Join(p, "."))
		}
		used[id] = true
	}
	return nil
}

// --- replacement update ---

type replacement struct{ doc *value.Document }

func (*replacement) isUpdate()           {}
func (*replacement) IsReplacement() bool { return true }
func (*replacement) IsPositional() bool  { return false }

// Apply replaces every field except _id with the replacement document's fields (mongod preserves the
// existing _id; the replacement may not specify a different _id, but moncko's command layer guards
// that). It reports whether the whole document actually changed (the empty-replacement path uses this;
// a non-empty replacement's nModified follows MongoDB 8.0's byte-equality (original vs replacement)
// rule applied in the store).
func (r *replacement) Apply(doc *value.Document, _ bool, _ string) (bool, error) {
	before, _ := doc.ToRaw()
	id, hasID := doc.Get("_id")
	*doc = *value.NewDocument()
	if hasID {
		doc.Set("_id", id)
	}
	for k, v := range r.doc.All() {
		if k == "_id" {
			continue // _id is preserved from the original
		}
		doc.Set(k, v)
	}
	after, err := doc.ToRaw()
	if err != nil {
		return false, err
	}
	return !bytes.Equal(before, after), nil
}

// --- pipeline-style update ---

// pipelineUpdate is the aggregation-pipeline form of `u` (MongoDB 8.0's pipeline update type): the matched
// (or upsert-seed) document is run through the pipeline and replaced by the single output document. It
// is not a replacement (multi:true is allowed) and uses no positional $.
type pipelineUpdate struct{ applier PipelineApplier }

func (*pipelineUpdate) isUpdate()           {}
func (*pipelineUpdate) IsReplacement() bool { return false }
func (*pipelineUpdate) IsPositional() bool  { return false }

// Apply runs doc through the pipeline and replaces it with the output, preserving _id per MongoDB 8.0:
// the original _id is kept when the output omits
// it, and an output that alters _id is rejected (the immutable-_id rule). Top-level $-prefixed fields
// are permitted.
//
// The "modified" flag follows MongoDB 8.0's replace noop rule, checked against the raw PIPELINE OUTPUT
// before _id reconciliation: the update is a noop iff the output is byte-equal to the original, OR the
// replace removes and inserts nothing — which arises only when the original has no field besides _id and the
// output is empty ({}), so the kept _id is the whole document and nothing changes. Otherwise it is
// modified — even a remove-then-reinsert that reproduces the original bytes counts (the rewrite is
// recorded), e.g. {$replaceWith:{a,b}} that restates the existing fields. _id reconciliation does not
// change this: a pipeline that drops _id while leaving other fields still modifies the document.
func (p *pipelineUpdate) Apply(doc *value.Document, _ bool, _ string) (bool, error) {
	before, err := doc.ToRaw()
	if err != nil {
		return false, err
	}
	origID, hadID := doc.Get("_id")
	origHasNonID := docHasNonIDField(doc) // captured clean: ApplyPipeline may collapse-mutate shared sub-docs
	out, err := p.applier.ApplyPipeline(doc)
	if err != nil {
		return false, err
	}
	outRaw, err := out.ToRaw()
	if err != nil {
		return false, err
	}
	// outRaw is the raw transformed document (before withID). len == emptyDocBSONSize ⟺ it has no field
	// to insert, so the replace inserts nothing; combined with no original field to remove (only _id), the
	// remove/insert sequence is empty and MongoDB 8.0 reports no change.
	modified := !bytes.Equal(before, outRaw) && (origHasNonID || len(outRaw) > emptyDocBSONSize)
	// MongoDB 8.0 tests for _id on the SERIALIZED output: a tombstoned _id (e.g.
	// {$project:{_id:0}}, which keeps the field slot as Missing) is dropped by ToRaw and so counts as
	// "no _id" — the original _id is then kept. Get returns a tombstone as present, so check for a LIVE
	// value, not mere presence.
	newID, hasNewID := out.Get("_id")
	if hasNewID && !value.IsMissing(newID) {
		if hadID && value.Compare(newID, origID) != 0 {
			return false, mongoerr.New(mongoerr.CodeImmutableField,
				"Performing an update on the path '_id' would modify the immutable field '_id'")
		}
	} else if hadID {
		out = withID(out, origID) // the output dropped _id → keep the original (mongod keeps it in place, first)
	}
	// A non-noop update whose oplog diff would record a field name twice is rejected (mongod's diff
	// builder, 7693400) — computed against the post-replace image, only when modified (mongod computes
	// the diff only for a non-noop update generating an oplog entry). No stage mutates its input, so doc
	// is still the original pre-image here.
	if modified {
		if name, dup := value.UpdateProducesDuplicate(doc, out); dup {
			return false, mongoerr.Newf(mongoerr.CodeUpdateDuplicateField,
				"Document already has a field named '%s'", name)
		}
	}
	*doc = *out
	return modified, nil
}

// emptyDocBSONSize is the byte length of an empty BSON document: int32 length (4) + the 0x00 terminator.
const emptyDocBSONSize = 5

// docHasNonIDField reports whether d carries a live (non-tombstone) field other than _id — i.e. whether
// a whole-document replace would have anything besides _id to remove.
func docHasNonIDField(d *value.Document) bool {
	for k, v := range d.All() {
		if k != "_id" && !value.IsMissing(v) {
			return true
		}
	}
	return false
}

// withID returns out with id as a leading _id field (MongoDB 8.0 keeps the original
// _id in its original — first — position when the replacement omits one). Any _id already in out is
// dropped first; the caller only invokes this when out has no _id.
func withID(out *value.Document, id value.Value) *value.Document {
	d := value.NewDocument()
	d.Append("_id", id)
	for k, v := range out.All() {
		if k != "_id" {
			d.Append(k, v)
		}
	}
	return d
}
