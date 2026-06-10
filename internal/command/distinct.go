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
// the array itself, as MongoDB 8.0 does when expanding an array on the trailing field), deduplicates by
// value equality (so the integer 1 and the double 1.0 collapse to one value), and returns the values in
// canonical order — MongoDB 8.0 collects the distinct values in canonical BSON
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
	if err := validateDistinctKey(key); err != nil {
		return nil, err
	}
	if err := rejectUnsupportedCommandOptions(req.Body, "distinct"); err != nil {
		return nil, err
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
	// Deduplicate by value equality (first-seen representation kept, as MongoDB 8.0 keeps the first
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

// validateDistinctKey rejects a malformed distinct key, matching MongoDB 8.0: an embedded NUL is rejected
// first (31032), then the key is validated as a FieldPath — an empty string is 40352, a trailing '.' is
// 40353, and an empty component (a leading or doubled '.') is 15998.
func validateDistinctKey(key string) error {
	if strings.IndexByte(key, 0) >= 0 {
		return mongoerr.New(mongoerr.CodeDistinctKeyNullByte, "Key field cannot contain an embedded null byte")
	}
	if key == "" {
		return mongoerr.New(mongoerr.CodeFieldPathEmptyPath, "FieldPath cannot be constructed with empty string")
	}
	if strings.HasSuffix(key, ".") {
		return mongoerr.New(mongoerr.CodeFieldPathEndDot, "FieldPath must not end with a '.'.")
	}
	if strings.HasPrefix(key, ".") || strings.Contains(key, "..") {
		return mongoerr.New(mongoerr.CodeFieldPathEmpty, "FieldPath field names may not be empty strings.")
	}
	if strings.HasPrefix(key, "$") || strings.Contains(key, ".$") {
		return mongoerr.New(mongoerr.CodeFieldPathDollar, "FieldPath field names may not start with '$'.")
	}
	return nil
}

// distinctCollect mirrors MongoDB 8.0's distinct path extraction (expanding an array on the trailing field):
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
		*out = append(*out, arr...) // trailing-field expansion: a leaf array contributes its elements
	} else {
		*out = append(*out, fv)
	}
}
