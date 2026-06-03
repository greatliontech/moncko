package command

import (
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/query"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

var mergeWhenMatched = map[string]bool{"replace": true, "keepExisting": true, "merge": true, "fail": true}
var mergeWhenNotMatched = map[string]bool{"insert": true, "discard": true, "fail": true}

// parseOut compiles $out (document_source_out.cpp): it replaces the entire target collection with the
// pipeline output. The spec is a collection-name string or a {db, coll} object (a strict IDL: a missing
// required field is 40414, an unknown field 40415, a non-string db/coll TypeMismatch); any other type
// is 16990. Faithful to mongod's write-to-temp-then-atomic-rename: moncko inserts the output into a
// temporary collection (so a duplicate _id surfaces as a write error with the TARGET left untouched),
// then renames it over the target with dropTarget. Empty output yields an empty target. $out is
// terminal (no documents flow downstream) and must be the last stage (40601, in parsePipeline).
func parseOut(pc *pipeCtx, spec bson.RawValue) (stageFn, error) {
	targetDB, targetColl, err := parseWriteTarget(pc.db, "$out", spec)
	if err != nil {
		return nil, err
	}
	targetNs := targetDB + "." + targetColl
	tempNs := targetDB + ".tmp.moncko.agg_out" // same-db temp; moncko aggregates single-threaded
	st := pc.store
	return func(docs []bson.Raw) ([]bson.Raw, error) {
		st.DropCollection(tempNs) // clear any stale temp; Insert (re)creates it even for empty output
		if _, werrs := st.Insert(tempNs, docs, true); len(werrs) > 0 {
			st.DropCollection(tempNs) // a duplicate _id (etc.) aborts $out with the target untouched
			return nil, werrs[0].Err
		}
		if ce := st.RenameCollection(tempNs, targetNs, true); ce != nil {
			st.DropCollection(tempNs)
			return nil, ce
		}
		return nil, nil // $out consumes the stream; the aggregate's cursor is empty
	}, nil
}

// parseWriteTarget parses a $out spec / $merge 'into' value into a (db, coll) pair. The string form
// uses the aggregation's database; the {db, coll} object form (a strict IDL for $out) requires both
// fields. stage selects the $out vs $merge error shape ($out: 16990 / IDL 40414/40415; $merge 'into':
// 51178 / 5786800 / 5786801).
func parseWriteTarget(aggDB, stage string, spec bson.RawValue) (db, coll string, err error) {
	switch spec.Type {
	case bson.TypeString:
		s := spec.StringValue()
		if stage == "$merge" && s == "" {
			return "", "", mongoerr.New(mongoerr.CodeMergeIntoEmpty, "$merge 'into' field cannot be an empty string")
		}
		return aggDB, s, nil
	case bson.TypeEmbeddedDocument:
		elems, _ := bson.Raw(spec.Document()).Elements()
		db = aggDB
		var haveColl, haveDB bool
		for _, e := range elems {
			switch e.Key() {
			case "coll":
				s, ok := e.Value().StringValueOK()
				if !ok {
					return "", "", mongoerr.Newf(mongoerr.CodeTypeMismatch, "BSON field '%s.coll' is the wrong type '%s', expected type 'string'", stage, e.Value().Type.String())
				}
				coll, haveColl = s, true
			case "db":
				s, ok := e.Value().StringValueOK()
				if !ok {
					return "", "", mongoerr.Newf(mongoerr.CodeTypeMismatch, "BSON field '%s.db' is the wrong type '%s', expected type 'string'", stage, e.Value().Type.String())
				}
				db, haveDB = s, true
			default:
				return "", "", mongoerr.Newf(mongoerr.CodeIDLUnknownField, "BSON field '%s.%s' is an unknown field.", stage, e.Key())
			}
		}
		if stage == "$merge" {
			if !haveColl || coll == "" {
				return "", "", mongoerr.New(mongoerr.CodeMergeIntoCollEmpty, "$merge 'into' field must specify a 'coll' that is not empty, null or undefined")
			}
			return db, coll, nil
		}
		// $out: strict IDL — both db and coll are required.
		if !haveDB {
			return "", "", mongoerr.New(mongoerr.CodeIDLFailedToParse, "BSON field '$out.db' is missing but a required field")
		}
		if !haveColl {
			return "", "", mongoerr.New(mongoerr.CodeIDLFailedToParse, "BSON field '$out.coll' is missing but a required field")
		}
		return db, coll, nil
	default:
		if stage == "$merge" {
			return "", "", mongoerr.Newf(mongoerr.CodeMergeIntoType, "$merge 'into' field must be either a string or an object, but found %s", spec.Type.String())
		}
		return "", "", mongoerr.Newf(mongoerr.CodeOutSpecType, "$out only supports a string or object argument, but found %s", spec.Type.String())
	}
}

// parseMerge compiles $merge (document_source_merge.cpp): per output document it finds the target
// document(s) matching the 'on' field(s) and applies 'whenMatched' (replace / keepExisting / merge /
// fail), or 'whenNotMatched' (insert / discard / fail) when none match. The spec is a string (shorthand
// for {into}) or an object {into, on?, whenMatched?, whenNotMatched?, let?}.
//
// Defaults: on=["_id"], whenMatched="merge", whenNotMatched="insert". The 'on'=_id case maps directly
// onto the store's match+upsert. Deferred (loud 115, docs/issues/merge-pipeline-on.md): the
// whenMatched update-pipeline (array) form with its 'let'/$$new machinery, and a non-_id 'on' (which
// mongod backs with a required unique index moncko does not model). Validation: into (51178 / 5786800 /
// 5786801); on a string/array of ≥1 distinct strings (51186 / 51134 / 51187 / 31465); whenMatched a
// string/array (51191) of a valid enum value (BadValue); whenNotMatched a valid enum value (BadValue);
// 'let' only with a pipeline whenMatched (51199); and the whenMatched:fail + whenNotMatched:{fail,
// discard} combination is unsupported (51189). $merge is terminal and must be the last stage (40601).
func parseMerge(pc *pipeCtx, spec bson.RawValue) (stageFn, error) {
	var intoRV bson.RawValue
	haveInto := false
	onFields := []string{"_id"}
	whenMatched, whenNotMatched := "merge", "insert"
	haveLet, pipelineForm := false, false
	switch spec.Type {
	case bson.TypeString:
		// A bare-string stage spec is the target namespace, resolved at lite-parse: empty → 73.
		if spec.StringValue() == "" {
			return nil, mongoerr.New(mongoerr.CodeInvalidNamespace, "Invalid $merge target namespace, ''")
		}
		intoRV, haveInto = spec, true
	case bson.TypeEmbeddedDocument:
		elems, _ := bson.Raw(spec.Document()).Elements()
		for _, e := range elems {
			switch e.Key() {
			case "into":
				intoRV, haveInto = e.Value(), true
			case "on":
				of, oerr := parseMergeOn(e.Value())
				if oerr != nil {
					return nil, oerr
				}
				onFields = of
			case "whenMatched":
				switch e.Value().Type {
				case bson.TypeString:
					s := e.Value().StringValue()
					if !mergeWhenMatched[s] {
						return nil, mongoerr.Newf(mongoerr.CodeBadValue, "Enumeration value '%s' for field 'whenMatched' is not a valid value.", s)
					}
					whenMatched = s
				case bson.TypeArray:
					pipelineForm = true
				default:
					return nil, mongoerr.Newf(mongoerr.CodeMergeWhenMatchedType, "$merge 'whenMatched' field  must be either a string or an array, but found %s", e.Value().Type.String())
				}
			case "whenNotMatched":
				s, ok := e.Value().StringValueOK()
				if !ok || !mergeWhenNotMatched[s] {
					return nil, mongoerr.Newf(mongoerr.CodeBadValue, "Enumeration value '%s' for field 'whenNotMatched' is not a valid value.", s)
				}
				whenNotMatched = s
			case "let":
				haveLet = true
			default:
				return nil, mongoerr.Newf(mongoerr.CodeIDLUnknownField, "BSON field '$merge.%s' is an unknown field.", e.Key())
			}
		}
		if !haveInto {
			return nil, mongoerr.New(mongoerr.CodeIDLFailedToParse, "BSON field '$merge.into' is missing but a required field")
		}
	default:
		// A scalar stage spec fails the lite-parse namespace read as a TypeMismatch (14).
		return nil, mongoerr.Newf(mongoerr.CodeTypeMismatch, "$merge only supports a string or object argument, not %s", spec.Type.String())
	}
	targetDB, targetColl, err := parseWriteTarget(pc.db, "$merge", intoRV)
	if err != nil {
		return nil, err
	}
	if pipelineForm {
		return nil, mongoerr.Unimplemented("$merge with a 'whenMatched' update pipeline")
	}
	if haveLet { // 'let' is only meaningful with a pipeline whenMatched (handled above)
		return nil, mongoerr.Newf(mongoerr.CodeMergeLetNonPipeline, "Cannot use 'let' variables with 'whenMatched: %s' mode", whenMatched)
	}
	if whenMatched == "fail" && whenNotMatched != "insert" {
		return nil, mongoerr.Newf(mongoerr.CodeMergeModeCombo, "Combination of $merge modes 'whenMatched: fail' and 'whenNotMatched: %s' is not supported", whenNotMatched)
	}
	if !(len(onFields) == 1 && onFields[0] == "_id") {
		return nil, mongoerr.Unimplemented("$merge with a non-_id 'on' field")
	}
	targetNs := targetDB + "." + targetColl
	st := pc.store
	return func(docs []bson.Raw) ([]bson.Raw, error) {
		for _, raw := range docs {
			inDoc, derr := value.FromRaw(raw)
			if derr != nil {
				return nil, mongoerr.Internal("decode $merge input: " + derr.Error())
			}
			idv, has := inDoc.Get("_id")
			switch {
			case !has: // _id is in 'on' and missing → mongod generates one
				inDoc.Set("_id", value.ObjectID(bson.NewObjectID()))
				idv, _ = inDoc.Get("_id")
				if raw, derr = inDoc.ToRaw(); derr != nil {
					return nil, mongoerr.Internal("encode $merge _id: " + derr.Error())
				}
			case isNullish(idv):
				return nil, mongoerr.New(mongoerr.CodeMergeOnFieldBad, "$merge write error: 'on' field '_id' cannot be missing, null, undefined or an array")
			}
			if whenMatched == "fail" { // insert-only: a colliding _id is a duplicate-key failure
				if _, werrs := st.Insert(targetNs, []bson.Raw{raw}, true); len(werrs) > 0 {
					return nil, werrs[0].Err
				}
				continue
			}
			matchDoc := value.NewDocument()
			matchDoc.Set("_id", idv)
			mraw, merr := matchDoc.ToRaw()
			if merr != nil {
				return nil, mongoerr.Internal("encode $merge match: " + merr.Error())
			}
			m, perr := query.Parse(mraw)
			if perr != nil {
				return nil, perr
			}
			pred := func(r bson.Raw) (bool, error) {
				d, e := value.FromRaw(r)
				if e != nil {
					return false, mongoerr.Internal("decode $merge target: " + e.Error())
				}
				return m.Matches(d, nil)
			}
			rawDoc := raw
			var replacementRaw bson.Raw
			if whenMatched == "replace" {
				replacementRaw = rawDoc
			}
			res, ce := st.Update(targetNs, pred, mergeApply(whenMatched, inDoc), false, whenNotMatched == "insert",
				func() (bson.Raw, error) { return rawDoc, nil }, replacementRaw)
			if ce != nil {
				return nil, ce
			}
			if whenNotMatched == "fail" && res.Matched == 0 {
				return nil, mongoerr.New(mongoerr.CodeMergeStageNoMatchingDocument,
					"$merge could not find a matching document in the target collection for at least one document in the source collection")
			}
		}
		return nil, nil // $merge consumes the stream; the aggregate's cursor is empty
	}, nil
}

// parseMergeOn parses the $merge 'on' field: a single string or an array of ≥1 distinct strings.
func parseMergeOn(rv bson.RawValue) ([]string, error) {
	switch rv.Type {
	case bson.TypeString:
		return []string{rv.StringValue()}, nil
	case bson.TypeArray:
		arr, _ := rv.ArrayOK()
		elems, _ := bson.Raw(arr).Elements()
		if len(elems) == 0 {
			return nil, mongoerr.New(mongoerr.CodeMergeOnEmpty, "If explicitly specifying $merge 'on', must include at least one field")
		}
		seen := make(map[string]bool, len(elems))
		out := make([]string, 0, len(elems))
		for _, e := range elems {
			s, ok := e.Value().StringValueOK()
			if !ok {
				return nil, mongoerr.Newf(mongoerr.CodeMergeOnElem, "$merge 'on' array elements must be strings, but found %s", e.Value().Type.String())
			}
			if seen[s] {
				return nil, mongoerr.Newf(mongoerr.CodeMergeOnDuplicate, "Found a duplicate field '%s'", s)
			}
			seen[s] = true
			out = append(out, s)
		}
		return out, nil
	default:
		return nil, mongoerr.Newf(mongoerr.CodeMergeOnType, "$merge 'on' field must be either a string or an array of strings, but found %s", rv.Type.String())
	}
}

// mergeApply returns the per-matched-document mutation for a string whenMatched mode (the _id is the
// match key, so it is left untouched): "merge" overlays the incoming top-level fields, "replace"
// substitutes them entirely, "keepExisting" is a no-op.
func mergeApply(mode string, inDoc *value.Document) func(*value.Document) (bool, error) {
	switch mode {
	case "keepExisting":
		return func(*value.Document) (bool, error) { return false, nil }
	case "replace":
		return func(target *value.Document) (bool, error) {
			var keys []string
			for k := range target.All() {
				if k != "_id" {
					keys = append(keys, k)
				}
			}
			for _, k := range keys {
				target.Remove(k)
			}
			for k, v := range inDoc.All() {
				if k != "_id" {
					target.Set(k, v)
				}
			}
			return true, nil
		}
	default: // merge: overlay the incoming fields onto the existing document
		return func(target *value.Document) (bool, error) {
			changed := false
			for k, v := range inDoc.All() {
				if k == "_id" {
					continue
				}
				if old, had := target.Get(k); !had || value.Compare(old, v) != 0 {
					changed = true
				}
				target.Set(k, v)
			}
			return changed, nil
		}
	}
}

// isNullish reports whether v is null/undefined/array — disallowed as an 'on' match-key value (51132).
func isNullish(v value.Value) bool {
	switch v.(type) {
	case value.Null, value.Undefined, value.Array:
		return true
	}
	return false
}
