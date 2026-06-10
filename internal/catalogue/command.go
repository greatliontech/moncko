package catalogue

import (
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/surface"
)

// Commands returns the data-only command spine: every recognized command (lower-cased wire name) and its
// command-atom guarantee rows (reply parity, lenient fail-loud, and the strict "unknown top-level field" /
// "missing collection" errorCode rows). internal/command binds handlers against this with surface.Bind;
// internal/conformance attaches evidence to the same rows. The option/nested/index rows are NOT here — they
// derive from each command's CommandMeta (CommandOptionGuarantees, docs/design/surface.md §13).
func Commands() surface.FamilyCatalogue {
	return surface.NewFamilyCatalogue(surface.FamilyCommand, unknownCommand, unimplementedCommand, commandDecls())
}

// unknownCommand / unimplementedCommand are the family routing rules. internal/command dispatches via the
// three-way Bound guard (preserving the original-case command name in the error), so these are not on its
// hot path; they keep the catalogue self-consistent for any caller that does route through Dispatch.
func unknownCommand(name string) error       { return mongoerr.CommandNotFound(name) }
func unimplementedCommand(name string) error { return mongoerr.CommandNotSupported(name) }

func commandAtom(wire string, guarantees ...surface.Guarantee) surface.AtomDecl {
	return surface.AtomDecl{Atom: surface.Atom{Family: surface.FamilyCommand, Name: wire}, Guarantees: guarantees}
}

func commandDecls() []surface.AtomDecl {
	return []surface.AtomDecl{
		// handshake / diagnostic
		commandAtom("hello", lenientOutcome()),
		commandAtom("ismaster", lenientOutcome()),
		commandAtom("ping", commandErrorCode("unknown top-level field")),
		commandAtom("endsessions", commandDifferential("ok reply", surface.CompareLogicalOrdered, surface.PlacementCommandReply)),
		commandAtom("buildinfo", commandDifferential("version reporting", surface.CompareLogicalOrdered, surface.PlacementCommandReply)),

		// reads + cursors
		commandAtom("find", commandErrorCode("unknown top-level field")),
		commandAtom("getmore", commandDifferential("cursor batch", surface.CompareByteExact, surface.PlacementCursorReply)),
		commandAtom("killcursors", commandDifferential("kill reply", surface.CompareLogicalOrdered, surface.PlacementCommandReply)),
		commandAtom("count", commandErrorCode("unknown top-level field")),
		commandAtom("distinct", commandErrorCode("unknown top-level field")),
		commandAtom("aggregate", commandDifferential("pipeline results", surface.CompareByteExact, surface.PlacementCursorReply)),
		commandAtom("listcollections", listCollectionsReply()),
		commandAtom("listindexes", commandErrorCode("missing collection")),

		// writes
		commandAtom("insert", commandErrorCode("unknown top-level field")),
		commandAtom("update", commandDifferential("write result", surface.CompareLogicalOrdered, surface.PlacementCommandReply)),
		commandAtom("delete", commandErrorCode("unknown top-level field")),
		commandAtom("findandmodify", commandDifferential("modify result", surface.CompareLogicalOrdered, surface.PlacementCommandReply)),
		commandAtom("bulkwrite", commandDifferential("bulk write result", surface.CompareLogicalOrdered, surface.PlacementCursorReply)),

		// DDL
		commandAtom("create", createReply(), commandErrorCode("unknown top-level field")),
		commandAtom("drop", dropReply(), commandErrorCode("unknown top-level field")),
		commandAtom("dropdatabase", dropDatabaseOutcome()),
		commandAtom("createindexes", commandDifferential("index reply", surface.CompareLogicalOrdered, surface.PlacementCommandReply)),
		commandAtom("dropindexes", commandErrorCode("missing collection")),
		commandAtom("renamecollection", renameReply()),
		commandAtom("collmod", commandFailLoud("collMod", "recognized collection command")),
		commandAtom("converttocapped", commandFailLoud("convertToCapped", "recognized collection command")),
		commandAtom("reindex", commandFailLoud("reIndex", "recognized collection command")),
		commandAtom("compact", commandFailLoud("compact", "recognized collection command")),

		// diagnostic / admin
		commandAtom("serverstatus", commandFailLoud("serverStatus", "recognized command")),
		commandAtom("hostinfo", commandFailLoud("hostInfo", "recognized admin command")),
		commandAtom("connectionstatus", commandFailLoud("connectionStatus", "recognized command")),
		commandAtom("listdatabases", listDatabasesOutcome()),
		commandAtom("dbstats", commandFailLoud("dbStats", "recognized command")),
		commandAtom("collstats", commandFailLoud("collStats", "recognized command")),
		commandAtom("datasize", commandFailLoud("dataSize", "recognized command")),
		commandAtom("explain", commandFailLoud("explain", "find command")),
		commandAtom("getparameter", commandFailLoud("getParameter", "recognized admin command")),
		commandAtom("getlog", commandFailLoud("getLog", "recognized admin command")),
		commandAtom("whatsmyuri", commandFailLoud("whatsmyuri", "recognized admin command")),
		commandAtom("listcommands", commandFailLoud("listCommands", "recognized command")),
		commandAtom("validate", commandFailLoud("validate", "recognized command")),

		// sessions
		commandAtom("killsessions", commandFailLoud("killSessions", "recognized command")),
		commandAtom("killallsessions", commandFailLoud("killAllSessions", "recognized admin command")),
		commandAtom("refreshsessions", commandFailLoud("refreshSessions", "recognized command")),

		// external-engine (JavaScript runtime / Atlas search)
		commandAtom("mapreduce", commandFailLoud("mapReduce", "javascript runtime")),
		commandAtom("createsearchindexes", commandBothReject("createSearchIndexes", "atlas search command")),
		commandAtom("dropsearchindex", commandBothReject("dropSearchIndex", "atlas search command")),
		commandAtom("updatesearchindex", commandBothReject("updateSearchIndex", "atlas search command")),
		commandAtom("listsearchindexes", commandBothReject("listSearchIndexes", "atlas search command")),
	}
}

// CommandMetas returns each command's structured option surface, keyed by lower-cased wire name. A
// command absent from the map (a lenient command with no options) has the zero CommandMeta — empty field
// set, empty unsupported set, no rows. internal/command derives validateFields / rejectUnsupportedCommand-
// Options from these (docs/design/surface.md §13.3). Each meta is validated; a malformed declaration
// panics at construction (CommandMeta.Validate).
func CommandMetas() map[string]surface.CommandMeta {
	out := make(map[string]surface.CommandMeta, len(commandOptionDecls))
	for _, d := range commandOptionDecls {
		out[d.wire] = d.meta
	}
	return out
}

// CommandOptionGuarantees returns every command's derived option/nested/index guarantee rows
// (meta.Rows(display) for each command, keyed under its DISPLAY name) plus the two genuinely irregular
// rows that key to no single option: find.min+max (the min∧max combination) and the standalone text
// index-key row (docs/design/surface.md §13.2).
func CommandOptionGuarantees() []surface.Guarantee {
	var rows []surface.Guarantee
	for _, d := range commandOptionDecls {
		rows = append(rows, d.meta.Rows(d.display)...)
	}
	rows = append(rows,
		failLoudRow(surface.FamilyOption, "find.min+max", "indexed bounds"),
		failLoudRow(surface.FamilyIndexKey, "text", "external text engine"),
	)
	return rows
}

// --- command-atom guarantee constructors (FamilyCommand rows on the AtomDecl) ---
//
// These build from the runner contracts (surface.Row/RowAt): expectation/oracle (and the single-shape
// runners' compare/placement) come from surface.Runners, so a command-atom row cannot drift from its
// runner. The reply/errorCode rows use an empty Atom — their name/family default to the owning command
// AtomDecl (the lower-cased wire name) when declGuarantees collects them.

func lenientOutcome() surface.Guarantee {
	return surface.Row(surface.EvidenceLenientCommandOutcome, surface.Atom{}, "unknown top-level field tolerated")
}

func createReply() surface.Guarantee {
	return surface.Row(surface.EvidenceCreateCommandReply, surface.Atom{}, "target states byte-exact ok reply",
		surface.EvidenceCaseAbsent, surface.EvidenceCaseEmpty, surface.EvidenceCaseWithDocs)
}

func dropReply() surface.Guarantee {
	return surface.Row(surface.EvidenceDropCommandReply, surface.Atom{}, "target states ns/nIndexesWas reply and empty post-state",
		surface.EvidenceCaseAbsent, surface.EvidenceCaseEmpty, surface.EvidenceCaseWithDocs)
}

func dropDatabaseOutcome() surface.Guarantee {
	return surface.Row(surface.EvidenceDropDatabaseOutcome, surface.Atom{}, "database states command outcome and empty seeded collections",
		surface.EvidenceCaseDropDatabaseSingleCollection, surface.EvidenceCaseDropDatabaseMultipleCollections,
		surface.EvidenceCaseDropDatabaseAbsent, surface.EvidenceCaseDropDatabaseRedrop)
}

func listCollectionsReply() surface.Guarantee {
	return surface.Row(surface.EvidenceListCollectionsReply, surface.Atom{}, "full/nameOnly/filter collection name set",
		surface.EvidenceCaseListCollectionsFull, surface.EvidenceCaseListCollectionsNameOnly,
		surface.EvidenceCaseListCollectionsNameFilter, surface.EvidenceCaseListCollectionsNameFilterNoMatch)
}

func listDatabasesOutcome() surface.Guarantee {
	return surface.Row(surface.EvidenceListDatabasesOutcome, surface.Atom{}, "nameOnly/full command outcome and required/absent name membership",
		surface.EvidenceCaseListDatabasesNameOnly, surface.EvidenceCaseListDatabasesFull)
}

func renameReply() surface.Guarantee {
	return surface.Row(surface.EvidenceRenameCommandReply, surface.Atom{}, "state matrix ok/code reply and byte-exact post-state",
		surface.EvidenceCaseRenameStateMatrix)
}

// commandErrorCode is a command-level errorCode row (strict "unknown top-level field" / "missing
// collection") with an empty Atom — its name/family default to the owning command AtomDecl.
func commandErrorCode(region string) surface.Guarantee {
	return surface.Row(surface.EvidenceCommandError, surface.Atom{}, region)
}

// commandFailLoud is a lenient command's command-error fail-loud row, keyed by the command's DISPLAY name
// (e.g. collMod, serverStatus), which differs in case from its wire dispatch name.
func commandFailLoud(display, region string) surface.Guarantee {
	return failLoudRow(surface.FamilyCommand, display, region)
}

// failLoudRow is a command-error fail-loud guarantee (the oracle accepts; moncko returns a loud
// CommandNotSupported). failLoud is multi-placement, so it pins the command-error placement via RowAt —
// distinct from the parse-time/eval-time failLoud rows in catalogue.go / expr.go.
func failLoudRow(family surface.Family, name, region string) surface.Guarantee {
	return surface.RowAt(surface.EvidenceFailLoud, surface.Atom{Family: family, Name: name}, region, surface.CompareOracleOKMonckoUnsupported, surface.PlacementCommandError)
}

// commandBothReject is a recognized command's both-reject row (EvidenceBothReject at command-error
// placement): the oracle rejects the command with its own code and moncko loud-fails (115). Keyed by the
// command's DISPLAY name; distinct from the parse-time bothReject rows for internal expr/query operators.
func commandBothReject(display, region string) surface.Guarantee {
	return surface.RowAt(surface.EvidenceBothReject, surface.Atom{Family: surface.FamilyCommand, Name: display}, region, surface.CompareBothReject, surface.PlacementCommandError)
}

// commandDifferential is an implemented command's reply-parity row (EvidenceCommandDifferential), attributed
// to the broad differential that already exercises its reply (docs/design/surface.md §3.1 thin tier). Empty
// atom → the owning command's wire name. compare is byteExact where the differential byte-compares the reply
// documents (aggregate/getMore) and logicalOrdered where it compares projected outcome fields / shape / a
// value subset (write results, killCursors counts, buildInfo version); placement is cursorReply for the
// cursor-returning commands (aggregate/getMore), commandReply otherwise.
func commandDifferential(region string, compare surface.Compare, placement surface.Placement) surface.Guarantee {
	return surface.RowAt(surface.EvidenceCommandDifferential, surface.Atom{}, region, compare, placement)
}

// --- option declarations (the single source the field set, unsupported list, and option rows derive from) ---

// commandOption holds a command's structured option surface plus the DISPLAY name used as its option-row
// prefix (which may differ in case from the wire dispatch name — findAndModify, getMore, buildInfo,
// createIndexes).
type commandOption struct {
	wire    string
	display string
	meta    surface.CommandMeta
}

func acc(name string) surface.OptionDecl     { return surface.OptionDecl{Name: name} }
func loud(name, r string) surface.OptionDecl { return surface.OptionDecl{Name: name, Loud: r} }
func unimpl(name string) surface.OptionDecl {
	return surface.OptionDecl{Name: name, Unimplemented: true}
}

func errc(region string) surface.OptionContract {
	return surface.OptionContract{Kind: surface.OptionErrorCode, Region: region}
}

func curs(region string) surface.OptionContract {
	return surface.OptionContract{Kind: surface.OptionCursorParity, Region: region}
}

// withContracts builds an own accepted field that carries one or more value-region contracts.
func withContracts(name string, cs ...surface.OptionContract) surface.OptionDecl {
	return surface.OptionDecl{Name: name, Contracts: cs}
}

// commandOptionDecls is every command that has a derivable option surface: every strict command (so its
// field set derives) plus the two lenient commands that value-check maxTimeMS (hello, buildInfo). The
// declarations are validated at package construction below.
var commandOptionDecls = func() []commandOption {
	decls := []commandOption{
		// handshake / diagnostic
		{wire: "ping", display: "ping", meta: surface.CommandMeta{Options: []surface.OptionDecl{
			{Name: "maxTimeMS", Generic: true, Contracts: []surface.OptionContract{errc("non-numeric"), errc("fractional"), errc("int32 overflow")}},
		}}},
		{wire: "hello", display: "hello", meta: surface.CommandMeta{Options: []surface.OptionDecl{
			{Name: "maxTimeMS", Generic: true, Contracts: []surface.OptionContract{errc("negative")}},
		}}},
		{wire: "buildinfo", display: "buildInfo", meta: surface.CommandMeta{Options: []surface.OptionDecl{
			{Name: "maxTimeMS", Generic: true, Contracts: []surface.OptionContract{errc("non-numeric"), errc("fractional"), errc("int32 overflow")}},
		}}},
		{wire: "endsessions", display: "endSessions", meta: surface.CommandMeta{Options: []surface.OptionDecl{
			acc("endSessions"),
		}}},

		// reads + cursors
		{wire: "find", display: "find", meta: surface.CommandMeta{Options: []surface.OptionDecl{
			acc("filter"), acc("projection"), acc("sort"), acc("hint"), acc("querySettings"),
			loud("collation", "simple collation"),
			withContracts("skip", errc("negative")),
			withContracts("limit", errc("negative")),
			withContracts("batchSize", errc("negative"), curs("zero opens empty firstBatch")),
			withContracts("singleBatch", errc("non-bool"), curs("batchSize 1 closes firstBatch")),
			acc("allowDiskUse"),
			loud("min", "indexed bounds"), loud("max", "indexed bounds"),
			loud("returnKey", "metadata projection"), loud("showRecordId", "record id metadata"),
			acc("$queryOptions"),
			unimpl("tailable"),
			acc("oplogReplay"), acc("noCursorTimeout"),
			unimpl("awaitData"),
			acc("allowPartialResults"),
			loud("let", "command variables"),
			acc("term"), acc("readOnce"), acc("allowSpeculativeMajorityRead"), acc("$_requestResumeToken"),
			acc("$_resumeAfter"), acc("readConcern"), acc("$_startAt"), acc("runtimeConstants"),
			acc("collectionUUID"), acc("encryptionInformation"), acc("mirrored"), acc("sampleId"),
			acc("includeQueryStatsMetrics"),
			{Name: "maxTimeMS", Generic: true, Contracts: []surface.OptionContract{errc("negative"), errc("non-numeric")}},
		}}},
		{wire: "getmore", display: "getMore", meta: surface.CommandMeta{Options: []surface.OptionDecl{
			acc("collection"),
			withContracts("batchSize", errc("negative"), curs("zero drains cursor"), curs("positive leaves cursor open")),
			withContracts("maxTimeMS", errc("non-awaitData cursor")),
			acc("term"), acc("lastKnownCommittedOpTime"), acc("includeQueryStatsMetrics"),
		}}},
		{wire: "killcursors", display: "killCursors", meta: surface.CommandMeta{Options: []surface.OptionDecl{
			acc("cursors"),
		}}},
		{wire: "count", display: "count", meta: surface.CommandMeta{Options: []surface.OptionDecl{
			acc("query"), acc("limit"),
			withContracts("skip", errc("negative")),
			withContracts("hint", errc("unknown index")),
			loud("collation", "simple collation"),
			acc("fields"), acc("encryptionInformation"), acc("mirrored"), acc("sampleId"),
		}}},
		{wire: "distinct", display: "distinct", meta: surface.CommandMeta{Options: []surface.OptionDecl{
			acc("key"), acc("query"),
			loud("collation", "simple collation"),
			acc("hint"), acc("querySettings"), acc("mirrored"), acc("sampleId"), acc("includeQueryStatsMetrics"),
		}}},
		{wire: "aggregate", display: "aggregate", meta: surface.CommandMeta{Options: []surface.OptionDecl{
			acc("pipeline"),
			{Name: "cursor", Contracts: []surface.OptionContract{errc("non-document")},
				Group: &surface.OptionGroup{Family: surface.FamilyOption, Path: "", Options: []surface.OptionDecl{
					withContracts("batchSize", errc("negative"), curs("one-doc firstBatch leaves cursor open")),
					withContracts("notAField", errc("unknown field")),
				}}},
			loud("explain", "explain plan"),
			acc("allowDiskUse"), acc("bypassDocumentValidation"), acc("readConcern"),
			loud("collation", "simple collation"),
			withContracts("hint", errc("unknown index")),
			loud("let", "command variables"),
			acc("needsMerge"), acc("fromMongos"), acc("fromRouter"), acc("$queryOptions"),
			acc("collectionUUID"), acc("encryptionInformation"), acc("isMapReduceCommand"),
			acc("requestResumeToken"), acc("useNewUpsert"), acc("includeQueryStatsMetrics"),
		}}},
		{wire: "listcollections", display: "listCollections", meta: surface.CommandMeta{Options: []surface.OptionDecl{
			acc("cursor"), acc("filter"), acc("nameOnly"), acc("authorizedCollections"), acc("includePendingDrops"),
		}}},
		{wire: "listindexes", display: "listIndexes", meta: surface.CommandMeta{Options: []surface.OptionDecl{
			acc("cursor"), acc("includeBuildUUIDs"),
		}}},

		// writes
		{wire: "insert", display: "insert", meta: surface.CommandMeta{Options: []surface.OptionDecl{
			acc("documents"), acc("bypassDocumentValidation"), acc("ordered"), acc("stmtIds"),
			acc("isTimeseriesNamespace"), acc("collectionUUID"), acc("encryptionInformation"), acc("bypassEmptyTsReplacement"),
		}}},
		{wire: "update", display: "update", meta: surface.CommandMeta{Options: []surface.OptionDecl{
			{Name: "updates", Group: &surface.OptionGroup{Family: surface.FamilyNestedOption, Path: "[]", Options: []surface.OptionDecl{
				withContracts("notAField", errc("unknown field")),
				loud("collation", "statement collation"),
				loud("sort", "single-update sort"),
			}}},
			loud("let", "command variables"),
			unimpl("runtimeConstants"),
			acc("bypassDocumentValidation"), acc("ordered"), acc("stmtIds"), acc("isTimeseriesNamespace"),
			acc("collectionUUID"), acc("encryptionInformation"), acc("bypassEmptyTsReplacement"),
		}}},
		{wire: "delete", display: "delete", meta: surface.CommandMeta{Options: []surface.OptionDecl{
			{Name: "deletes", Group: &surface.OptionGroup{Family: surface.FamilyNestedOption, Path: "[]", Options: []surface.OptionDecl{
				withContracts("notAField", errc("unknown field")),
				loud("collation", "statement collation"),
			}}},
			loud("let", "command variables"),
			unimpl("runtimeConstants"),
			acc("bypassDocumentValidation"), acc("ordered"), acc("stmtIds"), acc("isTimeseriesNamespace"),
			acc("collectionUUID"), acc("encryptionInformation"), acc("bypassEmptyTsReplacement"),
		}}},
		{wire: "findandmodify", display: "findAndModify", meta: surface.CommandMeta{Options: []surface.OptionDecl{
			acc("query"), acc("sort"), acc("remove"), acc("update"), acc("new"), acc("upsert"),
			loud("fields", "projection"),
			loud("arrayFilters", "array filters"),
			acc("bypassDocumentValidation"),
			loud("collation", "simple collation"),
			withContracts("hint", errc("unknown index")),
			loud("let", "command variables"),
			unimpl("runtimeConstants"),
			acc("encryptionInformation"), acc("sampleId"), acc("bypassEmptyTsReplacement"), acc("stmtId"), acc("collectionUUID"),
		}}},
		// bulkWrite's IDL is strict; its top-level field set (mongo r8.0.23 src/mongo/db/commands/bulk_write.idl
		// BulkWriteCommandRequest) is declared so an unknown top-level field loud-fails (IDLUnknownField) as the
		// oracle does. let is loud-failed like the sibling write commands (the per-op structure is validated in
		// the handler's parseBulkOps).
		{wire: "bulkwrite", display: "bulkWrite", meta: surface.CommandMeta{Options: []surface.OptionDecl{
			acc("ops"), acc("nsInfo"), acc("cursor"), acc("bypassDocumentValidation"), acc("ordered"),
			acc("stmtId"), acc("stmtIds"), acc("errorsOnly"), acc("bypassEmptyTsReplacement"),
			loud("let", "command variables"),
		}}},

		// DDL
		// create declares the COMPLETE set of collection-defining options of the pinned oracle (mongo
		// r8.0.23 src/mongo/db/commands/create.idl) so any present option loud-fails rather than being
		// silently ignored; re-verify this list when the oracle digest bumps. Three are proven opted-partial
		// (capped/validator/collation carry a fail-loud row); the rest are unimplemented-backlog. note is
		// accepted-and-ignored (mongod ignores it too — parity).
		{wire: "create", display: "create", meta: surface.CommandMeta{Options: []surface.OptionDecl{
			acc("note"),
			loud("capped", "collection option"),
			unimpl("autoIndexId"), unimpl("idIndex"), unimpl("size"), unimpl("max"), unimpl("storageEngine"),
			loud("validator", "collection option"),
			unimpl("validationLevel"), unimpl("validationAction"), unimpl("indexOptionDefaults"), unimpl("viewOn"), unimpl("pipeline"),
			loud("collation", "collection option"),
			unimpl("changeStreamPreAndPostImages"), unimpl("timeseries"), unimpl("clusteredIndex"), unimpl("recordIdsReplicated"),
			unimpl("expireAfterSeconds"), unimpl("encryptedFields"), unimpl("temp"), unimpl("flags"),
		}}},
		{wire: "drop", display: "drop", meta: surface.CommandMeta{Options: []surface.OptionDecl{
			acc("collectionUUID"),
		}}},
		{wire: "dropdatabase", display: "dropDatabase", meta: surface.CommandMeta{}},
		{wire: "createindexes", display: "createIndexes", meta: surface.CommandMeta{Options: []surface.OptionDecl{
			{Name: "indexes", Group: &surface.OptionGroup{Family: surface.FamilyIndexOption, Path: "[]", Options: []surface.OptionDecl{
				{Name: "key", Contracts: []surface.OptionContract{
					errc("missing"),
					{Kind: surface.OptionErrorCode, Region: "empty key pattern", Family: surface.FamilyIndexKey},
				}},
				withContracts("name", errc("missing")),
				loud("sparse", "index option"),
				// partialFilterExpression is implemented (the store enforces partial uniqueness over the
				// filter-matching subset). Two rejection regions loud-fail with CannotCreateIndex: a filter
				// using operators or nesting MongoDB forbids in a partial index (query.CheckPartialIndexFilter),
				// and a partial filter on the _id index (index_catalog_impl.cpp:1052).
				withContracts("partialFilterExpression", errc("unsupported expression"), errc("_id index")),
				loud("collation", "index option"),
				loud("expireAfterSeconds", "index option"),
			}}},
			acc("commitQuorum"), acc("ignoreUnknownIndexOptions"),
		}}},
		{wire: "dropindexes", display: "dropIndexes", meta: surface.CommandMeta{Options: []surface.OptionDecl{
			acc("index"), acc("collectionUUID"),
		}}},
		{wire: "renamecollection", display: "renameCollection", meta: surface.CommandMeta{Options: []surface.OptionDecl{
			acc("to"), acc("dropTarget"), acc("stayTemp"), acc("collectionUUID"),
		}}},

		// diagnostic / admin
		{wire: "listdatabases", display: "listDatabases", meta: surface.CommandMeta{Options: []surface.OptionDecl{
			acc("nameOnly"), acc("authorizedDatabases"), acc("filter"),
		}}},
	}
	for _, d := range decls {
		if err := d.meta.Validate(); err != nil {
			panic("catalogue: invalid command meta for " + d.wire + ": " + err.Error())
		}
	}
	return decls
}()
