package command

import (
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/query"
	"github.com/greatliontech/moncko/internal/update"
	"github.com/greatliontech/moncko/internal/value"
	"github.com/greatliontech/moncko/internal/wire"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// findAndModify finds a single document (the sort-first match of query) and atomically removes or
// updates it, replying {lastErrorObject: {n, updatedExisting?, upserted?}, value: <doc|null>, ok}. With
// new:true the post-image is returned (the pre-image otherwise; remove always returns the removed doc).
// Exactly one of `update`/`remove` is required. projection (`fields`), `arrayFilters`, and `collation`
// are result-relevant options moncko cannot yet honor → loud-unimplemented rather than silently ignored.
func (d *Dispatcher) findAndModify(req *wire.Request) (bson.D, error) {
	hasUpdate := present(req.Body, "update")
	remove := boolDefault(req.Body, "remove", false)
	switch {
	case hasUpdate && remove:
		return nil, mongoerr.New(mongoerr.CodeFailedToParse, "Cannot specify both an update and remove=true")
	case !hasUpdate && !remove:
		return nil, mongoerr.New(mongoerr.CodeFailedToParse, "Either an update or remove=true must be specified")
	}
	newImage := boolDefault(req.Body, "new", false)
	upsert := boolDefault(req.Body, "upsert", false)
	if remove && newImage {
		return nil, mongoerr.New(mongoerr.CodeFailedToParse, "Cannot specify both new=true and remove=true; 'remove' always returns the deleted document")
	}
	if remove && upsert {
		return nil, mongoerr.New(mongoerr.CodeFailedToParse, "Cannot specify both upsert=true and remove=true")
	}
	for _, opt := range []string{"fields", "arrayFilters", "collation"} {
		if present(req.Body, opt) {
			return nil, mongoerr.Unimplemented("findAndModify option " + opt)
		}
	}

	qRaw := subDoc(req.Body, "query")
	m, err := query.Parse(qRaw)
	if err != nil {
		return nil, err
	}
	pred := func(raw bson.Raw) (bool, error) {
		doc, derr := value.FromRaw(raw)
		if derr != nil {
			return false, mongoerr.Internal("decode stored document: " + derr.Error())
		}
		return m.Matches(doc, nil)
	}
	var less func(a, b bson.Raw) bool
	var sortCheck func([]bson.Raw) *mongoerr.CommandError
	if sortSpec := subDoc(req.Body, "sort"); sortSpec != nil {
		if less, sortCheck, err = sortLess(sortSpec); err != nil {
			return nil, err
		}
	}

	ns := nsOf(req.Body, req.Command)
	if ce := d.validateHint(ns, req.Body.Lookup("hint")); ce != nil {
		return nil, ce
	}
	var apply func(*value.Document) (bool, error)
	var mkInsert func() (bson.Raw, error)
	if hasUpdate {
		// findAndModify's arrayFilters option is loud-unimplemented above, so no array filters are passed;
		// a $[<id>] in the update then correctly errors (no filter found) and $[] still works. A nil
		// pipeline builder keeps the array form loud-unimplemented here (findAndModify pipeline updates
		// are wired separately from the update command).
		upd, perr := update.Parse(req.Body.Lookup("update"), nil, nil)
		if perr != nil {
			return nil, perr
		}
		apply = func(doc *value.Document) (bool, error) {
			matchedField, mferr := positionalField(upd, m, doc)
			if mferr != nil {
				return false, mferr
			}
			return upd.Apply(doc, false, matchedField)
		}
		mkInsert = func() (bson.Raw, error) {
			// An upsert insert has no matched document, so a positional $ cannot resolve (matchedField "").
			seed := equalitySeed(qRaw)
			if _, e := upd.Apply(seed, true, ""); e != nil {
				return nil, e
			}
			return seed.ToRaw()
		}
	}

	res, cerr := d.store.FindAndModify(ns, pred, less, sortCheck, remove, apply, newImage, upsert, mkInsert)
	if cerr != nil {
		return nil, cerr
	}

	leo := bson.D{{Key: "n", Value: int32(res.Matched)}}
	if !remove {
		n := res.Matched
		if res.UpsertedID != nil {
			n = 1
		}
		leo = bson.D{{Key: "n", Value: int32(n)}, {Key: "updatedExisting", Value: res.Matched > 0}}
		if res.UpsertedID != nil {
			idrv, err := encodeValue(res.UpsertedID)
			if err != nil {
				return nil, err
			}
			leo = append(leo, bson.E{Key: "upserted", Value: idrv})
		}
	}
	var valueField any // BSON null when there is no affected document
	if res.Value != nil {
		valueField = res.Value
	}
	return bson.D{
		{Key: "lastErrorObject", Value: leo},
		{Key: "value", Value: valueField},
		{Key: "ok", Value: float64(1)},
	}, nil
}
