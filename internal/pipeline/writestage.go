package pipeline

import (
	"sort"
	"strings"

	"github.com/greatliontech/moncko/internal/expr"
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/query"
	"github.com/greatliontech/moncko/internal/update"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

var mergeWhenMatched = map[string]bool{"replace": true, "keepExisting": true, "merge": true, "fail": true}
var mergeWhenNotMatched = map[string]bool{"insert": true, "discard": true, "fail": true}

var fieldPathAllowedDollarPrefixed = map[string]bool{
	"$id": true, "$ref": true, "$db": true, "$sortKey": true, "$recordId": true,
	"$searchSortValues": true, "$searchScore": true,
}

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
// Defaults: on=["_id"], whenMatched="merge", whenNotMatched="insert". Any explicit 'on' field set must
// have an exact supporting unique index (the implicit _id_ index supports only on=["_id"]); per output
// document, those fields are extracted into the update query, rejecting missing/null/undefined values
// (51132) and arrays (51185). Pipeline whenMatched uses the existing update-pipeline executor over the
// matched target document; its 'let' variables are evaluated against the incoming pipeline output doc.
// If 'let' is absent, $$new defaults to the incoming doc; if 'let' is explicit, it may define new only as
// "$$ROOT", and MongoDB injects that default only for whenNotMatched:"insert". Validation: into (51178 /
// 5786800 / 5786801); on a string/array of ≥1 distinct strings (51186 / 51134 / 51187 / 31465);
// supporting index (51183); whenMatched a string/array (51191) of a valid enum value (BadValue);
// whenNotMatched a valid enum value (BadValue); 'let' only with a pipeline whenMatched (51199); and the
// whenMatched:fail + whenNotMatched:{fail, discard} combination is unsupported (51189). $merge is
// terminal and must be the last stage (40601).
func parseMerge(pc *pipeCtx, spec bson.RawValue) (stageFn, error) {
	var intoRV bson.RawValue
	var pipelineRV, letRV bson.RawValue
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
					pipelineRV, pipelineForm = e.Value(), true
					whenMatched = "pipeline"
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
				if e.Value().Type != bson.TypeEmbeddedDocument {
					return nil, mongoerr.Newf(mongoerr.CodeTypeMismatch, "BSON field '$merge.let' is the wrong type '%s', expected type 'object'", e.Value().Type.String())
				}
				letRV, haveLet = e.Value(), true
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
	targetNs := targetDB + "." + targetColl
	if whenMatched == "fail" && whenNotMatched != "insert" {
		return nil, mongoerr.Newf(mongoerr.CodeMergeModeCombo, "Combination of $merge modes 'whenMatched: fail' and 'whenNotMatched: %s' is not supported", whenNotMatched)
	}
	if pipelineForm {
		if err := liteParseMergePipeline(pipelineRV); err != nil {
			return nil, err
		}
	}
	onFields, err = validateMergeOnFields(onFields)
	if err != nil {
		return nil, err
	}
	if !pc.store.HasSupportingUniqueIndexFor(targetNs, onFields) {
		return nil, mongoerr.New(mongoerr.CodeMergeOnNoIndex, "Cannot find index to verify that join fields will be unique")
	}
	var pipeline *mergePipeline
	if pipelineForm {
		pipeline, err = parseMergePipeline(pc, pipelineRV, letRV, haveLet, whenNotMatched)
		if err != nil {
			return nil, err
		}
	}
	if haveLet && !pipelineForm { // 'let' is only meaningful with a pipeline whenMatched (handled above)
		return nil, mongoerr.Newf(mongoerr.CodeMergeLetNonPipeline, "Cannot use 'let' variables with 'whenMatched: %s' mode", whenMatched)
	}
	st := pc.store
	return func(docs []bson.Raw) ([]bson.Raw, error) {
		for _, raw := range docs {
			inDoc, derr := value.FromRaw(raw)
			if derr != nil {
				return nil, mongoerr.Internal("decode $merge input: " + derr.Error())
			}
			rawDoc := raw
			if mergeOnIncludesID(onFields) {
				if idv, has := inDoc.Get("_id"); !has || value.IsMissing(idv) { // _id is in 'on' and missing → mongod generates one
					inDoc.Set("_id", value.ObjectID(bson.NewObjectID()))
					if rawDoc, derr = inDoc.ToRaw(); derr != nil {
						return nil, mongoerr.Internal("encode $merge _id: " + derr.Error())
					}
				}
			}
			matchRaw, merr := mergeOnMatchRaw(inDoc, onFields)
			if merr != nil {
				return nil, merr
			}
			if whenMatched == "fail" { // insert-only: a colliding _id is a duplicate-key failure
				if _, werrs := st.Insert(targetNs, []bson.Raw{rawDoc}, true); len(werrs) > 0 {
					return nil, werrs[0].Err
				}
				continue
			}
			m, perr := query.Parse(matchRaw)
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
			apply := mergeApply(whenMatched, inDoc)
			if pipeline != nil {
				apply = pipeline.apply(inDoc)
			}
			var replacementRaw bson.Raw
			if whenMatched == "replace" {
				replacementRaw = rawDoc
			}
			res, ce := st.Update(targetNs, pred, apply, false, whenNotMatched == "insert",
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
		out := make([]string, 0, len(elems))
		for _, e := range elems {
			s, ok := e.Value().StringValueOK()
			if !ok {
				return nil, mongoerr.Newf(mongoerr.CodeMergeOnElem, "$merge 'on' array elements must be strings, but found %s", e.Value().Type.String())
			}
			out = append(out, s)
		}
		return out, nil
	default:
		return nil, mongoerr.Newf(mongoerr.CodeMergeOnType, "$merge 'on' field must be either a string or an array of strings, but found %s", rv.Type.String())
	}
}

func validateMergeOnFields(fields []string) ([]string, error) {
	seen := make(map[string]bool, len(fields))
	out := append([]string(nil), fields...)
	for _, f := range out {
		if err := validateMergeOnFieldPath(f); err != nil {
			return nil, err
		}
		if seen[f] {
			return nil, mongoerr.Newf(mongoerr.CodeMergeOnDuplicate, "Found a duplicate field '%s'", f)
		}
		seen[f] = true
	}
	sort.Strings(out)
	return out, nil
}

func liteParseMergePipeline(rv bson.RawValue) error {
	if rv.Type != bson.TypeArray {
		return mongoerr.New(mongoerr.CodeTypeMismatch, "A pipeline must be an array of objects")
	}
	arr, _ := rv.ArrayOK()
	return liteParseMergePipelineArray(bson.Raw(arr))
}

func liteParseMergePipelineArray(arr bson.Raw) error {
	elems, err := bson.Raw(arr).Elements()
	if err != nil {
		return mongoerr.New(mongoerr.CodeBadValue, "malformed pipeline")
	}
	for _, e := range elems {
		stageObj, ok := e.Value().DocumentOK()
		if !ok {
			return mongoerr.New(mongoerr.CodeTypeMismatch, "Each element of the 'pipeline' array must be an object")
		}
		fields, ferr := bson.Raw(stageObj).Elements()
		if ferr != nil {
			return mongoerr.New(mongoerr.CodeBadValue, "malformed pipeline stage")
		}
		if len(fields) != 1 {
			return mongoerr.New(mongoerr.CodeLiteStageOneField, "A pipeline stage specification object must contain exactly one field.")
		}
		if name := fields[0].Key(); !implementedStages[name] && !knownStages[name] {
			return mongoerr.Newf(mongoerr.CodeUnknownStage, "Unrecognized pipeline stage name: '%s'", name)
		} else if err := liteParseMergeStageSpec(name, fields[0].Value()); err != nil {
			return err
		}
	}
	return nil
}

func liteParseMergeStageSpec(name string, spec bson.RawValue) error {
	switch name {
	case "$lookup":
		if spec.Type != bson.TypeEmbeddedDocument {
			return mongoerr.Newf(mongoerr.CodeFailedToParse, "the $lookup stage specification must be an object, but found %s", spec.Type.String())
		}
		return liteParseLookupPipeline(spec)
	case "$unionWith":
		if spec.Type != bson.TypeEmbeddedDocument && spec.Type != bson.TypeString {
			return mongoerr.Newf(mongoerr.CodeFailedToParse, "the $unionWith stage specification must be an object or string, but found %s", spec.Type.String())
		}
		if spec.Type == bson.TypeEmbeddedDocument {
			return liteParseUnionWithPipeline(spec)
		}
	case "$facet":
		return liteParseFacet(spec)
	case "$graphLookup":
		if spec.Type != bson.TypeEmbeddedDocument {
			return mongoerr.Newf(mongoerr.CodeFailedToParse, "the $graphLookup stage specification must be an object, but found %s", spec.Type.String())
		}
		doc := bson.Raw(spec.Document())
		from, err := doc.LookupErr("from")
		if err != nil {
			return mongoerr.Newf(mongoerr.CodeFailedToParse, "missing 'from' option to $graphLookup stage specification: %s", doc.String())
		}
		if from.Type != bson.TypeString && from.Type != bson.TypeEmbeddedDocument {
			return mongoerr.Newf(mongoerr.CodeFailedToParse, "$graphLookup 'from' field must be a string, but found %s", from.Type.String())
		}
		if from.Type == bson.TypeString && from.StringValue() == "" {
			return mongoerr.New(mongoerr.CodeInvalidNamespace, "invalid $graphLookup namespace: d.")
		}
		if from.Type == bson.TypeEmbeddedDocument {
			db, coll, err := liteParseNamespaceSpec(from)
			if err != nil {
				return err
			}
			if db != "local" || coll != "system.tenantMigration.oplogView" {
				return mongoerr.Newf(mongoerr.CodeFailedToParse, "$graphLookup with syntax {from: {db:<>, coll:<>},..} is not supported for db: %s and coll: %s", db, coll)
			}
		}
	case "$out":
		if spec.Type == bson.TypeString && spec.StringValue() == "" {
			return mongoerr.New(mongoerr.CodeInvalidNamespace, "Invalid $out target namespace, d.")
		}
		_, coll, err := parseWriteTarget("d", "$out", spec)
		if err == nil && coll == "" {
			return mongoerr.New(mongoerr.CodeInvalidNamespace, "Invalid $out target namespace, d.")
		}
		return err
	case "$merge":
		return liteParseNestedMerge(spec)
	}
	return nil
}

func liteParseNestedMerge(spec bson.RawValue) error {
	if spec.Type != bson.TypeString && spec.Type != bson.TypeEmbeddedDocument {
		return mongoerr.Newf(mongoerr.CodeTypeMismatch, "$merge requires a string or object argument, but found %s", spec.Type.String())
	}
	if spec.Type == bson.TypeString {
		if spec.StringValue() == "" {
			return mongoerr.New(mongoerr.CodeInvalidNamespace, "Invalid $merge target namespace: 'd.'")
		}
		return nil
	}
	elems, _ := bson.Raw(spec.Document()).Elements()
	var intoRV, pipelineRV bson.RawValue
	haveInto, pipelineForm := false, false
	whenMatched, whenNotMatched := "merge", "insert"
	for _, e := range elems {
		switch e.Key() {
		case "into":
			intoRV, haveInto = e.Value(), true
		case "on":
			if _, err := parseMergeOn(e.Value()); err != nil {
				return err
			}
		case "let":
			if e.Value().Type != bson.TypeEmbeddedDocument {
				return mongoerr.Newf(mongoerr.CodeTypeMismatch, "BSON field '$merge.let' is the wrong type '%s', expected type 'object'", e.Value().Type.String())
			}
		case "targetCollectionVersion":
			if e.Value().Type != bson.TypeEmbeddedDocument {
				return mongoerr.Newf(mongoerr.CodeTypeMismatch, "BSON field '$merge.targetCollectionVersion' is the wrong type '%s', expected type 'object'", e.Value().Type.String())
			}
			if err := liteParseChunkVersion(e.Value()); err != nil {
				return err
			}
		case "whenMatched":
			switch e.Value().Type {
			case bson.TypeString:
				s := e.Value().StringValue()
				if !mergeWhenMatched[s] {
					return mongoerr.Newf(mongoerr.CodeBadValue, "Enumeration value '%s' for field 'whenMatched' is not a valid value.", s)
				}
				whenMatched = s
			case bson.TypeArray:
				pipelineRV, pipelineForm = e.Value(), true
				whenMatched = "pipeline"
			default:
				return mongoerr.Newf(mongoerr.CodeMergeWhenMatchedType, "$merge 'whenMatched' field  must be either a string or an array, but found %s", e.Value().Type.String())
			}
		case "whenNotMatched":
			s, ok := e.Value().StringValueOK()
			if !ok || !mergeWhenNotMatched[s] {
				return mongoerr.Newf(mongoerr.CodeBadValue, "Enumeration value '%s' for field 'whenNotMatched' is not a valid value.", s)
			}
			whenNotMatched = s
		default:
			return mongoerr.Newf(mongoerr.CodeIDLUnknownField, "BSON field '$merge.%s' is an unknown field.", e.Key())
		}
	}
	if !haveInto {
		return mongoerr.New(mongoerr.CodeIDLFailedToParse, "BSON field '$merge.into' is missing but a required field")
	}
	_, coll, err := parseWriteTarget("d", "$merge", intoRV)
	if err != nil {
		return err
	}
	if coll == "" {
		return mongoerr.New(mongoerr.CodeInvalidNamespace, "Invalid $merge target namespace: 'd.'")
	}
	if whenMatched == "fail" && whenNotMatched != "insert" {
		return mongoerr.Newf(mongoerr.CodeMergeModeCombo, "Combination of $merge modes 'whenMatched: fail' and 'whenNotMatched: %s' is not supported", whenNotMatched)
	}
	if pipelineForm {
		return liteParseMergePipeline(pipelineRV)
	}
	return nil
}

func liteParseChunkVersion(rv bson.RawValue) error {
	doc := bson.Raw(rv.Document())
	for _, field := range []struct {
		name string
		typ  bson.Type
	}{
		{name: "e", typ: bson.TypeObjectID},
		{name: "t", typ: bson.TypeTimestamp},
		{name: "v", typ: bson.TypeTimestamp},
	} {
		got, err := doc.LookupErr(field.name)
		if err != nil {
			return mongoerr.Newf(mongoerr.CodeIDLFailedToParse, "BSON field 'targetCollectionVersion.%s' is missing but a required field", field.name)
		}
		if got.Type != field.typ {
			return mongoerr.Newf(mongoerr.CodeTypeMismatch, "BSON field 'targetCollectionVersion.%s' is the wrong type '%s', expected type '%s'", field.name, got.Type.String(), field.typ.String())
		}
	}
	return nil
}

func liteParseLookupPipeline(spec bson.RawValue) error {
	elems, _ := bson.Raw(spec.Document()).Elements()
	haveFrom := false
	var pipelineRV bson.RawValue
	havePipeline := false
	for _, e := range elems {
		switch e.Key() {
		case "from":
			haveFrom = true
			if e.Value().Type != bson.TypeString && e.Value().Type != bson.TypeEmbeddedDocument {
				return mongoerr.Newf(mongoerr.CodeFailedToParse, "$lookup 'from' field must be a string, but found %s", e.Value().Type.String())
			}
			if e.Value().Type == bson.TypeString && e.Value().StringValue() == "" {
				return mongoerr.New(mongoerr.CodeInvalidNamespace, "invalid $lookup namespace: d.")
			}
			if e.Value().Type == bson.TypeEmbeddedDocument {
				db, coll, err := liteParseNamespaceSpec(e.Value())
				if err != nil {
					return err
				}
				if !liteLookupObjectFromAllowed(db, coll) {
					return mongoerr.Newf(mongoerr.CodeFailedToParse, "$lookup with syntax {from: {db:<>, coll:<>},..} is not supported for db: %s and coll: %s", db, coll)
				}
			}
		case "pipeline":
			pipelineRV, havePipeline = e.Value(), true
		}
	}
	if !haveFrom {
		if !havePipeline {
			return mongoerr.New(mongoerr.CodeFailedToParse, "must specify 'pipeline' when 'from' is empty")
		}
		if err := validateCollectionlessFirstStage(pipelineRV, havePipeline, "$lookup"); err != nil {
			return err
		}
	}
	if havePipeline {
		return liteParseMergePipeline(pipelineRV)
	}
	return nil
}

func liteParseUnionWithPipeline(spec bson.RawValue) error {
	elems, _ := bson.Raw(spec.Document()).Elements()
	haveColl := false
	var pipelineRV bson.RawValue
	havePipeline := false
	for _, e := range elems {
		switch e.Key() {
		case "pipeline":
			pipelineRV, havePipeline = e.Value(), true
		case "coll":
			if e.Value().Type != bson.TypeString {
				return mongoerr.Newf(mongoerr.CodeTypeMismatch, "BSON field '$unionWith.coll' is the wrong type, expected string")
			}
			haveColl = true
		default:
			return mongoerr.Newf(mongoerr.CodeIDLUnknownField, "BSON field '$unionWith.%s' is an unknown field.", e.Key())
		}
	}
	if !haveColl {
		if err := validateCollectionlessFirstStage(pipelineRV, havePipeline, "$unionWith"); err != nil {
			return err
		}
	}
	if havePipeline {
		return liteParseMergePipeline(pipelineRV)
	}
	return nil
}

func validateCollectionlessFirstStage(pipelineRV bson.RawValue, havePipeline bool, stage string) error {
	msg := stage + " stage without explicit collection must have a pipeline with $documents as first stage"
	if !havePipeline {
		if stage == "$lookup" {
			return mongoerr.New(mongoerr.CodeFailedToParse, "must specify 'pipeline' when 'from' is empty")
		}
		return mongoerr.New(mongoerr.CodeFailedToParse, msg)
	}
	if pipelineRV.Type != bson.TypeArray {
		return liteParseMergePipeline(pipelineRV)
	}
	arr, _ := pipelineRV.ArrayOK()
	elems, err := bson.Raw(arr).Elements()
	if err != nil {
		return mongoerr.New(mongoerr.CodeBadValue, "malformed pipeline")
	}
	if len(elems) == 0 {
		return mongoerr.New(mongoerr.CodeFailedToParse, msg)
	}
	first, ok := elems[0].Value().DocumentOK()
	if !ok {
		return mongoerr.New(mongoerr.CodeTypeMismatch, "Each element of the 'pipeline' array must be an object")
	}
	fields, _ := bson.Raw(first).Elements()
	for _, f := range fields {
		if f.Key() == "$documents" || (stage == "$unionWith" && f.Key() == "$queue") {
			return nil
		}
	}
	return mongoerr.New(mongoerr.CodeFailedToParse, msg)
}

func liteParseNamespaceSpec(rv bson.RawValue) (db, coll string, err error) {
	elems, _ := bson.Raw(rv.Document()).Elements()
	for _, e := range elems {
		s, ok := e.Value().StringValueOK()
		if !ok {
			return "", "", mongoerr.Newf(mongoerr.CodeTypeMismatch, "BSON field '%s' is the wrong type '%s', expected type 'string'", e.Key(), e.Value().Type.String())
		}
		switch e.Key() {
		case "db":
			db = s
		case "coll":
			coll = s
		default:
			return "", "", mongoerr.Newf(mongoerr.CodeIDLUnknownField, "BSON field '%s' is an unknown field.", e.Key())
		}
	}
	return db, coll, nil
}

func liteLookupObjectFromAllowed(db, coll string) bool {
	return db == "config" && (coll == "collections" || coll == "chunks" || strings.HasPrefix(coll, "cache.chunks.")) ||
		db == "local" && (coll == "oplog.rs" || coll == "tenantMigration.oplogView")
}

func liteParseFacet(spec bson.RawValue) error {
	doc, ok := spec.DocumentOK()
	if !ok {
		return mongoerr.Newf(mongoerr.CodeFacetSpecNonEmpty, "the $facet specification must be a non-empty object, but found: %s", spec.String())
	}
	elems, _ := bson.Raw(doc).Elements()
	if len(elems) == 0 {
		return mongoerr.Newf(mongoerr.CodeFacetSpecNonEmpty, "the $facet specification must be a non-empty object, but found: %s", spec.String())
	}
	for _, e := range elems {
		name := e.Key()
		if err := validateFacetName(name); err != nil {
			return err
		}
		arr, ok := e.Value().ArrayOK()
		if !ok {
			return mongoerr.Newf(mongoerr.CodeFacetArgNotArray, "arguments to $facet must be arrays, %s is type %s", name, e.Value().Type.String())
		}
		if err := liteParseMergePipelineArray(bson.Raw(arr)); err != nil {
			return err
		}
	}
	return nil
}

func validateMergeOnFieldPath(path string) error {
	if path == "" {
		return mongoerr.New(mongoerr.CodeFieldPathEmptyPath, "FieldPath cannot be constructed with empty string")
	}
	if strings.HasSuffix(path, ".") {
		return mongoerr.New(mongoerr.CodeFieldPathEndDot, "FieldPath must not end with a '.'.")
	}
	parts := strings.Split(path, ".")
	if len(parts) > 200 {
		return mongoerr.New(mongoerr.CodeOverflow, "FieldPath is too long")
	}
	for _, name := range parts {
		if err := validateMergeOnFieldName(name); err != nil {
			return err
		}
	}
	return nil
}

func validateMergeOnFieldName(name string) error {
	switch {
	case name == "":
		return mongoerr.New(mongoerr.CodeFieldPathEmpty, "FieldPath field names may not be empty strings.")
	case name[0] == '$' && !fieldPathAllowedDollarPrefixed[name]:
		return mongoerr.Newf(mongoerr.CodeFieldPathDollar, "FieldPath field names may not start with '$', given '%s'.", name)
	case strings.IndexByte(name, 0) >= 0:
		return mongoerr.Newf(mongoerr.CodeFieldPathNul, "FieldPath field names may not contain '\\0', given '%s'.", name)
	case strings.Contains(name, "."):
		return mongoerr.Newf(mongoerr.CodeFieldPathDot, "FieldPath field names may not contain '.', given '%s'.", name)
	}
	return nil
}

type mergePipeline struct {
	upd      update.Update
	letVars  *expr.Vars
	cell     *expr.Vars
	letExprs []expr.Expr
}

func parseMergePipeline(pc *pipeCtx, pipelineRV, letRV bson.RawValue, haveLet bool, whenNotMatched string) (*mergePipeline, error) {
	names, letExprs, err := parseMergeLet(pc.vars, letRV, haveLet, whenNotMatched)
	if err != nil {
		return nil, err
	}
	vars := pc.vars
	var cell *expr.Vars
	if len(names) > 0 {
		cell = expr.NewNestedVars(pc.vars, names)
		vars = cell
	}
	upd, err := update.Parse(pipelineRV, nil, func(spec bson.RawValue) (update.PipelineApplier, error) {
		return buildUpdatePipelineInScope(pc, spec, vars)
	})
	if err != nil {
		return nil, err
	}
	return &mergePipeline{upd: upd, letVars: pc.vars, cell: cell, letExprs: letExprs}, nil
}

func parseMergeLet(outer *expr.Vars, letRV bson.RawValue, haveLet bool, whenNotMatched string) ([]string, []expr.Expr, error) {
	var elems []bson.RawElement
	if haveLet {
		elems, _ = bson.Raw(letRV.Document()).Elements()
	} else {
		elems = []bson.RawElement{mergeLetNewElement()}
	}
	names := make([]string, 0, len(elems)+1)
	letExprs := make([]expr.Expr, 0, len(elems)+1)
	haveNew := false
	for _, le := range elems {
		if verr := expr.ValidateVarName(le.Key()); verr != nil {
			return nil, nil, verr
		}
		if le.Key() == "new" {
			s, ok := le.Value().StringValueOK()
			if !ok || s != "$$ROOT" {
				return nil, nil, mongoerr.New(mongoerr.CodeMergeLetReservedNew, "'let' may not define a value for the reserved 'new' variable other than '$$ROOT'")
			}
			haveNew = true
		}
		ex, perr := expr.ParseWith(le.Value(), outer)
		if perr != nil {
			return nil, nil, perr
		}
		names = append(names, le.Key())
		letExprs = append(letExprs, ex)
	}
	if haveLet && !haveNew && whenNotMatched == "insert" {
		le := mergeLetNewElement()
		ex, perr := expr.ParseWith(le.Value(), outer)
		if perr != nil {
			return nil, nil, perr
		}
		names = append(names, le.Key())
		letExprs = append(letExprs, ex)
	}
	return names, letExprs, nil
}

func mergeLetNewElement() bson.RawElement {
	raw, err := bson.Marshal(bson.D{{Key: "new", Value: "$$ROOT"}})
	if err != nil {
		panic(err)
	}
	elems, _ := bson.Raw(raw).Elements()
	return elems[0]
}

func (m *mergePipeline) apply(inDoc *value.Document) func(*value.Document) (bool, error) {
	return func(target *value.Document) (bool, error) {
		if m.cell != nil {
			vals := make([]value.Value, len(m.letExprs))
			ctx := (&expr.EvalCtx{Root: inDoc}).WithVars(m.letVars)
			for i, le := range m.letExprs {
				v, err := le.Eval(ctx)
				if err != nil {
					return false, err
				}
				vals[i] = v
			}
			m.cell.Bind(vals)
		}
		return m.upd.Apply(target, false, "")
	}
}

func mergeOnIncludesID(onFields []string) bool {
	for _, f := range onFields {
		if f == "_id" {
			return true
		}
	}
	return false
}

func mergeOnMatchRaw(inDoc *value.Document, onFields []string) (bson.Raw, error) {
	matchDoc := value.NewDocument()
	for _, f := range onFields {
		v := getNested(inDoc, strings.Split(f, "."))
		switch v.(type) {
		case value.Array:
			return nil, mongoerr.Newf(mongoerr.CodeMergeOnFieldArray, "$merge write error: 'on' field '%s' is an array", f)
		case value.Missing, value.Null, value.Undefined:
			return nil, mongoerr.Newf(mongoerr.CodeMergeOnFieldBad, "$merge write error: 'on' field '%s' cannot be missing, null, undefined or an array", f)
		}
		matchDoc.Set(f, v)
	}
	raw, err := matchDoc.ToRaw()
	if err != nil {
		return nil, mongoerr.Internal("encode $merge match: " + err.Error())
	}
	return raw, nil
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
			if err := checkMergeImmutableID(target, inDoc); err != nil {
				return false, err
			}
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
			if err := checkMergeImmutableID(target, inDoc); err != nil {
				return false, err
			}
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

func checkMergeImmutableID(target, inDoc *value.Document) error {
	inID, hasIn := inDoc.Get("_id")
	if !hasIn || value.IsMissing(inID) {
		return nil
	}
	targetID, hasTarget := target.Get("_id")
	if hasTarget && !value.IsMissing(targetID) && value.Compare(targetID, inID) != 0 {
		return mongoerr.New(mongoerr.CodeImmutableField,
			"Performing an update on the path '_id' would modify the immutable field '_id'")
	}
	return nil
}
