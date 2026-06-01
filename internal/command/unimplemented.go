package command

import (
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/wire"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// This file holds the handlers for commands moncko recognizes but has not yet implemented. Each is a
// real method on *Dispatcher (fully defined), wired into the dispatch table in command.go; its body
// returns the loud CommandNotSupported. Implementing a command means replacing its method body here
// with the real logic (and moving it to its own file, e.g. find.go, as it grows) — the dispatch
// entry never changes.

func (d *Dispatcher) find(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) getMore(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) killCursors(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) count(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) distinct(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) aggregate(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) listCollections(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) listIndexes(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) insert(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) update(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) delete(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) findAndModify(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) bulkWrite(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) create(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) drop(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) dropDatabase(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) createIndexes(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) dropIndexes(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) renameCollection(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) collMod(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) convertToCapped(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) reIndex(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) compact(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) serverStatus(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) hostInfo(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) connectionStatus(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) listDatabases(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) dbStats(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) collStats(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) dataSize(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) explain(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) getParameter(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) getLog(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) whatsMyURI(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) listCommands(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) validate(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) killSessions(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) killAllSessions(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) refreshSessions(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) mapReduce(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) createSearchIndexes(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) dropSearchIndex(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) updateSearchIndex(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}

func (d *Dispatcher) listSearchIndexes(req *wire.Request) (bson.D, error) {
	return nil, mongoerr.CommandNotSupported(req.Command)
}
