package command

import (
	"sort"
	"strings"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/query"
	"github.com/greatliontech/moncko/internal/store"
	"github.com/greatliontech/moncko/internal/value"
	"github.com/greatliontech/moncko/internal/wire"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/x/bsonx/bsoncore"
)

// pipeCtx carries what a stage needs beyond its own document stream: the store and database, so a
// sub-pipeline stage ($unionWith, and later $lookup/$facet) can read another collection and run a
// nested pipeline. It is threaded through parsePipeline/parseStage so nesting composes.
type pipeCtx struct {
	store *store.Store
	db    string
}

// aggregate runs an aggregation pipeline over a collection and returns the first cursor batch. The
// pipeline is an ordered list of stages, each transforming the document stream; moncko executes them
// eagerly (materializing between stages), which is result-identical to mongod's lazy pull-stream — the
// reordering optimizer is a performance concern, not a parity one (pipeline.md §6), so an unoptimized
// pipeline yields the same results. Computed-field constant errors still surface at parse via the
// expr/query Optimize already wired in. The implemented stages (single-collection reshape over the
// existing query+expr+value layers) are listed in implementedStages; other real stages are recognized
// (knownStages) and loud-unimplemented, and an unregistered stage name is mongod's 40324.
func (d *Dispatcher) aggregate(req *wire.Request) (bson.D, error) {
	collName, ok := req.Body.Lookup(req.Command).StringValueOK()
	if !ok {
		return nil, mongoerr.Unimplemented("collectionless aggregate") // aggregate: 1 (e.g. $documents) is deferred
	}
	for _, opt := range []string{"collation", "hint", "explain"} {
		if present(req.Body, opt) {
			return nil, mongoerr.Unimplemented("aggregate option " + opt)
		}
	}
	db := strVal(req.Body, "$db")
	stages, err := parsePipeline(&pipeCtx{store: d.store, db: db}, req.Body.Lookup("pipeline"))
	if err != nil {
		return nil, err
	}
	ns := db + "." + collName
	docs := d.store.Find(ns)
	for _, st := range stages {
		if docs, err = st(docs); err != nil {
			return nil, err
		}
	}
	first, rest := splitBatch(docs, batchLimit(req.Body))
	id := int64(0)
	if len(rest) > 0 {
		id = d.cursors.register(ns, rest)
	}
	return cursorReply("firstBatch", id, ns, first), nil
}

// stageFn transforms the document stream for one pipeline stage.
type stageFn func([]bson.Raw) ([]bson.Raw, error)

// parsePipeline compiles the pipeline array into ordered stage functions. Parse IS validation: a
// malformed stage, a bad $limit/$skip/$count argument, or an unknown stage all error here, before any
// document is examined.
func parsePipeline(pc *pipeCtx, rv bson.RawValue) ([]stageFn, error) {
	arr, ok := rv.ArrayOK()
	if !ok {
		return nil, mongoerr.New(mongoerr.CodeTypeMismatch, "'pipeline' option must be specified as an array")
	}
	elems, err := bson.Raw(arr).Elements()
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed pipeline")
	}
	// Pass 1 (lite parse): every stage object's NAME must be a recognized stage, else 40324 — mongod's
	// lite parser validates all stage names before any stage's contents, so a later unknown stage's
	// error outranks an earlier stage's content-parse error.
	stageObjs := make([]bson.Raw, 0, len(elems))
	for _, e := range elems {
		stageObj, ok := e.Value().DocumentOK()
		if !ok {
			return nil, mongoerr.New(mongoerr.CodeTypeMismatch, "Each element of the 'pipeline' array must be an object")
		}
		if fields, _ := bson.Raw(stageObj).Elements(); len(fields) >= 1 {
			if name := fields[0].Key(); !implementedStages[name] && !knownStages[name] {
				return nil, mongoerr.Newf(mongoerr.CodeUnknownStage, "Unrecognized pipeline stage name: '%s'", name)
			}
		}
		stageObjs = append(stageObjs, bson.Raw(stageObj))
	}
	// Pass 2 (full parse): compile each stage's contents.
	stages := make([]stageFn, 0, len(stageObjs))
	for _, so := range stageObjs {
		st, err := parseStage(pc, so)
		if err != nil {
			return nil, err
		}
		stages = append(stages, st)
	}
	return stages, nil
}

// implementedStages are the pipeline stages moncko executes (the rest of the real stages loud-fail via
// knownStages, and an unregistered name is 40324).
var implementedStages = map[string]bool{
	"$match": true, "$sort": true, "$limit": true, "$skip": true, "$count": true,
	"$addFields": true, "$set": true, "$project": true, "$unset": true, "$group": true, "$unwind": true,
	"$replaceRoot": true, "$replaceWith": true, "$unionWith": true,
}

func parseStage(pc *pipeCtx, stageObj bson.Raw) (stageFn, error) {
	fields, err := stageObj.Elements()
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed pipeline stage")
	}
	if len(fields) != 1 {
		return nil, mongoerr.New(mongoerr.CodeStageOneField, "A pipeline stage specification object must contain exactly one field.")
	}
	name := fields[0].Key()
	spec := fields[0].Value()
	switch name {
	case "$match":
		matcher, err := query.Parse(subDocOf(spec))
		if err != nil {
			return nil, err
		}
		return func(docs []bson.Raw) ([]bson.Raw, error) { return d2match(docs, matcher) }, nil
	case "$sort":
		less, err := sortLess(subDocOf(spec))
		if err != nil {
			return nil, err
		}
		return func(docs []bson.Raw) ([]bson.Raw, error) {
			out := append([]bson.Raw(nil), docs...)
			sort.SliceStable(out, func(i, j int) bool { return less(out[i], out[j]) })
			return out, nil
		}, nil
	case "$limit":
		n, ok := pipelineInt(spec)
		if !ok || n <= 0 {
			return nil, mongoerr.New(mongoerr.CodeLimitNotPositive, "the limit must be positive")
		}
		return func(docs []bson.Raw) ([]bson.Raw, error) {
			if int64(len(docs)) > n {
				return docs[:n], nil
			}
			return docs, nil
		}, nil
	case "$skip":
		n, ok := pipelineInt(spec)
		if !ok || n < 0 {
			return nil, mongoerr.New(mongoerr.CodeSkipNegative, "Argument to $skip cannot be negative")
		}
		return func(docs []bson.Raw) ([]bson.Raw, error) {
			if int64(len(docs)) > n {
				return docs[n:], nil
			}
			return nil, nil
		}, nil
	case "$count":
		field, err := countField(spec)
		if err != nil {
			return nil, err
		}
		return func(docs []bson.Raw) ([]bson.Raw, error) {
			if len(docs) == 0 {
				return nil, nil // $group over an empty stream yields no group → no output document
			}
			idx, dst := bsoncore.AppendDocumentStart(nil)
			dst = bsoncore.AppendInt32Element(dst, field, int32(len(docs)))
			dst, _ = bsoncore.AppendDocumentEnd(dst, idx)
			return []bson.Raw{bson.Raw(dst)}, nil
		}, nil
	case "$addFields", "$set":
		if spec.Type != bson.TypeEmbeddedDocument {
			return nil, mongoerr.Newf(mongoerr.CodeProjectSpecNotObject, "%s specification stage must be an object", name)
		}
		exec, err := parseAddFields(subDocOf(spec))
		if err != nil {
			return nil, err
		}
		return exec.stage, nil
	case "$project":
		if spec.Type != bson.TypeEmbeddedDocument {
			return nil, mongoerr.New(mongoerr.CodeProjectNotObject, "$project specification must be an object")
		}
		exec, err := parseProject(subDocOf(spec), false) // aggregate: an empty $project is 51272
		if err != nil {
			return nil, err
		}
		return exec.stage, nil
	case "$unset":
		exec, err := parseUnset(spec)
		if err != nil {
			return nil, err
		}
		return exec.stage, nil
	case "$group":
		if spec.Type != bson.TypeEmbeddedDocument {
			return nil, mongoerr.New(mongoerr.CodeGroupNotObject, "a group's fields must be specified in an object")
		}
		g, err := parseGroup(subDocOf(spec))
		if err != nil {
			return nil, err
		}
		return g.stage, nil
	case "$unwind":
		u, err := parseUnwind(spec)
		if err != nil {
			return nil, err
		}
		return u.stage, nil
	case "$replaceRoot", "$replaceWith":
		r, err := parseReplaceRoot(name, spec)
		if err != nil {
			return nil, err
		}
		return r.stage, nil
	case "$unionWith":
		return parseUnionWith(pc, spec)
	}
	if knownStages[name] {
		return nil, mongoerr.Unimplemented("aggregation stage " + name)
	}
	return nil, mongoerr.Newf(mongoerr.CodeUnknownStage, "Unrecognized pipeline stage name: '%s'", name)
}

// parseUnionWith compiles a $unionWith stage (document_source_union_with.cpp). The spec is a foreign
// collection name (string form) or an object {coll?, pipeline?} — a strict IDL, so an unknown field is
// 40415. The stage emits its input stream unchanged, then the foreign collection run through the
// optional sub-pipeline appended after it (a union-ALL: no dedup, input first). A non-object/non-string
// spec is FailedToParse; a coll-less object must begin its pipeline with a collectionless source
// ($documents) else FailedToParse — moncko does not implement $documents, so a valid coll-less
// $unionWith reaches the loud-unimplemented path during sub-parse.
func parseUnionWith(pc *pipeCtx, spec bson.RawValue) (stageFn, error) {
	var collName string
	var subRV bson.RawValue
	var haveColl, havePipeline bool
	switch spec.Type {
	case bson.TypeString:
		collName, haveColl = spec.StringValue(), true
	case bson.TypeEmbeddedDocument:
		elems, _ := bson.Raw(spec.Document()).Elements()
		for _, e := range elems {
			switch e.Key() {
			case "coll":
				s, ok := e.Value().StringValueOK()
				if !ok {
					return nil, mongoerr.New(mongoerr.CodeTypeMismatch, "BSON field '$unionWith.coll' is the wrong type, expected string")
				}
				collName, haveColl = s, true
			case "pipeline":
				subRV, havePipeline = e.Value(), true
			default:
				return nil, mongoerr.Newf(mongoerr.CodeIDLUnknownField, "BSON field '$unionWith.%s' is an unknown field.", e.Key())
			}
		}
	default:
		return nil, mongoerr.Newf(mongoerr.CodeFailedToParse,
			"the $unionWith stage specification must be an object or string, but found %s", spec.Type.String())
	}
	if !haveColl && !collectionlessPipelineOK(havePipeline, subRV) {
		return nil, mongoerr.New(mongoerr.CodeFailedToParse,
			"$unionWith stage without explicit collection must have a pipeline with $documents as first stage.")
	}
	var subStages []stageFn
	if havePipeline {
		ss, err := parsePipeline(pc, subRV)
		if err != nil {
			return nil, err
		}
		subStages = ss
	}
	foreignNs := pc.db + "." + collName
	return func(docs []bson.Raw) ([]bson.Raw, error) {
		foreign := pc.store.Find(foreignNs)
		var err error
		for _, st := range subStages {
			if foreign, err = st(foreign); err != nil {
				return nil, err
			}
		}
		out := make([]bson.Raw, 0, len(docs)+len(foreign))
		out = append(out, docs...)
		out = append(out, foreign...)
		return out, nil
	}, nil
}

// collectionlessPipelineOK reports whether a coll-less $unionWith pipeline is valid: present, non-empty,
// and beginning with a collectionless source ($documents / $queue) — validateUnionWithCollectionlessPipeline.
func collectionlessPipelineOK(havePipeline bool, subRV bson.RawValue) bool {
	if !havePipeline {
		return false
	}
	arr, ok := subRV.ArrayOK()
	if !ok {
		return false
	}
	es, _ := bson.Raw(arr).Elements()
	if len(es) == 0 {
		return false
	}
	first, ok := es[0].Value().DocumentOK()
	if !ok {
		return false
	}
	fe, _ := bson.Raw(first).Elements()
	return len(fe) > 0 && (fe[0].Key() == "$documents" || fe[0].Key() == "$queue")
}

// d2match filters docs by the matcher (decode-on-demand, returning the byte-faithful stored raw).
func d2match(docs []bson.Raw, m query.MatchExpr) ([]bson.Raw, error) {
	var out []bson.Raw
	for _, raw := range docs {
		doc, err := value.FromRaw(raw)
		if err != nil {
			return nil, mongoerr.Internal("decode stored document: " + err.Error())
		}
		ok, err := m.Matches(doc, nil)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, raw)
		}
	}
	return out, nil
}

// subDocOf returns the embedded document of a stage spec, or a non-nil empty document if it is not a
// document (so e.g. {$match: <non-doc>} parses as an empty filter — the parser then validates).
func subDocOf(rv bson.RawValue) bson.Raw {
	if d, ok := rv.DocumentOK(); ok {
		return bson.Raw(d)
	}
	return nil
}

// pipelineInt reads a $limit/$skip argument as an integer (int/long, or an integral double).
func pipelineInt(rv bson.RawValue) (int64, bool) {
	switch rv.Type {
	case bson.TypeInt32:
		return int64(rv.Int32()), true
	case bson.TypeInt64:
		return rv.Int64(), true
	case bson.TypeDouble:
		if d := rv.Double(); d == float64(int64(d)) {
			return int64(d), true
		}
	}
	return 0, false
}

// countField validates a $count field name (document_source_count.cpp): a non-empty string, not
// $-prefixed and not containing a NUL or '.'.
func countField(rv bson.RawValue) (string, error) {
	s, ok := rv.StringValueOK()
	if !ok {
		return "", mongoerr.New(mongoerr.CodeCountFieldType, "the count field must be a non-empty string")
	}
	switch {
	case s == "":
		return "", mongoerr.New(mongoerr.CodeCountFieldType, "the count field must be a non-empty string")
	case s[0] == '$':
		return "", mongoerr.New(mongoerr.CodeCountFieldDollar, "the count field cannot be a $-prefixed path")
	case strings.IndexByte(s, 0) >= 0:
		return "", mongoerr.New(mongoerr.CodeCountFieldNul, "the count field cannot contain a null byte")
	case strings.Contains(s, "."):
		return "", mongoerr.New(mongoerr.CodeCountFieldDot, "the count field cannot contain '.'")
	}
	return s, nil
}

// knownStages is every real v8.0 aggregation stage moncko recognizes but has not implemented yet (so it
// loud-fails CommandNotSupported, distinct from mongod's 16436 for an unregistered name). The
// implemented stages ($match/$sort/$limit/$skip/$count) are handled above and are not listed here.
var knownStages = map[string]bool{
	"$redact": true, "$sortByCount": true, "$sample": true,
	"$bucket": true, "$bucketAuto": true, "$lookup": true, "$graphLookup": true,
	"$facet": true, "$documents": true, "$densify": true, "$fill": true,
	"$setWindowFields": true, "$out": true, "$merge": true, "$collStats": true, "$indexStats": true,
	"$listCatalog": true, "$listSessions": true, "$listLocalSessions": true, "$planCacheStats": true,
	"$currentOp": true, "$geoNear": true, "$search": true, "$searchMeta": true, "$vectorSearch": true,
	"$listSearchIndexes": true, "$changeStream": true, "$queryStats": true, "$indexes": true,
}
