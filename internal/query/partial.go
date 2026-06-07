package query

import (
	"github.com/greatliontech/moncko/internal/mongoerr"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// partialFilterMaxDepth is mongo's internalPartialFilterExpressionMaxDepth server parameter
// (query_knobs.idl, r8.0.23 default 4): a partialFilterExpression node at depth d is rejected when
// (d+1) > partialFilterMaxDepth.
const partialFilterMaxDepth = 4

// CheckPartialIndexFilter reports whether a filter is legal as a createIndexes
// partialFilterExpression, a faithful port of MongoDB r8.0.23 index_catalog_impl.cpp
// `_checkValidFilterExpressions`. Two things are validated, both yielding CannotCreateIndex (67) —
// the message is non-contractual, the code is the contract proven against the live oracle
// (architecture §1):
//
//   - operator set (checkPartial, over the parsed tree): only $and/$or of permitted sub-expressions
//     (NOT $nor), the comparisons $eq/$lt/$lte/$gt/$gte (incl. implicit equality), $in (NOT $nin),
//     $exists:true (NOT $exists:false, which mongo parses to NOT(exists)), and $type. Everything else
//     — $ne, $nin, $not, $nor, $regex, $size, $mod, $bits*, $all, $elemMatch, $expr — is rejected.
//   - depth (checkPartialDepth, over the raw bytes): mongo rejects a partialFilterExpression nested
//     deeper than partialFilterMaxDepth $and/$or levels.
//
// Geometry operators ($geoWithin/$near/…) are accepted by mongo in a partial filter, but moncko does
// not implement geo at all: query.Parse loud-fails them before they reach this walker, so they remain
// unimplemented (115), consistent with moncko's geo posture everywhere else.
//
// `m` is the parsed form of `filter` (the caller already parsed it to build the membership matcher);
// passing both avoids a second parse. Order is immaterial: mongo returns CannotCreateIndex for either
// failure, so the depth and operator checks share one code.
func CheckPartialIndexFilter(m MatchExpr, filter bson.Raw) error {
	if err := checkPartial(m); err != nil {
		return err
	}
	return checkPartialDepth(filter, 0)
}

func checkPartial(m MatchExpr) error {
	switch n := m.(type) {
	case *comparison:
		// op is always one of opEQ/opLT/opLTE/opGT/opGTE — $ne is parsed as a notNode, never a
		// comparison — so every comparison node is permitted.
		return nil
	case *inNode:
		if n.negate { // $nin
			return partialUnsupported()
		}
		return nil
	case *existsNode:
		if !n.want { // {$exists:false} is NOT(exists) in mongo → not in the permitted set
			return partialUnsupported()
		}
		return nil
	case *typeNode:
		return nil
	case *logical:
		if n.kind == kindNor { // $nor
			return partialUnsupported()
		}
		for _, c := range n.children {
			if err := checkPartial(c); err != nil {
				return err
			}
		}
		return nil
	default:
		// notNode ($not/$ne), sizeNode, modNode, bitsNode, regexNode, allNode, elemMatch*,
		// exprMatch ($expr), pathLeaf — none permitted in a partial index filter.
		return partialUnsupported()
	}
}

// checkPartialDepth mirrors the depth half of mongo's _checkValidFilterExpressions on the RAW filter,
// reconstructing mongo's parse tree (expression_parser.cpp `parse`): a document's implicit $and is
// unwrapped when it has exactly one child (line 465-466), each operator of a multi-operator field is
// a SEPARATE child of that $and (parseSub adds each to the enclosing AND), and $and/$or are nesting
// levels whose array elements parse one level deeper. `level` is the depth at which obj's resulting
// node is placed.
//
// Operating on the raw bytes — not query's parsed tree — is load-bearing: query nests a
// multi-operator field in its own sub-$and (e.g. {a:{$gt,$lt}} beside a sibling), which mongo
// flattens into the enclosing AND, so a parsed-tree walk would over-count depth and reject filters
// mongo accepts. This runs after checkPartial, so only the permitted operators are present (no
// $regex/$options pairing, no $not), and each operator element counts as exactly one child.
func checkPartialDepth(obj bson.Raw, level int) error {
	elems, err := obj.Elements()
	if err != nil {
		return nil // a malformed filter is already rejected by query.Parse upstream
	}
	// child of the implicit $and; subtrees != nil ⟺ an $and/$or node, holding its array elements.
	type child struct{ subtrees []bson.Raw }
	var children []child
	for _, e := range elems {
		switch k := e.Key(); {
		case k == "$and" || k == "$or":
			arr, _ := e.Value().ArrayOK()
			aelems, _ := bson.Raw(arr).Elements()
			docs := make([]bson.Raw, 0, len(aelems))
			for _, ae := range aelems {
				if d, ok := ae.Value().DocumentOK(); ok {
					docs = append(docs, bson.Raw(d))
				}
			}
			children = append(children, child{subtrees: docs})
		case isOperatorDoc(e.Value()):
			sub, _ := e.Value().DocumentOK()
			ops, _ := bson.Raw(sub).Elements()
			for range ops { // each operator is a separate $and child (mongo parseSub)
				children = append(children, child{})
			}
		default:
			children = append(children, child{}) // equality / pathless leaf
		}
	}

	// place validates one child node sitting at atLevel (and recurses an $and/$or's elements).
	place := func(c child, atLevel int) error {
		if err := checkPartialLevel(atLevel); err != nil {
			return err
		}
		for _, st := range c.subtrees {
			if err := checkPartialDepth(st, atLevel+1); err != nil {
				return err
			}
		}
		return nil
	}

	switch len(children) {
	case 0: // empty $and placed at level (mongo keeps it; numChildren != 1)
		return checkPartialLevel(level)
	case 1: // the implicit $and is unwrapped: the single child takes its place at `level`
		return place(children[0], level)
	default: // $and at `level`; its children one level deeper
		if err := checkPartialLevel(level); err != nil {
			return err
		}
		for _, c := range children {
			if err := place(c, level+1); err != nil {
				return err
			}
		}
		return nil
	}
}

func checkPartialLevel(level int) error {
	if level+1 > partialFilterMaxDepth {
		return mongoerr.New(mongoerr.CodeCannotCreateIndex, "partialFilterExpression depth exceeded")
	}
	return nil
}

func partialUnsupported() error {
	return mongoerr.New(mongoerr.CodeCannotCreateIndex, "unsupported expression in partial index")
}
