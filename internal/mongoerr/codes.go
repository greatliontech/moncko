// Code generated from the MongoDB 8.0 error-code catalogue; DO NOT EDIT.
// Regenerate: for each `{code: N, name: X}` entry in MongoDB 8.0's error catalogue, emit
// `CodeX Code = N` and a `codeNames[CodeX] = "X"` entry (the two blocks below).
//
// The full MongoDB ErrorCodes catalogue, named once (architecture §6: one error catalogue).
// Many codes are not yet surfaced by moncko — defined for completeness (define ALL, implement
// incrementally). The CommandError type and its constructors live in mongoerr.go.
package mongoerr

const (
	CodeOK                                                          Code = 0
	CodeInternalError                                               Code = 1
	CodeBadValue                                                    Code = 2
	CodeOBSOLETE_DuplicateKey                                       Code = 3
	CodeNoSuchKey                                                   Code = 4
	CodeGraphContainsCycle                                          Code = 5
	CodeHostUnreachable                                             Code = 6
	CodeHostNotFound                                                Code = 7
	CodeUnknownError                                                Code = 8
	CodeFailedToParse                                               Code = 9
	CodeCannotMutateObject                                          Code = 10
	CodeUserNotFound                                                Code = 11
	CodeUnsupportedFormat                                           Code = 12
	CodeUnauthorized                                                Code = 13
	CodeTypeMismatch                                                Code = 14
	CodeOverflow                                                    Code = 15
	CodeInvalidLength                                               Code = 16
	CodeProtocolError                                               Code = 17
	CodeAuthenticationFailed                                        Code = 18
	CodeCannotReuseObject                                           Code = 19
	CodeIllegalOperation                                            Code = 20
	CodeEmptyArrayOperation                                         Code = 21
	CodeInvalidBSON                                                 Code = 22
	CodeAlreadyInitialized                                          Code = 23
	CodeLockTimeout                                                 Code = 24
	CodeRemoteValidationError                                       Code = 25
	CodeNamespaceNotFound                                           Code = 26
	CodeIndexNotFound                                               Code = 27
	CodePathNotViable                                               Code = 28
	CodeNonExistentPath                                             Code = 29
	CodeInvalidPath                                                 Code = 30
	CodeRoleNotFound                                                Code = 31
	CodeRolesNotRelated                                             Code = 32
	CodePrivilegeNotFound                                           Code = 33
	CodeCannotBackfillArray                                         Code = 34
	CodeUserModificationFailed                                      Code = 35
	CodeRemoteChangeDetected                                        Code = 36
	CodeFileRenameFailed                                            Code = 37
	CodeFileNotOpen                                                 Code = 38
	CodeFileStreamFailed                                            Code = 39
	CodeConflictingUpdateOperators                                  Code = 40
	CodeFileAlreadyOpen                                             Code = 41
	CodeLogWriteFailed                                              Code = 42
	CodeCursorNotFound                                              Code = 43
	CodeUserDataInconsistent                                        Code = 45
	CodeLockBusy                                                    Code = 46
	CodeNoMatchingDocument                                          Code = 47
	CodeNamespaceExists                                             Code = 48
	CodeInvalidRoleModification                                     Code = 49
	CodeMaxTimeMSExpired                                            Code = 50
	CodeManualInterventionRequired                                  Code = 51
	CodeDollarPrefixedFieldName                                     Code = 52
	CodeInvalidIdField                                              Code = 53
	CodeNotSingleValueField                                         Code = 54
	CodeInvalidDBRef                                                Code = 55
	CodeEmptyFieldName                                              Code = 56
	CodeDottedFieldName                                             Code = 57
	CodeRoleModificationFailed                                      Code = 58
	CodeCommandNotFound                                             Code = 59
	CodeOBSOLETE_DatabaseNotFound                                   Code = 60
	CodeShardKeyNotFound                                            Code = 61
	CodeOplogOperationUnsupported                                   Code = 62
	CodeOBSOLETE_StaleShardVersion                                  Code = 63
	CodeWriteConcernFailed                                          Code = 64
	CodeMultipleErrorsOccurred                                      Code = 65
	CodeImmutableField                                              Code = 66
	CodeCannotCreateIndex                                           Code = 67
	CodeIndexAlreadyExists                                          Code = 68
	CodeAuthSchemaIncompatible                                      Code = 69
	CodeShardNotFound                                               Code = 70
	CodeReplicaSetNotFound                                          Code = 71
	CodeInvalidOptions                                              Code = 72
	CodeInvalidNamespace                                            Code = 73
	CodeNodeNotFound                                                Code = 74
	CodeWriteConcernLegacyOK                                        Code = 75
	CodeNoReplicationEnabled                                        Code = 76
	CodeOperationIncomplete                                         Code = 77
	CodeCommandResultSchemaViolation                                Code = 78
	CodeUnknownReplWriteConcern                                     Code = 79
	CodeRoleDataInconsistent                                        Code = 80
	CodeNoMatchParseContext                                         Code = 81
	CodeNoProgressMade                                              Code = 82
	CodeRemoteResultsUnavailable                                    Code = 83
	CodeOBSOLETE_DuplicateKeyValue                                  Code = 84
	CodeIndexOptionsConflict                                        Code = 85
	CodeIndexKeySpecsConflict                                       Code = 86
	CodeCannotSplit                                                 Code = 87
	CodeOBSOLETE_SplitFailed                                        Code = 88
	CodeNetworkTimeout                                              Code = 89
	CodeCallbackCanceled                                            Code = 90
	CodeShutdownInProgress                                          Code = 91
	CodeSecondaryAheadOfPrimary                                     Code = 92
	CodeInvalidReplicaSetConfig                                     Code = 93
	CodeNotYetInitialized                                           Code = 94
	CodeNotSecondary                                                Code = 95
	CodeOperationFailed                                             Code = 96
	CodeNoProjectionFound                                           Code = 97
	CodeDBPathInUse                                                 Code = 98
	CodeUnsatisfiableWriteConcern                                   Code = 100
	CodeOutdatedClient                                              Code = 101
	CodeIncompatibleAuditMetadata                                   Code = 102
	CodeNewReplicaSetConfigurationIncompatible                      Code = 103
	CodeNodeNotElectable                                            Code = 104
	CodeIncompatibleShardingMetadata                                Code = 105
	CodeDistributedClockSkewed                                      Code = 106
	CodeLockFailed                                                  Code = 107
	CodeInconsistentReplicaSetNames                                 Code = 108
	CodeConfigurationInProgress                                     Code = 109
	CodeCannotInitializeNodeWithData                                Code = 110
	CodeNotExactValueField                                          Code = 111
	CodeWriteConflict                                               Code = 112
	CodeInitialSyncFailure                                          Code = 113
	CodeInitialSyncOplogSourceMissing                               Code = 114
	CodeCommandNotSupported                                         Code = 115
	CodeDocTooLargeForCapped                                        Code = 116
	CodeConflictingOperationInProgress                              Code = 117
	CodeNamespaceNotSharded                                         Code = 118
	CodeInvalidSyncSource                                           Code = 119
	CodeOplogStartMissing                                           Code = 120
	CodeDocumentValidationFailure                                   Code = 121
	CodeOBSOLETE_ReadAfterOptimeTimeout                             Code = 122
	CodeNotAReplicaSet                                              Code = 123
	CodeIncompatibleElectionProtocol                                Code = 124
	CodeCommandFailed                                               Code = 125
	CodeRPCProtocolNegotiationFailed                                Code = 126
	CodeUnrecoverableRollbackError                                  Code = 127
	CodeLockNotFound                                                Code = 128
	CodeLockStateChangeFailed                                       Code = 129
	CodeSymbolNotFound                                              Code = 130
	CodeRLPInitializationFailed                                     Code = 131
	CodeOBSOLETE_ConfigServersInconsistent                          Code = 132
	CodeFailedToSatisfyReadPreference                               Code = 133
	CodeReadConcernMajorityNotAvailableYet                          Code = 134
	CodeStaleTerm                                                   Code = 135
	CodeCappedPositionLost                                          Code = 136
	CodeIncompatibleShardingConfigVersion                           Code = 137
	CodeRemoteOplogStale                                            Code = 138
	CodeJSInterpreterFailure                                        Code = 139
	CodeInvalidSSLConfiguration                                     Code = 140
	CodeSSLHandshakeFailed                                          Code = 141
	CodeJSUncatchableError                                          Code = 142
	CodeCursorInUse                                                 Code = 143
	CodeIncompatibleCatalogManager                                  Code = 144
	CodePooledConnectionsDropped                                    Code = 145
	CodeExceededMemoryLimit                                         Code = 146
	CodeZLibError                                                   Code = 147
	CodeReadConcernMajorityNotEnabled                               Code = 148
	CodeNoConfigPrimary                                             Code = 149
	CodeStaleEpoch                                                  Code = 150
	CodeOperationCannotBeBatched                                    Code = 151
	CodeOplogOutOfOrder                                             Code = 152
	CodeChunkTooBig                                                 Code = 153
	CodeInconsistentShardIdentity                                   Code = 154
	CodeCannotApplyOplogWhilePrimary                                Code = 155
	CodeOBSOLETE_NeedsDocumentMove                                  Code = 156
	CodeCanRepairToDowngrade                                        Code = 157
	CodeMustUpgrade                                                 Code = 158
	CodeDurationOverflow                                            Code = 159
	CodeMaxStalenessOutOfRange                                      Code = 160
	CodeIncompatibleCollationVersion                                Code = 161
	CodeCollectionIsEmpty                                           Code = 162
	CodeZoneStillInUse                                              Code = 163
	CodeInitialSyncActive                                           Code = 164
	CodeViewDepthLimitExceeded                                      Code = 165
	CodeCommandNotSupportedOnView                                   Code = 166
	CodeOptionNotSupportedOnView                                    Code = 167
	CodeInvalidPipelineOperator                                     Code = 168
	CodeCommandOnShardedViewNotSupportedOnMongod                    Code = 169
	CodeTooManyMatchingDocuments                                    Code = 170
	CodeCannotIndexParallelArrays                                   Code = 171
	CodeTransportSessionClosed                                      Code = 172
	CodeTransportSessionNotFound                                    Code = 173
	CodeTransportSessionUnknown                                     Code = 174
	CodeQueryPlanKilled                                             Code = 175
	CodeFileOpenFailed                                              Code = 176
	CodeZoneNotFound                                                Code = 177
	CodeRangeOverlapConflict                                        Code = 178
	CodeWindowsPdhError                                             Code = 179
	CodeBadPerfCounterPath                                          Code = 180
	CodeAmbiguousIndexKeyPattern                                    Code = 181
	CodeInvalidViewDefinition                                       Code = 182
	CodeClientMetadataMissingField                                  Code = 183
	CodeClientMetadataAppNameTooLarge                               Code = 184
	CodeClientMetadataDocumentTooLarge                              Code = 185
	CodeClientMetadataCannotBeMutated                               Code = 186
	CodeLinearizableReadConcernError                                Code = 187
	CodeIncompatibleServerVersion                                   Code = 188
	CodePrimarySteppedDown                                          Code = 189
	CodeMasterSlaveConnectionFailure                                Code = 190
	CodeOBSOLETE_BalancerLostDistributedLock                        Code = 191
	CodeFailPointEnabled                                            Code = 192
	CodeNoShardingEnabled_OBSOLETE                                  Code = 193
	CodeBalancerInterrupted                                         Code = 194
	CodeViewPipelineMaxSizeExceeded                                 Code = 195
	CodeInvalidIndexSpecificationOption                             Code = 197
	CodeOBSOLETE_ReceivedOpReplyMessage                             Code = 198
	CodeReplicaSetMonitorRemoved                                    Code = 199
	CodeChunkRangeCleanupPending                                    Code = 200
	CodeCannotBuildIndexKeys                                        Code = 201
	CodeNetworkInterfaceExceededTimeLimit                           Code = 202
	CodeShardingStateNotInitialized                                 Code = 203
	CodeTimeProofMismatch                                           Code = 204
	CodeClusterTimeFailsRateLimiter                                 Code = 205
	CodeNoSuchSession                                               Code = 206
	CodeInvalidUUID                                                 Code = 207
	CodeTooManyLocks                                                Code = 208
	CodeStaleClusterTime                                            Code = 209
	CodeCannotVerifyAndSignLogicalTime                              Code = 210
	CodeKeyNotFound                                                 Code = 211
	CodeIncompatibleRollbackAlgorithm                               Code = 212
	CodeDuplicateSession                                            Code = 213
	CodeAuthenticationRestrictionUnmet                              Code = 214
	CodeDatabaseDropPending                                         Code = 215
	CodeElectionInProgress                                          Code = 216
	CodeIncompleteTransactionHistory                                Code = 217
	CodeUpdateOperationFailed                                       Code = 218
	CodeFTDCPathNotSet                                              Code = 219
	CodeFTDCPathAlreadySet                                          Code = 220
	CodeIndexModified                                               Code = 221
	CodeCloseChangeStream                                           Code = 222
	CodeIllegalOpMsgFlag                                            Code = 223
	CodeQueryFeatureNotAllowed                                      Code = 224
	CodeAtomicityFailure                                            Code = 226
	CodeCannotImplicitlyCreateCollection                            Code = 227
	CodeSessionTransferIncomplete                                   Code = 228
	CodeMustDowngrade                                               Code = 229
	CodeDNSHostNotFound                                             Code = 230
	CodeDNSProtocolError                                            Code = 231
	CodeMaxSubPipelineDepthExceeded                                 Code = 232
	CodeTooManyDocumentSequences                                    Code = 233
	CodeRetryChangeStream                                           Code = 234
	CodeInternalErrorNotSupported                                   Code = 235
	CodeForTestingErrorExtraInfo                                    Code = 236
	CodeCursorKilled                                                Code = 237
	CodeNotImplemented                                              Code = 238
	CodeSnapshotTooOld                                              Code = 239
	CodeDNSRecordTypeMismatch                                       Code = 240
	CodeConversionFailure                                           Code = 241
	CodeCannotCreateCollection                                      Code = 242
	CodeIncompatibleWithUpgradedServer                              Code = 243
	CodeNOT_YET_AVAILABLE_TransactionAborted                        Code = 244
	CodeBrokenPromise                                               Code = 245
	CodeSnapshotUnavailable                                         Code = 246
	CodeProducerConsumerQueueBatchTooLarge                          Code = 247
	CodeProducerConsumerQueueEndClosed                              Code = 248
	CodeStaleDbVersion                                              Code = 249
	CodeStaleChunkHistory                                           Code = 250
	CodeReentrancyNotAllowed                                        Code = 252
	CodeFreeMonHttpInFlight                                         Code = 253
	CodeFreeMonHttpTemporaryFailure                                 Code = 254
	CodeFreeMonHttpPermanentFailure                                 Code = 255
	CodeTransactionCommitted                                        Code = 256
	CodeTransactionTooLarge                                         Code = 257
	CodeUnknownFeatureCompatibilityVersion                          Code = 258
	CodeKeyedExecutorRetry                                          Code = 259
	CodeInvalidResumeToken                                          Code = 260
	CodeTooManyLogicalSessions                                      Code = 261
	CodeExceededTimeLimit                                           Code = 262
	CodeOperationNotSupportedInTransaction                          Code = 263
	CodeTooManyFilesOpen                                            Code = 264
	CodeOrphanedRangeCleanUpFailed                                  Code = 265
	CodeFailPointSetFailed                                          Code = 266
	CodePreparedTransactionInProgress                               Code = 267
	CodeCannotBackup                                                Code = 268
	CodeDataModifiedByRepair                                        Code = 269
	CodeRepairedReplicaSetNode                                      Code = 270
	CodeJSInterpreterFailureWithStack                               Code = 271
	CodeMigrationConflict                                           Code = 272
	CodeProducerConsumerQueueProducerQueueDepthExceeded             Code = 273
	CodeProducerConsumerQueueConsumed                               Code = 274
	CodeExchangePassthrough                                         Code = 275
	CodeIndexBuildAborted                                           Code = 276
	CodeAlarmAlreadyFulfilled                                       Code = 277
	CodeUnsatisfiableCommitQuorum                                   Code = 278
	CodeClientDisconnect                                            Code = 279
	CodeChangeStreamFatalError                                      Code = 280
	CodeTransactionCoordinatorSteppingDown                          Code = 281
	CodeTransactionCoordinatorReachedAbortDecision                  Code = 282
	CodeWouldChangeOwningShard                                      Code = 283
	CodeForTestingErrorExtraInfoWithExtraInfoInNamespace            Code = 284
	CodeIndexBuildAlreadyInProgress                                 Code = 285
	CodeChangeStreamHistoryLost                                     Code = 286
	CodeTransactionCoordinatorDeadlineTaskCanceled                  Code = 287
	CodeChecksumMismatch                                            Code = 288
	CodeWaitForMajorityServiceEarlierOpTimeAvailable                Code = 289
	CodeTransactionExceededLifetimeLimitSeconds                     Code = 290
	CodeNoQueryExecutionPlans                                       Code = 291
	CodeQueryExceededMemoryLimitNoDiskUseAllowed                    Code = 292
	CodeInvalidSeedList                                             Code = 293
	CodeInvalidTopologyType                                         Code = 294
	CodeInvalidHeartBeatFrequency                                   Code = 295
	CodeTopologySetNameRequired                                     Code = 296
	CodeHierarchicalAcquisitionLevelViolation                       Code = 297
	CodeInvalidServerType                                           Code = 298
	CodeOCSPCertificateStatusRevoked                                Code = 299
	CodeRangeDeletionAbandonedBecauseCollectionWithUUIDDoesNotExist Code = 300
	CodeDataCorruptionDetected                                      Code = 301
	CodeOCSPCertificateStatusUnknown                                Code = 302
	CodeSplitHorizonChange                                          Code = 303
	CodeReadThroughCacheLookupCanceled                              Code = 306
	CodeRangeDeletionAbandonedBecauseTaskDocumentDoesNotExist       Code = 307
	CodeCurrentConfigNotCommittedYet                                Code = 308
	CodeExhaustCommandFinished                                      Code = 309
	CodePeriodicJobIsStopped                                        Code = 310
	CodeTransactionCoordinatorCanceled                              Code = 311
	CodeOperationIsKilledAndDelisted                                Code = 312
	CodeResumableRangeDeleterDisabled                               Code = 313
	CodeObjectIsBusy                                                Code = 314
	CodeTooStaleToSyncFromSource                                    Code = 315
	CodeQueryTrialRunCompleted                                      Code = 316
	CodeConnectionPoolExpired                                       Code = 317
	CodeForTestingOptionalErrorExtraInfo                            Code = 318
	CodeMovePrimaryInProgress                                       Code = 319
	CodeTenantMigrationConflict                                     Code = 320
	CodeTenantMigrationCommitted                                    Code = 321
	CodeAPIVersionError                                             Code = 322
	CodeAPIStrictError                                              Code = 323
	CodeAPIDeprecationError                                         Code = 324
	CodeTenantMigrationAborted                                      Code = 325
	CodeOplogQueryMinTsMissing                                      Code = 326
	CodeNoSuchTenantMigration                                       Code = 327
	CodeTenantMigrationAccessBlockerShuttingDown                    Code = 328
	CodeTenantMigrationInProgress                                   Code = 329
	CodeSkipCommandExecution                                        Code = 330
	CodeFailedToRunWithReplyBuilder                                 Code = 331
	CodeCannotDowngrade                                             Code = 332
	CodeServiceExecutorInShutdown                                   Code = 333
	CodeMechanismUnavailable                                        Code = 334
	CodeTenantMigrationForgotten                                    Code = 335
	CodeTimeseriesBucketCleared                                     Code = 336
	CodeAuthenticationAbandoned                                     Code = 337
	CodeReshardCollectionInProgress                                 Code = 338
	CodeNoSuchReshardCollection                                     Code = 339
	CodeReshardCollectionCommitted                                  Code = 340
	CodeReshardCollectionAborted                                    Code = 341
	CodeReshardingCriticalSectionTimeout                            Code = 342
	CodeShardCannotRefreshDueToLocksHeld                            Code = 343
	CodeAuditingNotEnabled                                          Code = 344
	CodeRuntimeAuditConfigurationNotEnabled                         Code = 345
	CodeChangeStreamInvalidated                                     Code = 346
	CodeAPIMismatchError                                            Code = 347
	CodeChangeStreamTopologyChange                                  Code = 348
	CodeKeyPatternShorterThanBound                                  Code = 349
	CodeReshardCollectionTruncatedError                             Code = 350
	CodeChangeStreamStartAfterInvalidate                            Code = 351
	CodeUnsupportedOpQueryCommand                                   Code = 352
	CodeNonRetryableTenantMigrationConflict                         Code = 353
	CodeLoadBalancerSupportMismatch                                 Code = 354
	CodeInterruptedDueToStorageChange                               Code = 355
	CodeTxnRetryCounterTooOld                                       Code = 356
	CodeInvalidBSONType                                             Code = 357
	CodeInternalTransactionNotSupported                             Code = 358
	CodeCannotConvertIndexToUnique                                  Code = 359
	CodePlacementVersionRefreshCanceled                             Code = 360
	CodeCollectionUUIDMismatch                                      Code = 361
	CodeFutureAlreadyRetrieved                                      Code = 362
	CodeRetryableTransactionInProgress                              Code = 363
	CodeTemporarilyUnavailable                                      Code = 365
	CodeWouldChangeOwningShardDeletedNoDocument                     Code = 366
	CodeFLECompactionPlaceholder                                    Code = 367
	CodeFLETransactionAbort                                         Code = 369
	CodeCannotDropShardKeyIndex                                     Code = 370
	CodeUserWritesBlocked                                           Code = 371
	CodeCloseConnectionForShutdownCommand                           Code = 372
	CodeInternalTransactionsExhaustiveFindHasMore                   Code = 373
	CodeTransactionAPIMustRetryTransaction                          Code = 374
	CodeTransactionAPIMustRetryCommit                               Code = 375
	CodeChangeStreamNotEnabled                                      Code = 376
	CodeFLEMaxTagLimitExceeded                                      Code = 377
	CodeNonConformantBSON                                           Code = 378
	CodeDatabaseMetadataRefreshCanceled                             Code = 379
	CodeRequestAlreadyFulfilled                                     Code = 380
	CodeReshardingCoordinatorServiceConflictingOperationInProgress  Code = 381
	CodeRemoteCommandExecutionError                                 Code = 382
	CodeCollectionIsEmptyLocally                                    Code = 383
	CodeConnectionError                                             Code = 384
	CodeConflictingServerlessOperation                              Code = 385
	CodeDuplicateKeyId                                              Code = 386
	CodeEncounteredFLEPayloadWhileApplyingHmac                      Code = 387
	CodeTransactionTooLargeForCache                                 Code = 388
	CodeLibmongocryptError                                          Code = 389
	CodeInvalidSignature                                            Code = 390
	CodeReauthenticationRequired                                    Code = 391
	CodeInvalidJWT                                                  Code = 392
	CodeInvalidTenantId                                             Code = 393
	CodeTruncatedSerialization                                      Code = 395
	CodeIndexInformationTooLarge                                    Code = 396
	CodeStreamTerminated                                            Code = 398
	CodeCannotUpgrade                                               Code = 400
	CodeResumeTenantChangeStream                                    Code = 401
	CodeResourceExhausted                                           Code = 402
	CodeUnsupportedShardingEventNotification                        Code = 403
	CodeLDAPRoleAcquisitionError                                    Code = 404
	CodeCannotCreateChunkDistribution                               Code = 405
	CodeMigrationBlockingOperationCoordinatorCleaningUp             Code = 406
	CodePooledConnectionAcquisitionExceededTimeLimit                Code = 407
	CodeCannotInsertTimeseriesBucketsWithMixedSchema                Code = 408
	CodeTimeseriesBucketCompressionFailed                           Code = 409
	CodeTimeseriesBucketFrozen                                      Code = 410
	CodeQueryRejectedBySettings                                     Code = 411
	CodeUpdatesStillPending                                         Code = 412
	CodeTransactionParticipantFailedUnyield                         Code = 413
	CodeAddOrRemoveShardInProgress                                  Code = 414
	CodeIndexIsEmpty                                                Code = 426
	CodeDbCheckSecondaryBatchTimeout                                Code = 427
	CodeDbCheckAttemptOnClusteredCollectionIdIndex                  Code = 428
	CodeDbCheckInconsistentHash                                     Code = 429
	CodeIndexKeyOrderViolation                                      Code = 430
	CodeRateLimitExceeded                                           Code = 449
	CodeSocketException                                             Code = 9001
	CodeOBSOLETE_RecvStaleConfig                                    Code = 9996
	CodeCannotGrowDocumentInCappedNamespace                         Code = 10003
	CodeLegacyNotPrimary                                            Code = 10058
	CodeNotWritablePrimary                                          Code = 10107
	CodeBSONObjectTooLarge                                          Code = 10334
	CodeDuplicateKey                                                Code = 11000
	CodeInterruptedAtShutdown                                       Code = 11600
	CodeInterrupted                                                 Code = 11601
	CodeInterruptedDueToReplStateChange                             Code = 11602
	CodeBackgroundOperationInProgressForDatabase                    Code = 12586
	CodeBackgroundOperationInProgressForNamespace                   Code = 12587
	CodeOBSOLETE_PrepareConfigsFailed                               Code = 13104
	CodeMergeStageNoMatchingDocument                                Code = 13113
	CodeDatabaseDifferCase                                          Code = 13297
	CodeStaleConfig                                                 Code = 13388
	CodeNotPrimaryNoSecondaryOk                                     Code = 13435
	CodeNotPrimaryOrSecondary                                       Code = 13436
	CodeOutOfDiskSpace                                              Code = 14031
	CodeOBSOLETE_KeyTooLong                                         Code = 17280
	CodeNamespaceCannotBeSharded                                    Code = 28769
	CodeSearchNotEnabled                                            Code = 31082
	CodeIDLDuplicateField                                           Code = 40413
	CodeIDLFailedToParse                                            Code = 40414
	CodeIDLUnknownField                                             Code = 40415
	CodeClientMarkedKilled                                          Code = 46841
	CodeNotARetryableWriteCommand                                   Code = 50768
	CodeBackupCursorOpenConflictWithCheckpoint                      Code = 50915
	CodeConfigServerUnreachable                                     Code = 56846
	CodeRetryableInternalTransactionNotSupported                    Code = 57986
	CodeIllegalChangeToExpectedShardVersion                         Code = 640570
	CodeIllegalChangeToExpectedDatabaseVersion                      Code = 640571
	CodeReadThroughCacheTimeMonotonicityViolation                   Code = 10171600
)

// codeNames maps each code to its mongod codeName (the codeName field of an error reply).
var codeNames = map[Code]string{
	CodeOK:                                               "OK",
	CodeInternalError:                                    "InternalError",
	CodeBadValue:                                         "BadValue",
	CodeOBSOLETE_DuplicateKey:                            "OBSOLETE_DuplicateKey",
	CodeNoSuchKey:                                        "NoSuchKey",
	CodeGraphContainsCycle:                               "GraphContainsCycle",
	CodeHostUnreachable:                                  "HostUnreachable",
	CodeHostNotFound:                                     "HostNotFound",
	CodeUnknownError:                                     "UnknownError",
	CodeFailedToParse:                                    "FailedToParse",
	CodeCannotMutateObject:                               "CannotMutateObject",
	CodeUserNotFound:                                     "UserNotFound",
	CodeUnsupportedFormat:                                "UnsupportedFormat",
	CodeUnauthorized:                                     "Unauthorized",
	CodeTypeMismatch:                                     "TypeMismatch",
	CodeOverflow:                                         "Overflow",
	CodeInvalidLength:                                    "InvalidLength",
	CodeProtocolError:                                    "ProtocolError",
	CodeAuthenticationFailed:                             "AuthenticationFailed",
	CodeCannotReuseObject:                                "CannotReuseObject",
	CodeIllegalOperation:                                 "IllegalOperation",
	CodeEmptyArrayOperation:                              "EmptyArrayOperation",
	CodeInvalidBSON:                                      "InvalidBSON",
	CodeAlreadyInitialized:                               "AlreadyInitialized",
	CodeLockTimeout:                                      "LockTimeout",
	CodeRemoteValidationError:                            "RemoteValidationError",
	CodeNamespaceNotFound:                                "NamespaceNotFound",
	CodeIndexNotFound:                                    "IndexNotFound",
	CodePathNotViable:                                    "PathNotViable",
	CodeNonExistentPath:                                  "NonExistentPath",
	CodeInvalidPath:                                      "InvalidPath",
	CodeRoleNotFound:                                     "RoleNotFound",
	CodeRolesNotRelated:                                  "RolesNotRelated",
	CodePrivilegeNotFound:                                "PrivilegeNotFound",
	CodeCannotBackfillArray:                              "CannotBackfillArray",
	CodeUserModificationFailed:                           "UserModificationFailed",
	CodeRemoteChangeDetected:                             "RemoteChangeDetected",
	CodeFileRenameFailed:                                 "FileRenameFailed",
	CodeFileNotOpen:                                      "FileNotOpen",
	CodeFileStreamFailed:                                 "FileStreamFailed",
	CodeConflictingUpdateOperators:                       "ConflictingUpdateOperators",
	CodeFileAlreadyOpen:                                  "FileAlreadyOpen",
	CodeLogWriteFailed:                                   "LogWriteFailed",
	CodeCursorNotFound:                                   "CursorNotFound",
	CodeUserDataInconsistent:                             "UserDataInconsistent",
	CodeLockBusy:                                         "LockBusy",
	CodeNoMatchingDocument:                               "NoMatchingDocument",
	CodeNamespaceExists:                                  "NamespaceExists",
	CodeInvalidRoleModification:                          "InvalidRoleModification",
	CodeMaxTimeMSExpired:                                 "MaxTimeMSExpired",
	CodeManualInterventionRequired:                       "ManualInterventionRequired",
	CodeDollarPrefixedFieldName:                          "DollarPrefixedFieldName",
	CodeInvalidIdField:                                   "InvalidIdField",
	CodeNotSingleValueField:                              "NotSingleValueField",
	CodeInvalidDBRef:                                     "InvalidDBRef",
	CodeEmptyFieldName:                                   "EmptyFieldName",
	CodeDottedFieldName:                                  "DottedFieldName",
	CodeRoleModificationFailed:                           "RoleModificationFailed",
	CodeCommandNotFound:                                  "CommandNotFound",
	CodeOBSOLETE_DatabaseNotFound:                        "OBSOLETE_DatabaseNotFound",
	CodeShardKeyNotFound:                                 "ShardKeyNotFound",
	CodeOplogOperationUnsupported:                        "OplogOperationUnsupported",
	CodeOBSOLETE_StaleShardVersion:                       "OBSOLETE_StaleShardVersion",
	CodeWriteConcernFailed:                               "WriteConcernFailed",
	CodeMultipleErrorsOccurred:                           "MultipleErrorsOccurred",
	CodeImmutableField:                                   "ImmutableField",
	CodeCannotCreateIndex:                                "CannotCreateIndex",
	CodeIndexAlreadyExists:                               "IndexAlreadyExists",
	CodeAuthSchemaIncompatible:                           "AuthSchemaIncompatible",
	CodeShardNotFound:                                    "ShardNotFound",
	CodeReplicaSetNotFound:                               "ReplicaSetNotFound",
	CodeInvalidOptions:                                   "InvalidOptions",
	CodeInvalidNamespace:                                 "InvalidNamespace",
	CodeNodeNotFound:                                     "NodeNotFound",
	CodeWriteConcernLegacyOK:                             "WriteConcernLegacyOK",
	CodeNoReplicationEnabled:                             "NoReplicationEnabled",
	CodeOperationIncomplete:                              "OperationIncomplete",
	CodeCommandResultSchemaViolation:                     "CommandResultSchemaViolation",
	CodeUnknownReplWriteConcern:                          "UnknownReplWriteConcern",
	CodeRoleDataInconsistent:                             "RoleDataInconsistent",
	CodeNoMatchParseContext:                              "NoMatchParseContext",
	CodeNoProgressMade:                                   "NoProgressMade",
	CodeRemoteResultsUnavailable:                         "RemoteResultsUnavailable",
	CodeOBSOLETE_DuplicateKeyValue:                       "OBSOLETE_DuplicateKeyValue",
	CodeIndexOptionsConflict:                             "IndexOptionsConflict",
	CodeIndexKeySpecsConflict:                            "IndexKeySpecsConflict",
	CodeCannotSplit:                                      "CannotSplit",
	CodeOBSOLETE_SplitFailed:                             "OBSOLETE_SplitFailed",
	CodeNetworkTimeout:                                   "NetworkTimeout",
	CodeCallbackCanceled:                                 "CallbackCanceled",
	CodeShutdownInProgress:                               "ShutdownInProgress",
	CodeSecondaryAheadOfPrimary:                          "SecondaryAheadOfPrimary",
	CodeInvalidReplicaSetConfig:                          "InvalidReplicaSetConfig",
	CodeNotYetInitialized:                                "NotYetInitialized",
	CodeNotSecondary:                                     "NotSecondary",
	CodeOperationFailed:                                  "OperationFailed",
	CodeNoProjectionFound:                                "NoProjectionFound",
	CodeDBPathInUse:                                      "DBPathInUse",
	CodeUnsatisfiableWriteConcern:                        "UnsatisfiableWriteConcern",
	CodeOutdatedClient:                                   "OutdatedClient",
	CodeIncompatibleAuditMetadata:                        "IncompatibleAuditMetadata",
	CodeNewReplicaSetConfigurationIncompatible:           "NewReplicaSetConfigurationIncompatible",
	CodeNodeNotElectable:                                 "NodeNotElectable",
	CodeIncompatibleShardingMetadata:                     "IncompatibleShardingMetadata",
	CodeDistributedClockSkewed:                           "DistributedClockSkewed",
	CodeLockFailed:                                       "LockFailed",
	CodeInconsistentReplicaSetNames:                      "InconsistentReplicaSetNames",
	CodeConfigurationInProgress:                          "ConfigurationInProgress",
	CodeCannotInitializeNodeWithData:                     "CannotInitializeNodeWithData",
	CodeNotExactValueField:                               "NotExactValueField",
	CodeWriteConflict:                                    "WriteConflict",
	CodeInitialSyncFailure:                               "InitialSyncFailure",
	CodeInitialSyncOplogSourceMissing:                    "InitialSyncOplogSourceMissing",
	CodeCommandNotSupported:                              "CommandNotSupported",
	CodeDocTooLargeForCapped:                             "DocTooLargeForCapped",
	CodeConflictingOperationInProgress:                   "ConflictingOperationInProgress",
	CodeNamespaceNotSharded:                              "NamespaceNotSharded",
	CodeInvalidSyncSource:                                "InvalidSyncSource",
	CodeOplogStartMissing:                                "OplogStartMissing",
	CodeDocumentValidationFailure:                        "DocumentValidationFailure",
	CodeOBSOLETE_ReadAfterOptimeTimeout:                  "OBSOLETE_ReadAfterOptimeTimeout",
	CodeNotAReplicaSet:                                   "NotAReplicaSet",
	CodeIncompatibleElectionProtocol:                     "IncompatibleElectionProtocol",
	CodeCommandFailed:                                    "CommandFailed",
	CodeRPCProtocolNegotiationFailed:                     "RPCProtocolNegotiationFailed",
	CodeUnrecoverableRollbackError:                       "UnrecoverableRollbackError",
	CodeLockNotFound:                                     "LockNotFound",
	CodeLockStateChangeFailed:                            "LockStateChangeFailed",
	CodeSymbolNotFound:                                   "SymbolNotFound",
	CodeRLPInitializationFailed:                          "RLPInitializationFailed",
	CodeOBSOLETE_ConfigServersInconsistent:               "OBSOLETE_ConfigServersInconsistent",
	CodeFailedToSatisfyReadPreference:                    "FailedToSatisfyReadPreference",
	CodeReadConcernMajorityNotAvailableYet:               "ReadConcernMajorityNotAvailableYet",
	CodeStaleTerm:                                        "StaleTerm",
	CodeCappedPositionLost:                               "CappedPositionLost",
	CodeIncompatibleShardingConfigVersion:                "IncompatibleShardingConfigVersion",
	CodeRemoteOplogStale:                                 "RemoteOplogStale",
	CodeJSInterpreterFailure:                             "JSInterpreterFailure",
	CodeInvalidSSLConfiguration:                          "InvalidSSLConfiguration",
	CodeSSLHandshakeFailed:                               "SSLHandshakeFailed",
	CodeJSUncatchableError:                               "JSUncatchableError",
	CodeCursorInUse:                                      "CursorInUse",
	CodeIncompatibleCatalogManager:                       "IncompatibleCatalogManager",
	CodePooledConnectionsDropped:                         "PooledConnectionsDropped",
	CodeExceededMemoryLimit:                              "ExceededMemoryLimit",
	CodeZLibError:                                        "ZLibError",
	CodeReadConcernMajorityNotEnabled:                    "ReadConcernMajorityNotEnabled",
	CodeNoConfigPrimary:                                  "NoConfigPrimary",
	CodeStaleEpoch:                                       "StaleEpoch",
	CodeOperationCannotBeBatched:                         "OperationCannotBeBatched",
	CodeOplogOutOfOrder:                                  "OplogOutOfOrder",
	CodeChunkTooBig:                                      "ChunkTooBig",
	CodeInconsistentShardIdentity:                        "InconsistentShardIdentity",
	CodeCannotApplyOplogWhilePrimary:                     "CannotApplyOplogWhilePrimary",
	CodeOBSOLETE_NeedsDocumentMove:                       "OBSOLETE_NeedsDocumentMove",
	CodeCanRepairToDowngrade:                             "CanRepairToDowngrade",
	CodeMustUpgrade:                                      "MustUpgrade",
	CodeDurationOverflow:                                 "DurationOverflow",
	CodeMaxStalenessOutOfRange:                           "MaxStalenessOutOfRange",
	CodeIncompatibleCollationVersion:                     "IncompatibleCollationVersion",
	CodeCollectionIsEmpty:                                "CollectionIsEmpty",
	CodeZoneStillInUse:                                   "ZoneStillInUse",
	CodeInitialSyncActive:                                "InitialSyncActive",
	CodeViewDepthLimitExceeded:                           "ViewDepthLimitExceeded",
	CodeCommandNotSupportedOnView:                        "CommandNotSupportedOnView",
	CodeOptionNotSupportedOnView:                         "OptionNotSupportedOnView",
	CodeInvalidPipelineOperator:                          "InvalidPipelineOperator",
	CodeCommandOnShardedViewNotSupportedOnMongod:         "CommandOnShardedViewNotSupportedOnMongod",
	CodeTooManyMatchingDocuments:                         "TooManyMatchingDocuments",
	CodeCannotIndexParallelArrays:                        "CannotIndexParallelArrays",
	CodeTransportSessionClosed:                           "TransportSessionClosed",
	CodeTransportSessionNotFound:                         "TransportSessionNotFound",
	CodeTransportSessionUnknown:                          "TransportSessionUnknown",
	CodeQueryPlanKilled:                                  "QueryPlanKilled",
	CodeFileOpenFailed:                                   "FileOpenFailed",
	CodeZoneNotFound:                                     "ZoneNotFound",
	CodeRangeOverlapConflict:                             "RangeOverlapConflict",
	CodeWindowsPdhError:                                  "WindowsPdhError",
	CodeBadPerfCounterPath:                               "BadPerfCounterPath",
	CodeAmbiguousIndexKeyPattern:                         "AmbiguousIndexKeyPattern",
	CodeInvalidViewDefinition:                            "InvalidViewDefinition",
	CodeClientMetadataMissingField:                       "ClientMetadataMissingField",
	CodeClientMetadataAppNameTooLarge:                    "ClientMetadataAppNameTooLarge",
	CodeClientMetadataDocumentTooLarge:                   "ClientMetadataDocumentTooLarge",
	CodeClientMetadataCannotBeMutated:                    "ClientMetadataCannotBeMutated",
	CodeLinearizableReadConcernError:                     "LinearizableReadConcernError",
	CodeIncompatibleServerVersion:                        "IncompatibleServerVersion",
	CodePrimarySteppedDown:                               "PrimarySteppedDown",
	CodeMasterSlaveConnectionFailure:                     "MasterSlaveConnectionFailure",
	CodeOBSOLETE_BalancerLostDistributedLock:             "OBSOLETE_BalancerLostDistributedLock",
	CodeFailPointEnabled:                                 "FailPointEnabled",
	CodeNoShardingEnabled_OBSOLETE:                       "NoShardingEnabled_OBSOLETE",
	CodeBalancerInterrupted:                              "BalancerInterrupted",
	CodeViewPipelineMaxSizeExceeded:                      "ViewPipelineMaxSizeExceeded",
	CodeInvalidIndexSpecificationOption:                  "InvalidIndexSpecificationOption",
	CodeOBSOLETE_ReceivedOpReplyMessage:                  "OBSOLETE_ReceivedOpReplyMessage",
	CodeReplicaSetMonitorRemoved:                         "ReplicaSetMonitorRemoved",
	CodeChunkRangeCleanupPending:                         "ChunkRangeCleanupPending",
	CodeCannotBuildIndexKeys:                             "CannotBuildIndexKeys",
	CodeNetworkInterfaceExceededTimeLimit:                "NetworkInterfaceExceededTimeLimit",
	CodeShardingStateNotInitialized:                      "ShardingStateNotInitialized",
	CodeTimeProofMismatch:                                "TimeProofMismatch",
	CodeClusterTimeFailsRateLimiter:                      "ClusterTimeFailsRateLimiter",
	CodeNoSuchSession:                                    "NoSuchSession",
	CodeInvalidUUID:                                      "InvalidUUID",
	CodeTooManyLocks:                                     "TooManyLocks",
	CodeStaleClusterTime:                                 "StaleClusterTime",
	CodeCannotVerifyAndSignLogicalTime:                   "CannotVerifyAndSignLogicalTime",
	CodeKeyNotFound:                                      "KeyNotFound",
	CodeIncompatibleRollbackAlgorithm:                    "IncompatibleRollbackAlgorithm",
	CodeDuplicateSession:                                 "DuplicateSession",
	CodeAuthenticationRestrictionUnmet:                   "AuthenticationRestrictionUnmet",
	CodeDatabaseDropPending:                              "DatabaseDropPending",
	CodeElectionInProgress:                               "ElectionInProgress",
	CodeIncompleteTransactionHistory:                     "IncompleteTransactionHistory",
	CodeUpdateOperationFailed:                            "UpdateOperationFailed",
	CodeFTDCPathNotSet:                                   "FTDCPathNotSet",
	CodeFTDCPathAlreadySet:                               "FTDCPathAlreadySet",
	CodeIndexModified:                                    "IndexModified",
	CodeCloseChangeStream:                                "CloseChangeStream",
	CodeIllegalOpMsgFlag:                                 "IllegalOpMsgFlag",
	CodeQueryFeatureNotAllowed:                           "QueryFeatureNotAllowed",
	CodeAtomicityFailure:                                 "AtomicityFailure",
	CodeCannotImplicitlyCreateCollection:                 "CannotImplicitlyCreateCollection",
	CodeSessionTransferIncomplete:                        "SessionTransferIncomplete",
	CodeMustDowngrade:                                    "MustDowngrade",
	CodeDNSHostNotFound:                                  "DNSHostNotFound",
	CodeDNSProtocolError:                                 "DNSProtocolError",
	CodeMaxSubPipelineDepthExceeded:                      "MaxSubPipelineDepthExceeded",
	CodeTooManyDocumentSequences:                         "TooManyDocumentSequences",
	CodeRetryChangeStream:                                "RetryChangeStream",
	CodeInternalErrorNotSupported:                        "InternalErrorNotSupported",
	CodeForTestingErrorExtraInfo:                         "ForTestingErrorExtraInfo",
	CodeCursorKilled:                                     "CursorKilled",
	CodeNotImplemented:                                   "NotImplemented",
	CodeSnapshotTooOld:                                   "SnapshotTooOld",
	CodeDNSRecordTypeMismatch:                            "DNSRecordTypeMismatch",
	CodeConversionFailure:                                "ConversionFailure",
	CodeCannotCreateCollection:                           "CannotCreateCollection",
	CodeIncompatibleWithUpgradedServer:                   "IncompatibleWithUpgradedServer",
	CodeNOT_YET_AVAILABLE_TransactionAborted:             "NOT_YET_AVAILABLE_TransactionAborted",
	CodeBrokenPromise:                                    "BrokenPromise",
	CodeSnapshotUnavailable:                              "SnapshotUnavailable",
	CodeProducerConsumerQueueBatchTooLarge:               "ProducerConsumerQueueBatchTooLarge",
	CodeProducerConsumerQueueEndClosed:                   "ProducerConsumerQueueEndClosed",
	CodeStaleDbVersion:                                   "StaleDbVersion",
	CodeStaleChunkHistory:                                "StaleChunkHistory",
	CodeReentrancyNotAllowed:                             "ReentrancyNotAllowed",
	CodeFreeMonHttpInFlight:                              "FreeMonHttpInFlight",
	CodeFreeMonHttpTemporaryFailure:                      "FreeMonHttpTemporaryFailure",
	CodeFreeMonHttpPermanentFailure:                      "FreeMonHttpPermanentFailure",
	CodeTransactionCommitted:                             "TransactionCommitted",
	CodeTransactionTooLarge:                              "TransactionTooLarge",
	CodeUnknownFeatureCompatibilityVersion:               "UnknownFeatureCompatibilityVersion",
	CodeKeyedExecutorRetry:                               "KeyedExecutorRetry",
	CodeInvalidResumeToken:                               "InvalidResumeToken",
	CodeTooManyLogicalSessions:                           "TooManyLogicalSessions",
	CodeExceededTimeLimit:                                "ExceededTimeLimit",
	CodeOperationNotSupportedInTransaction:               "OperationNotSupportedInTransaction",
	CodeTooManyFilesOpen:                                 "TooManyFilesOpen",
	CodeOrphanedRangeCleanUpFailed:                       "OrphanedRangeCleanUpFailed",
	CodeFailPointSetFailed:                               "FailPointSetFailed",
	CodePreparedTransactionInProgress:                    "PreparedTransactionInProgress",
	CodeCannotBackup:                                     "CannotBackup",
	CodeDataModifiedByRepair:                             "DataModifiedByRepair",
	CodeRepairedReplicaSetNode:                           "RepairedReplicaSetNode",
	CodeJSInterpreterFailureWithStack:                    "JSInterpreterFailureWithStack",
	CodeMigrationConflict:                                "MigrationConflict",
	CodeProducerConsumerQueueProducerQueueDepthExceeded:  "ProducerConsumerQueueProducerQueueDepthExceeded",
	CodeProducerConsumerQueueConsumed:                    "ProducerConsumerQueueConsumed",
	CodeExchangePassthrough:                              "ExchangePassthrough",
	CodeIndexBuildAborted:                                "IndexBuildAborted",
	CodeAlarmAlreadyFulfilled:                            "AlarmAlreadyFulfilled",
	CodeUnsatisfiableCommitQuorum:                        "UnsatisfiableCommitQuorum",
	CodeClientDisconnect:                                 "ClientDisconnect",
	CodeChangeStreamFatalError:                           "ChangeStreamFatalError",
	CodeTransactionCoordinatorSteppingDown:               "TransactionCoordinatorSteppingDown",
	CodeTransactionCoordinatorReachedAbortDecision:       "TransactionCoordinatorReachedAbortDecision",
	CodeWouldChangeOwningShard:                           "WouldChangeOwningShard",
	CodeForTestingErrorExtraInfoWithExtraInfoInNamespace: "ForTestingErrorExtraInfoWithExtraInfoInNamespace",
	CodeIndexBuildAlreadyInProgress:                      "IndexBuildAlreadyInProgress",
	CodeChangeStreamHistoryLost:                          "ChangeStreamHistoryLost",
	CodeTransactionCoordinatorDeadlineTaskCanceled:       "TransactionCoordinatorDeadlineTaskCanceled",
	CodeChecksumMismatch:                                 "ChecksumMismatch",
	CodeWaitForMajorityServiceEarlierOpTimeAvailable:     "WaitForMajorityServiceEarlierOpTimeAvailable",
	CodeTransactionExceededLifetimeLimitSeconds:          "TransactionExceededLifetimeLimitSeconds",
	CodeNoQueryExecutionPlans:                            "NoQueryExecutionPlans",
	CodeQueryExceededMemoryLimitNoDiskUseAllowed:         "QueryExceededMemoryLimitNoDiskUseAllowed",
	CodeInvalidSeedList:                                  "InvalidSeedList",
	CodeInvalidTopologyType:                              "InvalidTopologyType",
	CodeInvalidHeartBeatFrequency:                        "InvalidHeartBeatFrequency",
	CodeTopologySetNameRequired:                          "TopologySetNameRequired",
	CodeHierarchicalAcquisitionLevelViolation:            "HierarchicalAcquisitionLevelViolation",
	CodeInvalidServerType:                                "InvalidServerType",
	CodeOCSPCertificateStatusRevoked:                     "OCSPCertificateStatusRevoked",
	CodeRangeDeletionAbandonedBecauseCollectionWithUUIDDoesNotExist: "RangeDeletionAbandonedBecauseCollectionWithUUIDDoesNotExist",
	CodeDataCorruptionDetected:                                      "DataCorruptionDetected",
	CodeOCSPCertificateStatusUnknown:                                "OCSPCertificateStatusUnknown",
	CodeSplitHorizonChange:                                          "SplitHorizonChange",
	CodeReadThroughCacheLookupCanceled:                              "ReadThroughCacheLookupCanceled",
	CodeRangeDeletionAbandonedBecauseTaskDocumentDoesNotExist:       "RangeDeletionAbandonedBecauseTaskDocumentDoesNotExist",
	CodeCurrentConfigNotCommittedYet:                                "CurrentConfigNotCommittedYet",
	CodeExhaustCommandFinished:                                      "ExhaustCommandFinished",
	CodePeriodicJobIsStopped:                                        "PeriodicJobIsStopped",
	CodeTransactionCoordinatorCanceled:                              "TransactionCoordinatorCanceled",
	CodeOperationIsKilledAndDelisted:                                "OperationIsKilledAndDelisted",
	CodeResumableRangeDeleterDisabled:                               "ResumableRangeDeleterDisabled",
	CodeObjectIsBusy:                                                "ObjectIsBusy",
	CodeTooStaleToSyncFromSource:                                    "TooStaleToSyncFromSource",
	CodeQueryTrialRunCompleted:                                      "QueryTrialRunCompleted",
	CodeConnectionPoolExpired:                                       "ConnectionPoolExpired",
	CodeForTestingOptionalErrorExtraInfo:                            "ForTestingOptionalErrorExtraInfo",
	CodeMovePrimaryInProgress:                                       "MovePrimaryInProgress",
	CodeTenantMigrationConflict:                                     "TenantMigrationConflict",
	CodeTenantMigrationCommitted:                                    "TenantMigrationCommitted",
	CodeAPIVersionError:                                             "APIVersionError",
	CodeAPIStrictError:                                              "APIStrictError",
	CodeAPIDeprecationError:                                         "APIDeprecationError",
	CodeTenantMigrationAborted:                                      "TenantMigrationAborted",
	CodeOplogQueryMinTsMissing:                                      "OplogQueryMinTsMissing",
	CodeNoSuchTenantMigration:                                       "NoSuchTenantMigration",
	CodeTenantMigrationAccessBlockerShuttingDown:                    "TenantMigrationAccessBlockerShuttingDown",
	CodeTenantMigrationInProgress:                                   "TenantMigrationInProgress",
	CodeSkipCommandExecution:                                        "SkipCommandExecution",
	CodeFailedToRunWithReplyBuilder:                                 "FailedToRunWithReplyBuilder",
	CodeCannotDowngrade:                                             "CannotDowngrade",
	CodeServiceExecutorInShutdown:                                   "ServiceExecutorInShutdown",
	CodeMechanismUnavailable:                                        "MechanismUnavailable",
	CodeTenantMigrationForgotten:                                    "TenantMigrationForgotten",
	CodeTimeseriesBucketCleared:                                     "TimeseriesBucketCleared",
	CodeAuthenticationAbandoned:                                     "AuthenticationAbandoned",
	CodeReshardCollectionInProgress:                                 "ReshardCollectionInProgress",
	CodeNoSuchReshardCollection:                                     "NoSuchReshardCollection",
	CodeReshardCollectionCommitted:                                  "ReshardCollectionCommitted",
	CodeReshardCollectionAborted:                                    "ReshardCollectionAborted",
	CodeReshardingCriticalSectionTimeout:                            "ReshardingCriticalSectionTimeout",
	CodeShardCannotRefreshDueToLocksHeld:                            "ShardCannotRefreshDueToLocksHeld",
	CodeAuditingNotEnabled:                                          "AuditingNotEnabled",
	CodeRuntimeAuditConfigurationNotEnabled:                         "RuntimeAuditConfigurationNotEnabled",
	CodeChangeStreamInvalidated:                                     "ChangeStreamInvalidated",
	CodeAPIMismatchError:                                            "APIMismatchError",
	CodeChangeStreamTopologyChange:                                  "ChangeStreamTopologyChange",
	CodeKeyPatternShorterThanBound:                                  "KeyPatternShorterThanBound",
	CodeReshardCollectionTruncatedError:                             "ReshardCollectionTruncatedError",
	CodeChangeStreamStartAfterInvalidate:                            "ChangeStreamStartAfterInvalidate",
	CodeUnsupportedOpQueryCommand:                                   "UnsupportedOpQueryCommand",
	CodeNonRetryableTenantMigrationConflict:                         "NonRetryableTenantMigrationConflict",
	CodeLoadBalancerSupportMismatch:                                 "LoadBalancerSupportMismatch",
	CodeInterruptedDueToStorageChange:                               "InterruptedDueToStorageChange",
	CodeTxnRetryCounterTooOld:                                       "TxnRetryCounterTooOld",
	CodeInvalidBSONType:                                             "InvalidBSONType",
	CodeInternalTransactionNotSupported:                             "InternalTransactionNotSupported",
	CodeCannotConvertIndexToUnique:                                  "CannotConvertIndexToUnique",
	CodePlacementVersionRefreshCanceled:                             "PlacementVersionRefreshCanceled",
	CodeCollectionUUIDMismatch:                                      "CollectionUUIDMismatch",
	CodeFutureAlreadyRetrieved:                                      "FutureAlreadyRetrieved",
	CodeRetryableTransactionInProgress:                              "RetryableTransactionInProgress",
	CodeTemporarilyUnavailable:                                      "TemporarilyUnavailable",
	CodeWouldChangeOwningShardDeletedNoDocument:                     "WouldChangeOwningShardDeletedNoDocument",
	CodeFLECompactionPlaceholder:                                    "FLECompactionPlaceholder",
	CodeFLETransactionAbort:                                         "FLETransactionAbort",
	CodeCannotDropShardKeyIndex:                                     "CannotDropShardKeyIndex",
	CodeUserWritesBlocked:                                           "UserWritesBlocked",
	CodeCloseConnectionForShutdownCommand:                           "CloseConnectionForShutdownCommand",
	CodeInternalTransactionsExhaustiveFindHasMore:                   "InternalTransactionsExhaustiveFindHasMore",
	CodeTransactionAPIMustRetryTransaction:                          "TransactionAPIMustRetryTransaction",
	CodeTransactionAPIMustRetryCommit:                               "TransactionAPIMustRetryCommit",
	CodeChangeStreamNotEnabled:                                      "ChangeStreamNotEnabled",
	CodeFLEMaxTagLimitExceeded:                                      "FLEMaxTagLimitExceeded",
	CodeNonConformantBSON:                                           "NonConformantBSON",
	CodeDatabaseMetadataRefreshCanceled:                             "DatabaseMetadataRefreshCanceled",
	CodeRequestAlreadyFulfilled:                                     "RequestAlreadyFulfilled",
	CodeReshardingCoordinatorServiceConflictingOperationInProgress:  "ReshardingCoordinatorServiceConflictingOperationInProgress",
	CodeRemoteCommandExecutionError:                                 "RemoteCommandExecutionError",
	CodeCollectionIsEmptyLocally:                                    "CollectionIsEmptyLocally",
	CodeConnectionError:                                             "ConnectionError",
	CodeConflictingServerlessOperation:                              "ConflictingServerlessOperation",
	CodeDuplicateKeyId:                                              "DuplicateKeyId",
	CodeEncounteredFLEPayloadWhileApplyingHmac:                      "EncounteredFLEPayloadWhileApplyingHmac",
	CodeTransactionTooLargeForCache:                                 "TransactionTooLargeForCache",
	CodeLibmongocryptError:                                          "LibmongocryptError",
	CodeInvalidSignature:                                            "InvalidSignature",
	CodeReauthenticationRequired:                                    "ReauthenticationRequired",
	CodeInvalidJWT:                                                  "InvalidJWT",
	CodeInvalidTenantId:                                             "InvalidTenantId",
	CodeTruncatedSerialization:                                      "TruncatedSerialization",
	CodeIndexInformationTooLarge:                                    "IndexInformationTooLarge",
	CodeStreamTerminated:                                            "StreamTerminated",
	CodeCannotUpgrade:                                               "CannotUpgrade",
	CodeResumeTenantChangeStream:                                    "ResumeTenantChangeStream",
	CodeResourceExhausted:                                           "ResourceExhausted",
	CodeUnsupportedShardingEventNotification:                        "UnsupportedShardingEventNotification",
	CodeLDAPRoleAcquisitionError:                                    "LDAPRoleAcquisitionError",
	CodeCannotCreateChunkDistribution:                               "CannotCreateChunkDistribution",
	CodeMigrationBlockingOperationCoordinatorCleaningUp:             "MigrationBlockingOperationCoordinatorCleaningUp",
	CodePooledConnectionAcquisitionExceededTimeLimit:                "PooledConnectionAcquisitionExceededTimeLimit",
	CodeCannotInsertTimeseriesBucketsWithMixedSchema:                "CannotInsertTimeseriesBucketsWithMixedSchema",
	CodeTimeseriesBucketCompressionFailed:                           "TimeseriesBucketCompressionFailed",
	CodeTimeseriesBucketFrozen:                                      "TimeseriesBucketFrozen",
	CodeQueryRejectedBySettings:                                     "QueryRejectedBySettings",
	CodeUpdatesStillPending:                                         "UpdatesStillPending",
	CodeTransactionParticipantFailedUnyield:                         "TransactionParticipantFailedUnyield",
	CodeAddOrRemoveShardInProgress:                                  "AddOrRemoveShardInProgress",
	CodeIndexIsEmpty:                                                "IndexIsEmpty",
	CodeDbCheckSecondaryBatchTimeout:                                "DbCheckSecondaryBatchTimeout",
	CodeDbCheckAttemptOnClusteredCollectionIdIndex:                  "DbCheckAttemptOnClusteredCollectionIdIndex",
	CodeDbCheckInconsistentHash:                                     "DbCheckInconsistentHash",
	CodeIndexKeyOrderViolation:                                      "IndexKeyOrderViolation",
	CodeRateLimitExceeded:                                           "RateLimitExceeded",
	CodeSocketException:                                             "SocketException",
	CodeOBSOLETE_RecvStaleConfig:                                    "OBSOLETE_RecvStaleConfig",
	CodeCannotGrowDocumentInCappedNamespace:                         "CannotGrowDocumentInCappedNamespace",
	CodeLegacyNotPrimary:                                            "LegacyNotPrimary",
	CodeNotWritablePrimary:                                          "NotWritablePrimary",
	CodeBSONObjectTooLarge:                                          "BSONObjectTooLarge",
	CodeDuplicateKey:                                                "DuplicateKey",
	CodeInterruptedAtShutdown:                                       "InterruptedAtShutdown",
	CodeInterrupted:                                                 "Interrupted",
	CodeInterruptedDueToReplStateChange:                             "InterruptedDueToReplStateChange",
	CodeBackgroundOperationInProgressForDatabase:                    "BackgroundOperationInProgressForDatabase",
	CodeBackgroundOperationInProgressForNamespace:                   "BackgroundOperationInProgressForNamespace",
	CodeOBSOLETE_PrepareConfigsFailed:                               "OBSOLETE_PrepareConfigsFailed",
	CodeMergeStageNoMatchingDocument:                                "MergeStageNoMatchingDocument",
	CodeDatabaseDifferCase:                                          "DatabaseDifferCase",
	CodeStaleConfig:                                                 "StaleConfig",
	CodeNotPrimaryNoSecondaryOk:                                     "NotPrimaryNoSecondaryOk",
	CodeNotPrimaryOrSecondary:                                       "NotPrimaryOrSecondary",
	CodeOutOfDiskSpace:                                              "OutOfDiskSpace",
	CodeOBSOLETE_KeyTooLong:                                         "OBSOLETE_KeyTooLong",
	CodeNamespaceCannotBeSharded:                                    "NamespaceCannotBeSharded",
	CodeSearchNotEnabled:                                            "SearchNotEnabled",
	CodeIDLDuplicateField:                                           "IDLDuplicateField",
	CodeIDLFailedToParse:                                            "IDLFailedToParse",
	CodeIDLUnknownField:                                             "IDLUnknownField",
	CodeClientMarkedKilled:                                          "ClientMarkedKilled",
	CodeNotARetryableWriteCommand:                                   "NotARetryableWriteCommand",
	CodeBackupCursorOpenConflictWithCheckpoint:                      "BackupCursorOpenConflictWithCheckpoint",
	CodeConfigServerUnreachable:                                     "ConfigServerUnreachable",
	CodeRetryableInternalTransactionNotSupported:                    "RetryableInternalTransactionNotSupported",
	CodeIllegalChangeToExpectedShardVersion:                         "IllegalChangeToExpectedShardVersion",
	CodeIllegalChangeToExpectedDatabaseVersion:                      "IllegalChangeToExpectedDatabaseVersion",
	CodeReadThroughCacheTimeMonotonicityViolation:                   "ReadThroughCacheTimeMonotonicityViolation",
}
