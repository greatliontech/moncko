package command

import (
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func writeReply(n int, writeErrors bson.A) bson.D {
	reply := bson.D{{Key: "n", Value: int32(n)}}
	return appendWriteOutcome(reply, writeErrors)
}

func updateWriteReply(n, nModified int, upserted, writeErrors bson.A) bson.D {
	reply := bson.D{{Key: "n", Value: int32(n)}, {Key: "nModified", Value: int32(nModified)}}
	if len(upserted) > 0 {
		reply = append(reply, bson.E{Key: "upserted", Value: upserted})
	}
	return appendWriteOutcome(reply, writeErrors)
}

func appendWriteOutcome(reply bson.D, writeErrors bson.A) bson.D {
	if len(writeErrors) > 0 {
		reply = append(reply, bson.E{Key: "writeErrors", Value: writeErrors})
	}
	return append(reply, bson.E{Key: "ok", Value: float64(1)})
}

func storeWriteErrors(errs []store.WriteError) bson.A {
	if len(errs) == 0 {
		return nil
	}
	out := make(bson.A, 0, len(errs))
	for _, err := range errs {
		out = appendWriteError(out, err.Index, err.Err)
	}
	return out
}

func appendWriteError(dst bson.A, index int, err *mongoerr.CommandError) bson.A {
	return append(dst, writeErrorDoc(index, err))
}

func writeErrorDoc(index int, err *mongoerr.CommandError) bson.D {
	return bson.D{
		{Key: "index", Value: int32(index)},
		{Key: "code", Value: int32(err.Code)},
		{Key: "errmsg", Value: err.Message},
	}
}

func upsertedDoc(index int, id bson.RawValue) bson.D {
	return bson.D{{Key: "index", Value: int32(index)}, {Key: "_id", Value: id}}
}
