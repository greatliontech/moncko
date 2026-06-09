package pipeline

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
// Implemented so far: the accumulators $sum/$avg/$min/$max/$count/$push, the window endpoints
// $first/$last, the positional $shift, the rank functions $rank/$denseRank/$documentNumber,
// $stdDevPop/$stdDevSamp (the non-removable Welford recompute for left-unbounded windows, and the
// faithful removable add/remove slide for bounded windows so the degenerate-zero NumberInt 0 reproduces),
// the N / top-bottom family
// $minN/$maxN/$firstN/$lastN/$top/$bottom/$topN/$bottomN, $covariancePop/$covarianceSamp, the
// set-valued $addToSet (compared order-insensitively — its result order is non-contractual), the exact
// nearest-rank $percentile/$median, the left-unbounded exponential moving average $expMovingAvg, the
// trapezoidal $integral and endpoint-slope $derivative (with an optional time unit over a Date sortBy),
// the carry-forward fill $locf (a left-unbounded accumulator that rejects an explicit window), and the
// interpolating fill $linearFill (a whole-partition scan that rejects an explicit window) — over both
// documents-based AND numeric/time range-based windows. Every op is driven off the per-document window
// index span (windowSpans), position-based for documents bounds and value-based for range bounds (a time
// 'unit' range computes its boundaries with calendar dateAdd over a Date sortBy), so the slide
// (window_function_exec_removable_{document,range}.cpp both reduce to one add-then-remove diff over the
// span) and the recompute logic are shared. Decimal $sum/$avg use the same RemovableSum state shape as
// mongod: Decimal128 finite total + DoubleDoubleSummation non-decimal finite total + non-finite counts.
type windowExec struct {
	partitionBy   expr.Expr                               // nil if absent; a constant non-array yields a single partition
	sortLess      func(a, b bson.Raw) bool                // within-partition comparator (nil if no sortBy)
	sortCheck     func([]bson.Raw) *mongoerr.CommandError // parallel-array pre-check (nil if no sortBy)
	sortFieldExpr expr.Expr                               // "$<first sortBy field>" — the rank-function input (nil if no sortBy)
	outputs       []windowOutput
	vars          *expr.Vars // correlated $lookup sub-pipeline variables (nil outside one)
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
	pcts         []float64 // $percentile/$median requested percentiles (in [0,1]); $median is [0.5]
	alpha        value.Decimal
	unitMillis   int64 // $integral/$derivative time-unit scale in ms (0 = no unit)
}

func checkedWindowOutput(o windowOutput) (windowOutput, error) {
	if err := o.validatePayload(); err != nil {
		return windowOutput{}, err
	}
	return o, nil
}

func (o windowOutput) validatePayload() error {
	requireInput := false
	switch o.op {
	case wopSum, wopAvg, wopMin, wopMax, wopPush, wopFirst, wopLast, wopShift,
		wopStdDevPop, wopStdDevSamp, wopCovPop, wopCovSamp, wopLocf, wopLinearFill,
		wopAddToSet, wopPercentile, wopMedian, wopExpMovingAvg, wopIntegral, wopDerivative:
		requireInput = true
	}
	if requireInput && o.input == nil {
		return mongoerr.Internal("window output missing input payload")
	}
	if o.op == wopNAcc {
		if o.nacc == nil || o.nacc.name == "" {
			return mongoerr.Internal("window N/top-bottom output missing accumulator payload")
		}
	} else if o.nacc != nil {
		return mongoerr.Internal("window output has unexpected accumulator payload")
	}
	if (o.op == wopPercentile || o.op == wopMedian) && len(o.pcts) == 0 {
		return mongoerr.Internal("window percentile output missing percentile payload")
	}
	return nil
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
	wopLocf
	wopLinearFill
	wopAddToSet
	wopPercentile
	wopMedian
	wopExpMovingAvg
	wopIntegral
	wopDerivative
)

// boundKind classifies one end of a document-based window bound: unbounded, the current document
// (offset 0), or an integer offset relative to the current document's position in the sorted partition.
type boundKind int

const (
	bUnbounded boundKind = iota
	bCurrent
	bInt // documents window: an integer document offset (n)
	bNum // range window: a numeric sortBy-value offset (v)
)

type winBound struct {
	kind boundKind
	n    int         // offset, only meaningful for kind == bInt
	v    value.Value // offset, only meaningful for kind == bNum
}

type docWindowBounds struct {
	isRange      bool   // false: documents (position) bounds; true: range (sortBy-value) bounds
	unit         string // range+unit time window: the time unit (empty = numeric range or documents)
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

// validWindowOps is the full set of 8.0.23 window-function names (the parserMap keys assembled from the
// REGISTER_*_WINDOW_FUNCTION registrations). A $-prefixed output operator outside this set is mongod's
// FailedToParse "Unrecognized window function" (9); one inside it that moncko has not implemented yet
// is the loud CommandNotSupported (115). $mergeObjects is deliberately absent — it is an accumulator
// and an expression in 8.0.23 but NOT a window function, so {$mergeObjects: …} in a window output is 9.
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
	"$locf": wopLocf, "$linearFill": wopLinearFill, "$addToSet": wopAddToSet,
	"$percentile": wopPercentile, "$median": wopMedian, "$expMovingAvg": wopExpMovingAvg,
	"$integral": wopIntegral, "$derivative": wopDerivative,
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
func parseSetWindowFields(spec bson.RawValue, vars *expr.Vars) (stageFn, error) {
	doc, ok := spec.DocumentOK()
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeFailedToParse, "the $setWindowFields stage specification must be an object, found %s", spec.Type.String())
	}
	elems, _ := bson.Raw(doc).Elements()
	w := &windowExec{vars: vars}
	var sortRaw bson.Raw
	var outputRV bson.RawValue
	haveOutput := false
	for _, e := range elems {
		switch e.Key() {
		case "partitionBy":
			pb, err := expr.ParseWith(e.Value(), vars)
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
	si := sortInfo{present: sortRaw != nil}
	if sortRaw != nil {
		less, check, err := sortLess(sortRaw) // the within-partition comparator = mongod's inserted $sort
		if err != nil {
			return nil, err
		}
		w.sortLess, w.sortCheck = less, check
		sortElems, _ := sortRaw.Elements()
		si.single = len(sortElems) == 1
		if len(sortElems) > 0 { // the rank/range functions read the first sortBy field's value
			fe, ferr := fieldPathExpr(sortElems[0].Key())
			if ferr != nil {
				return nil, ferr
			}
			w.sortFieldExpr = fe
			dv, _ := value.Decode(sortElems[0].Value())
			si.ascending = value.IsNumeric(dv) && value.CoerceToDouble(dv) > 0
		}
	}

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
		o, err := parseWindowFunction(oe.Key(), oe.Value(), si, vars)
		if err != nil {
			return nil, err
		}
		o.path = comps
		w.outputs = append(w.outputs, o)
	}
	return w.stage, nil
}

// sortInfo summarizes the $setWindowFields sortBy for window-bound validation: whether a sortBy is
// present, whether it is a single field, and whether that field is ascending (the range-based-window
// requirements — window_bounds.cpp).
type sortInfo struct {
	present   bool
	single    bool
	ascending bool
}

// parseWindowFunction parses one output statement {<field>: {<op>: <arg>[, window: {...}]}}
// (WindowFunctionStatement::parse + window_function::Expression::parse). The operator is the first
// $-prefixed field; an unknown operator is 9, a recognized-but-unimplemented one is the loud 115, and
// the remaining fields are the operator argument, an optional 'window' bound, or an unknown-argument (9).
func parseWindowFunction(name string, rv bson.RawValue, si sortInfo, vars *expr.Vars) (windowOutput, error) {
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
		return parseShift(elems, si, vars)
	}
	if isRankOp(kind) {
		return parseRank(kind, opName, elems, si)
	}
	if kind == wopNAcc {
		return parseWindowNAcc(name, opName, elems, si, vars)
	}
	if kind == wopLocf {
		return parseLocf(elems, vars)
	}
	if kind == wopLinearFill {
		return parseLinearFill(elems, si, vars)
	}
	if kind == wopPercentile || kind == wopMedian {
		return parseWindowPercentile(name, opName, kind, elems, si, vars)
	}
	if kind == wopExpMovingAvg {
		return parseExpMovingAvg(elems, si, vars)
	}
	if kind == wopIntegral || kind == wopDerivative {
		return parseUnitWindow(opName, kind, elems, si, vars)
	}

	bounds := defaultDocBounds()
	var input expr.Expr
	haveFunc := false
	for _, e := range elems {
		key := e.Key()
		switch {
		case key == "window":
			b, err := parseWindowBounds(e.Value(), si, vars)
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
			ex, err := expr.ParseWith(e.Value(), vars)
			if err != nil {
				return windowOutput{}, err
			}
			input = ex
		default:
			return windowOutput{}, mongoerr.Newf(mongoerr.CodeFailedToParse, "Window function found an unknown argument: %s", key)
		}
	}
	return checkedWindowOutput(windowOutput{op: kind, input: input, bounds: bounds})
}

// parseShift parses a $shift output statement {$shift: {output: <expr>, by: <int>, default?: <const>}}
// (window_function_shift.cpp). $shift rejects a 'window' field, requires a sortBy, and its 'default'
// must be a constant; it is a positional access (documents:[by, by]) rather than a windowed accumulator.
func parseShift(elems []bson.RawElement, si sortInfo, vars *expr.Vars) (windowOutput, error) {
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
			if err := parseShiftArgs(bson.Raw(sub), &out, vars); err != nil {
				return windowOutput{}, err
			}
		default:
			return windowOutput{}, mongoerr.Newf(mongoerr.CodeFailedToParse, "Window function found an unknown argument: %s", key)
		}
	}
	if !si.present {
		return windowOutput{}, mongoerr.New(mongoerr.CodeFailedToParse, "'$shift' requires a sortBy")
	}
	return checkedWindowOutput(out)
}

// parseShiftArgs parses the {output, by, default?} body of $shift (window_function_shift.cpp
// parseShiftArgs): 'output' is the required expression, 'by' a required integer offset, 'default' an
// optional constant (default null).
func parseShiftArgs(sub bson.Raw, out *windowOutput, vars *expr.Vars) error {
	elems, _ := sub.Elements()
	haveOutput, haveBy := false, false
	for _, e := range elems {
		switch e.Key() {
		case "output":
			ex, err := expr.ParseWith(e.Value(), vars)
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
			ex, err := expr.ParseWith(e.Value(), vars)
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
func parseRank(kind windowOpKind, opName string, elems []bson.RawElement, si sortInfo) (windowOutput, error) {
	if len(elems) != 1 {
		return windowOutput{}, mongoerr.New(mongoerr.CodeWindowRankNoArgs, "Rank style window functions take no other arguments")
	}
	sub, ok := elems[0].Value().DocumentOK()
	if se, _ := bson.Raw(sub).Elements(); !ok || len(se) != 0 {
		return windowOutput{}, mongoerr.Newf(mongoerr.CodeWindowRankEmptyValue, "%s must be specified with '{}' as the value", opName)
	}
	if !si.present || !si.single {
		return windowOutput{}, mongoerr.Newf(mongoerr.CodeWindowRankSortBy, "%s must be specified with a top level sortBy expression with exactly one element", opName)
	}
	return checkedWindowOutput(windowOutput{op: kind})
}

// parseLocf parses a $locf output statement {$locf: <expr>} (window_function_expression.h
// ExpressionFromLeftUnboundedWindowFunction::parse, accumulator_locf.cpp). $locf is a non-removable
// left-unbounded [unbounded, current] window accumulator that carries forward the last non-nullish
// input value: it rejects a 'window' field (FailedToParse), takes a single expression input, and
// requires no sortBy (unlike the rank functions / $shift / $linearFill, the parse never calls
// validateSortBy). The bounds are fixed [unbounded, current] regardless of input order.
func parseLocf(elems []bson.RawElement, vars *expr.Vars) (windowOutput, error) {
	var input expr.Expr
	haveFunc := false
	for _, e := range elems {
		key := e.Key()
		switch {
		case key == "window":
			return windowOutput{}, mongoerr.New(mongoerr.CodeFailedToParse, "'window' field is not allowed in $locf")
		case validWindowOps[key]:
			if haveFunc {
				return windowOutput{}, mongoerr.New(mongoerr.CodeFailedToParse, "Cannot specify two functions in window function spec")
			}
			haveFunc = true
			ex, err := expr.ParseWith(e.Value(), vars)
			if err != nil {
				return windowOutput{}, err
			}
			input = ex
		default:
			return windowOutput{}, mongoerr.Newf(mongoerr.CodeFailedToParse, "Window function found an unknown argument: %s", key)
		}
	}
	return checkedWindowOutput(windowOutput{op: wopLocf, input: input, bounds: docWindowBounds{lower: winBound{kind: bUnbounded}, upper: winBound{kind: bCurrent}}})
}

// parseLinearFill parses a $linearFill output statement {$linearFill: <expr>}
// (window_function_expression.h ExpressionLinearFill::parse). Like $locf it rejects a 'window' field and
// takes a single expression input, but it additionally requires a single-element top-level sortBy
// (605001) — it interpolates the fill value against that sortBy value. The window bounds are the default
// [unbounded, unbounded]; the executor scans the whole partition (window_function_exec_linear_fill.cpp),
// so they are immaterial and the op is computed directly (computeOutput) rather than over a span.
func parseLinearFill(elems []bson.RawElement, si sortInfo, vars *expr.Vars) (windowOutput, error) {
	var input expr.Expr
	haveFunc := false
	for _, e := range elems {
		key := e.Key()
		switch {
		case key == "window":
			return windowOutput{}, mongoerr.New(mongoerr.CodeFailedToParse, "'window' field is not allowed in $linearFill")
		case validWindowOps[key]:
			if haveFunc {
				return windowOutput{}, mongoerr.New(mongoerr.CodeFailedToParse, "Cannot specify two functions in window function spec")
			}
			haveFunc = true
			ex, err := expr.ParseWith(e.Value(), vars)
			if err != nil {
				return windowOutput{}, err
			}
			input = ex
		default:
			return windowOutput{}, mongoerr.Newf(mongoerr.CodeFailedToParse, "Window function found an unknown argument: %s", key)
		}
	}
	if !si.present || !si.single {
		return windowOutput{}, mongoerr.New(mongoerr.CodeWindowLinearFillSortBy, "$linearFill must be specified with a top level sortBy expression with exactly one element")
	}
	return checkedWindowOutput(windowOutput{op: wopLinearFill, input: input, bounds: defaultDocBounds()})
}

// parseExpMovingAvg parses a $expMovingAvg output statement {$expMovingAvg: {input, N|alpha}}
// (window_function_expression.cpp ExpressionExpMovingAvg::parse). The output statement must have exactly
// one field (the $expMovingAvg object — so a 'window' field is rejected: the bounds are always fixed
// [unbounded, current]); the sub-object must have exactly two fields, 'input' and one of 'N'/'alpha'; and
// an explicit sortBy is required (any). 'N' must be a positive integer (alpha = 2/(N+1)); 'alpha' must be
// a number strictly in (0, 1). All malformed shapes are FailedToParse. Mongod carries the recurrence in
// Decimal128 and returns Decimal128 once any decimal input has appeared; otherwise it returns toDouble().
func parseExpMovingAvg(elems []bson.RawElement, si sortInfo, vars *expr.Vars) (windowOutput, error) {
	notObj := mongoerr.New(mongoerr.CodeFailedToParse, "$expMovingAvg must have exactly one argument that is an object")
	if len(elems) != 1 {
		return windowOutput{}, notObj
	}
	sub, ok := elems[0].Value().DocumentOK()
	if !ok {
		return windowOutput{}, notObj
	}
	subElems, _ := bson.Raw(sub).Elements()
	var inputRV bson.RawValue
	var nRV, alphaRV bson.RawValue
	var haveInput, haveN, haveAlpha bool
	for _, e := range subElems {
		switch e.Key() {
		case "input":
			inputRV, haveInput = e.Value(), true
		case "N":
			nRV, haveN = e.Value(), true
		case "alpha":
			alphaRV, haveAlpha = e.Value(), true
		}
	}
	if len(subElems) != 2 || !haveInput {
		return windowOutput{}, mongoerr.New(mongoerr.CodeFailedToParse, "$expMovingAvg sub object must have exactly two fields: An 'input' field, and either an 'N' field or an 'alpha' field")
	}
	if !si.present {
		return windowOutput{}, mongoerr.New(mongoerr.CodeFailedToParse, "$expMovingAvg requires an explicit 'sortBy'")
	}
	input, err := expr.ParseWith(inputRV, vars)
	if err != nil {
		return windowOutput{}, err
	}
	var alpha value.Decimal
	switch {
	case haveN:
		nv := decodeOrMissing(nRV)
		if !value.IsNumeric(nv) {
			return windowOutput{}, mongoerr.Newf(mongoerr.CodeFailedToParse, "'N' field must be an integer, but found type %s", nRV.Type.String())
		}
		f := value.CoerceToDouble(nv)
		if f != math.Floor(f) {
			return windowOutput{}, mongoerr.New(mongoerr.CodeFailedToParse, "'N' field must be an integer. To use a non-integer, use the 'alpha' argument instead")
		}
		n := int64(f)
		if n <= 0 {
			return windowOutput{}, mongoerr.New(mongoerr.CodeFailedToParse, "'N' must be greater than zero")
		}
		den := value.DecimalAdd(value.DecimalFromInt64(n), value.DecimalFromInt64(1))
		var zero bool
		alpha, zero = value.DecimalDiv(value.DecimalFromInt64(2), den)
		if zero {
			return windowOutput{}, mongoerr.New(mongoerr.CodeFailedToParse, "'N' must be greater than zero")
		}
	case haveAlpha:
		av := decodeOrMissing(alphaRV)
		if !value.IsNumeric(av) {
			return windowOutput{}, mongoerr.New(mongoerr.CodeFailedToParse, "'alpha' must be a number")
		}
		alpha = value.DecimalFromNumeric(av)
		if value.Compare(alpha, value.DecimalZero()) <= 0 || value.Compare(alpha, value.DecimalFromInt64(1)) >= 0 {
			return windowOutput{}, mongoerr.New(mongoerr.CodeFailedToParse, "'alpha' must be between 0 and 1 (exclusive)")
		}
	default:
		return windowOutput{}, mongoerr.New(mongoerr.CodeFailedToParse, "Got unrecognized field in $expMovingAvg")
	}
	return checkedWindowOutput(windowOutput{op: wopExpMovingAvg, input: input, alpha: alpha, bounds: docWindowBounds{lower: winBound{kind: bUnbounded}, upper: winBound{kind: bCurrent}}})
}

// parseUnitWindow parses a $integral or $derivative output statement {$op: {input, unit?}[, window]}
// (window_function_expression.h ExpressionWithUnit / ExpressionIntegral::parse / ExpressionDerivative::parse).
// Both require a single-element non-expression sortBy (validateSortBy); take an 'input' expression and an
// optional time 'unit' (week-or-smaller); and reject any other argument. $derivative additionally requires
// explicit window bounds (its default [unbounded, unbounded] would be a surprising slope); $integral
// defaults to [unbounded, unbounded]. The 'unit' scales a Date sortBy's millisecond differences into the
// result's units (stored as unitMillis; 0 = no unit).
func parseUnitWindow(opName string, kind windowOpKind, elems []bson.RawElement, si sortInfo, vars *expr.Vars) (windowOutput, error) {
	if !si.present {
		return windowOutput{}, mongoerr.Newf(mongoerr.CodeFailedToParse, "%s requires a sortBy", opName)
	}
	if !si.single {
		return windowOutput{}, mongoerr.Newf(mongoerr.CodeFailedToParse, "%s requires a non-compound sortBy", opName)
	}
	var argsRV bson.RawValue
	var bounds docWindowBounds
	haveWindow := false
	for _, e := range elems {
		key := e.Key()
		switch {
		case key == "window":
			if haveWindow {
				return windowOutput{}, mongoerr.Newf(mongoerr.CodeFailedToParse, "There can be only one 'window' field for %s", opName)
			}
			haveWindow = true
			b, err := parseWindowBounds(e.Value(), si, vars)
			if err != nil {
				return windowOutput{}, err
			}
			bounds = b
		case key == opName:
			argsRV = e.Value()
		default:
			return windowOutput{}, mongoerr.Newf(mongoerr.CodeFailedToParse, "%s got unexpected argument: %s", opName, key)
		}
	}
	argObj, ok := argsRV.DocumentOK()
	if !ok {
		return windowOutput{}, mongoerr.Newf(mongoerr.CodeFailedToParse, "%s expects an object, but got a %s", opName, argsRV.Type.String())
	}
	var input expr.Expr
	var unitMillis int64
	haveInput, haveUnit := false, false
	argElems, _ := bson.Raw(argObj).Elements()
	for _, e := range argElems {
		switch e.Key() {
		case "input":
			ex, err := expr.ParseWith(e.Value(), vars)
			if err != nil {
				return windowOutput{}, err
			}
			input, haveInput = ex, true
		case "unit":
			if haveUnit {
				return windowOutput{}, mongoerr.Newf(mongoerr.CodeFailedToParse, "There can be only one 'unit' field for %s", opName)
			}
			um, err := parseWindowUnit(e.Value())
			if err != nil {
				return windowOutput{}, err
			}
			unitMillis, haveUnit = um, true
		default:
			return windowOutput{}, mongoerr.Newf(mongoerr.CodeFailedToParse, "%s got unexpected argument: %s", opName, e.Key())
		}
	}
	if !haveInput {
		return windowOutput{}, mongoerr.Newf(mongoerr.CodeFailedToParse, "%s requires an 'input' expression", opName)
	}
	if kind == wopDerivative && !haveWindow {
		return windowOutput{}, mongoerr.New(mongoerr.CodeFailedToParse, "$derivative requires explicit window bounds")
	}
	if !haveWindow {
		bounds = defaultDocBounds() // $integral defaults to [unbounded, unbounded]
	}
	return checkedWindowOutput(windowOutput{op: kind, input: input, unitMillis: unitMillis, bounds: bounds})
}

// parseWindowUnit parses the $integral/$derivative 'unit' string into its typical millisecond span
// (timeUnitTypicalMilliseconds). Only week-or-smaller fixed units are allowed: a non-string is
// FailedToParse, an unknown unit string is FailedToParse "unknown time unit value", and year/quarter/
// month is 5490710 "unit must be 'week' or smaller" (their lengths vary too much for a fixed conversion).
func parseWindowUnit(rv bson.RawValue) (int64, error) {
	if rv.Type != bson.TypeString {
		return 0, mongoerr.Newf(mongoerr.CodeFailedToParse, "'unit' must be a string, but got %s", rv.Type.String())
	}
	switch rv.StringValue() {
	case "millisecond":
		return 1, nil
	case "second":
		return 1000, nil
	case "minute":
		return 60000, nil
	case "hour":
		return 3600000, nil
	case "day":
		return 86400000, nil
	case "week":
		return 604800000, nil
	case "year", "quarter", "month":
		return 0, mongoerr.New(mongoerr.CodeWindowUnitTooLarge, "unit must be 'week' or smaller")
	default:
		return 0, mongoerr.Newf(mongoerr.CodeFailedToParse, "unknown time unit value: %s", rv.StringValue())
	}
}

// parseWindowNAcc parses a $minN/$maxN/$firstN/$lastN/$top/$bottom/$topN/$bottomN window function
// {<$op>: <spec>[, window: {...}]} (window_function_expression.h ExpressionN::parse). The <spec> is the
// same {input, n} (N family) or {output, sortBy[, n]} (top/bottom) the $group accumulators parse, so the
// $group parsers are reused — and because the window path skips $group's structural array-unary check
// (accumulation_statement.cpp 40237), an array <spec> falls through to the object-expected codes
// (5787900/5788001), exactly as mongod's window parse does.
func parseWindowNAcc(name, opName string, elems []bson.RawElement, si sortInfo, vars *expr.Vars) (windowOutput, error) {
	ak := accKinds[opName]
	bounds := defaultDocBounds()
	var ga groupAcc
	haveFunc := false
	for _, e := range elems {
		key := e.Key()
		switch {
		case key == "window":
			b, err := parseWindowBounds(e.Value(), si, vars)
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
				ga, err = parseNAcc(name, ak, opName, e.Value(), vars)
			} else {
				ga, err = parseTopBottom(name, ak, opName, e.Value(), vars)
			}
			if err != nil {
				return windowOutput{}, err
			}
		default:
			return windowOutput{}, mongoerr.Newf(mongoerr.CodeFailedToParse, "%s got unexpected argument: %s", opName, key)
		}
	}
	return checkedWindowOutput(windowOutput{op: wopNAcc, bounds: bounds, nacc: &ga})
}

// parseWindowPercentile parses a $percentile {input, p, method} or $median {input, method} window
// function (window_function_expression.cpp ExpressionQuantile::parse). The {input, p, method} body and
// its validation (only method "approximate"; non-empty 'p' of numbers in [0,1]) reuse the $group
// accumulator parse (parsePercentileMedian) — the window and $group paths call the same accumulator IDL
// parser, so the codes match (unlike the N family, whose validateN runs at a different tier). Unlike the
// generic window parse, only the operator's OWN name is the function: a sibling function name is an
// "unexpected argument" (FailedToParse), not "two functions". The window bound is optional ($percentile
// and $median are removable — buildRemovable exists — so a bounded window is valid).
func parseWindowPercentile(name, opName string, kind windowOpKind, elems []bson.RawElement, si sortInfo, vars *expr.Vars) (windowOutput, error) {
	ak := accPercentile
	if kind == wopMedian {
		ak = accMedian
	}
	bounds := defaultDocBounds()
	var ga groupAcc
	haveFunc := false
	for _, e := range elems {
		key := e.Key()
		switch {
		case key == opName:
			if haveFunc {
				return windowOutput{}, mongoerr.Newf(mongoerr.CodeFailedToParse, "saw multiple specifications for '%sexpression ", opName)
			}
			haveFunc = true
			g, err := parsePercentileMedian(name, ak, opName, e.Value(), vars)
			if err != nil {
				return windowOutput{}, err
			}
			ga = g
		case key == "window":
			b, err := parseWindowBounds(e.Value(), si, vars)
			if err != nil {
				return windowOutput{}, err
			}
			bounds = b
		default:
			return windowOutput{}, mongoerr.Newf(mongoerr.CodeFailedToParse, "%s got unexpected argument: %s", opName, key)
		}
	}
	return checkedWindowOutput(windowOutput{op: kind, input: ga.arg, pcts: ga.pcts, bounds: bounds})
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
func (w *windowExec) windowNAcc(o windowOutput, part []*windowEntry, spans [][2]int) ([]value.Value, error) {
	ga := o.nacc
	n := 1 // $top/$bottom take an implicit n=1
	if ga.nExpr != nil {
		nv, err := ga.nExpr.Eval((&expr.EvalCtx{Root: value.NewDocument()}).WithVars(w.vars))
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
		a, b := spans[j][0], spans[j][1]
		acc := ga.makeWindowAcc(n)
		insts := []accumulator{acc}
		for k := a; k <= b; k++ {
			if err := feedAccs(accs, insts, (&expr.EvalCtx{Root: part[k].doc}).WithVars(w.vars)); err != nil {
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

// parseWindowBounds parses a window function's 'window' argument into document-based or range-based
// bounds (window_bounds.cpp WindowBounds::parse). Range-based bounds are by sortBy value; the time form
// {range: [...], unit: ...} computes its boundaries with calendar dateAdd over a Date sortBy.
func parseWindowBounds(rv bson.RawValue, si sortInfo, vars *expr.Vars) (docWindowBounds, error) {
	argObj, ok := rv.DocumentOK()
	if !ok {
		return docWindowBounds{}, mongoerr.New(mongoerr.CodeFailedToParse, "'window' field must be an object")
	}
	elems, _ := bson.Raw(argObj).Elements()
	var docsRV, rangeRV, unitRV bson.RawValue
	var haveDocs, haveRange, haveUnit bool
	for _, e := range elems {
		switch e.Key() {
		case "documents":
			docsRV, haveDocs = e.Value(), true
		case "range":
			rangeRV, haveRange = e.Value(), true
		case "unit":
			unitRV, haveUnit = e.Value(), true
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
		return parseRangeBounds(rangeRV, unitRV, haveUnit, len(elems), si, vars)
	}
	// document-based bounds
	if len(elems) != 1 {
		return docWindowBounds{}, mongoerr.New(mongoerr.CodeFailedToParse, "'window' field that specifies documents cannot have other fields")
	}
	lo, hi, err := unpackBoundPair(docsRV)
	if err != nil {
		return docWindowBounds{}, err
	}
	lower, err := parseDocBound(lo, vars)
	if err != nil {
		return docWindowBounds{}, err
	}
	upper, err := parseDocBound(hi, vars)
	if err != nil {
		return docWindowBounds{}, err
	}
	bounds := docWindowBounds{lower: lower, upper: upper}
	if err := checkBoundsForward(lower, upper); err != nil {
		return docWindowBounds{}, err
	}
	if !bounds.isUnbounded() && !si.present {
		return docWindowBounds{}, mongoerr.New(mongoerr.CodeWindowDocBoundsNeedSort, "Document-based bounds require a sortBy")
	}
	return bounds, nil
}

// parseRangeBounds parses range-based window bounds {range: [lo, hi][, unit]} (window_bounds.cpp
// RangeBased). A numeric range (no unit) takes numeric (possibly fractional) offsets; the time form
// {range: [...], unit: ...} takes INTEGER offsets and a unit (any unit, including the calendar months/
// years — parseTimeUnit, unlike $integral/$derivative's week-or-smaller restriction), and its boundaries
// are computed with calendar dateAdd over a Date sortBy at runtime. Both require a single ascending sortBy
// field (5339902/8947401).
func parseRangeBounds(rangeRV, unitRV bson.RawValue, haveUnit bool, nFields int, si sortInfo, vars *expr.Vars) (docWindowBounds, error) {
	lo, hi, err := unpackBoundPair(rangeRV)
	if err != nil {
		return docWindowBounds{}, err
	}
	var lower, upper winBound
	unit := ""
	if haveUnit {
		if nFields != 2 { // {range, unit} only
			return docWindowBounds{}, mongoerr.New(mongoerr.CodeFailedToParse, "'window' field that specifies unit cannot have other fields besides 'range'")
		}
		if unitRV.Type != bson.TypeString {
			return docWindowBounds{}, mongoerr.New(mongoerr.CodeFailedToParse, "'unit' must be a string")
		}
		if lower, err = parseRangeBoundInt(lo, vars); err != nil {
			return docWindowBounds{}, err
		}
		if upper, err = parseRangeBoundInt(hi, vars); err != nil {
			return docWindowBounds{}, err
		}
		if err := checkRangeBoundsForward(lower, upper); err != nil {
			return docWindowBounds{}, err
		}
		u := unitRV.StringValue()
		if !expr.IsTimeUnit(u) {
			return docWindowBounds{}, mongoerr.Newf(mongoerr.CodeFailedToParse, "unknown time unit value: %s", u)
		}
		unit = u
	} else {
		if nFields != 1 {
			return docWindowBounds{}, mongoerr.New(mongoerr.CodeFailedToParse, "'window' field that specifies range cannot have other fields besides 'unit'")
		}
		if lower, err = parseRangeBound(lo, vars); err != nil {
			return docWindowBounds{}, err
		}
		if upper, err = parseRangeBound(hi, vars); err != nil {
			return docWindowBounds{}, err
		}
		if err := checkRangeBoundsForward(lower, upper); err != nil {
			return docWindowBounds{}, err
		}
	}
	if !si.present || !si.single {
		return docWindowBounds{}, mongoerr.New(mongoerr.CodeWindowRangeNeedsSort, "Range-based bounds require sortBy a single field")
	}
	if !si.ascending {
		return docWindowBounds{}, mongoerr.New(mongoerr.CodeWindowRangeNeedsAsc, "Range-based bounds require an ascending sortBy")
	}
	return docWindowBounds{isRange: true, unit: unit, lower: lower, upper: upper}, nil
}

// parseRangeBoundInt parses one time-range bound: the string 'unbounded'/'current', or a constant INTEGER
// offset (window_bounds.cpp parseBound + parseInt — with a unit, fractional offsets are rejected).
func parseRangeBoundInt(rv bson.RawValue, vars *expr.Vars) (winBound, error) {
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
	e, err := expr.ParseWith(rv, vars)
	if err != nil {
		return winBound{}, err
	}
	cv, isConst := expr.ConstValue(e)
	if !isConst {
		return winBound{}, mongoerr.New(mongoerr.CodeFailedToParse, "Window bounds expression must be a constant.")
	}
	n, ok := value.Integral32(cv)
	if !ok {
		return winBound{}, mongoerr.New(mongoerr.CodeFailedToParse, "With 'unit', range-based bounds must be an integer")
	}
	return winBound{kind: bNum, v: value.Int32(n)}, nil
}

// parseRangeBound parses one range bound: the string 'unbounded'/'current', or a constant number
// (window_bounds.cpp parseBound + the range parseNumber). Unlike documents bounds, a range bound need
// not be an integer.
func parseRangeBound(rv bson.RawValue, vars *expr.Vars) (winBound, error) {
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
	e, err := expr.ParseWith(rv, vars)
	if err != nil {
		return winBound{}, err
	}
	cv, isConst := expr.ConstValue(e)
	if !isConst {
		return winBound{}, mongoerr.New(mongoerr.CodeFailedToParse, "Window bounds expression must be a constant.")
	}
	if !value.IsNumeric(cv) {
		return winBound{}, mongoerr.New(mongoerr.CodeFailedToParse, "Range-based bounds expression must be a number")
	}
	return winBound{kind: bNum, v: cv}, nil
}

// checkRangeBoundsForward enforces lower <= upper for range bounds by value, normalizing 'current' to 0
// (window_bounds.cpp checkBoundsForward).
func checkRangeBoundsForward(lower, upper winBound) error {
	lv, lok := rangeBoundValue(lower)
	uv, uok := rangeBoundValue(upper)
	if lok && uok && value.Compare(lv, uv) > 0 {
		return mongoerr.New(mongoerr.CodeWindowBoundsNotInOrder, "Lower bound must not exceed upper bound")
	}
	return nil
}

// rangeBoundValue returns the numeric value of a range bound (current = 0) and whether it is numeric.
func rangeBoundValue(b winBound) (value.Value, bool) {
	switch b.kind {
	case bCurrent:
		return value.Int32(0), true
	case bNum:
		return b.v, true
	default:
		return nil, false
	}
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
func parseDocBound(rv bson.RawValue, vars *expr.Vars) (winBound, error) {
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
	e, err := expr.ParseWith(rv, vars)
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
			kv, err := w.partitionBy.Eval((&expr.EvalCtx{Root: d}).WithVars(w.vars))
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
// aligned with the partition order. Every windowed operator is driven by the per-document index spans
// [aⱼ, bⱼ] of its window (windowSpans) — position-based for documents bounds, value-based for range
// bounds — so the operator logic is identical for both window kinds.
func (w *windowExec) computeOutput(o windowOutput, part []*windowEntry) ([]value.Value, error) {
	m := len(part)
	if isRankOp(o.op) { // rank functions take no window; they read the sortBy value incrementally
		return w.windowRank(o.op, part)
	}
	if o.op == wopLinearFill { // $linearFill scans the whole partition; it reads both the fill and sortBy values
		return w.windowLinearFill(o, part)
	}
	spans, err := w.windowSpans(o.bounds, part)
	if err != nil {
		return nil, err
	}
	if o.op == wopNAcc { // the N family feeds the $group accumulator from the documents directly
		return w.windowNAcc(o, part, spans)
	}
	in := make([]value.Value, m)
	if o.op == wopCount {
		for j := range in {
			in[j] = value.Int32(1) // $count is $sum of the constant 1 (window_function_count.cpp)
		}
	} else {
		for j, e := range part {
			v, err := o.input.Eval((&expr.EvalCtx{Root: e.doc}).WithVars(w.vars))
			if err != nil {
				return nil, err
			}
			in[j] = v
		}
	}
	// A left-unbounded window uses the non-removable executor (no result-type narrowing on $sum); any
	// other bound uses the removable executor. Same for documents and range bounds.
	removable := o.bounds.lower.kind != bUnbounded
	switch o.op {
	case wopSum, wopCount:
		return slideRemovableSum(in, spans, removable, false), nil
	case wopAvg:
		return slideRemovableSum(in, spans, removable, true), nil
	case wopMin:
		return windowMinMax(in, spans, false), nil
	case wopMax:
		return windowMinMax(in, spans, true), nil
	case wopPush:
		return windowPush(in, spans), nil
	case wopAddToSet:
		return windowAddToSet(in, spans), nil
	case wopPercentile:
		return windowPercentile(in, spans, o.pcts, false), nil
	case wopMedian:
		return windowPercentile(in, spans, o.pcts, true), nil
	case wopExpMovingAvg:
		return windowExpMovingAvg(in, o.alpha)
	case wopIntegral:
		return w.windowIntegral(o, part, in, spans)
	case wopDerivative:
		return w.windowDerivative(o, part, in, spans)
	case wopStdDevPop:
		if removable {
			return slideRemovableStdDev(in, spans, false), nil
		}
		return windowStdDev(in, spans, false), nil
	case wopStdDevSamp:
		if removable {
			return slideRemovableStdDev(in, spans, true), nil
		}
		return windowStdDev(in, spans, true), nil
	case wopCovPop:
		return windowCovariance(in, spans, false), nil
	case wopCovSamp:
		return windowCovariance(in, spans, true), nil
	case wopFirst:
		return windowEndpoint(in, spans, false), nil
	case wopLast:
		return windowEndpoint(in, spans, true), nil
	case wopShift:
		return windowShift(in, o.shiftBy, o.shiftDefault), nil
	case wopLocf:
		return windowLocf(in, spans), nil
	}
	return nil, mongoerr.Internal("unreachable window operator")
}

// windowSpans computes the per-document window as a contiguous index interval [aⱼ, bⱼ] (aⱼ > bⱼ encodes
// an empty window). For documents bounds the interval is position-based (windowSpan); for range bounds
// it is value-based over the sorted partition's sortBy values: the window holds the documents whose
// sortBy value lies in [vⱼ+lower, vⱼ+upper] (inclusive), which — since the partition is sorted ascending
// by that value — is a contiguous index interval (window_function_exec_removable_range.cpp + getEndpoints).
func (w *windowExec) windowSpans(bounds docWindowBounds, part []*windowEntry) ([][2]int, error) {
	m := len(part)
	spans := make([][2]int, m)
	if !bounds.isRange {
		for j := 0; j < m; j++ {
			a, b := windowSpan(j, m, bounds)
			spans[j] = [2]int{a, b}
		}
		return spans, nil
	}
	sv := make([]value.Value, m)
	for j := 0; j < m; j++ {
		v, err := w.sortFieldExpr.Eval((&expr.EvalCtx{Root: part[j].doc}).WithVars(w.vars))
		if err != nil {
			return nil, err
		}
		sv[j] = v
	}
	for j := 0; j < m; j++ {
		// Per-document sortBy-type check (getEndpointsRangeBased): a 'unit' range needs a Date, a unitless
		// range a numeric value. (A uniform-type corpus never trips this; it pins the mismatch codes.)
		if bounds.unit != "" {
			if !isDateValue(sv[j]) {
				return nil, mongoerr.Newf(mongoerr.CodeWindowRangeUnitNeedsDate, "Invalid range: Expected the sortBy field to be a Date, but it was %s", valTypeName(sv[j]))
			}
		} else {
			if isDateValue(sv[j]) {
				return nil, mongoerr.New(mongoerr.CodeWindowRangeNumNeedsUnit, "Invalid range: For windows that involve date or time ranges, a unit must be provided.")
			}
			if !value.IsNumeric(sv[j]) {
				return nil, mongoerr.Newf(mongoerr.CodeWindowRangeNeedsNumber, "Invalid range: Expected the sortBy field to be a number, but it was %s", valTypeName(sv[j]))
			}
		}
		span, err := rangeSpan(j, sv, bounds)
		if err != nil {
			return nil, err
		}
		spans[j] = span
	}
	return spans, nil
}

// rangeSpan computes the value-based window interval for document j: the first index whose sortBy value
// is >= boundary(lower) and the last whose value is <= boundary(upper). The sortBy values sv are
// non-decreasing (the partition is sorted ascending), so a linear scan from each end finds the contiguous
// interval. The boundary is vⱼ+offset for a numeric range and dateAdd(vⱼ, unit, offset) for a time range.
func rangeSpan(j int, sv []value.Value, bounds docWindowBounds) ([2]int, error) {
	m := len(sv)
	a := 0
	if bounds.lower.kind != bUnbounded {
		lowerT, err := rangeTarget(sv[j], bounds.lower, bounds.unit)
		if err != nil {
			return [2]int{}, err
		}
		for a < m && value.Compare(sv[a], lowerT) < 0 {
			a++
		}
	}
	b := m - 1
	if bounds.upper.kind != bUnbounded {
		upperT, err := rangeTarget(sv[j], bounds.upper, bounds.unit)
		if err != nil {
			return [2]int{}, err
		}
		for b >= 0 && value.Compare(sv[b], upperT) > 0 {
			b--
		}
	}
	if a > b {
		return [2]int{0, -1}, nil
	}
	return [2]int{a, b}, nil
}

// rangeTarget returns the boundary value for a range bound relative to the current sortBy value: the
// value itself for 'current', value + offset for a numeric bound, or dateAdd(value, unit, offset) for a
// time bound (calendar arithmetic over a Date sortBy, in UTC — partition_iterator.cpp).
func rangeTarget(sortVal value.Value, b winBound, unit string) (value.Value, error) {
	if b.kind == bCurrent {
		return sortVal, nil
	}
	if unit != "" { // bNum offset is an integer (parseRangeBoundInt); sortVal is a Date (windowSpans checked)
		dt := sortVal.(value.Datetime)
		off, _ := value.Integral32(b.v)
		ms, err := expr.DateAddMillis(int64(dt), unit, int64(off))
		if err != nil {
			return nil, err
		}
		return value.Datetime(ms), nil
	}
	return value.AddNumeric([]value.Value{sortVal, b.v}), nil // bNum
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
		sv, err := w.sortFieldExpr.Eval((&expr.EvalCtx{Root: part[j].doc}).WithVars(w.vars))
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
func windowEndpoint(in []value.Value, spans [][2]int, last bool) []value.Value {
	m := len(in)
	r := make([]value.Value, m)
	for j := 0; j < m; j++ {
		a, b := spans[j][0], spans[j][1]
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

// windowExpMovingAvg computes $expMovingAvg (accumulator_exp_moving_avg.cpp): the exponential moving
// average over the [unbounded, current] window, i.e. the recurrence applied incrementally over the numeric
// inputs in partition (sorted) order — result₀ = x₀, resultⱼ = xⱼ·alpha + resultⱼ₋₁·(1-alpha) — with
// non-numeric inputs skipped and a document whose prefix has no numeric value yielding null. Mongod carries
// the running value in Decimal128; it returns result.toDouble() until a Decimal128 input has appeared, then
// returns the Decimal128 state directly.
func windowExpMovingAvg(in []value.Value, alpha value.Decimal) ([]value.Value, error) {
	m := len(in)
	r := make([]value.Value, m)
	ema := value.DecimalZero()
	oneMinusAlpha := value.DecimalSub(value.DecimalFromInt64(1), alpha)
	init := false
	decimalSeen := false
	for j := 0; j < m; j++ {
		v := in[j]
		if value.IsNumeric(v) {
			if _, ok := v.(value.Decimal); ok {
				decimalSeen = true
			}
			d := value.DecimalFromNumeric(v)
			if !init {
				ema, init = d, true
			} else {
				ema = value.DecimalAdd(value.DecimalMul(d, alpha), value.DecimalMul(ema, oneMinusAlpha))
			}
		}
		if !init {
			r[j] = value.Null{}
		} else if decimalSeen {
			r[j] = ema
		} else {
			r[j] = value.Double(value.CoerceToDouble(ema))
		}
	}
	return r, nil
}

// sortByValues evaluates the single-element sortBy field's value for every document in a sorted partition
// (the x coordinate for $integral/$derivative).
func (w *windowExec) sortByValues(part []*windowEntry) ([]value.Value, error) {
	xv := make([]value.Value, len(part))
	for j := range part {
		x, err := w.sortFieldExpr.Eval((&expr.EvalCtx{Root: part[j].doc}).WithVars(w.vars))
		if err != nil {
			return nil, err
		}
		xv[j] = x
	}
	return xv, nil
}

// isNaNValue reports whether v is a NaN double (the only NaN a numeric/date sortBy or input can be).
func isNaNValue(v value.Value) bool {
	d, ok := v.(value.Double)
	return ok && math.IsNaN(float64(d))
}

// windowDerivative computes $derivative (window_function_exec_derivative.cpp): the slope between the
// window's two ENDPOINTS — (input(right)-input(left)) / (sortBy(right)-sortBy(left)) — optionally scaled
// by unitMillis to re-express a 1/millisecond rate in 1/unit. An empty window, or a single-document /
// zero-run window (divide by zero), yields null. With a 'unit' both endpoints' sortBy must be Date
// (5624900); without, neither may be a Date (5624901) and both must be numeric (5624902); a null/missing
// input at an endpoint is 5624903. The differential corpus keeps operands in the exactly representable
// double regime, so the result is compared exactly.
func (w *windowExec) windowDerivative(o windowOutput, part []*windowEntry, in []value.Value, spans [][2]int) ([]value.Value, error) {
	xv, err := w.sortByValues(part)
	if err != nil {
		return nil, err
	}
	m := len(part)
	r := make([]value.Value, m)
	for j := 0; j < m; j++ {
		a, b := spans[j][0], spans[j][1]
		if a > b { // empty window
			r[j] = value.Null{}
			continue
		}
		xL, xR := xv[a], xv[b]
		if o.unitMillis != 0 {
			if !isDateValue(xL) || !isDateValue(xR) {
				return nil, mongoerr.New(mongoerr.CodeDerivativeUnitNeedsDate, "$derivative with 'unit' expects the sortBy field to be a Date")
			}
		} else {
			if isDateValue(xL) || isDateValue(xR) {
				return nil, mongoerr.New(mongoerr.CodeDerivativeDateNeedsUnit, "$derivative where the sortBy is a Date requires an 'unit'")
			}
			if !value.IsNumeric(xL) || !value.IsNumeric(xR) {
				return nil, mongoerr.New(mongoerr.CodeDerivativeNeedsNumeric, "$derivative (with no 'unit') expects the sortBy field to be numeric")
			}
		}
		yL, yR := in[a], in[b]
		if nullish(yL) || nullish(yR) {
			return nil, mongoerr.New(mongoerr.CodeDerivativeInputNullish, "$derivative input must not be null or missing")
		}
		if !value.IsNumeric(yL) || !value.IsNumeric(yR) {
			return nil, mongoerr.Newf(mongoerr.CodeTypeMismatch, "can't $subtract %s from %s", valTypeName(yR), valTypeName(yL))
		}
		run := numOrDateFloat(xR) - numOrDateFloat(xL)
		if run == 0 {
			r[j] = value.Null{} // single-document / zero-run window: divide by zero → kDefault
			continue
		}
		result := (value.CoerceToDouble(yR) - value.CoerceToDouble(yL)) / run
		if o.unitMillis != 0 {
			result *= float64(o.unitMillis)
		}
		r[j] = value.Double(result)
	}
	return r, nil
}

// windowIntegral computes $integral (window_function_integral.cpp): the trapezoidal-rule integral of the
// input against the sortBy value over the window — Σ (xᵢ₊₁-xᵢ)·(yᵢ+yᵢ₊₁)/2 — optionally divided by
// unitMillis when the sortBy is a Date. Every document's pair is validated: the input must be numeric and
// the sortBy numeric-or-date (5423900), with 'unit' a Date (5423901) and without 'unit' numeric (5423902);
// a NaN in any pair makes the whole result NaN. An empty window is null; a single-document window has no
// trapezoid, so the running sum is empty — RemovableSum's empty getValue is NumberInt 0 without a 'unit'
// (a bare AccumulatorSum) and Double 0.0 with one (the divide coerces). A multi-document window is the
// running integral read off the removable slide (slideIntegral) — a DoubleDoubleSummation replayed by the
// exact add/remove sequence mongod's executor uses, so the result is BYTE-IDENTICAL (the trapezoid values
// are commutative-equal to mongod's Value arithmetic, and the compensated summation state matches).
func (w *windowExec) windowIntegral(o windowOutput, part []*windowEntry, in []value.Value, spans [][2]int) ([]value.Value, error) {
	xv, err := w.sortByValues(part)
	if err != nil {
		return nil, err
	}
	m := len(part)
	pts := make([]integralPoint, m)
	for j := 0; j < m; j++ {
		pts[j] = integralPoint{x: numOrDateFloat(xv[j]), y: value.CoerceToDouble(in[j])}
	}
	slid := slideIntegral(pts, spans) // the byte-exact running integral (a DoubleDoubleSum) per window
	r := make([]value.Value, m)
	for j := 0; j < m; j++ {
		a, b := spans[j][0], spans[j][1]
		if a > b { // empty window → null
			r[j] = value.Null{}
			continue
		}
		nan := false
		for k := a; k <= b; k++ {
			x, y := xv[k], in[k]
			if !value.IsNumeric(y) || !(value.IsNumeric(x) || isDateValue(x)) {
				return nil, mongoerr.New(mongoerr.CodeIntegralInvalidValue, "The input value of $integral window function must be a vector of 2 value, the first value must be numeric or date type and the second must be numeric.")
			}
			if o.unitMillis != 0 && !isDateValue(x) {
				return nil, mongoerr.New(mongoerr.CodeIntegralUnitNeedsDate, "$integral with 'unit' expects the sortBy field to be a Date")
			}
			if o.unitMillis == 0 && !value.IsNumeric(x) {
				return nil, mongoerr.New(mongoerr.CodeIntegralNeedsNumeric, "$integral (with no 'unit') expects the sortBy field to be numeric")
			}
			if isNaNValue(x) || isNaNValue(y) {
				nan = true
			}
		}
		if nan {
			r[j] = value.Double(math.NaN())
			continue
		}
		if a == b { // single document: no trapezoid, the running sum stays empty
			if o.unitMillis != 0 {
				r[j] = value.Double(0) // divide(NumberInt 0, unitMillis) → Double 0.0
			} else {
				r[j] = value.Int32(0) // RemovableSum empty getValue → NumberInt 0
			}
			continue
		}
		sum := slid[j]
		if o.unitMillis != 0 {
			sum /= float64(o.unitMillis)
		}
		r[j] = value.Double(sum)
	}
	return r, nil
}

// integralPoint is a (sortBy, input) pair converted to float64 (a Date sortBy is its epoch milliseconds).
type integralPoint struct{ x, y float64 }

// integralTrapezoid is the trapezoidal area between two adjacent points (window_function_integral.cpp
// integralOfTwoPointsByTrapezoidalRule): (x₂-x₁)·(y₁+y₂)/2, or 0 if any coordinate is NaN. The factor
// order matches mongod's ((y₂+y₁)·(x₂-x₁))/2 up to IEEE-commutative add/multiply, so it is bit-identical.
func integralTrapezoid(p1, p2 integralPoint) float64 {
	if math.IsNaN(p1.x) || math.IsNaN(p1.y) || math.IsNaN(p2.x) || math.IsNaN(p2.y) {
		return 0
	}
	return (p2.x - p1.x) * (p1.y + p2.y) / 2.0
}

// removableIntegral is the running $integral state — a faithful port of WindowFunctionIntegral: a
// DoubleDoubleSummation of the per-adjacent-pair trapezoids plus the window's points in order. add()
// contributes the trapezoid joining the new point to the previous last; remove() subtracts the trapezoid
// joining the departing first point to the new first — mongod's exact add/remove sequence, so the
// compensated sum is byte-identical (and add(t) then remove's add(-t) cancel exactly).
type removableIntegral struct {
	dd   value.DoubleDoubleSum
	fifo []integralPoint
}

func (s *removableIntegral) add(p integralPoint) {
	if len(s.fifo) > 0 {
		s.dd.AddDouble(integralTrapezoid(s.fifo[len(s.fifo)-1], p))
	}
	s.fifo = append(s.fifo, p)
}

func (s *removableIntegral) remove() {
	removed := s.fifo[0]
	s.fifo = s.fifo[1:]
	if len(s.fifo) > 0 {
		s.dd.AddDouble(-integralTrapezoid(removed, s.fifo[0]))
	}
}

// slideIntegral replays the removable executor's add-then-remove slide over the per-document spans (the
// same sequence slideRemovableSum uses), returning the running DoubleDoubleSummation integral for each
// window — the value mongod's _integral holds at that document, before any unit scaling. Validation and
// the empty/single/NaN special cases are handled by windowIntegral; here every point is added as-is.
func slideIntegral(pts []integralPoint, spans [][2]int) []float64 {
	m := len(pts)
	r := make([]float64, m)
	acc := &removableIntegral{}
	prevA, prevB := 0, -1
	for j := 0; j < m; j++ {
		a, b := spans[j][0], spans[j][1]
		switch {
		case a > b: // window became empty — remove everything still in it
			for len(acc.fifo) > 0 {
				acc.remove()
			}
			prevA, prevB = 0, -1
		case prevA > prevB: // previous window was empty — add the whole [a, b]
			for k := a; k <= b; k++ {
				acc.add(pts[k])
			}
			prevA, prevB = a, b
		default: // add the entered right (prevB, b], then remove the exited left [prevA, a)
			for k := prevB + 1; k <= b; k++ {
				acc.add(pts[k])
			}
			for k := prevA; k < a && len(acc.fifo) > 0; k++ {
				acc.remove()
			}
			prevA, prevB = a, b
		}
		r[j] = acc.dd.GetDouble()
	}
	return r
}

// windowPercentile computes $percentile (median=false → an array, one value per requested p) or $median
// (median=true → a single value, p=[0.5]) over each document's window by recomputing the exact
// nearest-rank percentile over the window's numeric values (window_function_percentile.h: the executor
// stores the window's doubles in a sorted flat_multiset and returns the value at computeTrueRank(n, p),
// the same exact selection $group's percentileAcc performs — no centroid compaction at window sizes). The
// removable and non-removable executors share this getValue, so both window forms are supported and the
// result is byte-identical (the selected input value coerced to double). An empty window yields N nulls
// ($percentile) or null ($median); non-numeric inputs are ignored. The corpus is finite-numeric so the
// flat_multiset/Go sort orders agree (a NaN's multiset position is not contractual).
func windowPercentile(in []value.Value, spans [][2]int, pcts []float64, median bool) []value.Value {
	m := len(in)
	r := make([]value.Value, m)
	for j := 0; j < m; j++ {
		a, b := spans[j][0], spans[j][1]
		acc := &percentileAcc{pcts: pcts, median: median}
		for k := a; k <= b; k++ {
			_ = acc.add(in[k]) // adds only numerics; never errors
		}
		r[j] = acc.result()
	}
	return r
}

// windowAddToSet computes $addToSet over each document's window: the distinct non-missing input values
// (dedup by the canonical value order — Int32(1), Int64(1), Double(1.0) are one element; null/undefined
// are kept). mongod returns the set in a non-contractual order (the non-removable AccumulatorAddToSet
// iterates a hash set; the removable WindowFunctionAddToSet iterates a ValueComparator multiset), so the
// differential compares it order-insensitively (groupSetCmp). $group's addToSetAcc (skip-missing) is
// reused: the non-removable executor skips a missing input explicitly, and although the removable
// executor's add() has no missing filter (unlike $push/$min/$max — window_function_add_to_set.h), a
// missing Value cannot be encoded as a BSON array element and so is dropped on serialization — making
// skip-missing observationally faithful for both, as TestDiffWindowAddToSet confirms over bounded
// windows with missing inputs. An empty window is the default empty array.
func windowAddToSet(in []value.Value, spans [][2]int) []value.Value {
	m := len(in)
	r := make([]value.Value, m)
	for j := 0; j < m; j++ {
		a, b := spans[j][0], spans[j][1]
		acc := &addToSetAcc{}
		for k := a; k <= b; k++ {
			_ = acc.add(in[k]) // skips missing, dedups by value.Equal, keeps null/undefined; never errors
		}
		r[j] = acc.result()
	}
	return r
}

// windowLocf computes $locf (accumulator_locf.cpp AccumulatorLocf): the last non-nullish input value
// seen up to and including each document, defaulting to null before the first non-nullish one. The
// window is fixed [unbounded, current], so each span is [0, j] and the result is the forward carry of
// the last non-nullish input within it; a null/missing/undefined input does not update the carry (it
// inherits the carried value, which is how $locf "fills" a previously-missing field). The result is the
// exact input value, so it is compared byte-exactly by the differential harness's logicalSpec().
func windowLocf(in []value.Value, spans [][2]int) []value.Value {
	m := len(in)
	r := make([]value.Value, m)
	for j := 0; j < m; j++ {
		a, b := spans[j][0], spans[j][1]
		var carry value.Value = value.Null{}
		for k := a; k <= b; k++ {
			if !nullish(in[k]) {
				carry = in[k]
			}
		}
		r[j] = carry
	}
	return r
}

// windowLinearFill computes $linearFill (window_function_exec_linear_fill.cpp): for each document whose
// fill value is nullish, it linearly interpolates against the sortBy value between the nearest preceding
// known point (X1, Y1) and the nearest following known point (X2, Y2) in partition (sorted) order —
// y = Y1 + (X - X1)·((Y2 - Y1)/(X2 - X1)). A nullish fill with no preceding known point (leading) or no
// following known point (trailing) is null; a known point is returned as its exact fill value. The sortBy
// value X may be numeric or a date (date differences are milliseconds, so the ratio is unit-independent).
// Validation mirrors getNext's per-document checks in iteration order: the fill must be numeric or nullish
// and the sortBy numeric or a date (both TypeMismatch), no two documents in a partition may share a sortBy
// value (6050106), and the sortBy type may not switch between numeric and date within a partition
// (TypeMismatch). The differential corpus keeps interpolation in the exactly representable double regime;
// known points are byte-exact. When any arithmetic operand is Decimal128, the same expression arithmetic
// promotes the interpolated result to Decimal128.
func (w *windowExec) windowLinearFill(o windowOutput, part []*windowEntry) ([]value.Value, error) {
	m := len(part)
	fill := make([]value.Value, m)
	sortv := make([]value.Value, m)
	for j := 0; j < m; j++ {
		fv, err := o.input.Eval((&expr.EvalCtx{Root: part[j].doc}).WithVars(w.vars))
		if err != nil {
			return nil, err
		}
		sv, err := w.sortFieldExpr.Eval((&expr.EvalCtx{Root: part[j].doc}).WithVars(w.vars))
		if err != nil {
			return nil, err
		}
		fill[j], sortv[j] = fv, sv
	}
	var prevSort value.Value
	havePrev := false
	for j := 0; j < m; j++ {
		fv, sv := fill[j], sortv[j]
		// getNext's per-document checks, in mongod's order: fill type, sortBy type, no-repeat, no-conflict.
		// (A non-numeric fill consumed by a downstream interpolation surfaces the same TypeMismatch via
		// ExpressionSubtract, so reporting it here at the offending document is code-faithful.)
		if !value.IsNumeric(fv) && !nullish(fv) {
			return nil, mongoerr.Newf(mongoerr.CodeTypeMismatch, "Value to be filled must be numeric or nullish, but found %s", valTypeName(fv))
		}
		if !value.IsNumeric(sv) && !isDateValue(sv) {
			return nil, mongoerr.Newf(mongoerr.CodeTypeMismatch, "Value of the sortBy field must be numeric or a date, but found %s", valTypeName(sv))
		}
		if havePrev {
			if value.Compare(sv, prevSort) == 0 {
				return nil, mongoerr.New(mongoerr.CodeWindowLinearFillRepeatedKey, "There can be no repeated values in the sort field in the same partition")
			}
			bothDate := isDateValue(sv) && isDateValue(prevSort)
			bothNum := value.IsNumeric(sv) && value.IsNumeric(prevSort)
			if !bothDate && !bothNum {
				return nil, mongoerr.Newf(mongoerr.CodeTypeMismatch, "Conflicting sort value types, previously received type %s, but found %s", valTypeName(prevSort), valTypeName(sv))
			}
		}
		prevSort, havePrev = sv, true
	}
	r := make([]value.Value, m)
	lastKnown := -1
	for j := 0; j < m; j++ {
		if !nullish(fill[j]) {
			r[j] = fill[j] // a known point returns its exact fill value
			lastKnown = j
			continue
		}
		if lastKnown < 0 {
			r[j] = value.Null{} // leading null: no preceding known point
			continue
		}
		next := -1
		for k := j + 1; k < m; k++ {
			if !nullish(fill[k]) { // the sortBy value is guaranteed non-nullish by the validation pass
				next = k
				break
			}
		}
		if next < 0 {
			r[j] = value.Null{} // trailing null: no following known point
			continue
		}
		r[j] = linearFillInterpolate(sortv[lastKnown], fill[lastKnown], sortv[next], fill[next], sortv[j])
	}
	return r, nil
}

// numOrDateFloat renders a numeric or Date sortBy/window value as a float64: a numeric is coerced
// directly, a Date is its epoch-millisecond count — so Date differences become millisecond differences,
// matching mongod's implicit Date-subtraction arithmetic ($linearFill interpolation, $integral
// trapezoids, $derivative slope) for the differential corpora.
func numOrDateFloat(v value.Value) float64 {
	if dt, ok := v.(value.Datetime); ok {
		return float64(int64(dt))
	}
	return value.CoerceToDouble(v)
}

// linearFillInterpolate evaluates y = Y1 + (X - X1)·((Y2 - Y1)/(X2 - X1)) with the same Value arithmetic
// operators mongod calls. X2 != X1 is guaranteed by the no-repeated-sort-value check.
func linearFillInterpolate(x1, y1, x2, y2, x value.Value) value.Value {
	xOff := linearFillSub(x, x1)
	yDiff := value.SubtractNumeric(y2, y1)
	xDiff := linearFillSub(x2, x1)
	slope, _ := value.DivideNumeric(yDiff, xDiff)
	return value.AddNumeric([]value.Value{y1, value.MultiplyNumeric([]value.Value{xOff, slope})})
}

func linearFillSub(a, b value.Value) value.Value {
	if ad, ok := a.(value.Datetime); ok {
		return value.Int64(int64(ad) - int64(b.(value.Datetime)))
	}
	return value.SubtractNumeric(a, b)
}

// isDateValue reports whether v is a BSON Date (the only sortBy type $linearFill accepts besides numerics
// in this corpus; mongod's coercibleToDate is broader but the differential generates only Date/numeric).
func isDateValue(v value.Value) bool {
	_, ok := v.(value.Datetime)
	return ok
}

// valTypeName names a value's BSON type for an error message (missing is reported as "missing").
func valTypeName(v value.Value) string {
	if value.IsMissing(v) {
		return "missing"
	}
	return v.Type().Name()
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
func windowMinMax(in []value.Value, spans [][2]int, isMax bool) []value.Value {
	m := len(in)
	r := make([]value.Value, m)
	for j := 0; j < m; j++ {
		a, b := spans[j][0], spans[j][1]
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
func windowPush(in []value.Value, spans [][2]int) []value.Value {
	m := len(in)
	r := make([]value.Value, m)
	for j := 0; j < m; j++ {
		a, b := spans[j][0], spans[j][1]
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
// partition order), so the differential compares the result exactly. (Bounded/removable windows use
// slideRemovableStdDev instead — their executor diverges; a non-finite value would there flip the result
// to null, out of scope for the finite corpus.)
func windowStdDev(in []value.Value, spans [][2]int, samp bool) []value.Value {
	m := len(in)
	r := make([]value.Value, m)
	for j := 0; j < m; j++ {
		a, b := spans[j][0], spans[j][1]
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

// removableStdDev is the removable (bounded-window) $stdDev state — a faithful port of
// WindowFunctionStdDev (window_function_stddev.h): two DoubleDoubleSummations (_sum and _m2) slid by an
// incremental add/remove update, plus a value count and a non-finite count. Unlike the non-removable
// Welford recompute (windowStdDev), the floating error of the m2 slide decides the degenerate-zero result
// TYPE (NumberInt 0 vs a Double), so the exact slide is replayed; getValue mutates (resets _m2) in the
// degenerate case — a side effect that persists into the next window's slide.
type removableStdDev struct {
	sum       value.DoubleDoubleSum
	m2        value.DoubleDoubleSum
	isSamp    bool
	count     int64
	nonfinite int
}

func (s *removableStdDev) add(v value.Value)    { s.update(v, 1) }
func (s *removableStdDev) remove(v value.Value) { s.update(v, -1) }

// update applies value v with quantity q (+1 add, -1 remove), mirroring WindowFunctionStdDev::update: a
// non-numeric is ignored; a non-finite double is diverted to the non-finite count; the first value seeds
// _sum type-exactly (mongod's _sum->process(value) — AddLong keeps a large int64 exact, while later adds
// are pre-coerced doubles); removing the last value resets everything; otherwise the incremental sum/m2
// are slid (the denominator count·(count∓1) is computed in int64, then to double, to match mongod).
func (s *removableStdDev) update(v value.Value, q int) {
	if !value.IsNumeric(v) {
		return
	}
	if d, ok := v.(value.Double); ok && (math.IsNaN(float64(d)) || math.IsInf(float64(d), 0)) {
		s.nonfinite += q
		s.count += int64(q)
		return
	}
	if s.count == 0 { // the first value seeds _sum, kept type-exact like mongod's _sum->process(value)
		s.count++
		if _, ok := v.(value.Decimal); ok {
			s.sum.AddDouble(value.CoerceToDouble(v)) // decimal stddev is out of scope; coerce like the Welford path
		} else {
			s.sum.AddNumeric(v) // AddLong keeps a large int64 (>2^53) exact, matching mongod's typed seed
		}
		return
	}
	if s.count+int64(q) == 0 { // removing the last value empties the window
		s.sum, s.m2 = value.DoubleDoubleSum{}, value.DoubleDoubleSum{}
		s.count, s.nonfinite = 0, 0
		return
	}
	x := float64(s.count)*value.CoerceToDouble(v) - s.sum.GetDouble()
	s.count += int64(q)
	s.sum.AddDouble(value.CoerceToDouble(v) * float64(q))
	s.m2.AddDouble(x * x * float64(q) / float64(s.count*(s.count-int64(q))))
}

// getValue reads the running std-dev (WindowFunctionStdDev::getValue): a non-finite value in the window
// yields null, a sample std-dev needs ≥2 values, and a negative m2 (floating error) or a single-element
// population std-dev is the degenerate zero — NumberInt 0, resetting _m2 (mongod's in-getValue side
// effect). Otherwise it is Double(sqrt(m2/adjusted)).
func (s *removableStdDev) getValue() value.Value {
	if s.nonfinite > 0 {
		return value.Null{}
	}
	adjusted := s.count
	if s.isSamp {
		adjusted = s.count - 1
	}
	if adjusted <= 0 {
		return value.Null{}
	}
	if sq := s.m2.GetDouble(); sq < 0 || (!s.isSamp && s.count == 1) {
		s.m2 = value.DoubleDoubleSum{} // mongod resets _m2 in the degenerate branch
		return value.Int32(0)
	}
	return value.Double(math.Sqrt(s.m2.GetDouble() / float64(adjusted)))
}

// slideRemovableStdDev computes $stdDevPop/$stdDevSamp over each BOUNDED (removable) window by replaying
// mongod's removable executor's exact add-then-remove slide (the same sequence slideRemovableSum replays),
// so the incremental _sum/_m2 DoubleDoubleSummations are byte-identical to mongod's — which is what makes
// the degenerate-zero NumberInt 0 (vs the non-removable Double 0.0) reproduce. A left-unbounded window
// uses windowStdDev (the non-removable Welford recompute) instead.
func slideRemovableStdDev(in []value.Value, spans [][2]int, samp bool) []value.Value {
	m := len(in)
	r := make([]value.Value, m)
	acc := &removableStdDev{isSamp: samp}
	var fifo []value.Value
	prevA, prevB := 0, -1
	for j := 0; j < m; j++ {
		a, b := spans[j][0], spans[j][1]
		switch {
		case a > b: // window became empty — remove everything still in it
			for len(fifo) > 0 {
				acc.remove(fifo[0])
				fifo = fifo[1:]
			}
			prevA, prevB = 0, -1
		case prevA > prevB: // previous window was empty — add the whole [a, b]
			for k := a; k <= b; k++ {
				acc.add(in[k])
				fifo = append(fifo, in[k])
			}
			prevA, prevB = a, b
		default: // add the entered right (prevB, b], then remove the exited left [prevA, a)
			for k := prevB + 1; k <= b; k++ {
				acc.add(in[k])
				fifo = append(fifo, in[k])
			}
			for k := prevA; k < a && len(fifo) > 0; k++ {
				acc.remove(fifo[0])
				fifo = fifo[1:]
			}
			prevA, prevB = a, b
		}
		r[j] = acc.getValue()
	}
	return r
}

// windowCovariance computes $covariancePop (samp=false) / $covarianceSamp (samp=true) over each
// document's window by replaying mongod's online single-pass covariance (window_function_covariance.cpp)
// over the removable add/remove slide — NOT a fresh two-pass recompute, so the result is BYTE-IDENTICAL.
// Its input is a 2-element array [x, y]; a document counts only when both elements are numeric
// (validateValue), otherwise it is skipped. covariance's getValue is shared by the removable and
// non-removable executors (always a Double; a single-pair population covariance is Double(0.0)), so both
// window forms are supported with no executor-dependent type. The conformance generator feeds finite
// numeric pairs; non-finite pair handling is not part of the pinned covariance corpus.
func windowCovariance(in []value.Value, spans [][2]int, samp bool) []value.Value {
	m := len(in)
	r := make([]value.Value, m)
	acc := &removableCovariance{isSamp: samp}
	var fifo []value.Value
	prevA, prevB := 0, -1
	for j := 0; j < m; j++ {
		a, b := spans[j][0], spans[j][1]
		switch {
		case a > b: // window became empty — remove everything still in it
			for len(fifo) > 0 {
				acc.remove(fifo[0])
				fifo = fifo[1:]
			}
			prevA, prevB = 0, -1
		case prevA > prevB: // previous window was empty — add the whole [a, b]
			for k := a; k <= b; k++ {
				acc.add(in[k])
				fifo = append(fifo, in[k])
			}
			prevA, prevB = a, b
		default: // add the entered right (prevB, b], then remove the exited left [prevA, a)
			for k := prevB + 1; k <= b; k++ {
				acc.add(in[k])
				fifo = append(fifo, in[k])
			}
			for k := prevA; k < a && len(fifo) > 0; k++ {
				acc.remove(fifo[0])
				fifo = fifo[1:]
			}
			prevA, prevB = a, b
		}
		r[j] = acc.getValue()
	}
	return r
}

// removableCovariance is the running $covariance state — a faithful port of WindowFunctionCovariance: two
// removable means (_meanX/_meanY, each a RemovableSum + count, reusing moncko's removableSum) and a
// DoubleDoubleSummation cXY of the online cross-product increments. The deltas are taken at mongod's exact
// points (deltaX before adding x / after removing x; deltaY after adding y / before removing y), so the
// compensated cXY sum is byte-identical. The corpus is finite numerics, so the non-finite branch is
// omitted.
type removableCovariance struct {
	count  int64
	meanX  removableSum
	meanY  removableSum
	cXY    value.DoubleDoubleSum
	isSamp bool
}

// covPair extracts the [x, y] numeric pair from a $covariance input, reporting whether it is valid
// (validateValue: a 2-element array of numerics). An invalid input is skipped (no impact on covariance).
func covPair(v value.Value) (xVal, yVal value.Value, ok bool) {
	arr, isArr := v.(value.Array)
	if !isArr || len(arr) != 2 || !value.IsNumeric(arr[0]) || !value.IsNumeric(arr[1]) {
		return nil, nil, false
	}
	return arr[0], arr[1], true
}

func (s *removableCovariance) add(v value.Value) {
	xVal, yVal, ok := covPair(v)
	if !ok {
		return
	}
	prevCount := s.count
	var deltaX float64
	haveDX := prevCount > 0
	if haveDX { // deltaX uses meanX BEFORE adding x (null when no prior value → cXY untouched)
		deltaX = value.CoerceToDouble(xVal) - value.CoerceToDouble(s.meanX.avgValue(true))
	}
	s.meanX.add(xVal)
	s.meanY.add(yVal)
	s.count++
	deltaY := value.CoerceToDouble(yVal) - value.CoerceToDouble(s.meanY.avgValue(true)) // meanY AFTER adding y
	if haveDX {
		s.cXY.AddDouble(deltaX * deltaY)
	}
}

func (s *removableCovariance) remove(v value.Value) {
	xVal, yVal, ok := covPair(v)
	if !ok {
		return
	}
	s.count--
	if s.count == 0 { // removing the last pair resets every accumulator
		s.meanX, s.meanY, s.cXY = removableSum{}, removableSum{}, value.DoubleDoubleSum{}
		return
	}
	s.meanX.remove(xVal)
	deltaX := value.CoerceToDouble(xVal) - value.CoerceToDouble(s.meanX.avgValue(true)) // meanX AFTER removing x
	deltaY := value.CoerceToDouble(yVal) - value.CoerceToDouble(s.meanY.avgValue(true)) // meanY BEFORE removing y
	s.cXY.AddDouble(-(deltaX * deltaY))
	s.meanY.remove(yVal)
}

// getValue reads the running covariance (WindowFunctionCovariance::getValue): a single-pair population
// covariance is Double(0.0), a sample covariance needs ≥2 pairs (else null), otherwise it is the running
// cXY divided by the adjusted count — always a Double.
func (s *removableCovariance) getValue() value.Value {
	if s.count == 1 && !s.isSamp {
		return value.Double(0)
	}
	adjusted := s.count
	if s.isSamp {
		adjusted = s.count - 1
	}
	if adjusted <= 0 {
		return value.Null{}
	}
	return value.Double(s.cXY.GetDouble() / float64(adjusted))
}

// slideRemovableSum computes $sum (avg=false) or $avg (avg=true) over each document's window by
// replaying mongod's window executors exactly. As the current document advances, both window endpoints
// (the index spans, monotonically non-decreasing) shift right; mongod's executors add the documents that
// entered on the right and then remove the documents that left on the left, in index order — both the
// document executor (window_function_exec_removable_document.cpp) and the range executor
// (window_function_exec_removable_range.cpp diffEndpoints) reduce to this same add-then-remove diff over
// the spans. A left-unbounded window (span lower fixed at 0) never removes — the non-removable executor.
// Replaying the exact add/remove sequence makes the compensated DoubleDoubleSummation byte-identical to
// mongod's; a fresh recompute per window would diverge in the low bits for a sliding floating-point sum.
//
// removable selects the result-type narrowing: the non-removable AccumulatorSum::getValue does NOT apply
// the extra long→int / double→int narrowing that the removable RemovableSum::getValue does, so a window
// $sum over a long input is NumberLong for an unbounded window but NumberInt (when it fits) for a bounded
// one. $avg coerces to double either way, so the flag is immaterial for it.
func slideRemovableSum(in []value.Value, spans [][2]int, removable, avg bool) []value.Value {
	m := len(in)
	r := make([]value.Value, m)
	acc := &removableSum{}
	var fifo []value.Value // the window's input values in add order (mirrors the executor's _values)
	prevA, prevB := 0, -1  // the previous window span; prevA > prevB encodes empty
	for j := 0; j < m; j++ {
		a, b := spans[j][0], spans[j][1]
		switch {
		case a > b: // window became empty — remove everything still in it
			for len(fifo) > 0 {
				acc.remove(fifo[0])
				fifo = fifo[1:]
			}
			prevA, prevB = 0, -1
		case prevA > prevB: // previous window was empty — add the whole [a, b]
			for k := a; k <= b; k++ {
				acc.add(in[k])
				fifo = append(fifo, in[k])
			}
			prevA, prevB = a, b
		default: // both non-empty: add the entered right (prevB, b], then remove the exited left [prevA, a)
			for k := prevB + 1; k <= b; k++ {
				acc.add(in[k])
				fifo = append(fifo, in[k])
			}
			for k := prevA; k < a && len(fifo) > 0; k++ {
				acc.remove(fifo[0])
				fifo = fifo[1:]
			}
			prevA, prevB = a, b
		}
		if avg {
			r[j] = acc.avgValue(removable)
		} else {
			r[j] = acc.sumValue(removable)
		}
	}
	return r
}

// removableSum is a removable $sum state — a faithful port of mongod's RemovableSum
// (window_function_sum.{h,cpp}): a DoubleDoubleSummation for finite int/long/double inputs, a Decimal128
// total for finite decimal inputs, and separate counts for NaN/±Inf plus observed double/decimal inputs,
// so add()/remove() can slide and the result type narrows exactly as mongod's getValue does.
type removableSum struct {
	dd           value.DoubleDoubleSum
	decTotal     value.Decimal
	posInf       int
	negInf       int
	nan          int
	doubleCount  int64
	decimalCount int64
	decimalSeen  bool  // a finite decimal has widened the accumulator state to Decimal128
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
		s.decimalCount += int64(q)
		switch {
		case x.IsNaN():
			s.nan += q
		case x.InfSign() == 1:
			s.posInf += q
		case x.InfSign() == -1:
			s.negInf += q
		default:
			if !s.decimalSeen {
				s.decimalSeen = true
				s.decTotal = value.DecimalZero()
			}
			if q < 0 {
				x = value.DecimalNeg(x)
			}
			s.decTotal = value.DecimalAdd(s.decTotal, x)
		}
	}
}

// minLongAsDouble / maxLongAsDouble bracket the int64 range as doubles: -2^63 is exact, +2^63 is the
// first double above LLONG_MAX (window_function_sum.cpp narrowing bounds / summation.h).
const (
	minLongAsDouble = -9223372036854775808.0
	maxLongAsDouble = 9223372036854775808.0
)

// sumValue reads the running total. NaN/±Inf counts decide first, then the finite total is read from
// the Decimal128+DoubleDouble state if any finite decimal has widened the accumulator state, otherwise
// from the DoubleDoubleSummation typed by the widest non-decimal input. When removable is set (the
// bounded-window executor's RemovableSum::getValue) it additionally narrows double/decimal→integral when
// no real double or decimal remains; the non-removable executor's AccumulatorSum does NOT, so an
// unbounded-window long sum stays NumberLong.
func (s *removableSum) sumValue(removable bool) value.Value {
	if s.nan > 0 {
		if s.decimalCount > 0 {
			return value.DecimalNaN()
		}
		return value.Double(math.NaN())
	}
	if s.posInf > 0 && s.negInf > 0 {
		if s.decimalCount > 0 {
			return value.DecimalNaN()
		}
		return value.Double(math.NaN())
	}
	if s.posInf > 0 {
		if s.decimalCount > 0 {
			return value.DecimalInf(1)
		}
		return value.Double(math.Inf(1))
	}
	if s.negInf > 0 {
		if s.decimalCount > 0 {
			return value.DecimalInf(-1)
		}
		return value.Double(math.Inf(-1))
	}
	if s.decimalSeen {
		dec := value.DecimalAdd(s.decTotal, s.dd.GetDecimal())
		if s.decimalCount > 0 {
			return dec
		}
		if s.doubleCount > 0 {
			return value.Double(value.CoerceToDouble(dec))
		}
		if l, ok := dec.Int64RoundTiesToEven(); ok {
			return value.IntOrLong(l)
		}
		return value.Double(value.CoerceToDouble(dec))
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
	// The NON-removable executor (a left-unbounded window) divides the non-decimal DoubleDoubleSummation's
	// getDouble (= _sum) by the count — mongod's AccumulatorAvg::getValue — NOT the getLong-narrowed integer
	// that the removable WindowFunctionAvg path (RemovableSum::getValue) produces. They differ when the
	// compensation addend would round the integer across a boundary (e.g. a left-unbounded $avg of
	// {int64Max, int64Min}: _sum=0/_addend=-1, so getLong → -1 but getDouble → 0, giving 0/2 = 0 not -0.5).
	if !removable {
		switch sum.(type) {
		case value.Int32, value.Int64:
			return value.Double(s.dd.GetDouble() / float64(s.count))
		}
	}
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
	case value.Decimal:
		if x.IsNaN() || x.InfSign() != 0 {
			return sum
		}
		return value.DecimalDivInt(x, s.count)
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
