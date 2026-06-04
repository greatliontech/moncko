package command

import (
	"math"
	"sort"
	"strings"

	"github.com/greatliontech/moncko/internal/expr"
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// groupExec is a compiled $group stage (document_source_group_base.cpp + the accumulator family). It
// partitions the input stream by a group-key expression (_id) and, per group, runs a set of
// accumulators. Group equality is the canonical value order (value.Compare == 0), so 1, 1L and 1.0
// share a group; the representative _id output is the first key seen. Output is one document per
// group, {_id: <key>, field: <accumulator result>, …}; a missing accumulator result becomes null
// (makeDocument's predictable-output rule). mongod's group output order is unspecified (hash order),
// so callers that need a deterministic order sort afterwards — moncko emits first-seen order.
type groupExec struct {
	id      expr.Expr
	accs    []groupAcc
	vars    *expr.Vars // correlated $lookup sub-pipeline variables (nil outside one)
	sbeExpr bool
}

type groupAcc struct {
	name   string
	kind   accumKind
	arg    expr.Expr     // the accumulator argument (per-document expr; the OUTPUT expr for $top/$bottom); nil for $count
	nExpr  expr.Expr     // the per-group 'n' expression for the N/top-bottom-N accumulators; nil otherwise
	sortBy []sortKeyPart // the $top/$bottom/$topN/$bottomN sort pattern; nil otherwise
	pcts   []float64     // the $percentile/$median percentiles (constant, in [0,1]); $median is [0.5]
}

// sortKeyPart is one component of a $top/$bottom sortBy: a field-path expression (mongod builds
// "$<field>" and evaluates it against the input document) with an ascending/descending direction.
type sortKeyPart struct {
	path expr.Expr
	asc  bool
}

type accumKind int

const (
	accSum accumKind = iota
	accAvg
	accMin
	accMax
	accFirst
	accLast
	accPush
	accCount
	accAddToSet
	accMergeObjects
	accMinN
	accMaxN
	accFirstN
	accLastN
	accTop
	accBottom
	accTopN
	accBottomN
	accStdDevPop
	accStdDevSamp
	accPercentile
	accMedian
)

// isNAcc reports whether a kind is an N-accumulator (an {input, n} object spec).
func isNAcc(k accumKind) bool {
	return k == accMinN || k == accMaxN || k == accFirstN || k == accLastN
}

// isTopBottom reports whether a kind is a $top/$bottom/$topN/$bottomN accumulator (a {output, sortBy
// [, n]} object spec, sorting the group's documents and emitting the boundary output values).
func isTopBottom(k accumKind) bool {
	return k == accTop || k == accBottom || k == accTopN || k == accBottomN
}

// isPercentile reports whether a kind is a $percentile/$median accumulator (a {input, p, method}
// object spec; $median is the implicit-p=[0.5] case).
func isPercentile(k accumKind) bool {
	return k == accPercentile || k == accMedian
}

// accKinds maps an implemented accumulator name to its kind. knownAccs additionally names the real
// v8.0 accumulators moncko recognises but has not implemented (loud-failed as CommandNotSupported,
// distinct from mongod's 15952 for an unknown operator).
var accKinds = map[string]accumKind{
	"$sum": accSum, "$avg": accAvg, "$min": accMin, "$max": accMax,
	"$first": accFirst, "$last": accLast, "$push": accPush, "$count": accCount,
	"$addToSet": accAddToSet, "$mergeObjects": accMergeObjects,
	"$minN": accMinN, "$maxN": accMaxN, "$firstN": accFirstN, "$lastN": accLastN,
	"$top": accTop, "$bottom": accBottom, "$topN": accTopN, "$bottomN": accBottomN,
	"$stdDevPop": accStdDevPop, "$stdDevSamp": accStdDevSamp,
	"$percentile": accPercentile, "$median": accMedian,
}

// knownAccs names the real v8.0 accumulators moncko recognises but has not implemented (loud-failed as
// CommandNotSupported, distinct from 15952 for a genuinely unknown operator). $concatArrays/$setUnion
// are deliberately absent: they are array EXPRESSIONS in v8.0, not accumulators (added as accumulators
// only in a later release), so as group operators they are unknown (15952), like any other non-operator.
var knownAccs = map[string]bool{
	"$accumulator": true,
}

// parseGroup compiles a $group spec: a required _id group-key expression plus zero or more
// accumulator statements. Parse is validation (15947/15948/15955/17390 and the accumulator codes
// 40234/40235/40236/40237/40238/15952), and computed-field constant errors surface here via expr's
// parse-time Optimize.
func parseGroup(spec bson.Raw, vars *expr.Vars) (*groupExec, error) {
	elems, err := spec.Elements()
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed $group specification")
	}
	g := &groupExec{vars: vars}
	for _, e := range elems {
		if e.Key() == "_id" {
			if g.id != nil {
				return nil, mongoerr.New(mongoerr.CodeGroupIdOnce, "a group's _id may only be specified once")
			}
			id, err := parseGroupID(e.Value(), vars)
			if err != nil {
				return nil, err
			}
			g.id = id
			continue
		}
		acc, err := parseAccStatement(e.Key(), e.Value(), vars)
		if err != nil {
			return nil, err
		}
		g.accs = append(g.accs, acc)
	}
	if g.id == nil {
		return nil, mongoerr.New(mongoerr.CodeGroupNoId, "a group specification must include an _id")
	}
	return g, nil
}

// parseGroupID parses the _id group-key expression (parseIdExpression): an empty object groups on the
// constant {}; an object whose first field is $-prefixed is an operator expression; any other object
// is a document key (an ExpressionObject) that may not use inclusion-style number/bool fields (17390);
// anything else (field path, constant) is a plain operand.
func parseGroupID(rv bson.RawValue, vars *expr.Vars) (expr.Expr, error) {
	if doc, ok := rv.DocumentOK(); ok {
		sub := bson.Raw(doc)
		sel, _ := sub.Elements()
		if len(sel) > 0 && !strings.HasPrefix(sel[0].Key(), "$") {
			for _, e := range sel {
				if v, _ := value.Decode(e.Value()); isNumberOrBool(v) {
					return nil, mongoerr.New(mongoerr.CodeGroupIdInclusion, "$group does not support inclusion-style expressions")
				}
			}
		}
	}
	return expr.ParseWith(rv, vars)
}

func isNumberOrBool(v value.Value) bool {
	if _, ok := v.(value.Bool); ok {
		return true
	}
	return value.IsNumeric(v)
}

// parseAccStatement parses one accumulator field {<field>: {<$acc>: <arg>}}
// (AccumulationStatement::parseAccumulationStatement).
func parseAccStatement(field string, val bson.RawValue, vars *expr.Vars) (groupAcc, error) {
	doc, ok := val.DocumentOK()
	sel, _ := bson.Raw(doc).Elements()
	if !ok || len(sel) == 0 || !strings.HasPrefix(sel[0].Key(), "$") {
		return groupAcc{}, mongoerr.Newf(mongoerr.CodeAccNotObject, "The field '%s' must be an accumulator object", field)
	}
	if strings.Contains(field, ".") {
		return groupAcc{}, mongoerr.Newf(mongoerr.CodeAccFieldDot, "The field name '%s' cannot contain '.'", field)
	}
	if strings.HasPrefix(field, "$") {
		return groupAcc{}, mongoerr.Newf(mongoerr.CodeAccFieldOperator, "The field name '%s' cannot be an operator name", field)
	}
	if len(sel) != 1 {
		return groupAcc{}, mongoerr.Newf(mongoerr.CodeAccOneField, "The field '%s' must specify one accumulator", field)
	}
	accName := sel[0].Key()
	argRV := sel[0].Value()
	// The array-unary check (40237) is structural and applies to EVERY accumulator before its parser
	// runs (accumulation_statement.cpp:104), so an array spec is "is a unary operator" even for the
	// object-spec accumulators ($minN, $topN, $percentile, …) — it precedes their spec parsing.
	if argRV.Type == bson.TypeArray {
		return groupAcc{}, mongoerr.Newf(mongoerr.CodeAccUnary, "The %s accumulator is a unary operator", accName)
	}
	if k, ok := accKinds[accName]; ok {
		if isNAcc(k) {
			return parseNAcc(field, k, accName, argRV, vars) // {input, n} object form
		}
		if isTopBottom(k) {
			return parseTopBottom(field, k, accName, argRV, vars) // {output, sortBy[, n]} object form
		}
		if isPercentile(k) {
			return parsePercentileMedian(field, k, accName, argRV, vars) // {input, p, method} object form
		}
	}
	kind, ok := accKinds[accName]
	if !ok {
		if knownAccs[accName] {
			return groupAcc{}, mongoerr.Unimplemented("accumulator " + accName)
		}
		return groupAcc{}, mongoerr.Newf(mongoerr.CodeGroupUnknownAcc, "unknown group operator '%s'", accName)
	}
	if kind == accCount { // $count takes no arguments, i.e. $count:{}
		if argRV.Type != bson.TypeEmbeddedDocument {
			return groupAcc{}, mongoerr.New(mongoerr.CodeTypeMismatch, "$count takes no arguments, i.e. $count:{}")
		}
		if e, _ := bson.Raw(argRV.Document()).Elements(); len(e) != 0 {
			return groupAcc{}, mongoerr.New(mongoerr.CodeTypeMismatch, "$count takes no arguments, i.e. $count:{}")
		}
		return groupAcc{name: field, kind: accCount}, nil
	}
	arg, err := expr.ParseWith(argRV, vars)
	if err != nil {
		return groupAcc{}, err
	}
	return groupAcc{name: field, kind: kind, arg: arg}, nil
}

// parseNAcc parses an N-accumulator statement {<field>: {$minN|$maxN|$firstN|$lastN: {input, n}}}
// (accumulator_multi.cpp parseArgs): the spec must be an object with exactly the 'input' and 'n'
// fields. 'input' is the per-document argument and 'n' is the per-group count expression.
func parseNAcc(field string, kind accumKind, accName string, argRV bson.RawValue, vars *expr.Vars) (groupAcc, error) {
	specCode := mongoerr.CodeNAccMinMaxSpec
	if kind == accFirstN || kind == accLastN {
		specCode = mongoerr.CodeNAccFirstLastSpec
	}
	obj, ok := argRV.DocumentOK()
	if !ok {
		return groupAcc{}, mongoerr.Newf(specCode, "specification must be an object; found %s: %s", accName, argRV.String())
	}
	elems, _ := bson.Raw(obj).Elements()
	var inputRV, nRV bson.RawValue
	var haveInput, haveN bool
	for _, e := range elems {
		switch e.Key() {
		case "input":
			inputRV, haveInput = e.Value(), true
		case "n":
			nRV, haveN = e.Value(), true
		default:
			return groupAcc{}, mongoerr.Newf(mongoerr.CodeNAccUnknownArg, "Unknown argument for 'n' operator: %s", e.Key())
		}
	}
	if !haveN {
		return groupAcc{}, mongoerr.New(mongoerr.CodeNAccMissingN, "Missing value for 'n'")
	}
	if !haveInput {
		return groupAcc{}, mongoerr.New(mongoerr.CodeNAccMissingInput, "Missing value for 'input'")
	}
	arg, err := expr.ParseWith(inputRV, vars)
	if err != nil {
		return groupAcc{}, err
	}
	nExpr, err := expr.ParseWith(nRV, vars)
	if err != nil {
		return groupAcc{}, err
	}
	return groupAcc{name: field, kind: kind, arg: arg, nExpr: nExpr}, nil
}

// parseTopBottom parses a $top/$bottom/$topN/$bottomN statement {output, sortBy[, n]}
// (accumulator_multi.cpp accumulatorNParseArgs, needSortBy=true). The single variants ($top/$bottom)
// take an implicit n=1 and do NOT accept an explicit 'n' field — it falls into the unknown-argument
// branch (5788002). The output expression is stored as arg; sortBy compiles to field-path sort parts;
// for the N variants 'n' is the per-group count expression. Missing-field codes (5788003/4/5) are
// checked after the field loop, so an unknown field (5788002) seen during the loop outranks them.
func parseTopBottom(field string, kind accumKind, accName string, argRV bson.RawValue, vars *expr.Vars) (groupAcc, error) {
	single := kind == accTop || kind == accBottom
	obj, ok := argRV.DocumentOK()
	if !ok {
		return groupAcc{}, mongoerr.Newf(mongoerr.CodeTopBottomSpec, "specification must be an object; found %s: %s", accName, argRV.String())
	}
	elems, _ := bson.Raw(obj).Elements()
	var outputRV, sortByRV, nRV bson.RawValue
	var haveOut, haveSort, haveN bool
	for _, e := range elems {
		switch {
		case e.Key() == "n" && !single:
			nRV, haveN = e.Value(), true
		case e.Key() == "output":
			outputRV, haveOut = e.Value(), true
		case e.Key() == "sortBy":
			sortByRV, haveSort = e.Value(), true
		default:
			return groupAcc{}, mongoerr.Newf(mongoerr.CodeTopBottomUnknownArg, "Unknown argument to %s '%s'", accName, e.Key())
		}
	}
	if !single && !haveN {
		return groupAcc{}, mongoerr.New(mongoerr.CodeTopBottomMissingN, "Missing value for 'n'")
	}
	if !haveOut {
		return groupAcc{}, mongoerr.New(mongoerr.CodeTopBottomMissingOut, "Missing value for 'output'")
	}
	if !haveSort {
		return groupAcc{}, mongoerr.New(mongoerr.CodeTopBottomMissingSort, "Missing value for 'sortBy'")
	}
	sortBy, err := parseSortBy(sortByRV)
	if err != nil {
		return groupAcc{}, err
	}
	out, err := expr.ParseWith(outputRV, vars)
	if err != nil {
		return groupAcc{}, err
	}
	acc := groupAcc{name: field, kind: kind, arg: out, sortBy: sortBy}
	if !single {
		nExpr, err := expr.ParseWith(nRV, vars)
		if err != nil {
			return groupAcc{}, err
		}
		acc.nExpr = nExpr
	}
	return acc, nil
}

// parseSortBy compiles a $top/$bottom sortBy object into field-path sort parts (sort_pattern.cpp):
// each field maps to a numeric direction (safeNumberLong; must be 1 ascending or -1 descending, else
// 15975; a non-number is 15974) and a "$<field>" path expression resolved against the input document.
// A duplicate field is 7472500. $meta sort keys are not supported here.
func parseSortBy(rv bson.RawValue) ([]sortKeyPart, error) {
	doc, ok := rv.DocumentOK()
	if !ok {
		return nil, mongoerr.New(mongoerr.CodeTypeMismatch, "sortBy must be an object")
	}
	elems, _ := bson.Raw(doc).Elements()
	parts := make([]sortKeyPart, 0, len(elems))
	seen := make(map[string]bool, len(elems))
	for _, e := range elems {
		ev := e.Value()
		var dir int64
		switch ev.Type {
		case bson.TypeInt32:
			dir = int64(ev.Int32())
		case bson.TypeInt64:
			dir = ev.Int64()
		case bson.TypeDouble:
			dir = int64(ev.Double()) // safeNumberLong: truncate toward zero
		default:
			return nil, mongoerr.Newf(mongoerr.CodeSortKeyNotNumber, "Illegal key in $sort specification: %s", e.String())
		}
		if dir != 1 && dir != -1 {
			return nil, mongoerr.New(mongoerr.CodeSortKeyBadDirection, "$sort key ordering must be 1 (for ascending) or -1 (for descending)")
		}
		if seen[e.Key()] {
			return nil, mongoerr.Newf(mongoerr.CodeSortKeyDuplicate, "$sort key must not contain duplicate keys (duplicate: '%s')", e.Key())
		}
		seen[e.Key()] = true
		pe, err := fieldPathExpr(e.Key())
		if err != nil {
			return nil, err
		}
		parts = append(parts, sortKeyPart{path: pe, asc: dir == 1})
	}
	return parts, nil
}

// fieldPathExpr builds the "$<field>" field-path expression used as a $top/$bottom sort key, matching
// mongod's construction of the sortFields argument (accumulator_multi.cpp parseTopBottomN).
func fieldPathExpr(field string) (expr.Expr, error) {
	tp, data, err := bson.MarshalValue("$" + field)
	if err != nil {
		return nil, mongoerr.Internal("encode sort field path: " + err.Error())
	}
	return expr.Parse(bson.RawValue{Type: tp, Value: data})
}

// parsePercentileMedian parses a $percentile {input, p, method} or $median {input, method} statement
// (accumulator_percentile.cpp / .idl, a strict struct). v8.0 supports only method "approximate"
// (BadValue otherwise). The struct is strict: an unrecognised field is 40415 and a missing required
// field is 40414 (checked after the field loop). The method validator runs while iterating, so a bad
// method outranks a missing field; 'p' contents are validated after the IDL parse (parseP). $median
// has no 'p' field (so a 'p' field is "unknown") and uses an implicit p=[0.5].
func parsePercentileMedian(field string, kind accumKind, accName string, argRV bson.RawValue, vars *expr.Vars) (groupAcc, error) {
	median := kind == accMedian
	obj, ok := argRV.DocumentOK()
	if !ok {
		return groupAcc{}, mongoerr.Newf(mongoerr.CodeIDLFailedToParse, "BSON field '%s' is the wrong type '%s', expected type 'object'", accName, argRV.Type.String())
	}
	elems, _ := bson.Raw(obj).Elements()
	var inputRV, pRV bson.RawValue
	var haveInput, haveP, haveMethod bool
	for _, e := range elems {
		switch e.Key() {
		case "input":
			inputRV, haveInput = e.Value(), true
		case "p":
			if median { // $median is strict and has no 'p' field
				return groupAcc{}, mongoerr.Newf(mongoerr.CodeIDLUnknownField, "BSON field '%s.p' is an unknown field.", accName[1:])
			}
			pRV, haveP = e.Value(), true
		case "method":
			haveMethod = true
			if s, _ := e.Value().StringValueOK(); s != "approximate" {
				return groupAcc{}, mongoerr.New(mongoerr.CodeBadValue, "Currently only 'approximate' can be used as percentile 'method'.")
			}
		default:
			return groupAcc{}, mongoerr.Newf(mongoerr.CodeIDLUnknownField, "BSON field '%s.%s' is an unknown field.", accName[1:], e.Key())
		}
	}
	if !haveInput {
		return groupAcc{}, mongoerr.Newf(mongoerr.CodeIDLFailedToParse, "BSON field '%s.input' is missing but a required field", accName[1:])
	}
	if !median && !haveP {
		return groupAcc{}, mongoerr.Newf(mongoerr.CodeIDLFailedToParse, "BSON field '%s.p' is missing but a required field", accName[1:])
	}
	if !haveMethod {
		return groupAcc{}, mongoerr.Newf(mongoerr.CodeIDLFailedToParse, "BSON field '%s.method' is missing but a required field", accName[1:])
	}
	pcts := []float64{0.5} // $median
	if !median {
		ps, err := parsePercentileArray(pRV)
		if err != nil {
			return groupAcc{}, err
		}
		pcts = ps
	}
	arg, err := expr.ParseWith(inputRV, vars)
	if err != nil {
		return groupAcc{}, err
	}
	return groupAcc{name: field, kind: kind, arg: arg, pcts: pcts}, nil
}

// parsePercentileArray validates the $percentile 'p' field (accumulator_percentile.cpp parseP): a
// non-empty array (7750301) of numbers (7750302) each in [0.0, 1.0] (7750303). In a $group the array
// is a literal, so the constant-expression requirement (7750300) is implicit.
func parsePercentileArray(rv bson.RawValue) ([]float64, error) {
	arr, ok := rv.ArrayOK()
	if !ok {
		return nil, mongoerr.New(mongoerr.CodePercentilePNotArray, "The $percentile 'p' field must be an array of numbers from [0.0, 1.0]")
	}
	elems, _ := bson.Raw(arr).Elements()
	if len(elems) == 0 {
		return nil, mongoerr.New(mongoerr.CodePercentilePNotArray, "The $percentile 'p' field must be an array of numbers from [0.0, 1.0]")
	}
	ps := make([]float64, 0, len(elems))
	for _, e := range elems {
		v, derr := value.Decode(e.Value())
		if derr != nil || !value.IsNumeric(v) {
			return nil, mongoerr.New(mongoerr.CodePercentilePNotNumeric, "The $percentile 'p' field must be an array of numbers from [0.0, 1.0]")
		}
		p := numToFloat(v)
		if p < 0 || p > 1 {
			return nil, mongoerr.New(mongoerr.CodePercentilePRange, "The $percentile 'p' field must be an array of numbers from [0.0, 1.0]")
		}
		ps = append(ps, p)
	}
	return ps, nil
}

// makeAcc builds a fresh accumulator for a new group. For the N-accumulators the per-group 'n' is
// evaluated against the group key and validated (numeric, integral, > 0) before constructing.
func (a groupAcc) makeAcc(keyCtx *expr.EvalCtx) (accumulator, error) {
	switch {
	case isNAcc(a.kind):
		nv, err := a.nExpr.Eval(keyCtx)
		if err != nil {
			return nil, err
		}
		n, err := validateAccN(nv)
		if err != nil {
			return nil, err
		}
		switch a.kind {
		case accMinN:
			return &minMaxNAcc{n: n, sense: 1}, nil
		case accMaxN:
			return &minMaxNAcc{n: n, sense: -1}, nil
		case accFirstN:
			return &firstLastNAcc{n: n}, nil
		default: // accLastN
			return &firstLastNAcc{n: n, last: true}, nil
		}
	case isTopBottom(a.kind):
		single := a.kind == accTop || a.kind == accBottom
		n := 1 // $top/$bottom take an implicit n=1
		if !single {
			nv, err := a.nExpr.Eval(keyCtx)
			if err != nil {
				return nil, err
			}
			nn, err := validateAccN(nv)
			if err != nil {
				return nil, err
			}
			n = nn
		}
		sense := 1 // $top/$topN keep the smallest sort keys
		if a.kind == accBottom || a.kind == accBottomN {
			sense = -1 // $bottom/$bottomN keep the largest
		}
		asc := make([]bool, len(a.sortBy))
		for i, sp := range a.sortBy {
			asc[i] = sp.asc
		}
		return &topBottomNAcc{n: n, sense: sense, asc: asc, single: single}, nil
	case isPercentile(a.kind):
		return &percentileAcc{pcts: a.pcts, median: a.kind == accMedian}, nil
	default:
		return newAccumulator(a.kind), nil
	}
}

// validateAccN coerces and validates an N-accumulator's 'n'. mongo 8.0 runs these accumulators through
// the SBE $group path, which requires 'n' to be losslessly coercible to a positive 64-bit integer and
// reports a single 7548606 for a constant 'n' that is non-numeric, fractional, or non-positive
// (sbe_stage_builder_accumulator.cpp) — not the classic interpreter's distinct codes.
func validateAccN(v value.Value) (int, error) {
	if value.IsNumeric(v) {
		f := numToFloat(v)
		if n := int64(f); float64(n) == f && n > 0 {
			return int(n), nil
		}
	}
	return 0, mongoerr.New(mongoerr.CodeNAccBadN, "parameter 'n' must be coercible to a positive 64-bit integer")
}

// feedAccs feeds one document (via ctx) to a group's accumulator instances: $count ignores its
// argument, the $top/$bottom family needs the sortBy key plus the output value (mirroring mongod's
// {output, sortFields0, …} argument object), and every other accumulator gets its evaluated argument.
// It is shared by $group's stage and $bucketAuto's manual bucketing.
func feedAccs(accs []groupAcc, insts []accumulator, ctx *expr.EvalCtx) error {
	for i, a := range accs {
		switch {
		case a.kind == accCount:
			_ = insts[i].add(value.Missing{})
		case isTopBottom(a.kind):
			key := make([]value.Value, len(a.sortBy))
			for j, sp := range a.sortBy {
				kv, err := sp.path.Eval(ctx)
				if err != nil {
					return err
				}
				if value.IsMissing(kv) {
					kv = value.Null{} // a missing sort field sorts as null
				}
				key[j] = kv
			}
			out, err := a.arg.Eval(ctx) // a.arg is the output expression
			if err != nil {
				return err
			}
			if value.IsMissing(out) {
				out = value.Null{} // a missing output upconverts to null
			}
			insts[i].(*topBottomNAcc).addKeyed(key, out)
		default:
			av, err := a.arg.Eval(ctx)
			if err != nil {
				return err
			}
			if err := insts[i].add(av); err != nil {
				return err
			}
		}
	}
	return nil
}

// stage executes the $group over the input stream and emits one document per group in first-seen
// order. Groups are matched by canonical value equality on the key.
func (g *groupExec) stage(docs []bson.Raw) ([]bson.Raw, error) {
	type group struct {
		key  value.Value
		accs []accumulator
	}
	var groups []*group
	for _, raw := range docs {
		doc, err := value.FromRaw(raw)
		if err != nil {
			return nil, mongoerr.Internal("decode stored document: " + err.Error())
		}
		ctx := (&expr.EvalCtx{Root: doc, SBESwitchNoMatchCode: g.sbeExpr}).WithVars(g.vars)
		key, err := g.id.Eval(ctx)
		if err != nil {
			return nil, err
		}
		var gr *group
		for _, e := range groups {
			if value.Compare(e.key, key) == 0 {
				gr = e
				break
			}
		}
		if gr == nil {
			keyDoc := value.NewDocument()
			keyDoc.Set("_id", key)
			keyCtx := (&expr.EvalCtx{Root: keyDoc, SBESwitchNoMatchCode: g.sbeExpr}).WithVars(g.vars) // N-accumulators' 'n' is evaluated against the group _id (with sub-pipeline vars)
			accs := make([]accumulator, len(g.accs))
			for i, a := range g.accs {
				ac, err := a.makeAcc(keyCtx)
				if err != nil {
					return nil, err
				}
				accs[i] = ac
			}
			gr = &group{key: key, accs: accs}
			groups = append(groups, gr)
		}
		if err := feedAccs(g.accs, gr.accs, ctx); err != nil {
			return nil, err
		}
	}
	out := make([]bson.Raw, 0, len(groups))
	for _, gr := range groups {
		d := value.NewDocument()
		d.Set("_id", gr.key)
		for i, a := range g.accs {
			r := gr.accs[i].result()
			if value.IsMissing(r) {
				r = value.Null{} // makeDocument: a missing accumulator value outputs null
			}
			d.Set(a.name, r)
		}
		rb, err := d.ToRaw()
		if err != nil {
			return nil, mongoerr.Internal("encode group document: " + err.Error())
		}
		out = append(out, rb)
	}
	return out, nil
}

// --- accumulators ---

// accumulator is a per-group accumulation state. add returns an error only for accumulators that
// validate their input ($mergeObjects rejects a non-object, 40400).
type accumulator interface {
	add(v value.Value) error
	result() value.Value
}

func newAccumulator(k accumKind) accumulator {
	switch k {
	case accAvg:
		return &avgAcc{}
	case accMin:
		return &minMaxAcc{sense: 1}
	case accMax:
		return &minMaxAcc{sense: -1}
	case accFirst:
		return &firstAcc{}
	case accLast:
		return &lastAcc{}
	case accPush:
		return &pushAcc{}
	case accCount:
		return &countAcc{}
	case accAddToSet:
		return &addToSetAcc{}
	case accMergeObjects:
		return &mergeObjectsAcc{out: value.NewDocument()}
	case accStdDevPop:
		return &stdDevAcc{}
	case accStdDevSamp:
		return &stdDevAcc{samp: true}
	default:
		return &sumAcc{}
	}
}

// sumAcc sums the numeric inputs (non-numeric ignored); an empty sum is Int32(0). The non-decimal
// total uses mongo's DoubleDoubleSummation (value.SumNonDecimalDD) so int/long/double sums are
// byte-exact with the oracle — int/long recovered exactly, double compensated. A group containing any
// decimal input falls back to value.AddNumeric (value-exact per-step decimal128 add); byte-exact
// decimal/mixed summation is still deferred (docs/issues/group-sum-double-summation.md).
type sumAcc struct{ nums []value.Value }

func (a *sumAcc) add(v value.Value) error {
	if value.IsNumeric(v) {
		a.nums = append(a.nums, v)
	}
	return nil
}
func (a *sumAcc) result() value.Value {
	if anyDecimal(a.nums) {
		return value.AddNumeric(a.nums) // decimal/mixed: deferred (group-sum-double-summation.md)
	}
	return value.SumNonDecimalDD(a.nums)
}

// avgAcc averages the numeric inputs (non-numeric ignored); an empty group is null. For non-decimal
// inputs the result is a double = DoubleDoubleSummation total / count (mongo's
// nonDecimalTotal.getDouble()/count). A group containing any decimal stays on the deferred decimal path.
type avgAcc struct {
	nums  []value.Value
	count int64
}

func (a *avgAcc) add(v value.Value) error {
	if value.IsNumeric(v) {
		a.nums = append(a.nums, v)
		a.count++
	}
	return nil
}
func (a *avgAcc) result() value.Value {
	if a.count == 0 {
		return value.Null{}
	}
	if anyDecimal(a.nums) {
		return value.Double(numToFloat(value.AddNumeric(a.nums)) / float64(a.count)) // decimal: deferred
	}
	var dd value.DoubleDoubleSum
	for _, v := range a.nums {
		dd.AddNumeric(v)
	}
	return value.Double(dd.GetDouble() / float64(a.count))
}

// anyDecimal reports whether any value is a NumberDecimal — the guard that routes $sum/$avg to the
// deferred decimal path (the non-decimal path is the byte-exact DoubleDoubleSummation).
func anyDecimal(nums []value.Value) bool {
	for _, v := range nums {
		if _, ok := v.(value.Decimal); ok {
			return true
		}
	}
	return false
}

// numToFloat converts an integral/double numeric value to float64. Decimal is part of the deferred
// decimal-summation gap and is not reached by the differential.
func numToFloat(v value.Value) float64 {
	switch x := v.(type) {
	case value.Int32:
		return float64(x)
	case value.Int64:
		return float64(x)
	case value.Double:
		return float64(x)
	default:
		return 0
	}
}

// minMaxAcc keeps the canonical min (sense=1) or max (sense=-1) of the non-nullish inputs; an empty
// group (no non-nullish value) is null. Among value-EQUAL inputs of different numeric type (e.g.
// Int32(0) and Double(0.0), which value.Compare ranks equal), the LAST one seen is kept — mongod's
// observed accumulator behaviour: a tie replaces the running value (verified differentially; the
// distinction is invisible for same-type ties and is otherwise non-contractual).
type minMaxAcc struct {
	sense int
	best  value.Value
	have  bool
}

func (a *minMaxAcc) add(v value.Value) error {
	if nullish(v) {
		return nil
	}
	if !a.have || value.Compare(a.best, v)*a.sense >= 0 {
		a.best = v
		a.have = true
	}
	return nil
}
func (a *minMaxAcc) result() value.Value {
	if !a.have {
		return value.Null{}
	}
	return a.best
}

func nullish(v value.Value) bool {
	switch v.(type) {
	case value.Null, value.Missing, value.Undefined:
		return true
	}
	return false
}

// firstAcc / lastAcc keep the first / last value seen (including missing — which the output converts
// to null).
type firstAcc struct {
	val  value.Value
	have bool
}

func (a *firstAcc) add(v value.Value) error {
	if !a.have {
		a.val = v
		a.have = true
	}
	return nil
}
func (a *firstAcc) result() value.Value {
	if !a.have {
		return value.Missing{}
	}
	return a.val
}

type lastAcc struct{ val value.Value }

func (a *lastAcc) add(v value.Value) error { a.val = v; return nil }
func (a *lastAcc) result() value.Value {
	if a.val == nil {
		return value.Missing{}
	}
	return a.val
}

// pushAcc collects the non-missing inputs into an array (null/undefined are kept; only missing is
// dropped, per accumulator_push.cpp).
type pushAcc struct{ arr value.Array }

func (a *pushAcc) add(v value.Value) error {
	if !value.IsMissing(v) {
		a.arr = append(a.arr, v)
	}
	return nil
}
func (a *pushAcc) result() value.Value {
	if a.arr == nil {
		return value.Array{}
	}
	return a.arr
}

// countAcc counts the documents in the group (= $sum of the constant 1): Int32 unless it overflows
// into Int64.
type countAcc struct{ n int64 }

func (a *countAcc) add(value.Value) error { a.n++; return nil }
func (a *countAcc) result() value.Value {
	if a.n <= math.MaxInt32 {
		return value.Int32(int32(a.n))
	}
	return value.Int64(a.n)
}

// addToSetAcc collects the distinct non-missing inputs (dedup by the canonical value order, so 1 and
// 1.0 are the same element; null/undefined are kept). mongod returns the set in an unspecified (hash)
// order, so the differential must compare it order-insensitively. moncko collects first-seen order.
type addToSetAcc struct{ arr value.Array }

func (a *addToSetAcc) add(v value.Value) error {
	if value.IsMissing(v) {
		return nil
	}
	for _, e := range a.arr {
		if value.Equal(e, v) {
			return nil
		}
	}
	a.arr = append(a.arr, v)
	return nil
}
func (a *addToSetAcc) result() value.Value {
	if a.arr == nil {
		return value.Array{}
	}
	return a.arr
}

// mergeObjectsAcc merges the input documents into one (later fields override earlier; a missing field
// is skipped, null/undefined kept). A nullish input is skipped; any other non-document input is 40400
// (accumulator_merge_objects.cpp).
type mergeObjectsAcc struct{ out *value.Document }

func (a *mergeObjectsAcc) add(v value.Value) error {
	if nullish(v) {
		return nil
	}
	doc, ok := v.(*value.Document)
	if !ok {
		return mongoerr.Newf(mongoerr.CodeMergeObjectsNonObject, "$mergeObjects requires object inputs, but input is of type %T", v)
	}
	for k, fv := range doc.All() {
		if value.IsMissing(fv) {
			continue
		}
		a.out.Set(k, fv)
	}
	return nil
}
func (a *mergeObjectsAcc) result() value.Value { return a.out }

// minMaxNAcc collects the n smallest ($minN, sense=+1) or n largest ($maxN, sense=-1) non-nullish
// inputs (accumulator_multi.cpp AccumulatorMinMaxN). $minN outputs them ascending, $maxN descending.
// Inputs are gathered and selected at result time; since the differential corpus uses values whose
// canonical equality implies byte equality, which tied instance is kept does not matter.
type minMaxNAcc struct {
	n     int
	sense int // +1 = min, -1 = max
	vals  []value.Value
}

func (a *minMaxNAcc) add(v value.Value) error {
	if !nullish(v) { // $minN/$maxN ignore nullish values
		a.vals = append(a.vals, v)
	}
	return nil
}

func (a *minMaxNAcc) result() value.Value {
	sorted := append(value.Array{}, a.vals...)
	sort.SliceStable(sorted, func(i, j int) bool { return value.Compare(sorted[i], sorted[j]) < 0 })
	out := value.Array{}
	if a.sense > 0 { // $minN: the first n, ascending
		for i := 0; i < a.n && i < len(sorted); i++ {
			out = append(out, sorted[i])
		}
	} else { // $maxN: the last n, descending
		for i := 0; i < a.n && i < len(sorted); i++ {
			out = append(out, sorted[len(sorted)-1-i])
		}
	}
	return out
}

// firstLastNAcc collects the first ($firstN) or last ($lastN) n inputs in group order
// (accumulator_multi.cpp AccumulatorFirstLastN); a missing input is stored as null. Output is in
// insertion order.
type firstLastNAcc struct {
	n    int
	last bool
	vals value.Array
}

func (a *firstLastNAcc) add(v value.Value) error {
	if value.IsMissing(v) {
		v = value.Null{} // $firstN/$lastN convert missing to null (and keep an explicit null)
	}
	if a.last {
		a.vals = append(a.vals, v)
		if len(a.vals) > a.n {
			a.vals = a.vals[len(a.vals)-a.n:]
		}
		return nil
	}
	if len(a.vals) < a.n { // $firstN stops once it has n
		a.vals = append(a.vals, v)
	}
	return nil
}

func (a *firstLastNAcc) result() value.Value { return append(value.Array{}, a.vals...) }

// stdDevAcc computes the population ($stdDevPop) or sample ($stdDevSamp) standard deviation of the
// numeric inputs (non-numeric ignored), via Welford's online algorithm exactly as mongod does
// (accumulator_std_dev.cpp / sbe/vm/arith.cpp aggStdDevImpl — the two engines do the identical
// operations in the same order). Inputs are evaluated as float64 (numToFloat). The result is
// sqrt(m2/adjustedCount), with adjustedCount = count (pop) or count-1 (samp); an empty group (pop) or
// fewer than two values (samp) is null. The result is irrational, so the differential compares it with
// a relative tolerance rather than byte-exact.
type stdDevAcc struct {
	samp  bool
	count int64
	mean  float64
	m2    float64
}

func (a *stdDevAcc) add(v value.Value) error {
	if !value.IsNumeric(v) {
		return nil // non-numeric values do not affect the standard deviation
	}
	val := numToFloat(v)
	a.count++
	delta := val - a.mean
	a.mean += delta / float64(a.count)
	a.m2 += delta * (val - a.mean)
	return nil
}

func (a *stdDevAcc) result() value.Value {
	if a.count == 0 || (a.samp && a.count == 1) {
		return value.Null{} // standard deviation is not well defined here
	}
	adjusted := a.count
	if a.samp {
		adjusted = a.count - 1
	}
	return value.Double(math.Sqrt(a.m2 / float64(adjusted)))
}

// percentileAcc implements $percentile (an array result, one value per requested p) and $median (a
// single value, p=[0.5]) — accumulator_percentile.cpp. v8.0 uses the t-digest "approximate" method,
// but for the group sizes a $group sees (far below the t-digest delta) no centroid is ever compacted,
// so every value stays its own weight-1 centroid and the result is the EXACT nearest-rank percentile:
// the value at computeTrueRank(n, p) in the sorted finite inputs (p>=1 → max, p<=0 → min). Inputs are
// taken as float64 (non-numeric ignored). An empty group yields N nulls ($percentile) or null
// ($median). Output values are always doubles (t-digest converts inputs to double).
type percentileAcc struct {
	pcts   []float64
	median bool
	vals   []float64
}

func (a *percentileAcc) add(v value.Value) error {
	if value.IsNumeric(v) {
		a.vals = append(a.vals, numToFloat(v))
	}
	return nil
}

func (a *percentileAcc) result() value.Value {
	if len(a.vals) == 0 {
		if a.median {
			return value.Null{}
		}
		out := make(value.Array, len(a.pcts)) // one null per requested percentile
		for i := range out {
			out[i] = value.Null{}
		}
		return out
	}
	sorted := append([]float64(nil), a.vals...)
	sort.Float64s(sorted)
	if a.median {
		return value.Double(sorted[percentileRank(len(sorted), a.pcts[0])])
	}
	out := make(value.Array, len(a.pcts))
	for i, p := range a.pcts {
		out[i] = value.Double(sorted[percentileRank(len(sorted), p)])
	}
	return out
}

// percentileRank is mongod's PercentileAlgorithm::computeTrueRank (percentile_algo.h): the 0-based rank
// of the p-th percentile over n sorted values. p>=1 selects the max (n-1); p<=0 selects the min (0).
func percentileRank(n int, p float64) int {
	if p >= 1.0 {
		return n - 1
	}
	r := int(math.Ceil(float64(n)*p)) - 1
	if r < 0 {
		return 0
	}
	return r
}

// topBottomNAcc implements $top/$bottom/$topN/$bottomN (accumulator_multi.cpp AccumulatorTopBottomN).
// It keeps the n elements with the smallest ($top, sense=+1) or largest ($bottom, sense=-1) sort keys
// under the sortBy order. mongod backs this with a bounded std::multimap keyed by the sort key: at
// capacity a strictly-better newcomer evicts the current worst (for $top the largest-key element,
// std::prev(end); for $bottom the smallest-key element, begin), and a tie at the boundary keeps the
// first-seen element. The eviction is order-dependent, so this is a faithful simulation rather than a
// single sort: `kept` is held sorted by (sortKey asc, insertion-seq asc) — exactly the multimap's
// iteration order — so getValue reads off directly (both senses iterate begin→end, i.e. ascending
// sort-key order). The single variants ($top/$bottom) use n=1 and emit the lone output value (null if
// the group was empty); the N variants emit the array.
type topBottomNAcc struct {
	n      int
	sense  int    // +1 = top (keep smallest keys), -1 = bottom (keep largest)
	asc    []bool // per sort-field direction (ascending vs descending)
	single bool   // $top/$bottom (scalar result) vs $topN/$bottomN (array result)
	kept   []topBottomEntry
	seq    int64
}

type topBottomEntry struct {
	key []value.Value
	out value.Value
	seq int64
}

// add is unused: stage() routes $top/$bottom through addKeyed (which carries the sort key). It exists
// only to satisfy the accumulator interface.
func (a *topBottomNAcc) add(value.Value) error { return nil }

// cmpKey orders two sort keys under the sortBy directions: ascending uses the canonical value order,
// descending negates it. Returns <0 if x sorts before y, 0 on a tie.
func (a *topBottomNAcc) cmpKey(x, y []value.Value) int {
	for i := range x {
		c := value.Compare(x[i], y[i])
		if !a.asc[i] {
			c = -c
		}
		if c != 0 {
			return c
		}
	}
	return 0
}

// insertSorted places e before the first kept element with a strictly-greater sort key, so equal keys
// stay in insertion order (FIFO) — matching std::multimap::insert.
func (a *topBottomNAcc) insertSorted(e topBottomEntry) {
	idx := len(a.kept)
	for i := range a.kept {
		if a.cmpKey(a.kept[i].key, e.key) > 0 {
			idx = i
			break
		}
	}
	a.kept = append(a.kept, topBottomEntry{})
	copy(a.kept[idx+1:], a.kept[idx:])
	a.kept[idx] = e
}

func (a *topBottomNAcc) addKeyed(key []value.Value, out value.Value) {
	e := topBottomEntry{key: key, out: out, seq: a.seq}
	a.seq++
	if len(a.kept) < a.n {
		a.insertSorted(e)
		return
	}
	if a.sense > 0 { // $top: evict the largest-key kept element if the newcomer is strictly smaller
		worst := a.kept[len(a.kept)-1]
		if a.cmpKey(worst.key, e.key) > 0 {
			a.kept = a.kept[:len(a.kept)-1]
			a.insertSorted(e)
		}
	} else { // $bottom: evict the smallest-key kept element if the newcomer is strictly larger
		worst := a.kept[0]
		if a.cmpKey(e.key, worst.key) > 0 {
			a.kept = a.kept[1:]
			a.insertSorted(e)
		}
	}
}

func (a *topBottomNAcc) result() value.Value {
	if a.single {
		if len(a.kept) == 0 {
			return value.Null{}
		}
		return a.kept[0].out
	}
	out := value.Array{}
	for _, e := range a.kept {
		out = append(out, e.out)
	}
	return out
}
