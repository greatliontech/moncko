package command

import (
	"strings"

	"github.com/greatliontech/moncko/internal/expr"
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/query"
	"github.com/greatliontech/moncko/internal/store"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// parseGraphLookup compiles $graphLookup (document_source_graph_lookup.cpp): a per-input-document
// breadth-first transitive-closure traversal over a foreign collection. For each input document,
// 'startWith' is evaluated to seed a frontier; each round matches the foreign documents whose
// 'connectToField' is in the frontier (AND 'restrictSearchWithMatch', plus a connectToField:$exists
// guard when the frontier holds null/missing — createMatchStageFromFrontier), newly-visited documents
// (de-duplicated by _id) are collected into 'as', and their 'connectFromField' value(s) — array-
// flattened via visitAllValuesAtPath — seed the next round; the loop stops at 'maxDepth' or when no
// new documents are found. 'depthField', if set, records each document's first-discovery depth (the
// round at which it was reached; the first round is depth 0).
//
// mongod assembles 'as' from an unordered map, so its element ORDER is unspecified (testing.md §5):
// moncko emits BFS-discovery order, and the differential compares 'as' as a set keyed by _id. The
// first-discovery depth is order-independent (level-synchronous BFS), so 'depthField' is deterministic.
//
// Validation: spec an object / 'from' a string / present (FailedToParse); maxDepth numeric (40100),
// nonnegative (40101), integral (40102); connectFromField/connectToField/as/depthField strings
// (40103); restrictSearchWithMatch an object (40185); unknown argument (40104); the required set
// from/as/startWith/connectFromField/connectToField (40105). A matched foreign document missing _id is
// 40271. The correlated variant (inside a $lookup sub-pipeline) loud-fails via parseStage's
// correlatedUnsupported guard (docs/issues/lookup-correlated-stages.md), so pc.vars is nil here.
func parseGraphLookup(pc *pipeCtx, spec bson.RawValue) (stageFn, error) {
	g, err := parseGraphLookupExec(pc, spec)
	if err != nil {
		return nil, err
	}
	return g.stage, nil
}

func parseGraphLookupExec(pc *pipeCtx, spec bson.RawValue) (*graphLookupExec, error) {
	doc, ok := spec.DocumentOK()
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeFailedToParse, "the $graphLookup stage specification must be an object, but found %s", spec.Type.String())
	}
	elems, _ := bson.Raw(doc).Elements()
	var from, connectFromField, connectToField, as, depthField string
	var startWithRV, restrictRV bson.RawValue
	var haveStartWith, haveConnectFrom, haveConnectTo, haveAs, haveDepthField, haveRestrict bool
	var maxDepth int64
	var haveMaxDepth bool
	for _, e := range elems {
		switch e.Key() {
		case "from":
			s, ok := e.Value().StringValueOK()
			if !ok {
				return nil, mongoerr.Newf(mongoerr.CodeFailedToParse, "$graphLookup 'from' field must be a string, but found %s", e.Value().Type.String())
			}
			from = s
		case "startWith":
			startWithRV, haveStartWith = e.Value(), true
		case "connectFromField":
			s, ferr := graphStringArg(e.Key(), e.Value())
			if ferr != nil {
				return nil, ferr
			}
			connectFromField, haveConnectFrom = s, true
		case "connectToField":
			s, ferr := graphStringArg(e.Key(), e.Value())
			if ferr != nil {
				return nil, ferr
			}
			connectToField, haveConnectTo = s, true
		case "as":
			s, ferr := graphStringArg(e.Key(), e.Value())
			if ferr != nil {
				return nil, ferr
			}
			as, haveAs = s, true
		case "depthField":
			s, ferr := graphStringArg(e.Key(), e.Value())
			if ferr != nil {
				return nil, ferr
			}
			depthField, haveDepthField = s, true
		case "maxDepth":
			d, ferr := graphMaxDepth(e.Value())
			if ferr != nil {
				return nil, ferr
			}
			maxDepth, haveMaxDepth = d, true
		case "restrictSearchWithMatch":
			if e.Value().Type != bson.TypeEmbeddedDocument {
				return nil, mongoerr.Newf(mongoerr.CodeGraphLookupRestrictObject, "restrictSearchWithMatch must be an object, found %s", e.Value().Type.String())
			}
			restrictRV, haveRestrict = e.Value(), true
		default:
			return nil, mongoerr.Newf(mongoerr.CodeGraphLookupUnknownArg, "Unknown argument to $graphLookup: %s", e.Key())
		}
	}
	if from == "" || !haveAs || !haveStartWith || !haveConnectFrom || !haveConnectTo {
		return nil, mongoerr.New(mongoerr.CodeGraphLookupMissingRequired,
			"$graphLookup requires 'from', 'as', 'startWith', 'connectFromField', and 'connectToField' to be specified.")
	}
	startWith, err := expr.ParseWith(startWithRV, pc.vars)
	if err != nil {
		return nil, err
	}
	var restrict query.MatchExpr
	if haveRestrict {
		restrict, err = query.Parse(bson.Raw(restrictRV.Document()))
		if err != nil {
			return nil, err
		}
	}
	connectFromPath := strings.Split(connectFromField, ".")
	foreignNs := pc.db + "." + from
	g := &graphLookupExec{
		foreignNs:       foreignNs,
		store:           pc.store,
		vars:            pc.vars,
		startWith:       startWith,
		connectFromPath: connectFromPath,
		connectToField:  connectToField,
		as:              as,
		restrict:        restrict,
		maxDepth:        maxDepth,
		haveMaxDepth:    haveMaxDepth,
		depthField:      depthField,
		haveDepthField:  haveDepthField,
	}
	return g, nil
}

type graphLookupExec struct {
	foreignNs       string
	store           *store.Store
	vars            *expr.Vars
	startWith       expr.Expr
	connectFromPath []string
	connectToField  string
	as              string
	restrict        query.MatchExpr
	maxDepth        int64
	haveMaxDepth    bool
	depthField      string
	haveDepthField  bool
}

func (g *graphLookupExec) stage(docs []bson.Raw) ([]bson.Raw, error) {
	in := make([]*value.Document, len(docs))
	for i, raw := range docs {
		doc, err := value.FromRaw(raw)
		if err != nil {
			return nil, mongoerr.Internal("decode graphLookup input: " + err.Error())
		}
		in[i] = doc
	}
	outDocs, err := g.apply(in)
	if err != nil {
		return nil, err
	}
	out := make([]bson.Raw, len(outDocs))
	for i, doc := range outDocs {
		raw, err := doc.ToRaw()
		if err != nil {
			return nil, mongoerr.Internal("encode graphLookup output: " + err.Error())
		}
		out[i] = raw
	}
	return out, nil
}

func (g *graphLookupExec) apply(docs []*value.Document) ([]*value.Document, error) {
	foreignRaw := g.store.Find(g.foreignNs)
	fdocs := make([]*value.Document, len(foreignRaw)) // decode the foreign collection once
	for i, fr := range foreignRaw {
		fd, ferr := value.FromRaw(fr)
		if ferr != nil {
			return nil, mongoerr.Internal("decode graphLookup foreign: " + ferr.Error())
		}
		fdocs[i] = fd
	}
	out := make([]*value.Document, 0, len(docs))
	for _, inDoc := range docs {
		results, terr := g.traverse(inDoc, fdocs)
		if terr != nil {
			return nil, terr
		}
		inDoc.Set(g.as, results)
		out = append(out, inDoc)
	}
	return out, nil
}

// traverse runs the breadth-first transitive closure for one input document and returns the visited
// foreign documents (each carrying its first-discovery depth when depthField is set).
func (g *graphLookupExec) traverse(inDoc *value.Document, fdocs []*value.Document) (value.Array, error) {
	sv, err := g.startWith.Eval((&expr.EvalCtx{Root: inDoc}).WithVars(g.vars))
	if err != nil {
		return nil, err
	}
	var frontier []value.Value
	if arr, ok := sv.(value.Array); ok { // an array seed contributes each element separately (one level)
		frontier = append(frontier, arr...)
	} else {
		frontier = []value.Value{sv}
	}
	var visitedIDs []value.Value
	results := value.Array{}
	depth := int64(0)
	for len(frontier) > 0 {
		m, merr := graphRoundMatcher(g.connectToField, frontier)
		if merr != nil {
			return nil, merr
		}
		var next []value.Value
		for _, fd := range fdocs {
			ok, e := m.Matches(fd, nil)
			if e != nil {
				return nil, e
			}
			if !ok {
				continue
			}
			if g.restrict != nil {
				rok, re := g.restrict.Matches(fd, nil)
				if re != nil {
					return nil, re
				}
				if !rok {
					continue
				}
			}
			id, hasID := fd.Get("_id")
			if !hasID || value.IsMissing(id) {
				return nil, mongoerr.Newf(mongoerr.CodeGraphLookupForeignNoID,
					"Documents in the '%s' namespace must contain an _id for de-duplication in $graphLookup", g.foreignNs)
			}
			if graphVisited(visitedIDs, id) {
				continue
			}
			visitedIDs = append(visitedIDs, id)
			rd := fd
			if g.haveDepthField {
				rd = fd.Clone()
				rd.Set(g.depthField, value.Int64(depth))
			}
			results = append(results, rd)
			for _, fv := range lookupLocalValues(fd, g.connectFromPath) { // connectFromField → next frontier
				next = append(next, fv)
			}
		}
		depth++
		if g.haveMaxDepth && depth > g.maxDepth {
			break
		}
		frontier = graphDedup(next)
	}
	return results, nil
}

// graphRoundMatcher builds one BFS round's match: {connectToField: {$in: <frontier>}}, plus a
// {connectToField: {$exists: true}} guard when the frontier holds null/missing (mongod's
// makeMatchStageFromFrontier: a null/absent seed would otherwise match documents whose connectToField
// is missing). Missing seeds contribute nothing to $in (nothing equals a missing value) but still arm
// the $exists guard.
func graphRoundMatcher(connectToField string, frontier []value.Value) (query.MatchExpr, error) {
	in := make(value.Array, 0, len(frontier))
	guard := false
	for _, v := range frontier {
		if value.IsMissing(v) {
			guard = true
			continue
		}
		if _, isNull := v.(value.Null); isNull {
			guard = true
		}
		in = append(in, v)
	}
	inDoc := value.NewDocument()
	inDoc.Set("$in", in)
	clause := value.NewDocument()
	clause.Set(connectToField, inDoc)
	matchDoc := clause
	if guard {
		existsInner := value.NewDocument()
		existsInner.Set("$exists", value.Bool(true))
		existsClause := value.NewDocument()
		existsClause.Set(connectToField, existsInner)
		matchDoc = value.NewDocument()
		matchDoc.Set("$and", value.Array{clause, existsClause})
	}
	raw, err := matchDoc.ToRaw()
	if err != nil {
		return nil, mongoerr.Internal("encode graphLookup match: " + err.Error())
	}
	return query.Parse(raw)
}

// graphVisited reports whether id is already in the visited set (canonical value equality).
func graphVisited(visited []value.Value, id value.Value) bool {
	for _, v := range visited {
		if value.Compare(v, id) == 0 {
			return true
		}
	}
	return false
}

// graphDedup removes duplicate frontier values (mongod's frontier is a set), preserving first-seen
// order. Termination relies on the visited-set, not on this; dedup bounds the per-round $in.
func graphDedup(vals []value.Value) []value.Value {
	if len(vals) <= 1 {
		return vals
	}
	out := vals[:0:0]
	for _, v := range vals {
		dup := false
		for _, o := range out {
			if value.Compare(o, v) == 0 {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, v)
		}
	}
	return out
}

// graphStringArg reads a string $graphLookup argument (connectFromField/connectToField/as/depthField),
// erroring 40103 on a non-string.
func graphStringArg(name string, rv bson.RawValue) (string, error) {
	s, ok := rv.StringValueOK()
	if !ok {
		return "", mongoerr.Newf(mongoerr.CodeGraphLookupFieldString, "expected string as argument for %s, found: %s", name, rv.Type.String())
	}
	return s, nil
}

// graphMaxDepth reads the 'maxDepth' argument: numeric (40100), nonnegative (40101), and integral —
// representable as a long long (40102), mirroring safeNumberLong + the equality check.
func graphMaxDepth(rv bson.RawValue) (int64, error) {
	var n int64
	switch rv.Type {
	case bson.TypeInt32:
		n = int64(rv.Int32())
	case bson.TypeInt64:
		n = rv.Int64()
	case bson.TypeDouble:
		d := rv.Double()
		n = int64(d) // safeNumberLong: truncate toward zero
		if n < 0 {
			return 0, mongoerr.Newf(mongoerr.CodeGraphLookupMaxDepthNeg, "maxDepth requires a nonnegative argument, found: %v", d)
		}
		if float64(n) != d { // non-integral (or out of range / NaN / Inf)
			return 0, mongoerr.Newf(mongoerr.CodeGraphLookupMaxDepthInt, "maxDepth could not be represented as a long long: %v", d)
		}
		return n, nil
	default:
		return 0, mongoerr.Newf(mongoerr.CodeGraphLookupMaxDepthNum, "maxDepth must be numeric, found type: %s", rv.Type.String())
	}
	if n < 0 {
		return 0, mongoerr.Newf(mongoerr.CodeGraphLookupMaxDepthNeg, "maxDepth requires a nonnegative argument, found: %d", n)
	}
	return n, nil
}
