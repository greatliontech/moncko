package pipeline

import (
	"math"
	"math/rand/v2"
	"sort"
	"strings"

	"github.com/greatliontech/moncko/internal/expr"
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/query"
	"github.com/greatliontech/moncko/internal/store"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/x/bsonx/bsoncore"
)

// Context carries the non-stream dependencies a pipeline needs: the backing store, database name,
// optional correlated expression variables, and the immediately enclosing sub-pipeline container.
type Context struct {
	Store        *store.Store
	DB           string
	Vars         *expr.Vars
	SubContainer string
}

// pipeCtx carries what a stage needs beyond its own document stream: the store and database, so a
// sub-pipeline stage ($unionWith, $lookup, $facet) can read another collection and run a nested
// pipeline. It is threaded through parsePipeline/parseStage so nesting composes. vars is the
// correlated-variable cell of an enclosing $lookup sub-pipeline (nil at the top level and in
// non-correlated sub-pipelines); expression-bearing stages thread it so $$var resolves to the
// per-input-document binding, including nested sub-pipelines and desugared stages.
type pipeCtx struct {
	store *store.Store
	db    string
	vars  *expr.Vars
	// subContainer is the immediately-enclosing sub-pipeline container ("$lookup" / "$unionWith"), or ""
	// at the top level. The write stages ($out/$merge) are disallowed inside one (51047 / 31441); $facet
	// blocks them earlier via facetDisallowed (40600).
	subContainer string
}

func (c Context) pipeCtx() *pipeCtx {
	return &pipeCtx{store: c.Store, db: c.DB, vars: c.Vars, subContainer: c.SubContainer}
}

// Pipeline is a parsed, validated aggregation pipeline: an ordered stage AST with executable stage
// payloads. Optimize is an explicit lifecycle step even while the current optimizer has no
// result-changing rewrites to apply; parse-time expression/query optimization already happens inside
// stage parsing.
type Pipeline struct{ stages []pipelineStage }

// Parse compiles the pipeline array into an ordered stage executor. Parse IS validation: malformed
// stages, bad stage arguments, and unknown stage names error before any document is examined.
func Parse(ctx Context, rv bson.RawValue) (*Pipeline, error) {
	stages, err := parsePipelineStages(ctx.pipeCtx(), rv)
	if err != nil {
		return nil, err
	}
	return &Pipeline{stages: stages}, nil
}

// Optimize runs the pipeline optimizer lifecycle. The currently implemented rewrites are all
// result-preserving performance concerns (pipeline.md §6), so there is no work to apply here yet;
// parse-time constant folding remains owned by the stage/expression parsers.
func (p *Pipeline) Optimize() error { return nil }

// RunRaw executes the parsed pipeline over raw BSON input and returns raw BSON output at the cursor
// edge. Stored documents enter as raw bytes; pipeline stages operate over value.Document internally.
func (p *Pipeline) RunRaw(raws []bson.Raw) ([]bson.Raw, error) {
	docs, err := rawToDocuments(raws, "stored document")
	if err != nil {
		return nil, err
	}
	docs, err = p.RunDocuments(docs)
	if err != nil {
		return nil, err
	}
	return documentsToRaw(docs, "pipeline document")
}

// RunDocuments executes the parsed pipeline over a value.Document stream, preserving inter-stage
// tombstones and raw/materialized state.
func (p *Pipeline) RunDocuments(docs []*value.Document) ([]*value.Document, error) {
	var err error
	for _, st := range p.stages {
		if docs, err = st.op(docs); err != nil {
			return nil, err
		}
	}
	return docs, nil
}

// RawStage transforms a BSON document stream for one compiled pipeline segment.
type RawStage func([]bson.Raw) ([]bson.Raw, error)

type stageFn = RawStage

// docStreamOp transforms a value.Document stream while preserving raw-backed/materialized state across
// document-preserving stages.
type docStreamOp func([]*value.Document) ([]*value.Document, error)

// pipelineStage is the single parsed representation of an aggregation stage. Aggregate execution uses
// op; update pipelines additionally reuse docStage for the six SingleDocumentTransformation stages, so
// those stages are parsed once for validation and execution. rawBoundary records the explicit legacy
// BSON boundary for stages not yet ported to a native Document executor.
type pipelineStage struct {
	name        string
	op          docStreamOp
	docStage    docStage
	rawBoundary bool
}

// parsePipeline compiles the pipeline array into ordered stage functions. Parse IS validation: a
// malformed stage, a bad $limit/$skip/$count argument, or an unknown stage all error here, before any
// document is examined.
func parsePipeline(pc *pipeCtx, rv bson.RawValue) ([]docStreamOp, error) {
	stages, err := parsePipelineStages(pc, rv)
	if err != nil {
		return nil, err
	}
	pipe := &Pipeline{stages: stages}
	if err := pipe.Optimize(); err != nil {
		return nil, err
	}
	ops := make([]docStreamOp, len(pipe.stages))
	for i, st := range pipe.stages {
		ops[i] = st.op
	}
	return ops, nil
}

func parsePipelineStages(pc *pipeCtx, rv bson.RawValue) ([]pipelineStage, error) {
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
	// Pass 2 (full parse): compile each stage's contents. The pipeline's default boundary is
	// value.Document, not BSON, because raw/materialized state is observable for duplicate-field
	// projection behaviour. Stages that still have raw implementations cross that boundary explicitly via
	// rawStageOp.
	stages := make([]pipelineStage, 0, len(stageObjs))
	countDocumentsShape := isCountDocumentsShape(stageObjs)
	for _, so := range stageObjs {
		fields, _ := so.Elements()
		if len(fields) != 1 {
			st, err := parseStage(pc, so)
			if err != nil {
				return nil, err
			}
			stages = append(stages, pipelineStage{op: rawStageOp(st), rawBoundary: true})
			continue
		}
		name := fields[0].Key()
		spec := fields[0].Value()
		sbeMatch := countDocumentsShape && len(stages) == 0 && name == "$match"
		if st, ok, err := parseDocStreamStage(pc, name, spec, sbeMatch); ok || err != nil {
			if err != nil {
				return nil, err
			}
			stages = append(stages, st)
			continue
		}
		st, err := parseStage(pc, so)
		if err != nil {
			return nil, err
		}
		stages = append(stages, pipelineStage{name: name, op: rawStageOp(st), rawBoundary: true})
	}
	// Pass 3 (position): a collectionless source ($documents) is only valid as the FIRST stage and a
	// write stage ($out/$merge) only as the LAST (pipeline.cpp validateCommon, PositionRequirement
	// kFirst→40602 / kLast→40601). Checked after full parse so a stage content error outranks it.
	for i, so := range stageObjs {
		fields, _ := so.Elements()
		if len(fields) == 0 {
			continue
		}
		name := fields[0].Key()
		if i != 0 && collectionlessSource[name] {
			return nil, mongoerr.Newf(mongoerr.CodeStageFirstOnly, "%s is only valid as the first stage in a pipeline", name)
		}
		if i != len(stageObjs)-1 && writeStages[name] {
			return nil, mongoerr.Newf(mongoerr.CodeStageLastOnly, "%s can only be the final stage in the pipeline", name)
		}
	}
	return stages, nil
}

func rawStageOp(st stageFn) docStreamOp {
	return func(docs []*value.Document) ([]*value.Document, error) {
		raws, err := documentsToRaw(docs, "raw-stage input")
		if err != nil {
			return nil, err
		}
		outRaw, err := st(raws)
		if err != nil {
			return nil, err
		}
		out, err := rawToDocuments(outRaw, "raw-stage output")
		if err != nil {
			return nil, err
		}
		for _, doc := range out {
			doc.MarkMaterialized()
		}
		return out, nil
	}
}

func rawStagePreserveIdenticalOp(st stageFn) docStreamOp {
	return func(docs []*value.Document) ([]*value.Document, error) {
		raws, err := documentsToRaw(docs, "raw-stage input")
		if err != nil {
			return nil, err
		}
		states := map[string][]bool{}
		for i, raw := range raws {
			states[string(raw)] = append(states[string(raw)], docs[i].RawBacked())
		}
		outRaw, err := st(raws)
		if err != nil {
			return nil, err
		}
		out, err := rawToDocuments(outRaw, "raw-stage output")
		if err != nil {
			return nil, err
		}
		for i, doc := range out {
			key := string(outRaw[i])
			state := states[key]
			if len(state) == 0 {
				doc.MarkMaterialized()
				continue
			}
			states[key] = state[1:]
			if state[0] {
				doc.MarkRawBacked()
			} else {
				doc.MarkMaterialized()
			}
		}
		return out, nil
	}
}

func rawToDocuments(raws []bson.Raw, label string) ([]*value.Document, error) {
	docs := make([]*value.Document, len(raws))
	for i, raw := range raws {
		doc, err := value.FromRaw(raw)
		if err != nil {
			return nil, mongoerr.Internal("decode " + label + ": " + err.Error())
		}
		docs[i] = doc
	}
	return docs, nil
}

func documentsToRaw(docs []*value.Document, label string) ([]bson.Raw, error) {
	raws := make([]bson.Raw, len(docs))
	for i, doc := range docs {
		raw, err := doc.ToRaw()
		if err != nil {
			return nil, mongoerr.Internal("encode " + label + ": " + err.Error())
		}
		raws[i] = raw
	}
	return raws, nil
}

func cloneDocSlice(docs []*value.Document) []*value.Document {
	out := make([]*value.Document, len(docs))
	for i, doc := range docs {
		out[i] = doc.DeepClone()
	}
	return out
}

func parseDocStreamStage(pc *pipeCtx, name string, spec bson.RawValue, sbeMatch bool) (pipelineStage, bool, error) {
	switch name {
	case "$match":
		var matcher query.MatchExpr
		var err error
		if sbeMatch {
			matcher, err = query.ParseInScopeSBE(subDocOf(spec), pc.vars)
		} else {
			matcher, err = query.ParseInScope(subDocOf(spec), pc.vars)
		}
		if err != nil {
			return pipelineStage{}, true, err
		}
		op := func(docs []*value.Document) ([]*value.Document, error) {
			out := docs[:0]
			for _, doc := range docs {
				ok, err := matcher.Matches(doc, nil)
				if err != nil {
					return nil, err
				}
				if ok {
					out = append(out, doc)
				}
			}
			return out, nil
		}
		return pipelineStage{name: name, op: op}, true, nil
	case "$sort":
		sortSpec := subDocOf(spec)
		if err := validateSortStageNonEmpty(sortSpec); err != nil {
			return pipelineStage{}, true, err
		}
		less, check, err := sortLess(sortSpec)
		if err != nil {
			return pipelineStage{}, true, err
		}
		op := func(docs []*value.Document) ([]*value.Document, error) {
			raws := make([]bson.Raw, len(docs))
			for i, doc := range docs {
				raw, err := doc.ToRaw()
				if err != nil {
					return nil, mongoerr.Internal("encode sort document: " + err.Error())
				}
				raws[i] = raw
			}
			if ce := check(raws); ce != nil {
				return nil, ce
			}
			idx := make([]int, len(docs))
			for i := range idx {
				idx[i] = i
			}
			sort.SliceStable(idx, func(i, j int) bool { return less(raws[idx[i]], raws[idx[j]]) })
			out := make([]*value.Document, len(docs))
			for i, old := range idx {
				out[i] = docs[old]
			}
			return out, nil
		}
		return pipelineStage{name: name, op: op}, true, nil
	case "$limit":
		n, ok := pipelineInt(spec)
		if !ok || n <= 0 {
			return pipelineStage{}, true, mongoerr.New(mongoerr.CodeLimitNotPositive, "the limit must be positive")
		}
		op := func(docs []*value.Document) ([]*value.Document, error) {
			if int64(len(docs)) > n {
				return docs[:n], nil
			}
			return docs, nil
		}
		return pipelineStage{name: name, op: op}, true, nil
	case "$skip":
		n, ok := pipelineInt(spec)
		if !ok || n < 0 {
			return pipelineStage{}, true, mongoerr.New(mongoerr.CodeSkipNegative, "Argument to $skip cannot be negative")
		}
		op := func(docs []*value.Document) ([]*value.Document, error) {
			if int64(len(docs)) > n {
				return docs[n:], nil
			}
			return nil, nil
		}
		return pipelineStage{name: name, op: op}, true, nil
	case "$addFields", "$set", "$project", "$unset", "$replaceRoot", "$replaceWith":
		st, err := parseDocStage(pc, name, spec)
		if err != nil {
			return pipelineStage{}, true, err
		}
		return pipelineStage{name: name, op: docStageStreamOp(st), docStage: st}, true, nil
	case "$unwind":
		u, err := parseUnwind(spec)
		if err != nil {
			return pipelineStage{}, true, err
		}
		op := func(docs []*value.Document) ([]*value.Document, error) {
			var out []*value.Document
			for _, doc := range docs {
				out = append(out, u.unwind(doc)...)
			}
			return out, nil
		}
		return pipelineStage{name: name, op: op}, true, nil
	case "$redact":
		r, err := parseRedactStage(spec, pc.vars)
		if err != nil {
			return pipelineStage{}, true, err
		}
		op := func(docs []*value.Document) ([]*value.Document, error) {
			out := make([]*value.Document, 0, len(docs))
			for _, doc := range docs {
				red, keep, err := r.redactObject(doc, doc)
				if err != nil {
					return nil, err
				}
				if keep {
					out = append(out, red)
				}
			}
			return out, nil
		}
		return pipelineStage{name: name, op: op}, true, nil
	case "$sample":
		size, err := parseSampleSize(spec)
		if err != nil {
			return pipelineStage{}, true, err
		}
		op := func(docs []*value.Document) ([]*value.Document, error) {
			if size == 0 || len(docs) == 0 {
				return nil, nil
			}
			out := append([]*value.Document(nil), docs...)
			rand.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
			if int64(len(out)) > size {
				out = out[:size]
			}
			return out, nil
		}
		return pipelineStage{name: name, op: op}, true, nil
	case "$lookup":
		l, err := parseLookupExec(pc, spec)
		if err != nil {
			return pipelineStage{}, true, err
		}
		return pipelineStage{name: name, op: l.apply}, true, nil
	case "$graphLookup":
		g, err := parseGraphLookupExec(pc, spec)
		if err != nil {
			return pipelineStage{}, true, err
		}
		return pipelineStage{name: name, op: g.apply}, true, nil
	case "$unionWith":
		u, err := parseUnionWithExec(pc, spec)
		if err != nil {
			return pipelineStage{}, true, err
		}
		return pipelineStage{name: name, op: u.apply}, true, nil
	case "$facet":
		f, err := parseFacetExec(pc, spec)
		if err != nil {
			return pipelineStage{}, true, err
		}
		return pipelineStage{name: name, op: f.apply}, true, nil
	case "$densify":
		st, err := parseDensify(pc, spec)
		if err != nil {
			return pipelineStage{}, true, err
		}
		return pipelineStage{name: name, op: rawStagePreserveIdenticalOp(st), rawBoundary: true}, true, nil
	}
	return pipelineStage{}, false, nil
}

func docStageStreamOp(st docStage) docStreamOp {
	return func(docs []*value.Document) ([]*value.Document, error) {
		out := make([]*value.Document, 0, len(docs))
		for _, doc := range docs {
			res, err := st.apply(doc)
			if err != nil {
				return nil, err
			}
			out = append(out, res)
		}
		return out, nil
	}
}

func isCountDocumentsShape(stageObjs []bson.Raw) bool {
	if len(stageObjs) < 2 || stageName(stageObjs[0]) != "$match" {
		return false
	}
	i := 1
	if i < len(stageObjs) && stageName(stageObjs[i]) == "$skip" {
		i++
	}
	if i < len(stageObjs) && stageName(stageObjs[i]) == "$limit" {
		i++
	}
	if i != len(stageObjs)-1 || stageName(stageObjs[i]) != "$group" {
		return false
	}
	fields, _ := stageObjs[i].Elements()
	return len(fields) == 1 && isCountDocumentsGroup(fields[0].Value())
}

func stageName(stageObj bson.Raw) string {
	fields, _ := stageObj.Elements()
	if len(fields) != 1 {
		return ""
	}
	return fields[0].Key()
}

func isCountDocumentsGroup(rv bson.RawValue) bool {
	doc, ok := rv.DocumentOK()
	if !ok {
		return false
	}
	elems, err := bson.Raw(doc).Elements()
	if err != nil || len(elems) != 2 {
		return false
	}
	seenID, seenN := false, false
	for _, e := range elems {
		switch e.Key() {
		case "_id":
			seenID = numericOne(e.Value())
		case "n":
			seenN = isSumOne(e.Value())
		default:
			return false
		}
	}
	return seenID && seenN
}

func isSumOne(rv bson.RawValue) bool {
	doc, ok := rv.DocumentOK()
	if !ok {
		return false
	}
	elems, err := bson.Raw(doc).Elements()
	return err == nil && len(elems) == 1 && elems[0].Key() == "$sum" && numericOne(elems[0].Value())
}

func numericOne(rv bson.RawValue) bool {
	switch rv.Type {
	case bson.TypeInt32:
		return rv.Int32() == 1
	case bson.TypeInt64:
		return rv.Int64() == 1
	case bson.TypeDouble:
		return rv.Double() == 1
	}
	return false
}

func parseDocStage(pc *pipeCtx, name string, spec bson.RawValue) (docStage, error) {
	switch name {
	case "$addFields", "$set":
		if spec.Type != bson.TypeEmbeddedDocument {
			return nil, mongoerr.Newf(mongoerr.CodeProjectSpecNotObject, "%s specification stage must be an object", name)
		}
		return parseAddFields(subDocOf(spec), pc.vars)
	case "$project":
		if spec.Type != bson.TypeEmbeddedDocument {
			return nil, mongoerr.New(mongoerr.CodeProjectNotObject, "$project specification must be an object")
		}
		return parseProject(subDocOf(spec), false, false, pc.vars)
	case "$unset":
		return parseUnset(spec)
	default:
		return parseReplaceRoot(name, spec, pc.vars)
	}
}

// writeStages are the pipeline write stages ($out/$merge): PositionRequirement::kLast, and disallowed
// inside a $lookup/$unionWith/$facet sub-pipeline (see parseStage's subContainer guard + facetDisallowed).
var writeStages = map[string]bool{"$out": true, "$merge": true}

// implementedStages are the pipeline stages moncko executes (the rest of the real stages loud-fail via
// knownStages, and an unregistered name is 40324).
var implementedStages = map[string]bool{
	"$match": true, "$sort": true, "$limit": true, "$skip": true, "$count": true,
	"$addFields": true, "$set": true, "$project": true, "$unset": true, "$group": true, "$unwind": true,
	"$replaceRoot": true, "$replaceWith": true, "$unionWith": true, "$facet": true, "$lookup": true,
	"$graphLookup": true, "$bucket": true, "$bucketAuto": true, "$sortByCount": true, "$sample": true,
	"$redact": true, "$documents": true, "$out": true, "$merge": true, "$setWindowFields": true,
	"$fill": true, "$densify": true,
}

// facetDisallowed are the stages mongod forbids inside a $facet sub-pipeline (StageConstraints
// FacetRequirement::kNotAllowed) — output stages, initial sources, and $facet itself (no nesting). A
// sub-pipeline containing one is 40600. (Of the stages moncko implements, only $facet is disallowed;
// the rest of this set is unimplemented anyway, so listing it keeps the error code faithful to mongod
// rather than degrading to the loud-unimplemented path.)
var facetDisallowed = map[string]bool{
	"$facet": true, "$out": true, "$merge": true, "$collStats": true, "$indexStats": true,
	"$planCacheStats": true, "$currentOp": true, "$geoNear": true, "$documents": true,
	"$changeStream": true, "$listSessions": true, "$listLocalSessions": true, "$listCatalog": true,
	"$queryStats": true, "$listSampledQueries": true, "$listSearchIndexes": true, "$vectorSearch": true,
	"$changeStreamSplitLargeEvent": true, "$operationMetrics": true, "$querySettings": true,
	"$search": true, "$searchBeta": true,
	"$_internalAllCollectionStats": true, "$_internalApplyOplogUpdate": true,
	"$_internalChangeStreamAddPostImage": true, "$_internalChangeStreamAddPreImage": true,
	"$_internalChangeStreamCheckInvalidate": true, "$_internalChangeStreamCheckResumability": true,
	"$_internalChangeStreamCheckTopologyChange": true, "$_internalChangeStreamHandleTopologyChange": true,
	"$_internalChangeStreamOplogMatch": true, "$_internalChangeStreamTransform": true,
	"$_internalChangeStreamUnwindTransaction": true, "$_internalConvertBucketIndexStats": true,
	"$_internalFindAndModifyImageLookup": true, "$_internalListCollections": true,
	"$_internalSearchIdLookup": true, "$_internalSearchMongotRemote": true,
	"$_internalShardServerInfo": true, "$_internalUnpackBucket": true, "$_unpackBucket": true,
	"$queue": true, "$setVariableFromSubPipeline": true,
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
	if pc.subContainer != "" && writeStages[name] { // $out/$merge are disallowed inside a $lookup/$unionWith sub-pipeline
		if pc.subContainer == "$unionWith" {
			return nil, mongoerr.Newf(mongoerr.CodeUnionStageNotAllow, "%s is not allowed within a $unionWith pipeline", name)
		}
		return nil, mongoerr.Newf(mongoerr.CodeLookupStageNotAllow, "%s is not allowed within a $lookup's sub-pipeline", name)
	}
	switch name {
	case "$match":
		matcher, err := query.ParseInScope(subDocOf(spec), pc.vars)
		if err != nil {
			return nil, err
		}
		return func(docs []bson.Raw) ([]bson.Raw, error) { return d2match(docs, matcher) }, nil
	case "$sort":
		sortSpec := subDocOf(spec)
		if err := validateSortStageNonEmpty(sortSpec); err != nil {
			return nil, err
		}
		less, check, err := sortLess(sortSpec)
		if err != nil {
			return nil, err
		}
		return func(docs []bson.Raw) ([]bson.Raw, error) {
			if ce := check(docs); ce != nil {
				return nil, ce
			}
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
		exec, err := parseAddFields(subDocOf(spec), pc.vars)
		if err != nil {
			return nil, err
		}
		return exec.stage, nil
	case "$project":
		if spec.Type != bson.TypeEmbeddedDocument {
			return nil, mongoerr.New(mongoerr.CodeProjectNotObject, "$project specification must be an object")
		}
		exec, err := parseProject(subDocOf(spec), false, false, pc.vars) // aggregate: an empty $project is 51272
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
		g, err := parseGroup(subDocOf(spec), pc.vars)
		if err != nil {
			return nil, err
		}
		g.sbeExpr = true
		return g.stage, nil
	case "$unwind":
		u, err := parseUnwind(spec)
		if err != nil {
			return nil, err
		}
		return u.stage, nil
	case "$replaceRoot", "$replaceWith":
		r, err := parseReplaceRoot(name, spec, pc.vars)
		if err != nil {
			return nil, err
		}
		return r.stage, nil
	case "$unionWith":
		return parseUnionWith(pc, spec)
	case "$facet":
		return parseFacet(pc, spec)
	case "$lookup":
		return parseLookup(pc, spec)
	case "$graphLookup":
		return parseGraphLookup(pc, spec)
	case "$sortByCount":
		return parseSortByCount(spec, pc.vars)
	case "$sample":
		return parseSample(spec)
	case "$redact":
		return parseRedact(pc, spec)
	case "$documents":
		return parseDocuments(spec, pc.vars)
	case "$out":
		return parseOut(pc, spec)
	case "$merge":
		return parseMerge(pc, spec)
	case "$bucket":
		return parseBucket(spec, pc.vars)
	case "$bucketAuto":
		return parseBucketAuto(spec, pc.vars)
	case "$setWindowFields":
		return parseSetWindowFields(spec, pc.vars)
	case "$fill":
		return parseFill(pc, spec)
	case "$densify":
		return parseDensify(pc, spec)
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
	u, err := parseUnionWithExec(pc, spec)
	if err != nil {
		return nil, err
	}
	return u.stage, nil
}

type unionWithExec struct {
	store     *store.Store
	foreignNs string
	subStages []docStreamOp
}

func parseUnionWithExec(pc *pipeCtx, spec bson.RawValue) (*unionWithExec, error) {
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
	var subStages []docStreamOp
	if havePipeline {
		ss, err := parsePipeline(&pipeCtx{store: pc.store, db: pc.db, vars: pc.vars, subContainer: "$unionWith"}, subRV)
		if err != nil {
			return nil, err
		}
		subStages = ss
	}
	foreignNs := pc.db + "." + collName
	return &unionWithExec{store: pc.store, foreignNs: foreignNs, subStages: subStages}, nil
}

func (u *unionWithExec) stage(raws []bson.Raw) ([]bson.Raw, error) {
	docs, err := rawToDocuments(raws, "unionWith input")
	if err != nil {
		return nil, err
	}
	outDocs, err := u.apply(docs)
	if err != nil {
		return nil, err
	}
	return documentsToRaw(outDocs, "unionWith output")
}

func (u *unionWithExec) apply(docs []*value.Document) ([]*value.Document, error) {
	foreign, err := rawToDocuments(u.store.Find(u.foreignNs), "unionWith foreign")
	if err != nil {
		return nil, err
	}
	for _, st := range u.subStages {
		if foreign, err = st(foreign); err != nil {
			return nil, err
		}
	}
	out := make([]*value.Document, 0, len(docs)+len(foreign))
	out = append(out, docs...)
	out = append(out, foreign...)
	return out, nil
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

// facetPipeline is one named sub-pipeline of a $facet.
type facetPipeline struct {
	name   string
	stages []docStreamOp
}

// parseFacet compiles a $facet stage (document_source_facet.cpp): a non-empty object mapping output
// field names to sub-pipelines. Every sub-pipeline runs over the SAME input — the full stream entering
// $facet — and its result becomes an array under its name in the single output document $facet always
// emits (even over empty input). Validation: a non-empty object (40169); each field name a valid field
// path (15998/16410/16411/16412); each value an array (40170) of objects (40171); and no sub-pipeline
// stage may be facet-disallowed (40600), checked before sub-parse so the code is faithful.
func parseFacet(pc *pipeCtx, spec bson.RawValue) (stageFn, error) {
	f, err := parseFacetExec(pc, spec)
	if err != nil {
		return nil, err
	}
	return f.stage, nil
}

type facetExec struct {
	facets []facetPipeline
}

func parseFacetExec(pc *pipeCtx, spec bson.RawValue) (*facetExec, error) {
	doc, ok := spec.DocumentOK()
	elems, _ := bson.Raw(doc).Elements()
	if !ok || len(elems) == 0 {
		return nil, mongoerr.Newf(mongoerr.CodeFacetSpecNonEmpty, "the $facet specification must be a non-empty object, but found: %s", spec.String())
	}
	facets := make([]facetPipeline, 0, len(elems))
	for _, e := range elems {
		name := e.Key()
		if err := validateFacetName(name); err != nil {
			return nil, err
		}
		arr, ok := e.Value().ArrayOK()
		if !ok {
			return nil, mongoerr.Newf(mongoerr.CodeFacetArgNotArray, "arguments to $facet must be arrays, %s is type %s", name, e.Value().Type.String())
		}
		subElems, _ := bson.Raw(arr).Elements()
		for _, se := range subElems {
			sd, ok := se.Value().DocumentOK()
			if !ok {
				return nil, mongoerr.Newf(mongoerr.CodeFacetArgElemNotObject, "elements of arrays in $facet spec must be non-empty objects, %s argument contained an element of type %s", name, se.Value().Type.String())
			}
			if fields, _ := bson.Raw(sd).Elements(); len(fields) > 0 && facetDisallowed[fields[0].Key()] {
				return nil, mongoerr.Newf(mongoerr.CodeFacetStageNotAllowed, "%s is not allowed to be used within a $facet stage", fields[0].Key())
			}
		}
		stages, err := parsePipeline(pc, e.Value())
		if err != nil {
			return nil, err
		}
		facets = append(facets, facetPipeline{name: name, stages: stages})
	}
	return &facetExec{facets: facets}, nil
}

func (f *facetExec) stage(raws []bson.Raw) ([]bson.Raw, error) {
	docs, err := rawToDocuments(raws, "facet input")
	if err != nil {
		return nil, err
	}
	outDocs, err := f.apply(docs)
	if err != nil {
		return nil, err
	}
	return documentsToRaw(outDocs, "facet output")
}

func (f *facetExec) apply(docs []*value.Document) ([]*value.Document, error) {
	out := value.NewDocument()
	for _, facet := range f.facets {
		res := cloneDocSlice(docs)
		var err error
		for _, st := range facet.stages {
			if res, err = st(res); err != nil {
				return nil, err
			}
		}
		arr := make(value.Array, len(res))
		for i, rd := range res {
			arr[i] = rd
		}
		out.Set(facet.name, arr)
	}
	return []*value.Document{out}, nil // $facet always emits exactly one document
}

// validateFacetName checks a $facet output field name against mongod's field-path rules
// (FieldPath::validateFieldName): non-empty (15998), not $-prefixed (16410), no NUL (16411), no '.' (16412).
func validateFacetName(name string) error {
	switch {
	case name == "":
		return mongoerr.New(mongoerr.CodeFieldPathEmpty, "FieldPath field names may not be empty strings.")
	case name[0] == '$':
		return mongoerr.Newf(mongoerr.CodeFieldPathDollar, "FieldPath field names may not start with '$', given '%s'.", name)
	case strings.IndexByte(name, 0) >= 0:
		return mongoerr.Newf(mongoerr.CodeFieldPathNul, "FieldPath field names may not contain '\\0', given '%s'.", name)
	case strings.Contains(name, "."):
		return mongoerr.Newf(mongoerr.CodeFieldPathDot, "FieldPath field names may not contain '.', given '%s'.", name)
	}
	return nil
}

// parseLookup compiles $lookup (document_source_lookup.cpp createFromBson). Two shapes:
//
//   - Equality form {from, localField, foreignField, as}: a left outer equi-join — for each input
//     document, the foreign documents whose foreignField equals the localField value(s) are collected
//     into the array field 'as'. mongod builds a {foreignField: {$eq|$in: <localValues>}} $match per
//     input document and runs it over 'from'; moncko does the same. A missing/absent localField joins
//     on null.
//   - Correlated sub-pipeline form {from, [let,] pipeline, as} (optionally combined with
//     localField/foreignField): for each input document, the 'let' expressions are evaluated against
//     that document, bound as $$vars (expr.Vars), and the 'pipeline' is run over 'from' with those
//     vars in scope; the results collect into 'as'. The combined form additionally pre-filters 'from'
//     by the equi-join (mongod prepends the {$eq|$in} $match to the sub-pipeline). The 'let' names
//     are mongod's mutable Variables re-set per input document (resolveLetVariables); moncko's
//     expr.Vars cell is the faithful single-threaded collapse. Expression-bearing sub-pipeline stages
//     thread the cell through nested pipelines and desugared stages, never silently dropping $$var.
//
// Validation (all FailedToParse): an unknown argument, a non-string from/as/localField/foreignField,
// or a non-object let; 'as' required; with a pipeline, localField/foreignField are both-or-neither;
// without a pipeline both are required and a 'let' is rejected ("must also specify 'pipeline'").
func parseLookup(pc *pipeCtx, spec bson.RawValue) (stageFn, error) {
	l, err := parseLookupExec(pc, spec)
	if err != nil {
		return nil, err
	}
	return l.stage, nil
}

func parseLookupExec(pc *pipeCtx, spec bson.RawValue) (*lookupExec, error) {
	doc, ok := spec.DocumentOK()
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeFailedToParse, "the $lookup stage specification must be an object, but found %s", spec.Type.String())
	}
	elems, _ := bson.Raw(doc).Elements()
	var from, localField, foreignField, as string
	var haveLocal, haveForeign, haveLet, havePipeline bool
	var letRV, pipelineRV bson.RawValue
	for _, e := range elems {
		switch e.Key() {
		case "from":
			s, ok := e.Value().StringValueOK()
			if !ok {
				return nil, mongoerr.Newf(mongoerr.CodeFailedToParse, "$lookup 'from' field must be a string, but found %s", e.Value().Type.String())
			}
			from = s
		case "as":
			s, ok := e.Value().StringValueOK()
			if !ok {
				return nil, mongoerr.Newf(mongoerr.CodeFailedToParse, "$lookup argument '%s' must be a string, found %s", e.Key(), e.Value().Type.String())
			}
			as = s
		case "localField":
			s, ok := e.Value().StringValueOK()
			if !ok {
				return nil, mongoerr.Newf(mongoerr.CodeFailedToParse, "$lookup argument '%s' must be a string, found %s", e.Key(), e.Value().Type.String())
			}
			localField, haveLocal = s, true
		case "foreignField":
			s, ok := e.Value().StringValueOK()
			if !ok {
				return nil, mongoerr.Newf(mongoerr.CodeFailedToParse, "$lookup argument '%s' must be a string, found %s", e.Key(), e.Value().Type.String())
			}
			foreignField, haveForeign = s, true
		case "let":
			if e.Value().Type != bson.TypeEmbeddedDocument {
				return nil, mongoerr.Newf(mongoerr.CodeFailedToParse, "$lookup argument 'let' must be an object, is type %s", e.Value().Type.String())
			}
			letRV, haveLet = e.Value(), true
		case "pipeline":
			pipelineRV, havePipeline = e.Value(), true
		default:
			return nil, mongoerr.Newf(mongoerr.CodeFailedToParse, "unknown argument to $lookup: %s", e.Key())
		}
	}
	if from == "" {
		return nil, mongoerr.New(mongoerr.CodeFailedToParse, "$lookup stage without explicit collection must have a pipeline with $documents as first stage")
	}
	if as == "" {
		return nil, mongoerr.New(mongoerr.CodeFailedToParse, "must specify 'as' field for a $lookup")
	}
	if havePipeline {
		if (haveLocal || haveForeign) && !(haveLocal && haveForeign) {
			return nil, mongoerr.New(mongoerr.CodeFailedToParse, "$lookup requires both or neither of 'localField' and 'foreignField' to be specified")
		}
	} else {
		if !haveLocal || !haveForeign {
			return nil, mongoerr.New(mongoerr.CodeFailedToParse, "$lookup requires either 'pipeline' or both 'localField' and 'foreignField' to be specified")
		}
		if haveLet {
			return nil, mongoerr.New(mongoerr.CodeFailedToParse, "$lookup with a 'let' argument must also specify 'pipeline'")
		}
	}
	foreignNs := pc.db + "." + from
	if !havePipeline {
		if err := rejectLookupNumericPathComponents(localField, foreignField); err != nil {
			return nil, err
		}
		return &lookupExec{store: pc.store, foreignNs: foreignNs, localPath: strings.Split(localField, "."), foreignField: foreignField, as: as}, nil
	}
	return parseLookupPipelineExec(pc, foreignNs, as, letRV, haveLet, pipelineRV, localField, foreignField, haveLocal && haveForeign)
}

func rejectLookupNumericPathComponents(localField, foreignField string) error {
	if hasNumericPathComponent(localField) {
		return mongoerr.Unimplemented("$lookup localField with numeric path components")
	}
	if hasNumericPathComponent(foreignField) {
		return mongoerr.Unimplemented("$lookup foreignField with numeric path components")
	}
	return nil
}

func hasNumericPathComponent(path string) bool {
	for _, part := range strings.Split(path, ".") {
		if isStrictNumericPathComponent(part) {
			return true
		}
	}
	return false
}

func isStrictNumericPathComponent(part string) bool {
	if part == "" || (len(part) > 1 && part[0] == '0') {
		return false
	}
	for i := range part {
		if part[i] < '0' || part[i] > '9' {
			return false
		}
	}
	return true
}

type lookupExec struct {
	store        *store.Store
	foreignNs    string
	localPath    []string
	foreignField string
	as           string
	letVars      *expr.Vars
	cell         *expr.Vars
	letExprs     []expr.Expr
	subStages    []docStreamOp
	combined     bool
}

// lookupPipeline compiles and executes the correlated sub-pipeline form. The 'let' expressions are
// parsed once against the OUTER scope (pc.vars, nil at top level — resolveLetVariables uses the outer
// Variables); a child cell is created when this lookup declares variables, and the sub-pipeline parses
// against that child cell or the inherited outer cell. At run, per input document: evaluate the 'let'
// expressions against the current outer bindings, Bind the child cell, optionally pre-filter 'from' by
// the equi-join (combined form), run the sub-pipeline, and collect the output into 'as'.
func parseLookupPipelineExec(pc *pipeCtx, foreignNs, as string, letRV bson.RawValue, haveLet bool, pipelineRV bson.RawValue, localField, foreignField string, combined bool) (*lookupExec, error) {
	var cell *expr.Vars
	var letExprs []expr.Expr
	subVars := pc.vars
	if haveLet {
		letElems, _ := bson.Raw(letRV.Document()).Elements()
		names := make([]string, 0, len(letElems))
		for _, le := range letElems {
			if verr := expr.ValidateVarName(le.Key()); verr != nil {
				return nil, verr
			}
			ex, perr := expr.ParseWith(le.Value(), pc.vars) // 'let' values see the outer scope
			if perr != nil {
				return nil, perr
			}
			names = append(names, le.Key())
			letExprs = append(letExprs, ex)
		}
		if len(names) > 0 {
			cell = expr.NewNestedVars(pc.vars, names)
			subVars = cell
		}
	}
	subStages, err := parsePipeline(&pipeCtx{store: pc.store, db: pc.db, vars: subVars, subContainer: "$lookup"}, pipelineRV)
	if err != nil {
		return nil, err
	}
	if combined {
		if err := rejectLookupNumericPathComponents(localField, foreignField); err != nil {
			return nil, err
		}
	}
	return &lookupExec{
		store:        pc.store,
		foreignNs:    foreignNs,
		localPath:    strings.Split(localField, "."),
		foreignField: foreignField,
		as:           as,
		letVars:      pc.vars,
		cell:         cell,
		letExprs:     letExprs,
		subStages:    subStages,
		combined:     combined,
	}, nil
}

func (l *lookupExec) stage(raws []bson.Raw) ([]bson.Raw, error) {
	docs := make([]*value.Document, len(raws))
	for i, raw := range raws {
		doc, err := value.FromRaw(raw)
		if err != nil {
			return nil, mongoerr.Internal("decode lookup input: " + err.Error())
		}
		docs[i] = doc
	}
	outDocs, err := l.apply(docs)
	if err != nil {
		return nil, err
	}
	out := make([]bson.Raw, len(outDocs))
	for i, doc := range outDocs {
		raw, err := doc.ToRaw()
		if err != nil {
			return nil, mongoerr.Internal("encode lookup output: " + err.Error())
		}
		out[i] = raw
	}
	return out, nil
}

func (l *lookupExec) apply(docs []*value.Document) ([]*value.Document, error) {
	foreign := l.store.Find(l.foreignNs)
	if len(l.subStages) == 0 {
		return l.applyEquality(docs, foreign)
	}
	return l.applyPipeline(docs, foreign)
}

func (l *lookupExec) applyEquality(docs []*value.Document, foreign []bson.Raw) ([]*value.Document, error) {
	fdocs := make([]*value.Document, len(foreign))
	for i, fraw := range foreign {
		fd, ferr := value.FromRaw(fraw)
		if ferr != nil {
			return nil, mongoerr.Internal("decode lookup foreign: " + ferr.Error())
		}
		fdocs[i] = fd
	}
	out := make([]*value.Document, 0, len(docs))
	for _, inDoc := range docs {
		local := lookupLocalValues(inDoc, l.localPath)
		if len(local) == 0 {
			local = []value.Value{value.Null{}} // an absent/missing localField joins on null
		}
		m, perr := lookupJoinMatcher(l.foreignField, local)
		if perr != nil {
			return nil, perr
		}
		matched := value.Array{}
		for _, fd := range fdocs {
			ok, merr := m.Matches(fd, nil)
			if merr != nil {
				return nil, merr
			}
			if ok {
				matched = append(matched, fd)
			}
		}
		inDoc.Set(l.as, matched)
		out = append(out, inDoc)
	}
	return out, nil
}

func (l *lookupExec) applyPipeline(docs []*value.Document, foreign []bson.Raw) ([]*value.Document, error) {
	out := make([]*value.Document, 0, len(docs))
	for _, inDoc := range docs {
		if l.cell != nil { // resolve 'let' against this input document, bind for the sub-pipeline run
			vals := make([]value.Value, len(l.letExprs))
			inCtx := (&expr.EvalCtx{Root: inDoc}).WithVars(l.letVars)
			for i, le := range l.letExprs {
				v, eerr := le.Eval(inCtx)
				if eerr != nil {
					return nil, eerr
				}
				vals[i] = v
			}
			l.cell.Bind(vals)
		}
		fstream := foreign
		if l.combined { // prepend the equi-join (mongod's makeMatchStageFromInput)
			local := lookupLocalValues(inDoc, l.localPath)
			if len(local) == 0 {
				local = []value.Value{value.Null{}}
			}
			m, perr := lookupJoinMatcher(l.foreignField, local)
			if perr != nil {
				return nil, perr
			}
			filtered, ferr := d2match(fstream, m)
			if ferr != nil {
				return nil, ferr
			}
			fstream = filtered
		}
		res, err := rawToDocuments(fstream, "lookup sub-pipeline input")
		if err != nil {
			return nil, err
		}
		for _, st := range l.subStages {
			if res, err = st(res); err != nil {
				return nil, err
			}
		}
		joined := make(value.Array, 0, len(res))
		for _, rd := range res {
			joined = append(joined, rd)
		}
		inDoc.Set(l.as, joined)
		out = append(out, inDoc)
	}
	return out, nil
}

// lookupLocalValues extracts the equi-join values at path from doc, mongod's
// document_path_support::visitAllValuesAtPath: it descends documents and arrays-of-documents and
// flattens a trailing array into its non-missing elements (it does NOT expand arrays-within-arrays).
// The numeric-positional path form ("a.0") is rejected at parse until that traversal mode is modeled.
func lookupLocalValues(doc *value.Document, path []string) []value.Value {
	var out []value.Value
	visitLookupPath(doc, path, &out)
	return out
}

func visitLookupPath(v value.Value, path []string, out *[]value.Value) {
	d, ok := v.(*value.Document)
	if !ok {
		return
	}
	fv, ok := d.Get(path[0])
	if !ok {
		return // missing field contributes no value
	}
	if len(path) == 1 { // trailing value: flatten an array into its non-missing elements
		if arr, isArr := fv.(value.Array); isArr {
			for _, e := range arr {
				if !value.IsMissing(e) {
					*out = append(*out, e)
				}
			}
		} else if !value.IsMissing(fv) {
			*out = append(*out, fv)
		}
		return
	}
	switch x := fv.(type) {
	case value.Array:
		for _, e := range x { // descend only into object elements (no array-in-array expansion)
			if ed, ok := e.(*value.Document); ok {
				visitLookupPath(ed, path[1:], out)
			}
		}
	case *value.Document:
		visitLookupPath(x, path[1:], out)
	}
}

// lookupJoinMatcher builds the per-input-document equi-join matcher mongod constructs in
// createMatchStageJoinObj: {foreignField: {$eq: v}} for a single local value, else {foreignField:
// {$in: [v, …]}} (the $in array semantics give the "matches any element" behaviour for arrays).
func lookupJoinMatcher(foreignField string, local []value.Value) (query.MatchExpr, error) {
	inner := value.NewDocument()
	if len(local) == 1 {
		inner.Set("$eq", local[0])
	} else {
		inner.Set("$in", value.Array(local))
	}
	q := value.NewDocument()
	q.Set(foreignField, inner)
	raw, err := q.ToRaw()
	if err != nil {
		return nil, mongoerr.Internal("encode lookup join: " + err.Error())
	}
	return query.Parse(raw)
}

// parseSortByCount compiles $sortByCount (document_source_sort_by_count.cpp), which mongod desugars to
// {$group: {_id: <arg>, count: {$sum: 1}}} then {$sort: {count: -1}}. The argument must be a $-prefixed
// path string (40148) or an expression object whose first field is $-prefixed (40147); any other type
// is 40149. The {count:-1} sort leaves tied counts in an unspecified order (as in mongod).
func parseSortByCount(spec bson.RawValue, vars *expr.Vars) (stageFn, error) {
	switch spec.Type {
	case bson.TypeEmbeddedDocument:
		d, _ := spec.DocumentOK()
		e, err := bson.Raw(d).IndexErr(0)
		if err != nil || !strings.HasPrefix(e.Key(), "$") {
			return nil, mongoerr.New(mongoerr.CodeSortByCountBadObject,
				"the sortByCount field must be defined as a $-prefixed path or an expression inside an object")
		}
	case bson.TypeString:
		if s := spec.StringValue(); !(len(s) > 1 && s[0] == '$') {
			return nil, mongoerr.New(mongoerr.CodeSortByCountBadString,
				"the sortByCount field must be defined as a $-prefixed path or an expression inside an object")
		}
	default:
		return nil, mongoerr.New(mongoerr.CodeSortByCountBadType,
			"the sortByCount field must be specified as a string or as an object")
	}
	argVal, derr := value.Decode(spec)
	if derr != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "invalid $sortByCount argument")
	}
	groupDoc := value.NewDocument()
	groupDoc.Set("_id", argVal)
	groupDoc.Set("count", bucketDoc("$sum", value.Int32(1)))
	groupRaw, err := groupDoc.ToRaw()
	if err != nil {
		return nil, mongoerr.Internal("encode $sortByCount group: " + err.Error())
	}
	g, err := parseGroup(groupRaw, vars)
	if err != nil {
		return nil, err
	}
	g.sbeExpr = true
	sortDoc := value.NewDocument()
	sortDoc.Set("count", value.Int32(-1))
	sortRaw, err := sortDoc.ToRaw()
	if err != nil {
		return nil, mongoerr.Internal("encode $sortByCount sort: " + err.Error())
	}
	less, check, err := sortLess(sortRaw)
	if err != nil {
		return nil, err
	}
	return func(docs []bson.Raw) ([]bson.Raw, error) {
		grouped, gerr := g.stage(docs)
		if gerr != nil {
			return nil, gerr
		}
		if ce := check(grouped); ce != nil {
			return nil, ce
		}
		out := append([]bson.Raw(nil), grouped...)
		sort.SliceStable(out, func(i, j int) bool { return less(out[i], out[j]) })
		return out, nil
	}, nil
}

// parseSample compiles $sample (document_source_sample.cpp): {size: N} returns a random sample of
// min(N, |input|) distinct documents (without replacement). mongod assigns each document a random sort
// key ($rand) and takes the top N; moncko shuffles and truncates — both yield a uniform random subset,
// so the contract (size, distinctness, subset) is what the differential checks, not the order/identity.
// Validation: spec an object (28745); 'size' present (28749), numeric (28746, safeNumberLong-truncated),
// nonnegative (28747); any other field 28748.
func parseSample(spec bson.RawValue) (stageFn, error) {
	size, err := parseSampleSize(spec)
	if err != nil {
		return nil, err
	}
	return func(docs []bson.Raw) ([]bson.Raw, error) {
		if size == 0 || len(docs) == 0 {
			return nil, nil
		}
		out := append([]bson.Raw(nil), docs...)
		rand.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
		if int64(len(out)) > size {
			out = out[:size]
		}
		return out, nil
	}, nil
}

func parseSampleSize(spec bson.RawValue) (int64, error) {
	doc, ok := spec.DocumentOK()
	if !ok {
		return 0, mongoerr.New(mongoerr.CodeSampleSpecObject, "the $sample stage specification must be an object")
	}
	elems, _ := bson.Raw(doc).Elements()
	var size int64
	haveSize := false
	for _, e := range elems {
		if e.Key() != "size" {
			return 0, mongoerr.Newf(mongoerr.CodeSampleUnknownArg, "unrecognized option to $sample: %s", e.Key())
		}
		n, ok := sampleSize(e.Value())
		if !ok {
			return 0, mongoerr.New(mongoerr.CodeSampleSizeNum, "size argument to $sample must be a number")
		}
		size, haveSize = n, true
	}
	if !haveSize {
		return 0, mongoerr.New(mongoerr.CodeSampleSizeMissing, "$sample stage must specify a size")
	}
	if size < 0 {
		return 0, mongoerr.New(mongoerr.CodeSampleSizeNeg, "size argument to $sample must not be negative")
	}
	return size, nil
}

// sampleSize reads the $sample 'size' as a long (safeNumberLong: a double truncates toward zero, NaN→0).
func sampleSize(rv bson.RawValue) (int64, bool) {
	switch rv.Type {
	case bson.TypeInt32:
		return int64(rv.Int32()), true
	case bson.TypeInt64:
		return rv.Int64(), true
	case bson.TypeDouble:
		d := rv.Double()
		if math.IsNaN(d) {
			return 0, true
		}
		return int64(d), true
	}
	return 0, false
}

// parseDocuments compiles $documents (document_source_documents.cpp): a collectionless source whose
// argument is an expression that must evaluate to an array of objects, emitted as the stage's output.
// mongod desugars it to {$queue:[{}]},$project,$unwind,$replaceRoot — i.e. the expression is evaluated
// against a single empty document; a non-array result rides $unwind's strict 5858203, and a non-object
// element rides $replaceRoot's 40228. $documents is independent of any collection and must be the first
// stage (40602 elsewhere — enforced in parsePipeline / ValidateCollectionlessAggregate).
func parseDocuments(spec bson.RawValue, vars *expr.Vars) (stageFn, error) {
	e, err := expr.ParseWith(spec, vars)
	if err != nil {
		return nil, err
	}
	return func(_ []bson.Raw) ([]bson.Raw, error) {
		v, eerr := e.Eval((&expr.EvalCtx{Root: value.NewDocument()}).WithVars(vars))
		if eerr != nil {
			return nil, eerr
		}
		arr, ok := v.(value.Array)
		if !ok {
			return nil, mongoerr.New(mongoerr.CodeDocumentsNonArr, "an array is expected")
		}
		out := make([]bson.Raw, 0, len(arr))
		for _, el := range arr {
			doc, ok := el.(*value.Document)
			if !ok {
				return nil, mongoerr.New(mongoerr.CodeReplaceRootNonObject,
					"elements within the array passed to $documents must evaluate to an object, but resulting value was not an object")
			}
			rb, rerr := doc.ToRaw()
			if rerr != nil {
				return nil, mongoerr.Internal("encode $documents element: " + rerr.Error())
			}
			out = append(out, rb)
		}
		return out, nil
	}, nil
}

// collectionlessSource are the initial-source stages that generate their own documents (mongod's
// StageConstraints isIndependentOfAnyCollection): valid only as the FIRST stage of a collectionless
// pipeline (aggregate:1, or a collectionless sub-pipeline). moncko implements $documents.
var collectionlessSource = map[string]bool{"$documents": true}

// IsCollectionlessAggregate reports whether the aggregate command target is the literal 1
// ({aggregate: 1}).
func IsCollectionlessAggregate(rv bson.RawValue) bool {
	switch rv.Type {
	case bson.TypeInt32:
		return rv.Int32() == 1
	case bson.TypeInt64:
		return rv.Int64() == 1
	case bson.TypeDouble:
		return rv.Double() == 1
	}
	return false
}

// ValidateCollectionlessAggregate enforces the top-level collectionless contract (pipeline.cpp
// validateTopLevelPipeline), after the pipeline has parsed (a stage content error outranks it): an
// empty {aggregate:1} pipeline is 73; {aggregate:1} requires the first stage to be a collectionless
// source (73); a collectionless source as the first stage of a normal (over-a-collection) aggregate is
// 73 ("can only be run with {aggregate: 1}").
func ValidateCollectionlessAggregate(collectionless bool, pipelineRV bson.RawValue) *mongoerr.CommandError {
	arr, ok := pipelineRV.ArrayOK()
	if !ok {
		return nil // parsePipeline already reported the non-array
	}
	elems, _ := bson.Raw(arr).Elements()
	if len(elems) == 0 {
		if collectionless {
			return mongoerr.New(mongoerr.CodeInvalidNamespace, "{aggregate: 1} is not valid for an empty pipeline.")
		}
		return nil
	}
	first, _ := elems[0].Value().DocumentOK()
	fe, _ := bson.Raw(first).Elements()
	if len(fe) == 0 {
		return nil
	}
	name := fe[0].Key()
	switch {
	case collectionless && !collectionlessSource[name]:
		return mongoerr.Newf(mongoerr.CodeInvalidNamespace, "{aggregate: 1} is not valid for '%s'; a collection is required.", name)
	case !collectionless && collectionlessSource[name]:
		return mongoerr.Newf(mongoerr.CodeInvalidNamespace, "'%s' can only be run with {aggregate: 1}", name)
	}
	return nil
}

// parseBucket compiles $bucket (document_source_bucket.cpp), which mongod desugars to a $group over a
// $switch on the sorted boundaries followed by $sort {_id:1}. moncko builds the identical $group spec
// (as a value tree, so the decoded constants round-trip) and reuses parseGroup; a value that falls
// outside every boundary with no 'default' rides the $switch's 40066 at group time. groupBy must be a
// $-path/expression (40202); boundaries an array (40200) of ≥2 (40192) constant (40191)
// same-canonical-type (40193) ascending (40194) values; default a constant (40195) outside the range
// (40199); output an object (40196); groupBy+boundaries are required (40198); an unknown option is
// 40197; the spec must be an object (40201).
func parseBucket(spec bson.RawValue, vars *expr.Vars) (stageFn, error) {
	doc, ok := spec.DocumentOK()
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeBucketSpecObject, "Argument to $bucket stage must be an object, but found type: %s.", spec.Type.String())
	}
	elems, _ := bson.Raw(doc).Elements()
	var groupBy, defVal value.Value
	var boundaries []value.Value
	var haveGroupBy, haveBoundaries, haveDefault, haveOutput bool
	output := value.NewDocument()
	for _, e := range elems {
		switch e.Key() {
		case "groupBy":
			rv := e.Value()
			if !((rv.Type == bson.TypeString && strings.HasPrefix(rv.StringValue(), "$")) || isOperatorDoc(rv)) {
				return nil, mongoerr.Newf(mongoerr.CodeBucketGroupByType, "The $bucket 'groupBy' field must be defined as a $-prefixed path or an expression, but found: %s.", rv.String())
			}
			groupBy, _ = value.Decode(rv)
			haveGroupBy = true
		case "boundaries":
			arr, ok := e.Value().ArrayOK()
			if !ok {
				return nil, mongoerr.Newf(mongoerr.CodeBucketBoundariesType, "The $bucket 'boundaries' field must be an array, but found type: %s.", e.Value().Type.String())
			}
			belems, _ := bson.Raw(arr).Elements()
			for _, be := range belems {
				v, isConst := bucketConstant(be.Value())
				if !isConst {
					return nil, mongoerr.Newf(mongoerr.CodeBucketBoundaryNotConst, "The $bucket 'boundaries' field must be an array of constant values, but found value: %s.", be.Value().String())
				}
				boundaries = append(boundaries, v)
			}
			if len(boundaries) < 2 {
				return nil, mongoerr.Newf(mongoerr.CodeBucketTooFewBoundaries, "The $bucket 'boundaries' field must have at least 2 values, but found %d value(s).", len(boundaries))
			}
			for i := 1; i < len(boundaries); i++ {
				if boundaries[i-1].Type().CanonicalRank() != boundaries[i].Type().CanonicalRank() {
					return nil, mongoerr.New(mongoerr.CodeBucketBoundaryTypes, "All values in the 'boundaries' option to $bucket must have the same type.")
				}
				if value.Compare(boundaries[i-1], boundaries[i]) >= 0 { // strictly ascending (also rejects duplicates)
					return nil, mongoerr.Newf(mongoerr.CodeBucketBoundariesUnsort, "The 'boundaries' option to $bucket must be sorted, but elements %d and %d are not in ascending order.", i-1, i)
				}
			}
			haveBoundaries = true
		case "default":
			v, isConst := bucketConstant(e.Value())
			if !isConst {
				return nil, mongoerr.Newf(mongoerr.CodeBucketDefaultNotConst, "The $bucket 'default' field must be a constant expression, but found: %s.", e.Value().String())
			}
			defVal, haveDefault = v, true
		case "output":
			od, ok := e.Value().DocumentOK()
			if !ok {
				return nil, mongoerr.Newf(mongoerr.CodeBucketOutputNotObject, "The $bucket 'output' field must be an object, but found type: %s.", e.Value().Type.String())
			}
			oelems, _ := bson.Raw(od).Elements()
			for _, oe := range oelems {
				ov, _ := value.Decode(oe.Value())
				output.Set(oe.Key(), ov)
			}
			haveOutput = true
		default:
			return nil, mongoerr.Newf(mongoerr.CodeBucketUnknownArg, "Unrecognized option to $bucket: %s.", e.Key())
		}
	}
	if !haveGroupBy || !haveBoundaries {
		return nil, mongoerr.New(mongoerr.CodeBucketMissingRequired, "$bucket requires 'groupBy' and 'boundaries' to be specified.")
	}
	if haveDefault && defVal.Type().CanonicalRank() == boundaries[0].Type().CanonicalRank() {
		lo, hi := boundaries[0], boundaries[len(boundaries)-1]
		if !(value.Compare(defVal, lo) < 0 || value.Compare(defVal, hi) >= 0) {
			return nil, mongoerr.New(mongoerr.CodeBucketDefaultInRange, "The $bucket 'default' field must be less than the lowest boundary or greater than or equal to the highest boundary.")
		}
	}
	// Build the equivalent $group spec: _id = $switch over [lower,upper) branches (then=lower), plus the
	// output accumulators (or a default count). Constants round-trip through the value encoding.
	branches := value.Array{}
	for i := 1; i < len(boundaries); i++ {
		lo, hi := boundaries[i-1], boundaries[i]
		caseExpr := bucketDoc("$and", value.Array{
			bucketDoc("$gte", value.Array{groupBy, lo}),
			bucketDoc("$lt", value.Array{groupBy, hi}),
		})
		br := value.NewDocument()
		br.Set("case", caseExpr)
		br.Set("then", lo)
		branches = append(branches, br)
	}
	sw := value.NewDocument()
	sw.Set("branches", branches)
	if haveDefault {
		sw.Set("default", defVal)
	}
	groupDoc := value.NewDocument()
	groupDoc.Set("_id", bucketDoc("$switch", sw))
	if haveOutput {
		for k, v := range output.All() {
			groupDoc.Set(k, v)
		}
	} else {
		groupDoc.Set("count", bucketDoc("$sum", value.Int32(1)))
	}
	groupRaw, err := groupDoc.ToRaw()
	if err != nil {
		return nil, mongoerr.Internal("encode $bucket group: " + err.Error())
	}
	g, err := parseGroup(groupRaw, vars)
	if err != nil {
		return nil, err
	}
	g.sbeExpr = true
	return func(docs []bson.Raw) ([]bson.Raw, error) {
		grouped, gerr := g.stage(docs)
		if gerr != nil {
			return nil, gerr
		}
		out := append([]bson.Raw(nil), grouped...)
		sort.SliceStable(out, func(i, j int) bool { return value.Compare(bucketID(out[i]), bucketID(out[j])) < 0 })
		return out, nil
	}, nil
}

// bucketConstant returns the decoded value of a $bucket boundary/default if it is a scalar constant
// (mongod's getExpressionConstant): a $-prefixed string is a field path and an object/array is an
// expression — neither is a constant.
func bucketConstant(rv bson.RawValue) (value.Value, bool) {
	switch rv.Type {
	case bson.TypeString:
		if strings.HasPrefix(rv.StringValue(), "$") {
			return nil, false
		}
	case bson.TypeEmbeddedDocument, bson.TypeArray:
		return nil, false
	}
	v, err := value.Decode(rv)
	if err != nil {
		return nil, false
	}
	return v, true
}

// bucketDoc builds a single-field document {key: v} for assembling the $bucket group expression tree.
func bucketDoc(key string, v value.Value) *value.Document {
	d := value.NewDocument()
	d.Set(key, v)
	return d
}

// bucketID extracts a grouped document's _id for ordering the $bucket output ($sort {_id:1}); the _id
// values are the boundary constants (and the default), so value.Compare is the exact order.
func bucketID(raw bson.Raw) value.Value {
	v, _ := value.Decode(raw.Lookup("_id"))
	return v
}

// parseBucketAuto compiles $bucketAuto (document_source_bucket_auto.cpp): it sorts the input by groupBy
// and divides it into 'buckets' buckets of ≈ round(n/buckets) documents each (the last bucket takes the
// remainder), emitting one document per bucket {_id: {min, max}, …output}. A bucket boundary never
// splits equal groupBy values (they are absorbed into the earlier bucket); a bucket's max is the next
// bucket's min (exclusive), or the actual max for the last bucket. With granularity, min/max boundaries
// are rounded through MongoDB's GranularityRounder series and newly in-range values are absorbed into
// the current bucket. Missing groupBy is treated as null (as in $group), except granularity requires the
// raw groupBy key to be numeric, non-NaN, and non-negative (40258/40259/40260). groupBy must be a
// $-path/expression (40239); buckets a positive (40243) integral (40242) number (40241); output an
// object (40244); groupBy+buckets required (40246); unknown option 40245; spec an object (40240);
// granularity a known string (40261/40257).
func parseBucketAuto(spec bson.RawValue, vars *expr.Vars) (stageFn, error) {
	doc, ok := spec.DocumentOK()
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeBucketAutoSpecObject, "The argument to $bucketAuto must be an object, but found type: %s", spec.Type.String())
	}
	elems, _ := bson.Raw(doc).Elements()
	var groupBy expr.Expr
	var buckets int
	var haveGroupBy, haveBuckets bool
	var accs []groupAcc
	var rounder bucketAutoRounder
	for _, e := range elems {
		switch e.Key() {
		case "groupBy":
			rv := e.Value()
			if !((rv.Type == bson.TypeString && strings.HasPrefix(rv.StringValue(), "$")) || isOperatorDoc(rv)) {
				return nil, mongoerr.Newf(mongoerr.CodeBucketAutoGroupByType, "The $bucketAuto 'groupBy' field must be defined as a $-prefixed path or an expression object, but found: %s", rv.String())
			}
			g, err := expr.ParseWith(rv, vars)
			if err != nil {
				return nil, err
			}
			groupBy, haveGroupBy = g, true
		case "buckets":
			n, num, integral := bucketAutoBuckets(e.Value())
			if !num {
				return nil, mongoerr.Newf(mongoerr.CodeBucketAutoBucketsNum, "The $bucketAuto 'buckets' field must be a numeric value, but found type: %s", e.Value().Type.String())
			}
			if !integral {
				return nil, mongoerr.New(mongoerr.CodeBucketAutoBucketsInt, "The $bucketAuto 'buckets' field must be representable as a 32-bit integer")
			}
			buckets, haveBuckets = n, true
		case "output":
			od, ok := e.Value().DocumentOK()
			if !ok {
				return nil, mongoerr.Newf(mongoerr.CodeBucketAutoOutputObj, "The $bucketAuto 'output' field must be an object, but found type: %s", e.Value().Type.String())
			}
			oelems, _ := bson.Raw(od).Elements()
			for _, oe := range oelems {
				a, err := parseAccStatement(oe.Key(), oe.Value(), vars)
				if err != nil {
					return nil, err
				}
				accs = append(accs, a)
			}
		case "granularity":
			gv, derr := value.Decode(e.Value())
			if derr != nil {
				return nil, mongoerr.Internal("decode $bucketAuto granularity: " + derr.Error())
			}
			r, err := parseBucketAutoGranularity(gv)
			if err != nil {
				return nil, err
			}
			rounder = r
		default:
			return nil, mongoerr.Newf(mongoerr.CodeBucketAutoUnknownArg, "Unrecognized option to $bucketAuto: %s", e.Key())
		}
	}
	if !haveGroupBy || !haveBuckets {
		return nil, mongoerr.New(mongoerr.CodeBucketAutoMissing, "$bucketAuto requires 'groupBy' and 'buckets' to be specified")
	}
	if buckets <= 0 {
		return nil, mongoerr.Newf(mongoerr.CodeBucketAutoBucketsPos, "The $bucketAuto 'buckets' field must be greater than 0, but found: %d", buckets)
	}
	if len(accs) == 0 { // default output: {count: {$sum: 1}}
		a, err := defaultCountAcc()
		if err != nil {
			return nil, err
		}
		accs = []groupAcc{a}
	}
	return func(docs []bson.Raw) ([]bson.Raw, error) {
		type pair struct {
			key value.Value
			doc *value.Document
		}
		pairs := make([]pair, 0, len(docs))
		for _, raw := range docs {
			d, derr := value.FromRaw(raw)
			if derr != nil {
				return nil, mongoerr.Internal("decode $bucketAuto input: " + derr.Error())
			}
			k, kerr := groupBy.Eval((&expr.EvalCtx{Root: d}).WithVars(vars))
			if kerr != nil {
				return nil, kerr
			}
			if rounder != nil {
				if err := validateBucketAutoGranularityKey(k); err != nil {
					return nil, err
				}
			}
			if value.IsMissing(k) {
				k = value.Null{} // missing groupBy is grouped as null (as in $group)
			}
			pairs = append(pairs, pair{k, d})
		}
		sort.SliceStable(pairs, func(i, j int) bool { return value.Compare(pairs[i].key, pairs[j].key) < 0 })
		n := len(pairs)
		out := make([]bson.Raw, 0, buckets)
		if n == 0 {
			return out, nil
		}
		approx := int(math.Round(float64(n) / float64(buckets)))
		if approx < 1 {
			approx = 1
		}
		var previousMax value.Value
		for i, bucketNum := 0, 0; i < n; bucketNum++ {
			isLast := bucketNum == buckets-1
			bmin := pairs[i].key
			if rounder != nil {
				if previousMax != nil {
					bmin = previousMax
				} else {
					bmin = rounder.roundDown(pairs[i].key)
				}
			}
			end := i + approx
			if isLast || end > n {
				end = n
			}
			actualMax := pairs[end-1].key
			var bmax value.Value
			if rounder != nil {
				boundary := rounder.roundUp(actualMax)
				for end < n && (value.Compare(boundary, pairs[end].key) > 0 || value.Compare(actualMax, pairs[end].key) == 0) {
					actualMax = pairs[end].key
					end++
				}
				if value.CoerceToDouble(boundary) == 0 && end < n {
					bmax = rounder.roundDown(pairs[end].key)
				} else {
					bmax = boundary
				}
			} else {
				for end < n && value.Compare(pairs[end].key, actualMax) == 0 {
					actualMax = pairs[end].key
					end++ // never split equal groupBy values across a boundary
				}
				bmax = actualMax // last bucket: inclusive actual max
				if end < n {
					bmax = pairs[end].key // otherwise the next bucket's (exclusive) min
				}
			}
			bdocs := make([]*value.Document, end-i)
			for j := i; j < end; j++ {
				bdocs[j-i] = pairs[j].doc
			}
			res, aerr := runBucketAccs(accs, bdocs, vars)
			if aerr != nil {
				return nil, aerr
			}
			outDoc := value.NewDocument()
			idDoc := value.NewDocument()
			idDoc.Set("min", bmin)
			idDoc.Set("max", bmax)
			outDoc.Set("_id", idDoc)
			for k, v := range res.All() {
				outDoc.Set(k, v)
			}
			rb, rerr := outDoc.ToRaw()
			if rerr != nil {
				return nil, mongoerr.Internal("encode $bucketAuto output: " + rerr.Error())
			}
			out = append(out, rb)
			previousMax = bmax
			i = end
		}
		return out, nil
	}, nil
}

// bucketAutoBuckets reads the 'buckets' argument: (value, isNumeric, isIntegral).
func bucketAutoBuckets(rv bson.RawValue) (int, bool, bool) {
	switch rv.Type {
	case bson.TypeInt32:
		return int(rv.Int32()), true, true
	case bson.TypeInt64:
		return int(rv.Int64()), true, true
	case bson.TypeDouble:
		d := rv.Double()
		if d != math.Trunc(d) || math.IsInf(d, 0) || math.IsNaN(d) {
			return 0, true, false
		}
		return int(d), true, true
	}
	return 0, false, false
}

// defaultCountAcc builds the implicit $bucket(Auto) output accumulator {count: {$sum: 1}}.
func defaultCountAcc() (groupAcc, error) {
	wrap := value.NewDocument()
	wrap.Set("count", bucketDoc("$sum", value.Int32(1)))
	raw, err := wrap.ToRaw()
	if err != nil {
		return groupAcc{}, mongoerr.Internal("encode default count: " + err.Error())
	}
	return parseAccStatement("count", raw.Lookup("count"), nil) // implicit count: no correlated variables
}

// runBucketAccs accumulates one $bucketAuto bucket's documents through the output accumulators (no
// group key — the N/top-bottom 'n'/sortBy are constants, evaluated against an empty key) and returns
// the result fields. A missing accumulator result outputs null (makeDocument's rule).
func runBucketAccs(accs []groupAcc, docs []*value.Document, vars *expr.Vars) (*value.Document, error) {
	keyCtx := (&expr.EvalCtx{Root: value.NewDocument()}).WithVars(vars)
	insts := make([]accumulator, len(accs))
	for i, a := range accs {
		ac, err := a.makeAcc(keyCtx)
		if err != nil {
			return nil, err
		}
		insts[i] = ac
	}
	for _, d := range docs {
		if err := feedAccs(accs, insts, (&expr.EvalCtx{Root: d}).WithVars(vars)); err != nil {
			return nil, err
		}
	}
	res := value.NewDocument()
	for i, a := range accs {
		r := insts[i].result()
		if value.IsMissing(r) {
			r = value.Null{}
		}
		res.Set(a.name, r)
	}
	return res, nil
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

// isOperatorDoc reports whether rv is a document whose first field is a $-operator.
func isOperatorDoc(rv bson.RawValue) bool {
	doc, ok := rv.DocumentOK()
	if !ok {
		return false
	}
	elems, err := bson.Raw(doc).Elements()
	return err == nil && len(elems) > 0 && strings.HasPrefix(elems[0].Key(), "$")
}

// knownStages is every real 8.0.23 aggregation stage moncko recognizes but has not implemented yet (so it
// loud-fails CommandNotSupported, distinct from mongod's 16436 for an unregistered name). The
// implemented stages ($match/$sort/$limit/$skip/$count) are handled above and are not listed here.
var knownStages = map[string]bool{
	"$changeStream": true, "$changeStreamSplitLargeEvent": true, "$collStats": true, "$currentOp": true,
	"$geoNear": true, "$indexStats": true, "$indexes": true, "$listCatalog": true,
	"$listClusterCatalog": true, "$listLocalSessions": true, "$listSampledQueries": true,
	"$listSearchIndexes": true, "$listSessions": true, "$operationMetrics": true, "$planCacheStats": true,
	"$querySettings": true, "$queryStats": true, "$rankFusion": true, "$search": true, "$searchBeta": true,
	"$searchMeta": true, "$shardedDataDistribution": true, "$vectorSearch": true,
	"$_internalAllCollectionStats": true, "$_internalApplyOplogUpdate": true, "$_internalBoundedSort": true,
	"$_internalChangeStreamAddPostImage": true, "$_internalChangeStreamAddPreImage": true,
	"$_internalChangeStreamCheckInvalidate": true, "$_internalChangeStreamCheckResumability": true,
	"$_internalChangeStreamCheckTopologyChange": true, "$_internalChangeStreamHandleTopologyChange": true,
	"$_internalChangeStreamOplogMatch": true, "$_internalChangeStreamTransform": true,
	"$_internalChangeStreamUnwindTransaction": true, "$_internalComputeGeoNearDistance": true,
	"$_internalConvertBucketIndexStats": true, "$_internalDensify": true,
	"$_internalFindAndModifyImageLookup": true, "$_internalInhibitOptimization": true,
	"$_internalListCollections": true, "$_internalProjection": true, "$_internalReplaceRoot": true,
	"$_internalSearchIdLookup": true, "$_internalSearchMongotRemote": true, "$_internalSetWindowFields": true,
	"$_internalShardServerInfo": true, "$_internalShredDocuments": true, "$_internalSplitPipeline": true,
	"$_internalStreamingGroup": true, "$_internalUnpackBucket": true, "$_unpackBucket": true,
	"$queue": true, "$setMetadata": true, "$setVariableFromSubPipeline": true,
}
