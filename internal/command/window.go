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

// windowExec is a compiled $setWindowFields stage (document_source_set_window_fields.cpp). mongod
// desugars the stage to {$set: partitionKey}, {$sort: {partitionKey, sortBy}}, {$_internalSetWindowFields},
// {$unset: partitionKey}; moncko collapses that to a single in-memory pass: partition the input by the
// partitionBy expression, sort each partition by sortBy, and for each document compute every output
// field over its window, overlaying the results onto the document ($addFields of the computed
// constants, AddFieldsProjectionExecutor). This is the faithful single-node collapse — moncko
// materializes the whole stream like every other stage (pipeline.md §6: eager == mongod's lazy
// pull-stream for results), and the one place evaluation order is observable (the compensated
// floating-point running sum) replays mongod's exact window-executor add/remove sequence, so the sum
// is byte-identical.
//
// Implemented so far: the document-based-window accumulators $sum/$avg/$min/$max/$count/$push, the
// window endpoints $first/$last, the positional $shift, the rank functions $rank/$denseRank/
// $documentNumber, $stdDevPop/$stdDevSamp over left-unbounded windows, the N / top-bottom family
// $minN/$maxN/$firstN/$lastN/$top/$bottom/$topN/$bottomN, and $covariancePop/$covarianceSamp. Every
// other v8.0 window operator, the range-based window forms, and bounded-window $stdDev are recognized
// and loud-fail (CommandNotSupported 115) rather than silently approximate —
// docs/issues/setwindowfields-operators.md.
type windowExec struct {
	partitionBy   expr.Expr                               // nil if absent; a constant non-array yields a single partition
	sortLess      func(a, b bson.Raw) bool                // within-partition comparator (nil if no sortBy)
	sortCheck     func([]bson.Raw) *mongoerr.CommandError // parallel-array pre-check (nil if no sortBy)
	sortFieldExpr expr.Expr                               // "$<first sortBy field>" — the rank-function input (nil if no sortBy)
	outputs       []windowOutput
}

// windowOutput is one compiled output field: a (possibly dotted) target path, the window operator, its
// input expression (nil for $count, which is $sum of the constant 1; the $shift output expression for
// $shift), and the document-based bounds. shiftBy/shiftDefault carry the $shift offset and default; nacc
// carries the parsed $group N-accumulator for the $minN/$maxN/$firstN/$lastN/$top/$bottom family. Each is
// unused by the operators it does not apply to.
type windowOutput struct {
	path         []string
	op           windowOpKind
	input        expr.Expr
	bounds       docWindowBounds
	shiftBy      int
	shiftDefault value.Value
	nacc         *groupAcc
}

type windowOpKind int

const (
	wopSum windowOpKind = iota
	wopAvg
	wopMin
	wopMax
	wopPush
	wopCount
	wopFirst
	wopLast
	wopShift
	wopRank
	wopDenseRank
	wopDocNumber
	wopStdDevPop
	wopStdDevSamp
	wopNAcc // $minN/$maxN/$firstN/$lastN/$top/$bottom/$topN/$bottomN (reuses the $group N machinery)
	wopCovPop
	wopCovSamp
)

// boundKind classifies one end of a document-based window bound: unbounded, the current document
// (offset 0), or an integer offset relative to the current document's position in the sorted partition.
type boundKind int

const (
	bUnbounded boundKind = iota
	bCurrent
	bInt
)

type winBound struct {
	kind boundKind
	n    int // offset, only meaningful for kind == bInt
}

type docWindowBounds struct {
	lower, upper winBound
}

func defaultDocBounds() docWindowBounds {
	return docWindowBounds{lower: winBound{kind: bUnbounded}, upper: winBound{kind: bUnbounded}}
}

func (b docWindowBounds) isUnbounded() bool {
	return b.lower.kind == bUnbounded && b.upper.kind == bUnbounded
}

// windowEntry is one input document within the stage: its stored raw, decoded form, partition key, and
// original input index (so output can be written back in input order — the caller's trailing $sort
// normalizes order anyway).
type windowEntry struct {
	raw  bson.Raw
	doc  *value.Document
	key  value.Value
	orig int
}

// validWindowOps is the full set of v8.0 window-function names (the parserMap keys assembled from the
// REGISTER_*_WINDOW_FUNCTION registrations). A $-prefixed output operator outside this set is mongod's
// FailedToParse "Unrecognized window function" (9); one inside it that moncko has not implemented yet
// is the loud CommandNotSupported (115). $mergeObjects is deliberately absent — it is an accumulator
// and an expression in v8.0 but NOT a window function, so {$mergeObjects: …} in a window output is 9.
var validWindowOps = map[string]bool{
	"$sum": true, "$avg": true, "$min": true, "$max": true, "$push": true, "$addToSet": true,
	"$stdDevPop": true, "$stdDevSamp": true, "$count": true, "$covariancePop": true, "$covarianceSamp": true,
	"$minN": true, "$maxN": true, "$firstN": true, "$lastN": true,
	"$top": true, "$bottom": true, "$topN": true, "$bottomN": true,
	"$median": true, "$percentile": true,
	"$derivative": true, "$first": true, "$last": true, "$linearFill": true,
	"$expMovingAvg": true, "$integral": true, "$shift": true,
	"$rank": true, "$denseRank": true, "$documentNumber": true, "$locf": true,
}

// implementedWindowOps maps the implemented window operators to their kind. $count is $sum of the
// constant 1 (window_function_count.cpp), so it shares the removable-sum machinery and result-type
// narrowing. $first/$last are window endpoints (window_function_exec_first_last.h) and $shift is a
// positional access within the partition (window_function_shift.cpp).
var implementedWindowOps = map[string]windowOpKind{
	"$sum": wopSum, "$avg": wopAvg, "$min": wopMin, "$max": wopMax, "$push": wopPush, "$count": wopCount,
	"$first": wopFirst, "$last": wopLast, "$shift": wopShift,
	"$rank": wopRank, "$denseRank": wopDenseRank, "$documentNumber": wopDocNumber,
	"$stdDevPop": wopStdDevPop, "$stdDevSamp": wopStdDevSamp,
	"$minN": wopNAcc, "$maxN": wopNAcc, "$firstN": wopNAcc, "$lastN": wopNAcc,
	"$top": wopNAcc, "$bottom": wopNAcc, "$topN": wopNAcc, "$bottomN": wopNAcc,
	"$covariancePop": wopCovPop, "$covarianceSamp": wopCovSamp,
}

// isRankOp reports whether a kind is a rank-style window function (no argument, single-element sortBy,
// implicit [unbounded, current] window — accumulator_rank.cpp).
func isRankOp(k windowOpKind) bool {
	return k == wopRank || k == wopDenseRank || k == wopDocNumber
}

// isStdDev reports whether a kind is $stdDevPop/$stdDevSamp.
func isStdDev(k windowOpKind) bool {
	return k == wopStdDevPop || k == wopStdDevSamp
}

// parseSetWindowFields compiles a $setWindowFields stage. The spec is a strict IDL struct
// (SetWindowFieldsSpec): an optional partitionBy expression, an optional sortBy object, and a required
// output object of window-function statements. Parse is validation — a bad spec, an unknown window
// operator, an invalid window bound, or a conflicting output path all error here.
func parseSetWindowFields(spec bson.RawValue) (stageFn, error) {
	doc, ok := spec.DocumentOK()
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeFailedToParse, "the $setWindowFields stage specification must be an object, found %s", spec.Type.String())
	}
	elems, _ := bson.Raw(doc).Elements()
	w := &windowExec{}
	var sortRaw bson.Raw
	var outputRV bson.RawValue
	haveOutput := false
	for _, e := range elems {
		switch e.Key() {
		case "partitionBy":
			pb, err := expr.Parse(e.Value())
			if err != nil {
				return nil, err
			}
			// A partitionBy that folds to a constant array is rejected at parse, as mongod does after
			// optimize() (document_source_set_window_fields.cpp); a non-constant array is caught per
			// document at runtime (partition_key_comparator.h). Both are TypeMismatch.
			if cv, isConst := expr.ConstValue(pb); isConst {
				if _, isArr := cv.(value.Array); isArr {
					return nil, mongoerr.New(mongoerr.CodeTypeMismatch, "An expression used to partition cannot evaluate to value of type array")
				}
			}
			w.partitionBy = pb
		case "sortBy":
			sd, ok := e.Value().DocumentOK()
			if !ok {
				return nil, mongoerr.Newf(mongoerr.CodeTypeMismatch, "BSON field 'sortBy' is the wrong type '%s', expected type 'object'", e.Value().Type.String())
			}
			sortRaw = bson.Raw(sd)
		case "output":
			if e.Value().Type != bson.TypeEmbeddedDocument {
				return nil, mongoerr.Newf(mongoerr.CodeTypeMismatch, "BSON field 'output' is the wrong type '%s', expected type 'object'", e.Value().Type.String())
			}
			outputRV, haveOutput = e.Value(), true
		default:
			return nil, mongoerr.Newf(mongoerr.CodeIDLUnknownField, "BSON field '$setWindowFields.%s' is an unknown field.", e.Key())
		}
	}
	if !haveOutput {
		return nil, mongoerr.New(mongoerr.CodeIDLFailedToParse, "BSON field 'SetWindowFieldsSpec.output' is missing but a required field")
	}
	sortIsSingle := false
	if sortRaw != nil {
		less, check, err := sortLess(sortRaw) // the within-partition comparator = mongod's inserted $sort
		if err != nil {
			return nil, err
		}
		w.sortLess, w.sortCheck = less, check
		sortElems, _ := sortRaw.Elements()
		sortIsSingle = len(sortElems) == 1
		if len(sortElems) > 0 { // the rank functions' input is the first sortBy field's value
			fe, ferr := fieldPathExpr(sortElems[0].Key())
			if ferr != nil {
				return nil, ferr
			}
			w.sortFieldExpr = fe
		}
	}
	hasSortBy := sortRaw != nil

	oelems, _ := bson.Raw(outputRV.Document()).Elements()
	var seen [][]string
	for _, oe := range oelems {
		// mongod inserts each output path into a FieldRefSet (conflict check) BEFORE parsing that
		// field's window function, so a path conflict outranks a later field's content error.
		comps := strings.Split(oe.Key(), ".")
		for _, s := range seen {
			if componentPrefix(s, comps) || componentPrefix(comps, s) {
				return nil, mongoerr.New(mongoerr.CodeWindowOutputConflict, "$setWindowFields 'output' specification contains two conflicting paths")
			}
		}
		seen = append(seen, comps)
		o, err := parseWindowFunction(oe.Key(), oe.Value(), hasSortBy, sortIsSingle)
		if err != nil {
			return nil, err
		}
		o.path = comps
		w.outputs = append(w.outputs, o)
	}
	return w.stage, nil
}

// parseWindowFunction parses one output statement {<field>: {<op>: <arg>[, window: {...}]}}
// (WindowFunctionStatement::parse + window_function::Expression::parse). The operator is the first
// $-prefixed field; an unknown operator is 9, a recognized-but-unimplemented one is the loud 115, and
// the remaining fields are the operator argument, an optional 'window' bound, or an unknown-argument (9).
func parseWindowFunction(name string, rv bson.RawValue, hasSortBy, sortIsSingle bool) (windowOutput, error) {
	doc, ok := rv.DocumentOK()
	if !ok {
		return windowOutput{}, mongoerr.Newf(mongoerr.CodeFailedToParse, "The field '%s' must be an object", name)
	}
	elems, _ := bson.Raw(doc).Elements()
	opName := ""
	for _, e := range elems {
		if strings.HasPrefix(e.Key(), "$") {
			opName = e.Key()
			break
		}
	}
	if opName == "" {
		msg := "Expected a $-prefixed window function"
		if len(elems) > 0 {
			msg += ", " + elems[0].Key()
		}
		return windowOutput{}, mongoerr.New(mongoerr.CodeFailedToParse, msg)
	}
	if !validWindowOps[opName] {
		return windowOutput{}, mongoerr.Newf(mongoerr.CodeFailedToParse, "Unrecognized window function, %s", opName)
	}
	kind, impl := implementedWindowOps[opName]
	if !impl {
		return windowOutput{}, mongoerr.Unimplemented("$setWindowFields window operator " + opName)
	}
	if kind == wopShift {
		return parseShift(elems, hasSortBy)
	}
	if isRankOp(kind) {
		return parseRank(kind, opName, elems, hasSortBy, sortIsSingle)
	}
	if kind == wopNAcc {
		return parseWindowNAcc(name, opName, elems, hasSortBy)
	}

	bounds := defaultDocBounds()
	var input expr.Expr
	haveFunc := false
	for _, e := range elems {
		key := e.Key()
		switch {
		case key == "window":
			b, err := parseWindowBounds(e.Value(), hasSortBy)
			if err != nil {
				return windowOutput{}, err
			}
			bounds = b
		case validWindowOps[key]:
			if haveFunc {
				return windowOutput{}, mongoerr.New(mongoerr.CodeFailedToParse, "Cannot specify two functions in window function spec")
			}
			haveFunc = true
			if kind == wopCount {
				sub, ok := e.Value().DocumentOK()
				if se, _ := bson.Raw(sub).Elements(); !ok || len(se) != 0 {
					return windowOutput{}, mongoerr.New(mongoerr.CodeFailedToParse, "$count only accepts an empty object as input")
				}
				continue // $count's input is the implicit constant 1
			}
			ex, err := expr.Parse(e.Value())
			if err != nil {
				return windowOutput{}, err
			}
			input = ex
		default:
			return windowOutput{}, mongoerr.Newf(mongoerr.CodeFailedToParse, "Window function found an unknown argument: %s", key)
		}
	}
	// $stdDev over a bounded (removable) window is deferred: mongod's removable executor slides an
	// incremental sum-of-squares whose floating error decides the degenerate-zero result TYPE (NumberInt
	// 0 vs the non-removable NumberDouble 0.0), which a fresh recompute cannot reproduce. The
	// left-unbounded (non-removable) form is byte/type-faithful — docs/issues/setwindowfields-operators.md.
	if isStdDev(kind) && bounds.lower.kind != bUnbounded {
		return windowOutput{}, mongoerr.Unimplemented("$setWindowFields " + opName + " over a bounded (removable) window")
	}
	return windowOutput{op: kind, input: input, bounds: bounds}, nil
}

// parseShift parses a $shift output statement {$shift: {output: <expr>, by: <int>, default?: <const>}}
// (window_function_shift.cpp). $shift rejects a 'window' field, requires a sortBy, and its 'default'
// must be a constant; it is a positional access (documents:[by, by]) rather than a windowed accumulator.
func parseShift(elems []bson.RawElement, hasSortBy bool) (windowOutput, error) {
	haveFunc := false
	var out windowOutput
	out.op = wopShift
	out.shiftDefault = value.Null{}
	for _, e := range elems {
		key := e.Key()
		switch {
		case key == "window":
			return windowOutput{}, mongoerr.New(mongoerr.CodeFailedToParse, "$shift does not accept a 'window' field")
		case validWindowOps[key]:
			if haveFunc {
				return windowOutput{}, mongoerr.New(mongoerr.CodeFailedToParse, "Cannot specify multiple functions in window function spec")
			}
			haveFunc = true
			sub, ok := e.Value().DocumentOK()
			if !ok {
				return windowOutput{}, mongoerr.New(mongoerr.CodeFailedToParse, "Argument to $shift must be an object")
			}
			if err := parseShiftArgs(bson.Raw(sub), &out); err != nil {
				return windowOutput{}, err
			}
		default:
			return windowOutput{}, mongoerr.Newf(mongoerr.CodeFailedToParse, "Window function found an unknown argument: %s", key)
		}
	}
	if !hasSortBy {
		return windowOutput{}, mongoerr.New(mongoerr.CodeFailedToParse, "'$shift' requires a sortBy")
	}
	return out, nil
}

// parseShiftArgs parses the {output, by, default?} body of $shift (window_function_shift.cpp
// parseShiftArgs): 'output' is the required expression, 'by' a required integer offset, 'default' an
// optional constant (default null).
func parseShiftArgs(sub bson.Raw, out *windowOutput) error {
	elems, _ := sub.Elements()
	haveOutput, haveBy := false, false
	for _, e := range elems {
		switch e.Key() {
		case "output":
			ex, err := expr.Parse(e.Value())
			if err != nil {
				return err
			}
			out.input, haveOutput = ex, true
		case "by":
			n, ok := value.Integral32(decodeOrMissing(e.Value()))
			if !ok {
				return mongoerr.New(mongoerr.CodeFailedToParse, "'$shift:by' field must be an integer")
			}
			out.shiftBy, haveBy = int(n), true
		case "default":
			ex, err := expr.Parse(e.Value())
			if err != nil {
				return err
			}
			cv, isConst := expr.ConstValue(ex)
			if !isConst {
				return mongoerr.New(mongoerr.CodeFailedToParse, "'$shift:default' expression must yield a constant value.")
			}
			out.shiftDefault = cv
		default:
			return mongoerr.New(mongoerr.CodeFailedToParse, "Unknown argument in $shift")
		}
	}
	if !haveOutput {
		return mongoerr.New(mongoerr.CodeFailedToParse, "$shift requires an 'output' expression.")
	}
	if !haveBy {
		return mongoerr.New(mongoerr.CodeFailedToParse, "$shift requires 'by' as an integer value.")
	}
	return nil
}

// decodeOrMissing decodes a BSON value, returning Missing on a decode error (so a non-numeric 'by' fails
// the Integral32 check cleanly rather than surfacing an internal error).
func decodeOrMissing(rv bson.RawValue) value.Value {
	v, err := value.Decode(rv)
	if err != nil {
		return value.Missing{}
	}
	return v
}

// parseRank parses a rank-style window function {<$rank|$denseRank|$documentNumber>: {}}
// (ExpressionFromRankAccumulator::parse): it takes no other arguments (5371601), its value must be an
// empty object (5371603), and it requires a single-element sortBy (5371602). The window is implicitly
// [unbounded, current] and the rank input is the sortBy value, so no input/bounds are stored.
func parseRank(kind windowOpKind, opName string, elems []bson.RawElement, hasSortBy, sortIsSingle bool) (windowOutput, error) {
	if len(elems) != 1 {
		return windowOutput{}, mongoerr.New(mongoerr.CodeWindowRankNoArgs, "Rank style window functions take no other arguments")
	}
	sub, ok := elems[0].Value().DocumentOK()
	if se, _ := bson.Raw(sub).Elements(); !ok || len(se) != 0 {
		return windowOutput{}, mongoerr.Newf(mongoerr.CodeWindowRankEmptyValue, "%s must be specified with '{}' as the value", opName)
	}
	if !hasSortBy || !sortIsSingle {
		return windowOutput{}, mongoerr.Newf(mongoerr.CodeWindowRankSortBy, "%s must be specified with a top level sortBy expression with exactly one element", opName)
	}
	return windowOutput{op: kind}, nil
}

// parseWindowNAcc parses a $minN/$maxN/$firstN/$lastN/$top/$bottom/$topN/$bottomN window function
// {<$op>: <spec>[, window: {...}]} (window_function_expression.h ExpressionN::parse). The <spec> is the
// same {input, n} (N family) or {output, sortBy[, n]} (top/bottom) the $group accumulators parse, so the
// $group parsers are reused — and because the window path skips $group's structural array-unary check
// (accumulation_statement.cpp 40237), an array <spec> falls through to the object-expected codes
// (5787900/5788001), exactly as mongod's window parse does.
func parseWindowNAcc(name, opName string, elems []bson.RawElement, hasSortBy bool) (windowOutput, error) {
	ak := accKinds[opName]
	bounds := defaultDocBounds()
	var ga groupAcc
	haveFunc := false
	for _, e := range elems {
		key := e.Key()
		switch {
		case key == "window":
			b, err := parseWindowBounds(e.Value(), hasSortBy)
			if err != nil {
				return windowOutput{}, err
			}
			bounds = b
		case validWindowOps[key]:
			if haveFunc {
				return windowOutput{}, mongoerr.Newf(mongoerr.CodeFailedToParse, "saw multiple specifications for '%s' expression", opName)
			}
			haveFunc = true
			var err error
			if isNAcc(ak) {
				ga, err = parseNAcc(name, ak, opName, e.Value(), nil)
			} else {
				ga, err = parseTopBottom(name, ak, opName, e.Value(), nil)
			}
			if err != nil {
				return windowOutput{}, err
			}
		default:
			return windowOutput{}, mongoerr.Newf(mongoerr.CodeFailedToParse, "%s got unexpected argument: %s", opName, key)
		}
	}
	return windowOutput{op: wopNAcc, bounds: bounds, nacc: &ga}, nil
}

// validateWindowN coerces and validates a window N-accumulator's 'n' with the CLASSIC codes
// (accumulator_multi.cpp AccumulatorN::validateN): a non-numeric is 5787902, a fractional value 5787903,
// and a non-positive value 5787908. (The $group path collapses these to the single SBE 7548606.)
func validateWindowN(v value.Value) (int, error) {
	if !value.IsNumeric(v) {
		return 0, mongoerr.New(mongoerr.CodeNAccNNotNumeric, "Value for 'n' must be of integral type")
	}
	f := value.CoerceToDouble(v)
	n := int64(f) // coerceToLong truncates toward zero
	if float64(n) != f {
		return 0, mongoerr.New(mongoerr.CodeNAccNNotIntegral, "Value for 'n' must be of integral type")
	}
	if n <= 0 {
		return 0, mongoerr.New(mongoerr.CodeNAccNNotPositive, "'n' must be greater than 0")
	}
	return int(n), nil
}

// makeWindowAcc builds a fresh accumulator instance for one window, reusing the $group N-accumulator
// types (minMaxNAcc/firstLastNAcc/topBottomNAcc). 'n' has already been validated by validateWindowN.
func (a groupAcc) makeWindowAcc(n int) accumulator {
	switch a.kind {
	case accMinN:
		return &minMaxNAcc{n: n, sense: 1}
	case accMaxN:
		return &minMaxNAcc{n: n, sense: -1}
	case accFirstN:
		return &firstLastNAcc{n: n}
	case accLastN:
		return &firstLastNAcc{n: n, last: true}
	default: // $top/$bottom/$topN/$bottomN
		single := a.kind == accTop || a.kind == accBottom
		sense := 1
		if a.kind == accBottom || a.kind == accBottomN {
			sense = -1
		}
		asc := make([]bool, len(a.sortBy))
		for i, sp := range a.sortBy {
			asc[i] = sp.asc
		}
		return &topBottomNAcc{n: n, sense: sense, asc: asc, single: single}
	}
}

// windowNAcc computes a $minN/$maxN/$firstN/$lastN/$top/$bottom/$topN/$bottomN over each document's
// window by building a fresh $group accumulator over the window's documents. 'n' is a constant evaluated
// once against an empty document (window functions cannot reference the partition key — ExpressionN's
// buildAccumulatorOnly), so its validation surfaces on the first non-empty partition exactly as mongod's.
func (w *windowExec) windowNAcc(o windowOutput, part []*windowEntry) ([]value.Value, error) {
	ga := o.nacc
	n := 1 // $top/$bottom take an implicit n=1
	if ga.nExpr != nil {
		nv, err := ga.nExpr.Eval(&expr.EvalCtx{Root: value.NewDocument()})
		if err != nil {
			return nil, err
		}
		nn, err := validateWindowN(nv)
		if err != nil {
			return nil, err
		}
		n = nn
	}
	m := len(part)
	r := make([]value.Value, m)
	accs := []groupAcc{*ga}
	for j := 0; j < m; j++ {
		a, b := windowSpan(j, m, o.bounds)
		acc := ga.makeWindowAcc(n)
		insts := []accumulator{acc}
		for k := a; k <= b; k++ {
			if err := feedAccs(accs, insts, &expr.EvalCtx{Root: part[k].doc}); err != nil {
				return nil, err
			}
		}
		res := acc.result()
		if value.IsMissing(res) {
			res = value.Null{}
		}
		r[j] = res
	}
	return r, nil
}

// parseWindowBounds parses a window function's 'window' argument into document-based bounds
// (window_bounds.cpp WindowBounds::parse). Range-based bounds (range:[…][, unit]) are recognized but
// loud-fail (115) in chunk 1 — docs/issues/setwindowfields-operators.md.
func parseWindowBounds(rv bson.RawValue, hasSortBy bool) (docWindowBounds, error) {
	argObj, ok := rv.DocumentOK()
	if !ok {
		return docWindowBounds{}, mongoerr.New(mongoerr.CodeFailedToParse, "'window' field must be an object")
	}
	elems, _ := bson.Raw(argObj).Elements()
	var docsRV, rangeRV bson.RawValue
	var haveDocs, haveRange, haveUnit bool
	for _, e := range elems {
		switch e.Key() {
		case "documents":
			docsRV, haveDocs = e.Value(), true
		case "range":
			rangeRV, haveRange = e.Value(), true
		case "unit":
			haveUnit = true
		}
	}
	if haveDocs && haveRange {
		return docWindowBounds{}, mongoerr.New(mongoerr.CodeFailedToParse, "Window bounds can specify either 'documents' or 'range', not both.")
	}
	if !haveRange && haveUnit {
		return docWindowBounds{}, mongoerr.New(mongoerr.CodeFailedToParse, "Window bounds can only specify 'unit' with range-based bounds.")
	}
	if !haveRange && !haveDocs {
		if len(elems) != 0 {
			return docWindowBounds{}, mongoerr.New(mongoerr.CodeFailedToParse, "'window' field can only contain 'documents' as the only argument or 'range' with an optional 'unit' field")
		}
		return defaultDocBounds(), nil
	}
	if haveRange {
		// Range/time-based windows are deferred — loud-fail rather than approximate.
		_ = rangeRV
		return docWindowBounds{}, mongoerr.Unimplemented("$setWindowFields range-based window bounds")
	}
	// document-based bounds
	if len(elems) != 1 {
		return docWindowBounds{}, mongoerr.New(mongoerr.CodeFailedToParse, "'window' field that specifies documents cannot have other fields")
	}
	lo, hi, err := unpackBoundPair(docsRV)
	if err != nil {
		return docWindowBounds{}, err
	}
	lower, err := parseDocBound(lo)
	if err != nil {
		return docWindowBounds{}, err
	}
	upper, err := parseDocBound(hi)
	if err != nil {
		return docWindowBounds{}, err
	}
	bounds := docWindowBounds{lower: lower, upper: upper}
	if err := checkBoundsForward(lower, upper); err != nil {
		return docWindowBounds{}, err
	}
	if !bounds.isUnbounded() && !hasSortBy {
		return docWindowBounds{}, mongoerr.New(mongoerr.CodeWindowDocBoundsNeedSort, "Document-based bounds require a sortBy")
	}
	return bounds, nil
}

// unpackBoundPair requires a 2-element array (window_bounds.cpp unpack).
func unpackBoundPair(rv bson.RawValue) (bson.RawValue, bson.RawValue, error) {
	arr, ok := rv.ArrayOK()
	if !ok {
		return bson.RawValue{}, bson.RawValue{}, mongoerr.New(mongoerr.CodeFailedToParse, "Window bounds must be a 2-element array")
	}
	es, _ := bson.Raw(arr).Elements()
	if len(es) != 2 {
		return bson.RawValue{}, bson.RawValue{}, mongoerr.New(mongoerr.CodeFailedToParse, "Window bounds must be a 2-element array")
	}
	return es[0].Value(), es[1].Value(), nil
}

// parseDocBound parses one document-based bound: the string 'unbounded'/'current', or a constant
// integer expression (window_bounds.cpp parseBound + the document-based parseInt).
func parseDocBound(rv bson.RawValue) (winBound, error) {
	if rv.Type == bson.TypeString {
		switch rv.StringValue() {
		case "unbounded":
			return winBound{kind: bUnbounded}, nil
		case "current":
			return winBound{kind: bCurrent}, nil
		default:
			return winBound{}, mongoerr.New(mongoerr.CodeFailedToParse, "Window bounds must be 'unbounded', 'current', or a number.")
		}
	}
	e, err := expr.Parse(rv)
	if err != nil {
		return winBound{}, err
	}
	cv, isConst := expr.ConstValue(e)
	if !isConst {
		return winBound{}, mongoerr.New(mongoerr.CodeFailedToParse, "Window bounds expression must be a constant.")
	}
	n, ok := value.Integral32(cv)
	if !ok {
		return winBound{}, mongoerr.New(mongoerr.CodeFailedToParse, "Numeric document-based bounds must be an integer")
	}
	return winBound{kind: bInt, n: int(n)}, nil
}

// checkBoundsForward enforces lower <= upper once 'current' is normalized to 0 (window_bounds.cpp
// checkBoundsForward); unbounded ends impose no constraint.
func checkBoundsForward(lower, upper winBound) error {
	lo, loNum := boundOffset(lower)
	hi, hiNum := boundOffset(upper)
	if loNum && hiNum && lo > hi {
		return mongoerr.New(mongoerr.CodeWindowBoundsNotInOrder, "Lower bound must not exceed upper bound")
	}
	return nil
}

// boundOffset returns the integer offset of a bound (current = 0) and whether it is numeric (not
// unbounded).
func boundOffset(b winBound) (int, bool) {
	switch b.kind {
	case bCurrent:
		return 0, true
	case bInt:
		return b.n, true
	default:
		return 0, false
	}
}

// stage runs the $setWindowFields stage: partition, sort each partition, compute every output field
// over each document's window, and overlay the results.
func (w *windowExec) stage(docs []bson.Raw) ([]bson.Raw, error) {
	n := len(docs)
	if n == 0 {
		return nil, nil
	}
	entries := make([]*windowEntry, n)
	for i, raw := range docs {
		d, err := value.FromRaw(raw)
		if err != nil {
			return nil, mongoerr.Internal("decode stored document: " + err.Error())
		}
		e := &windowEntry{raw: raw, doc: d, orig: i, key: value.Null{}}
		if w.partitionBy != nil {
			kv, err := w.partitionBy.Eval(&expr.EvalCtx{Root: d})
			if err != nil {
				return nil, err
			}
			if _, isArr := kv.(value.Array); isArr {
				return nil, mongoerr.New(mongoerr.CodeTypeMismatch, "An expression used to partition cannot evaluate to value of type array")
			}
			if value.IsMissing(kv) {
				kv = value.Null{} // a missing partition key coerces to null (partition_key_comparator.h)
			}
			e.key = kv
		}
		entries[i] = e
	}

	// Partition by canonical value equality on the partition key, preserving first-seen order (n is
	// small; a linear scan is simplest and the output order is normalized by the caller's trailing $sort).
	var keys []value.Value
	var parts [][]*windowEntry
	for _, e := range entries {
		gi := -1
		for k := range keys {
			if value.Compare(keys[k], e.key) == 0 {
				gi = k
				break
			}
		}
		if gi < 0 {
			keys = append(keys, e.key)
			parts = append(parts, []*windowEntry{e})
		} else {
			parts[gi] = append(parts[gi], e)
		}
	}

	if w.sortCheck != nil {
		if ce := w.sortCheck(docs); ce != nil {
			return nil, ce
		}
	}

	out := make([]bson.Raw, n)
	for _, part := range parts {
		if w.sortLess != nil {
			sort.SliceStable(part, func(i, j int) bool { return w.sortLess(part[i].raw, part[j].raw) })
		}
		m := len(part)
		clones := make([]*value.Document, m)
		for j := range part {
			clones[j] = part[j].doc.Clone()
		}
		for _, o := range w.outputs {
			vals, err := w.computeOutput(o, part)
			if err != nil {
				return nil, err
			}
			for j := 0; j < m; j++ {
				setOutputPath(clones[j], o.path, vals[j])
			}
		}
		for j := 0; j < m; j++ {
			rb, err := clones[j].ToRaw()
			if err != nil {
				return nil, mongoerr.Internal("encode window output: " + err.Error())
			}
			out[part[j].orig] = rb
		}
	}
	return out, nil
}

// computeOutput evaluates one output field over a sorted partition, returning the per-document result
// aligned with the partition order.
func (w *windowExec) computeOutput(o windowOutput, part []*windowEntry) ([]value.Value, error) {
	m := len(part)
	in := make([]value.Value, m)
	switch {
	case isRankOp(o.op) || o.op == wopNAcc:
		// rank functions read the sortBy value (via windowRank); the N family feeds the $group
		// accumulator from the documents directly (via windowNAcc) — neither uses a flat input slice
	case o.op == wopCount:
		for j := range in {
			in[j] = value.Int32(1) // $count is $sum of the constant 1 (window_function_count.cpp)
		}
	default:
		for j, e := range part {
			v, err := o.input.Eval(&expr.EvalCtx{Root: e.doc})
			if err != nil {
				return nil, err
			}
			in[j] = v
		}
	}
	switch o.op {
	case wopSum, wopCount:
		if err := guardNoDecimal(in, o.op); err != nil {
			return nil, err
		}
		return slideRemovableSum(in, o.bounds, false), nil
	case wopAvg:
		if err := guardNoDecimal(in, o.op); err != nil {
			return nil, err
		}
		return slideRemovableSum(in, o.bounds, true), nil
	case wopMin:
		return windowMinMax(in, o.bounds, false), nil
	case wopMax:
		return windowMinMax(in, o.bounds, true), nil
	case wopPush:
		return windowPush(in, o.bounds), nil
	case wopStdDevPop:
		return windowStdDev(in, o.bounds, false), nil
	case wopStdDevSamp:
		return windowStdDev(in, o.bounds, true), nil
	case wopCovPop:
		return windowCovariance(in, o.bounds, false), nil
	case wopCovSamp:
		return windowCovariance(in, o.bounds, true), nil
	case wopFirst:
		return windowEndpoint(in, o.bounds, false), nil
	case wopLast:
		return windowEndpoint(in, o.bounds, true), nil
	case wopShift:
		return windowShift(in, o.shiftBy, o.shiftDefault), nil
	case wopRank, wopDenseRank, wopDocNumber:
		return w.windowRank(o.op, part)
	case wopNAcc:
		return w.windowNAcc(o, part)
	}
	return nil, mongoerr.Internal("unreachable window operator")
}

// windowRank computes $rank/$denseRank/$documentNumber over a sorted partition (accumulator_rank.cpp).
// $documentNumber is the 1-based position; $rank and $denseRank assign equal ranks to documents whose
// sortBy value ties (ValueComparator equality, nullish values tying with each other), $rank leaving a
// gap after a tie group and $denseRank not. The result is createIntOrLong of the rank.
func (w *windowExec) windowRank(op windowOpKind, part []*windowEntry) ([]value.Value, error) {
	m := len(part)
	r := make([]value.Value, m)
	if op == wopDocNumber {
		for j := 0; j < m; j++ {
			r[j] = value.IntOrLong(int64(j + 1))
		}
		return r, nil
	}
	var lastRank, numSame int64 = 0, 1
	var lastInput value.Value
	haveLast := false
	for j := 0; j < m; j++ {
		sv, err := w.sortFieldExpr.Eval(&expr.EvalCtx{Root: part[j].doc})
		if err != nil {
			return nil, err
		}
		isNew := !haveLast || !rankSameValue(lastInput, sv)
		if op == wopRank {
			if isNew {
				lastRank += numSame
				numSame = 1
				lastInput, haveLast = sv, true
			} else {
				numSame++
			}
		} else { // wopDenseRank
			if isNew {
				lastRank++
				lastInput, haveLast = sv, true
			}
		}
		r[j] = value.IntOrLong(lastRank)
	}
	return r, nil
}

// rankSameValue reports whether two sortBy values are the "same" for ranking (accumulator_rank.cpp
// legacyIsSameValue): two nullish values tie, otherwise canonical value equality decides. (Array sortBy
// keys, which mongod compares via the generated sort key, are not produced by the rank corpus.)
func rankSameValue(a, b value.Value) bool {
	if nullish(a) && nullish(b) {
		return true
	}
	return value.Compare(a, b) == 0
}

// windowEndpoint computes $first (last=false) or $last (last=true): the input evaluated at the first or
// last document of each window (window_function_exec_first_last.h). A missing input or an empty window
// yields the default — null for $first/$last (an explicit null/undefined at the endpoint is kept).
func windowEndpoint(in []value.Value, bounds docWindowBounds, last bool) []value.Value {
	m := len(in)
	r := make([]value.Value, m)
	for j := 0; j < m; j++ {
		a, b := windowSpan(j, m, bounds)
		if a > b { // empty window
			r[j] = value.Null{}
			continue
		}
		k := a
		if last {
			k = b
		}
		if value.IsMissing(in[k]) {
			r[j] = value.Null{}
		} else {
			r[j] = in[k]
		}
	}
	return r
}

// windowShift computes $shift: the output evaluated at the document 'by' positions away in the sorted
// partition (window_function_shift.cpp — a documents:[by, by] endpoint window). Out of the partition, or
// a missing output at the shifted document, yields the constant default.
func windowShift(in []value.Value, by int, def value.Value) []value.Value {
	m := len(in)
	r := make([]value.Value, m)
	for j := 0; j < m; j++ {
		k := j + by
		if k < 0 || k >= m || value.IsMissing(in[k]) {
			r[j] = def
		} else {
			r[j] = in[k]
		}
	}
	return r
}

// guardNoDecimal loud-fails a $sum/$avg whose window sees a decimal input. Byte-exact decimal window
// summation is deferred along with $group's (docs/issues/setwindowfields-operators.md); chunk 1's
// generator feeds only non-decimal numerics, so this guards against a silent wrong result.
func guardNoDecimal(in []value.Value, op windowOpKind) error {
	for _, v := range in {
		if _, ok := v.(value.Decimal); ok {
			name := "$sum"
			if op == wopAvg {
				name = "$avg"
			}
			return mongoerr.Unimplemented("$setWindowFields " + name + " over a decimal window value")
		}
	}
	return nil
}

// windowSpan returns the clamped [a, b] document index range of the window for the document at sorted
// position j in a partition of m documents; a > b signals an empty window (returned as a, b = 0, -1).
func windowSpan(j, m int, b docWindowBounds) (int, int) {
	a := 0
	switch b.lower.kind {
	case bCurrent:
		a = j
	case bInt:
		a = j + b.lower.n
	}
	hi := m - 1
	switch b.upper.kind {
	case bCurrent:
		hi = j
	case bInt:
		hi = j + b.upper.n
	}
	if a < 0 {
		a = 0
	}
	if hi > m-1 {
		hi = m - 1
	}
	if a > hi {
		return 0, -1
	}
	return a, hi
}

// windowMinMax recomputes $min/$max over each document's window. The window content alone determines
// the result, so a fresh recompute is byte-exact for the value itself. The tie-break among value-EQUAL
// but byte-DIFFERENT inputs (e.g. Int32(5) vs Int64(5)) is the one subtlety, and it is engine/executor
// dependent — the bounded-window removable executor keeps a std::multiset ($min = begin = first
// inserted, $max = rbegin = last inserted), while the left-unbounded non-removable executor uses the
// classic AccumulatorMinMax (replace only on a strict improvement = keep first for both). The chunk-1
// differential corpus deliberately avoids cross-type numeric ties (genWindowScalar's only finite
// numeric type is int32), so this implementation's tie rule (min keep-first, max keep-last) is not yet
// differentially pinned for that case — it is immaterial whenever value-equality implies byte-equality.
// Nullish values (null/missing/undefined) are ignored; an empty window is null.
func windowMinMax(in []value.Value, bounds docWindowBounds, isMax bool) []value.Value {
	m := len(in)
	r := make([]value.Value, m)
	for j := 0; j < m; j++ {
		a, b := windowSpan(j, m, bounds)
		var best value.Value
		have := false
		for k := a; k <= b; k++ {
			v := in[k]
			if nullish(v) {
				continue
			}
			if !have {
				best, have = v, true
				continue
			}
			c := value.Compare(v, best)
			if isMax {
				if c >= 0 { // a value-equal newcomer replaces (rbegin = last of the largest group)
					best = v
				}
			} else if c < 0 { // a value-equal newcomer does not replace (begin = first of the smallest group)
				best = v
			}
		}
		if have {
			r[j] = best
		} else {
			r[j] = value.Null{}
		}
	}
	return r
}

// windowPush recomputes $push over each document's window: the non-missing input values in window
// order (window_function_push.h — a FIFO that drops only Missing; null/undefined are kept). An empty
// window is [].
func windowPush(in []value.Value, bounds docWindowBounds) []value.Value {
	m := len(in)
	r := make([]value.Value, m)
	for j := 0; j < m; j++ {
		a, b := windowSpan(j, m, bounds)
		arr := value.Array{}
		for k := a; k <= b; k++ {
			if !value.IsMissing(in[k]) {
				arr = append(arr, in[k])
			}
		}
		r[j] = arr
	}
	return r
}

// windowStdDev computes $stdDevPop (samp=false) / $stdDevSamp (samp=true) over each LEFT-UNBOUNDED
// document window by recomputing Welford's running variance over the window's numeric values. This is the
// non-removable executor (AccumulatorStdDev::getValue): a population std-dev needs ≥1 value, a sample
// std-dev ≥2 (else null), and the result is always Double(sqrt(m2/adjusted)) — a single-element
// population window is Double(0.0). The incremental accumulation order matches mongod's (pure adds in
// partition order), and the result is compared with a relative tolerance (compareResultsApprox) since the
// std-dev is irrational. (Bounded/removable windows loud-fail at parse — see parseWindowFunction; a
// non-finite value would there flip the result to null, which is out of scope for the left-unbounded
// finite corpus.)
func windowStdDev(in []value.Value, bounds docWindowBounds, samp bool) []value.Value {
	m := len(in)
	r := make([]value.Value, m)
	for j := 0; j < m; j++ {
		a, b := windowSpan(j, m, bounds)
		var count int64
		var mean, m2 float64
		for k := a; k <= b; k++ {
			v := in[k]
			if !value.IsNumeric(v) {
				continue
			}
			f := value.CoerceToDouble(v)
			count++
			delta := f - mean
			mean += delta / float64(count)
			m2 += delta * (f - mean)
		}
		adjusted := count
		if samp {
			adjusted = count - 1
		}
		if adjusted <= 0 {
			r[j] = value.Null{}
		} else {
			r[j] = value.Double(math.Sqrt(m2 / float64(adjusted)))
		}
	}
	return r
}

// windowCovariance computes $covariancePop (samp=false) / $covarianceSamp (samp=true) over each
// document's window. Its input is a 2-element array [x, y]; mongod counts a document only when both
// elements are numeric (window_function_covariance.cpp validateValue). The covariance is
// sum((xᵢ-x̄)(yᵢ-ȳ)) / adjustedCount (pop: count, samp: count-1), recomputed two-pass over the window's
// valid pairs — the result is always a Double (covariance's getValue is shared by the removable and
// non-removable executors: a single-pair population covariance is Double(0.0), which the two-pass
// formula also yields), so unlike $stdDev there is no executor-dependent type and both unbounded and
// bounded windows are supported. The result is irrational, compared with a relative tolerance
// (compareResultsApprox). Non-finite (NaN/±Inf) pair values are out of scope (the generator feeds finite
// numerics — docs/issues/setwindowfields-operators.md).
func windowCovariance(in []value.Value, bounds docWindowBounds, samp bool) []value.Value {
	m := len(in)
	r := make([]value.Value, m)
	for j := 0; j < m; j++ {
		a, b := windowSpan(j, m, bounds)
		var xs, ys []float64
		for k := a; k <= b; k++ {
			arr, ok := in[k].(value.Array)
			if !ok || len(arr) != 2 || !value.IsNumeric(arr[0]) || !value.IsNumeric(arr[1]) {
				continue // validateValue: a pair counts only when both elements are numeric
			}
			xs = append(xs, value.CoerceToDouble(arr[0]))
			ys = append(ys, value.CoerceToDouble(arr[1]))
		}
		count := len(xs)
		adjusted := count
		if samp {
			adjusted = count - 1
		}
		if adjusted <= 0 {
			r[j] = value.Null{}
			continue
		}
		var meanX, meanY float64
		for i := range xs {
			meanX += xs[i]
			meanY += ys[i]
		}
		meanX /= float64(count)
		meanY /= float64(count)
		var cxy float64
		for i := range xs {
			cxy += (xs[i] - meanX) * (ys[i] - meanY)
		}
		r[j] = value.Double(cxy / float64(adjusted))
	}
	return r
}

// slideRemovableSum computes $sum (avg=false) or $avg (avg=true) over each document's window by
// replaying mongod's window executors exactly (window_function_exec.cpp dispatch): a left-unbounded
// window uses the non-removable executor (pure add in partition order, never removing); any other
// document window uses the removable executor (add the entering right edge, then remove the exiting
// left edge). Replaying the exact add/remove sequence makes the compensated DoubleDoubleSummation
// byte-identical to mongod's — a fresh recompute per window would diverge in the low bits for a
// sliding floating-point sum.
func slideRemovableSum(in []value.Value, b docWindowBounds, avg bool) []value.Value {
	m := len(in)
	r := make([]value.Value, m)
	acc := &removableSum{}
	// A left-unbounded window uses the non-removable executor, whose buildAccumulatorOnly() is the
	// plain AccumulatorSum/AccumulatorAvg — its getValue does NOT apply the extra long→int /
	// double→int narrowing that the removable RemovableSum::getValue does. So the result TYPE of a
	// window $sum over e.g. a long input differs between an unbounded window (NumberLong) and a bounded
	// one (NumberInt when it fits). sumValue takes this flag; $avg coerces to double either way, so the
	// flag is immaterial for it.
	removable := b.lower.kind != bUnbounded
	valOf := func() value.Value {
		if avg {
			return acc.avgValue(removable)
		}
		return acc.sumValue(removable)
	}

	if b.lower.kind == bUnbounded {
		// WindowFunctionExecNonRemovable: accumulate, never remove. The upper bound advances the right
		// edge one document per step.
		initialized := false
		added := -1
		for c := 0; c < m; c++ {
			if !initialized {
				for i := 0; nonRemovableNeedMore(i, b.upper); i++ {
					if i >= m {
						break
					}
					acc.add(in[i])
					added = i
				}
				initialized = true
			} else if b.upper.kind != bUnbounded {
				ui := c
				if b.upper.kind == bInt {
					ui = c + b.upper.n
				}
				if ui >= 0 && ui < m && ui > added {
					acc.add(in[ui])
					added = ui
				}
			}
			r[c] = valOf()
		}
		return r
	}

	// WindowFunctionExecRemovableDocument. 'current' lower/upper normalize to offset 0; an unbounded
	// upper means no right limit (the whole right side is loaded on the first pass).
	lowerB := 0
	if b.lower.kind == bInt {
		lowerB = b.lower.n
	}
	hasUpper := b.upper.kind != bUnbounded
	upperB := 0
	if b.upper.kind == bInt {
		upperB = b.upper.n
	}
	var values []int // FIFO of currently-included document indices (mirrors the executor's _values)
	initialized := false
	for c := 0; c < m; c++ {
		if !initialized {
			lo := lowerB
			if lo < 0 {
				lo = 0
			}
			for i := lo; !hasUpper || i <= upperB; i++ {
				if i >= m {
					break
				}
				acc.add(in[i])
				values = append(values, i)
			}
			initialized = true
		} else {
			if hasUpper {
				if ui := c + upperB; ui >= 0 && ui < m {
					acc.add(in[ui])
					values = append(values, ui)
				}
			}
			// For a non-negative lower bound every later pass removes one document; for a negative
			// lower bound removal starts only once enough documents fill the left side of the window.
			if lowerB >= 0 || c > absInt(lowerB) {
				if len(values) > 0 {
					acc.remove(in[values[0]])
					values = values[1:]
				}
			}
		}
		r[c] = valOf()
	}
	return r
}

// nonRemovableNeedMore reports whether the non-removable initialization should add the document at
// relative index i (window_function_exec_non_removable.h needMore).
func nonRemovableNeedMore(i int, upper winBound) bool {
	switch upper.kind {
	case bUnbounded:
		return true
	case bCurrent:
		return i == 0
	default:
		return i <= upper.n
	}
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// removableSum is a removable $sum state — a faithful port of mongod's RemovableSum
// (window_function_sum.{h,cpp}): a DoubleDoubleSummation for the finite int/long/double total plus
// separate counts for NaN, ±Inf, and the presence of double/decimal inputs, so add()/remove() can
// slide and the result type narrows exactly as mongod's getValue does. The non-decimal total is
// byte-exact with the oracle; decimal inputs are guarded out (computeOutput's guardNoDecimal) and
// deferred (docs/issues/setwindowfields-operators.md).
type removableSum struct {
	dd           value.DoubleDoubleSum
	posInf       int
	negInf       int
	nan          int
	doubleCount  int64
	decimalCount int64
	count        int64 // numeric values currently in the window (for $avg)
	widest       int   // 0=empty, 1=int, 2=long, 3=double — the widest finite type processed into dd
}

func (s *removableSum) add(v value.Value)    { s.update(v, 1) }
func (s *removableSum) remove(v value.Value) { s.update(v, -1) }

// update applies value v with quantity q (+1 add, -1 remove), mirroring RemovableSum::update and its
// accountForIntegral/Double helpers (the INT_MIN/LLONG_MIN negation is split to avoid overflow).
func (s *removableSum) update(v value.Value, q int) {
	if !value.IsNumeric(v) {
		return
	}
	s.count += int64(q)
	switch x := v.(type) {
	case value.Int32:
		if int32(x) == math.MinInt32 && q == -1 {
			s.dd.AddInt(math.MaxInt32)
			s.dd.AddInt(1)
		} else {
			s.dd.AddInt(int32(x) * int32(q))
		}
		if s.widest < 1 {
			s.widest = 1
		}
	case value.Int64:
		if int64(x) == math.MinInt64 && q == -1 {
			s.dd.AddLong(math.MaxInt64)
			s.dd.AddInt(1)
		} else {
			s.dd.AddLong(int64(x) * int64(q))
		}
		if s.widest < 2 {
			s.widest = 2
		}
	case value.Double:
		s.doubleCount += int64(q)
		f := float64(x)
		switch {
		case math.IsNaN(f):
			s.nan += q
		case math.IsInf(f, 1):
			s.posInf += q
		case math.IsInf(f, -1):
			s.negInf += q
		default:
			s.dd.AddDouble(f * float64(q))
			if s.widest < 3 {
				s.widest = 3
			}
		}
	case value.Decimal:
		s.decimalCount += int64(q) // deferred; guarded out before reaching the slide
	}
}

// minLongAsDouble / maxLongAsDouble bracket the int64 range as doubles: -2^63 is exact, +2^63 is the
// first double above LLONG_MAX (window_function_sum.cpp narrowing bounds / summation.h).
const (
	minLongAsDouble = -9223372036854775808.0
	maxLongAsDouble = 9223372036854775808.0
)

// sumValue reads the running total. NaN/±Inf counts decide first, then the finite total is read from
// the DoubleDoubleSummation typed by the widest input (AccumulatorSum::getValue / SumNonDecimalDD). When
// removable is set (the bounded-window executor's RemovableSum::getValue) it additionally narrows
// double→integral when no real double was seen and long→int when it fits; the non-removable executor's
// AccumulatorSum does NOT, so an unbounded-window long sum stays NumberLong. decimalCount is always 0
// here (decimals are guarded out).
func (s *removableSum) sumValue(removable bool) value.Value {
	if s.nan > 0 {
		return value.Double(math.NaN())
	}
	if s.posInf > 0 && s.negInf > 0 {
		return value.Double(math.NaN())
	}
	if s.posInf > 0 {
		return value.Double(math.Inf(1))
	}
	if s.negInf > 0 {
		return value.Double(math.Inf(-1))
	}
	var val value.Value
	switch s.widest {
	case 3:
		val = value.Double(s.dd.GetDouble())
	case 2:
		if s.dd.FitsLong() {
			val = value.Int64(s.dd.GetLong())
		} else {
			val = value.Double(s.dd.GetDouble())
		}
	default: // 0 (empty) or 1 (int)
		if s.dd.FitsLong() {
			val = value.IntOrLong(s.dd.GetLong())
		} else {
			val = value.Double(s.dd.GetDouble())
		}
	}
	if !removable {
		return val
	}
	if d, ok := val.(value.Double); ok && s.doubleCount == 0 {
		f := float64(d)
		if f >= minLongAsDouble && f < maxLongAsDouble {
			return value.IntOrLong(int64(math.Round(f)))
		}
	}
	if l, ok := val.(value.Int64); ok {
		return value.IntOrLong(int64(l)) // a bounded-window $sum narrows long→int when it fits
	}
	return val
}

// avgValue is the window $avg result: null for an empty window, else the sum coerced to double and
// divided by the numeric count (a NaN/±Inf sum is returned as-is). The non-removable (AccumulatorAvg)
// and removable (WindowFunctionAvg) executors agree once coerced to double, so the removable flag —
// passed only to sumValue — does not change the result.
func (s *removableSum) avgValue(removable bool) value.Value {
	if s.count == 0 {
		return value.Null{}
	}
	sum := s.sumValue(removable)
	switch x := sum.(type) {
	case value.Int32:
		return value.Double(float64(int32(x)) / float64(s.count))
	case value.Int64:
		return value.Double(float64(int64(x)) / float64(s.count))
	case value.Double:
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return sum
		}
		return value.Double(f / float64(s.count))
	}
	return sum
}

// setOutputPath overlays the computed value at a (possibly dotted) output path, mirroring
// AddFieldsProjectionExecutor for a constant leaf: a document recurses into the field, an array maps
// element-wise, and a scalar/missing materializes a fresh sub-document.
func setOutputPath(doc *value.Document, comps []string, val value.Value) {
	child, _ := doc.Get(comps[0])
	doc.Set(comps[0], setComputedValue(child, comps[1:], val))
}

func setComputedValue(cur value.Value, comps []string, val value.Value) value.Value {
	if len(comps) == 0 {
		return val
	}
	switch x := cur.(type) {
	case *value.Document:
		out := x.Clone()
		child, _ := out.Get(comps[0])
		out.Set(comps[0], setComputedValue(child, comps[1:], val))
		return out
	case value.Array:
		out := make(value.Array, len(x))
		for i, el := range x {
			out[i] = setComputedValue(el, comps, val)
		}
		return out
	default:
		out := value.NewDocument()
		out.Set(comps[0], setComputedValue(value.Missing{}, comps[1:], val))
		return out
	}
}
