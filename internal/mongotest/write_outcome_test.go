package mongotest

import (
	"slices"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

// insertOutcome is the contract-relevant projection of an insert reply: a command-level failure (ok:0)
// with its code, or success (ok:1) with the inserted count and the per-statement write-error codes —
// paralleling deleteOutcome/updateOutcome.
type insertOutcome struct {
	failed   bool
	cmdErr   int32
	n        int32
	errCodes []int32
}

// deleteOutcome is the contract-relevant projection of a delete reply: a command-level failure (ok:0)
// with its code, or success (ok:1) with the deleted count and the per-statement write-error codes.
type deleteOutcome struct {
	failed   bool
	cmdErr   int32
	n        int32
	errCodes []int32
}

// updateOutcome is the contract-relevant projection of an update reply: a command-level failure (ok:0)
// with its code, or success (ok:1) with n/nModified, whether an upsert occurred, and the per-statement
// write-error codes.
type updateOutcome struct {
	failed   bool
	cmdErr   int32
	n, nMod  int32
	upserted bool
	errCodes []int32
}

func writeErrorCodes(raw bson.Raw) []int32 {
	arr, ok := raw.Lookup("writeErrors").ArrayOK()
	if !ok {
		return nil
	}
	elems, _ := bson.Raw(arr).Elements()
	codes := make([]int32, 0, len(elems))
	for _, e := range elems {
		doc, _ := e.Value().DocumentOK()
		if code, ok := bson.Raw(doc).Lookup("code").Int32OK(); ok {
			codes = append(codes, code)
		}
	}
	return codes
}

func writeExceptionCodes(we mongo.WriteException) []int32 {
	codes := writeErrorCodes(we.Raw)
	if len(codes) > 0 {
		return codes
	}
	for _, w := range we.WriteErrors {
		codes = append(codes, int32(w.Code))
	}
	return codes
}

func insertOutcomeFromRaw(raw bson.Raw) insertOutcome {
	out := insertOutcome{errCodes: writeErrorCodes(raw)}
	out.n, _ = raw.Lookup("n").Int32OK()
	return out
}

func deleteOutcomeFromRaw(raw bson.Raw) deleteOutcome {
	out := deleteOutcome{errCodes: writeErrorCodes(raw)}
	out.n, _ = raw.Lookup("n").Int32OK()
	return out
}

func updateOutcomeFromRaw(raw bson.Raw) updateOutcome {
	out := updateOutcome{errCodes: writeErrorCodes(raw)}
	out.n, _ = raw.Lookup("n").Int32OK()
	out.nMod, _ = raw.Lookup("nModified").Int32OK()
	_, out.upserted = raw.Lookup("upserted").ArrayOK()
	return out
}

func TestWriteOutcomeFromRawKeepsCountsWithWriteErrors(t *testing.T) {
	raw, err := bson.Marshal(bson.D{
		{Key: "ok", Value: 1.0},
		{Key: "n", Value: int32(2)},
		{Key: "nModified", Value: int32(1)},
		{Key: "writeErrors", Value: bson.A{bson.D{{Key: "index", Value: int32(2)}, {Key: "code", Value: int32(11000)}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := insertOutcomeFromRaw(raw); got.n != 2 || !slices.Equal(got.errCodes, []int32{11000}) {
		t.Fatalf("insertOutcomeFromRaw = %+v, want n=2 errCodes=[11000]", got)
	}
	if got := deleteOutcomeFromRaw(raw); got.n != 2 || !slices.Equal(got.errCodes, []int32{11000}) {
		t.Fatalf("deleteOutcomeFromRaw = %+v, want n=2 errCodes=[11000]", got)
	}
	if got := updateOutcomeFromRaw(raw); got.n != 2 || got.nMod != 1 || !slices.Equal(got.errCodes, []int32{11000}) {
		t.Fatalf("updateOutcomeFromRaw = %+v, want n=2 nMod=1 errCodes=[11000]", got)
	}
}
