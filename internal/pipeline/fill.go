package pipeline

import (
	"strings"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/x/bsonx/bsoncore"
)

// parseFill compiles a $fill stage (document_source_fill.cpp). $fill is pure parse-time SUGAR: mongod's
// document_source_fill::createFromBson desugars it into a $setWindowFields stage (for every 'method'
// output field — locf→{$locf: "$f"}, linear→{$linearFill: "$f"}) followed by an $addFields stage (for
// every 'value' output field — {$ifNull: ["$f", <value>]}), carrying sortBy/partitionBy/partitionByFields
// onto the $setWindowFields. moncko performs the IDENTICAL desugar — it builds the same two spec objects
// and delegates to the existing parseSetWindowFields / parseAddFields, composing their stageFns in the
// same order (SWF first, then $addFields). This is the faithful single-tier collapse: $fill IS its
// desugar, run over moncko's already-oracle-verified window/addFields parsers.
//
// A subtlety preserved from the cpp: the $setWindowFields spec (and hence its sortBy/partitionBy
// validation) is built and parsed ONLY when at least one method field is present (needSWF). A value-only
// $fill therefore ignores sortBy/partitionBy entirely and runs a bare $addFields, exactly as mongod does.
// The 6050204 "at most one of partitionBy/partitionByFields" check, by contrast, fires unconditionally
// during the desugar, before that gate.
func parseFill(pc *pipeCtx, spec bson.RawValue) (stageFn, error) {
	doc, ok := spec.DocumentOK()
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeFailedToParse,
			"The $fill stage specification must be an object, found %s", spec.Type.String())
	}

	// FillSpec (strict IDL): output (object, required), sortBy (object), partitionBy (object|string),
	// partitionByFields (array<string>). A wrong-typed field is TypeMismatch (14), an unknown field 40415,
	// each thrown at first encounter in BSON order; a missing required 'output' is 40414 after the scan.
	var outputRV, sortByRV, partitionByRV bson.RawValue
	var partitionByFields []string
	var haveOutput, haveSortBy, havePartitionBy, havePartitionByFields bool
	elems, _ := bson.Raw(doc).Elements()
	for _, e := range elems {
		switch e.Key() {
		case "output":
			if e.Value().Type != bson.TypeEmbeddedDocument {
				return nil, mongoerr.Newf(mongoerr.CodeTypeMismatch,
					"BSON field '$fill.output' is the wrong type '%s', expected type 'object'", e.Value().Type.String())
			}
			outputRV, haveOutput = e.Value(), true
		case "sortBy":
			if e.Value().Type != bson.TypeEmbeddedDocument {
				return nil, mongoerr.Newf(mongoerr.CodeTypeMismatch,
					"BSON field '$fill.sortBy' is the wrong type '%s', expected type 'object'", e.Value().Type.String())
			}
			sortByRV, haveSortBy = e.Value(), true
		case "partitionBy":
			if t := e.Value().Type; t != bson.TypeEmbeddedDocument && t != bson.TypeString {
				return nil, mongoerr.Newf(mongoerr.CodeTypeMismatch,
					"BSON field '$fill.partitionBy' is the wrong type '%s', expected types '[object, string]'", t.String())
			}
			partitionByRV, havePartitionBy = e.Value(), true
		case "partitionByFields":
			arr, ok := e.Value().ArrayOK()
			if !ok {
				return nil, mongoerr.Newf(mongoerr.CodeTypeMismatch,
					"BSON field '$fill.partitionByFields' is the wrong type '%s', expected type 'array'", e.Value().Type.String())
			}
			aes, _ := bson.Raw(arr).Elements()
			for _, ae := range aes {
				s, ok := ae.Value().StringValueOK()
				if !ok {
					return nil, mongoerr.Newf(mongoerr.CodeTypeMismatch,
						"BSON field '$fill.partitionByFields.%s' is the wrong type '%s', expected type 'string'", ae.Key(), ae.Value().Type.String())
				}
				partitionByFields = append(partitionByFields, s)
			}
			havePartitionByFields = true
		default:
			return nil, mongoerr.Newf(mongoerr.CodeIDLUnknownField, "BSON field '$fill.%s' is an unknown field.", e.Key())
		}
	}
	if !haveOutput {
		return nil, mongoerr.New(mongoerr.CodeIDLFailedToParse, "BSON field 'FillSpec.output' is missing but a required field")
	}

	outElems, _ := bson.Raw(outputRV.Document()).Elements()
	if len(outElems) == 0 {
		return nil, mongoerr.New(mongoerr.CodeFillOutputEmpty, "The output field in '$fill' must contain an object with at least one element")
	}

	// Build the $setWindowFields output sub-document (method fields) and the $addFields document (value
	// fields) in one pass over the output spec, mirroring createFromBson's loop.
	var swfOutIdx int32
	var swfOut []byte
	swfOutIdx, swfOut = bsoncore.AppendDocumentStart(nil)
	var addIdx int32
	var addDoc []byte
	addIdx, addDoc = bsoncore.AppendDocumentStart(nil)
	var needSWF, haveAddFields bool

	for _, oe := range outElems {
		fieldName := oe.Key()
		if oe.Value().Type != bson.TypeEmbeddedDocument {
			return nil, mongoerr.New(mongoerr.CodeFillOutputSpecObject, "Each fill output specification must be an object with exactly one field")
		}
		// FillOutputSpec (strict IDL): method (string), value (any), both optional.
		var method string
		var valueRV bson.RawValue
		var haveMethod, haveValue bool
		fes, _ := bson.Raw(oe.Value().Document()).Elements()
		for _, fe := range fes {
			switch fe.Key() {
			case "method":
				s, ok := fe.Value().StringValueOK()
				if !ok {
					return nil, mongoerr.Newf(mongoerr.CodeTypeMismatch,
						"BSON field '$fill.method' is the wrong type '%s', expected type 'string'", fe.Value().Type.String())
				}
				method, haveMethod = s, true
			case "value":
				valueRV, haveValue = fe.Value(), true
			default:
				return nil, mongoerr.Newf(mongoerr.CodeIDLUnknownField, "BSON field '$fill.%s' is an unknown field.", fe.Key())
			}
		}

		if haveMethod {
			if haveValue {
				return nil, mongoerr.New(mongoerr.CodeFillBothMethodValue,
					"Each fill output specification must have exactly one of 'method' or 'value' fields, not both")
			}
			var fullMethod string
			switch method {
			case "locf":
				fullMethod = "$locf"
			case "linear":
				fullMethod = "$linearFill"
			default:
				return nil, mongoerr.New(mongoerr.CodeFillBadMethod, "Method must be either locf or linear")
			}
			// {<fieldName>: {<fullMethod>: "$<fieldName>"}}
			var mIdx int32
			var m []byte
			mIdx, m = bsoncore.AppendDocumentStart(nil)
			m = bsoncore.AppendStringElement(m, fullMethod, "$"+fieldName)
			m, _ = bsoncore.AppendDocumentEnd(m, mIdx)
			swfOut = bsoncore.AppendDocumentElement(swfOut, fieldName, m)
			needSWF = true
		}
		if haveValue {
			// {<fieldName>: {$ifNull: ["$<fieldName>", <value>]}}
			var ifIdx int32
			var ifDoc []byte
			ifIdx, ifDoc = bsoncore.AppendDocumentStart(nil)
			var arrIdx int32
			arrIdx, ifDoc = bsoncore.AppendArrayElementStart(ifDoc, "$ifNull")
			ifDoc = bsoncore.AppendStringElement(ifDoc, "0", "$"+fieldName)
			ifDoc = bsoncore.AppendValueElement(ifDoc, "1", coreValue(valueRV))
			ifDoc, _ = bsoncore.AppendArrayEnd(ifDoc, arrIdx)
			ifDoc, _ = bsoncore.AppendDocumentEnd(ifDoc, ifIdx)
			addDoc = bsoncore.AppendDocumentElement(addDoc, fieldName, ifDoc)
			haveAddFields = true
		}
	}
	swfOut, _ = bsoncore.AppendDocumentEnd(swfOut, swfOutIdx)
	addDoc, _ = bsoncore.AppendDocumentEnd(addDoc, addIdx)

	// 6050204 fires unconditionally (before the needSWF gate): at most one partition spec.
	if havePartitionBy && havePartitionByFields {
		return nil, mongoerr.New(mongoerr.CodeFillBothPartition,
			"Maximum one of 'partitionBy' and 'partitionByFields can be specified in '$fill'")
	}

	var swfStage, addStage stageFn
	if needSWF {
		var swfIdx int32
		var swfDoc []byte
		swfIdx, swfDoc = bsoncore.AppendDocumentStart(nil)
		swfDoc = bsoncore.AppendDocumentElement(swfDoc, "output", swfOut)
		if haveSortBy {
			swfDoc = bsoncore.AppendValueElement(swfDoc, "sortBy", coreValue(sortByRV))
		}
		if havePartitionBy {
			swfDoc = bsoncore.AppendValueElement(swfDoc, "partitionBy", coreValue(partitionByRV))
		}
		if havePartitionByFields {
			swfDoc = bsoncore.AppendDocumentElement(swfDoc, "partitionBy", fillPartitionByFieldsObj(partitionByFields))
		}
		swfDoc, _ = bsoncore.AppendDocumentEnd(swfDoc, swfIdx)
		st, err := parseSetWindowFields(bson.RawValue{Type: bson.TypeEmbeddedDocument, Value: swfDoc}, pc.vars)
		if err != nil {
			return nil, err
		}
		swfStage = st
	}
	if haveAddFields {
		exec, err := parseAddFields(bson.Raw(addDoc), pc.vars)
		if err != nil {
			return nil, err
		}
		addStage = exec.stage
	}

	return func(docs []bson.Raw) ([]bson.Raw, error) {
		var err error
		if swfStage != nil {
			if docs, err = swfStage(docs); err != nil {
				return nil, err
			}
		}
		if addStage != nil {
			if docs, err = addStage(docs); err != nil {
				return nil, err
			}
		}
		return docs, nil
	}, nil
}

// coreValue adapts a bson.RawValue to a bsoncore.Value, copying its bytes verbatim — the moncko analogue
// of mongod embedding a BSONElement's value into the desugared spec.
func coreValue(rv bson.RawValue) bsoncore.Value {
	return bsoncore.Value{Type: bsoncore.Type(rv.Type), Data: rv.Value}
}

// fillPartitionByFieldsObj builds the partitionBy object expression that mongod's createFromBson produces
// from partitionByFields: for each field f it runs MutableDocument::setNestedField(f, "$"+f), which treats
// f as a dotted FieldPath (so "a.b" nests as {a: {b: "$a.b"}}) and, per its contract, creates/REPLACES any
// intermediate that is not already a document — so a later path overwrites an earlier conflicting one
// (last write along a path wins). The resulting object is parsed as an object-literal expression by the
// $setWindowFields partitionBy parser.
func fillPartitionByFieldsObj(fields []string) []byte {
	root := &fillPartNode{kids: map[string]*fillPartNode{}}
	for _, f := range fields {
		root.set(strings.Split(f, "."), f)
	}
	idx, b := bsoncore.AppendDocumentStart(nil)
	b = root.append(b)
	b, _ = bsoncore.AppendDocumentEnd(b, idx)
	return b
}

// fillPartNode is one node of the partitionBy tree built by fillPartitionByFieldsObj: either a leaf
// carrying the "$"+fullField reference, or a branch with ordered child paths.
type fillPartNode struct {
	isLeaf bool
	leaf   string // the full dotted field; the emitted value is "$" + leaf
	order  []string
	kids   map[string]*fillPartNode
}

// set inserts the path → "$"+full reference, replicating setNestedField: descending through a leaf turns
// it into a branch (discarding the prior value), and writing a leaf where a branch was discards the
// subtree — last write along the path wins.
func (n *fillPartNode) set(path []string, full string) {
	if len(path) == 0 {
		return
	}
	cur := n
	for _, comp := range path[:len(path)-1] {
		child, ok := cur.kids[comp]
		if !ok {
			child = &fillPartNode{kids: map[string]*fillPartNode{}}
			cur.kids[comp] = child
			cur.order = append(cur.order, comp)
		} else if child.isLeaf { // descend through a former leaf → it becomes a branch
			child.isLeaf, child.leaf = false, ""
			child.kids = map[string]*fillPartNode{}
		}
		cur = child
	}
	last := path[len(path)-1]
	child, ok := cur.kids[last]
	if !ok {
		child = &fillPartNode{kids: map[string]*fillPartNode{}}
		cur.kids[last] = child
		cur.order = append(cur.order, last)
	}
	child.isLeaf, child.leaf = true, full // writing a leaf discards any prior subtree
	child.kids, child.order = nil, nil
}

func (n *fillPartNode) append(dst []byte) []byte {
	for _, k := range n.order {
		c := n.kids[k]
		if c.isLeaf {
			dst = bsoncore.AppendStringElement(dst, k, "$"+c.leaf)
			continue
		}
		var idx int32
		idx, dst = bsoncore.AppendDocumentElementStart(dst, k)
		dst = c.append(dst)
		dst, _ = bsoncore.AppendDocumentEnd(dst, idx)
	}
	return dst
}
