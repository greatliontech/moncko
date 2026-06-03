package command

import (
	"github.com/greatliontech/moncko/internal/mongoerr"
	"go.mongodb.org/mongo-driver/v2/bson"
)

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
