package command

import (
	"sort"
	"strings"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/query"
	"github.com/greatliontech/moncko/internal/value"
	"github.com/greatliontech/moncko/internal/wire"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// distinct implements the distinct command: the distinct values of `key` across the documents matching
// the optional query. It expands arrays along the key path (a leaf array contributes its elements, not
// the array itself — dps::extractAllElementsAlongPath with expandArrayOnTrailingField), deduplicates by
// value equality (so the integer 1 and the double 1.0 collapse to one value), and returns the values in
// canonical order — mongod collects into a BSONElementSet whose iteration order is the canonical BSON
// sort order (value.Compare). An absent key path contributes nothing; an explicit null contributes null.
// The matcher is parsed eagerly (parse is validation): a malformed query errors before any document is
// examined. collation is result-relevant and not yet honored → loud-unimplemented; hint only selects a
// plan, so it is validated (a hint to no existing index is BadValue) and then ignored.
func (d *Dispatcher) distinct(req *wire.Request) (bson.D, error) {
	key, ok := req.Body.Lookup("key").StringValueOK()
	if !ok {
		if present(req.Body, "key") {
			return nil, mongoerr.New(mongoerr.CodeTypeMismatch, "\"key\" had the wrong type. Expected string")
		}
		return nil, mongoerr.New(mongoerr.CodeIDLFailedToParse, "BSON field 'distinct.key' is missing but a required field")
	}
	matcher, err := query.Parse(subDoc(req.Body, "query"))
	if err != nil {
		return nil, err
	}
	if present(req.Body, "collation") {
		return nil, mongoerr.Unimplemented("distinct option collation")
	}
	ns := nsOf(req.Body, req.Command)
	if ce := d.validateHint(ns, req.Body.Lookup("hint")); ce != nil {
		return nil, ce
	}
	matched, err := d.match(ns, matcher)
	if err != nil {
		return nil, err
	}
	path := strings.Split(key, ".")
	var vals []value.Value
	for _, raw := range matched {
		doc, derr := value.FromRaw(raw)
		if derr != nil {
			return nil, mongoerr.Internal("decode stored document: " + derr.Error())
		}
		distinctCollect(doc, path, &vals)
	}
	// Deduplicate by value equality (first-seen representation kept, as a BSONElementSet keeps the first
	// insert among equal elements), then sort canonically to mirror the set's iteration order.
	var uniq []value.Value
	for _, v := range vals {
		seen := false
		for _, u := range uniq {
			if value.Compare(v, u) == 0 {
				seen = true
				break
			}
		}
		if !seen {
			uniq = append(uniq, v)
		}
	}
	sort.SliceStable(uniq, func(i, j int) bool { return value.Compare(uniq[i], uniq[j]) < 0 })

	// Emit the values array by wrapping it in a document and extracting the encoded array RawValue.
	wrap := value.NewDocument()
	wrap.Set("values", value.Array(uniq))
	raw, err := wrap.ToRaw()
	if err != nil {
		return nil, mongoerr.Internal("encode distinct values: " + err.Error())
	}
	return bson.D{
		{Key: "values", Value: raw.Lookup("values")},
		{Key: "ok", Value: float64(1)},
	}, nil
}

// distinctCollect mirrors mongod's dps::_extractAllElementsAlongPath (expandArrayOnTrailingField=true):
// it walks the dotted path, descending objects and mapping the remaining path over the elements of a
// non-leaf array, and at the leaf appends the field value — expanding a leaf array into its elements
// (one level) — while contributing nothing for an absent path. Numeric array-index path components are
// not handled (the matcher does not support them either, and the distinct generator avoids them); a
// scalar reached mid-path or a non-document at the leaf simply contributes nothing.
func distinctCollect(node value.Value, path []string, out *[]value.Value) {
	if len(path) > 1 {
		doc, ok := node.(*value.Document)
		if !ok {
			return
		}
		fv, ok := doc.Get(path[0])
		if !ok {
			return
		}
		switch child := fv.(type) {
		case *value.Document:
			distinctCollect(child, path[1:], out)
		case value.Array:
			for _, e := range child {
				distinctCollect(e, path[1:], out) // map the rest of the path over array elements
			}
		}
		return
	}
	doc, ok := node.(*value.Document)
	if !ok {
		return
	}
	fv, ok := doc.Get(path[0])
	if !ok {
		return
	}
	if arr, isArr := fv.(value.Array); isArr {
		*out = append(*out, arr...) // expandArrayOnTrailingField: a leaf array contributes its elements
	} else {
		*out = append(*out, fv)
	}
}
