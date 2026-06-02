package command

import (
	"math"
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
	id   expr.Expr
	accs []groupAcc
}

type groupAcc struct {
	name string
	kind accumKind
	arg  expr.Expr // the accumulator argument expression; nil for $count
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
)

// accKinds maps an implemented accumulator name to its kind. knownAccs additionally names the real
// v8.0 accumulators moncko recognises but has not implemented (loud-failed as CommandNotSupported,
// distinct from mongod's 15952 for an unknown operator).
var accKinds = map[string]accumKind{
	"$sum": accSum, "$avg": accAvg, "$min": accMin, "$max": accMax,
	"$first": accFirst, "$last": accLast, "$push": accPush, "$count": accCount,
	"$addToSet": accAddToSet, "$mergeObjects": accMergeObjects,
}

var knownAccs = map[string]bool{
	"$stdDevPop": true, "$stdDevSamp": true,
	"$top": true, "$topN": true, "$bottom": true, "$bottomN": true, "$firstN": true,
	"$lastN": true, "$minN": true, "$maxN": true, "$median": true, "$percentile": true,
	"$accumulator": true, "$concatArrays": true, "$setUnion": true,
}

// parseGroup compiles a $group spec: a required _id group-key expression plus zero or more
// accumulator statements. Parse is validation (15947/15948/15955/17390 and the accumulator codes
// 40234/40235/40236/40237/40238/15952), and computed-field constant errors surface here via expr's
// parse-time Optimize.
func parseGroup(spec bson.Raw) (*groupExec, error) {
	elems, err := spec.Elements()
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed $group specification")
	}
	g := &groupExec{}
	for _, e := range elems {
		if e.Key() == "_id" {
			if g.id != nil {
				return nil, mongoerr.New(mongoerr.CodeGroupIdOnce, "a group's _id may only be specified once")
			}
			id, err := parseGroupID(e.Value())
			if err != nil {
				return nil, err
			}
			g.id = id
			continue
		}
		acc, err := parseAccStatement(e.Key(), e.Value())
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
func parseGroupID(rv bson.RawValue) (expr.Expr, error) {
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
	return expr.Parse(rv)
}

func isNumberOrBool(v value.Value) bool {
	if _, ok := v.(value.Bool); ok {
		return true
	}
	return value.IsNumeric(v)
}

// parseAccStatement parses one accumulator field {<field>: {<$acc>: <arg>}}
// (AccumulationStatement::parseAccumulationStatement).
func parseAccStatement(field string, val bson.RawValue) (groupAcc, error) {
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
	if argRV.Type == bson.TypeArray {
		return groupAcc{}, mongoerr.Newf(mongoerr.CodeAccUnary, "The %s accumulator is a unary operator", accName)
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
	arg, err := expr.Parse(argRV)
	if err != nil {
		return groupAcc{}, err
	}
	return groupAcc{name: field, kind: kind, arg: arg}, nil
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
		ctx := &expr.EvalCtx{Root: doc}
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
			gr = &group{key: key, accs: make([]accumulator, len(g.accs))}
			for i, a := range g.accs {
				gr.accs[i] = newAccumulator(a.kind)
			}
			groups = append(groups, gr)
		}
		for i, a := range g.accs {
			if a.kind == accCount {
				_ = gr.accs[i].add(value.Missing{}) // count ignores its argument
				continue
			}
			av, err := a.arg.Eval(ctx)
			if err != nil {
				return nil, err
			}
			if err := gr.accs[i].add(av); err != nil {
				return nil, err
			}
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
	default:
		return &sumAcc{}
	}
}

// sumAcc sums the numeric inputs (non-numeric ignored), with int→long→double widening
// (value.AddNumeric == AddState); an empty sum is Int32(0). Double/decimal inputs are excluded from
// the differential — byte-exact double/decimal summation needs mongo's DoubleDoubleSummation /
// decimal accumulation (docs/issues/group-sum-double-summation.md).
type sumAcc struct{ nums []value.Value }

func (a *sumAcc) add(v value.Value) error {
	if value.IsNumeric(v) {
		a.nums = append(a.nums, v)
	}
	return nil
}
func (a *sumAcc) result() value.Value { return value.AddNumeric(a.nums) }

// avgAcc averages the numeric inputs (non-numeric ignored); an empty group is null. The result is a
// double = sum/count (mongo's nonDecimalTotal.getDouble()/count for non-decimal inputs).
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
	return value.Double(numToFloat(value.AddNumeric(a.nums)) / float64(a.count))
}

// numToFloat converts an integral/double numeric value to float64. Decimal is part of the deferred
// double/decimal-summation gap and is not reached by the differential.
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
