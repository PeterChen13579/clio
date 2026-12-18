#pragma once

#ifdef __cplusplus
extern "C" {
#endif

void
GetStatesHashFromLedgerHeader(char* ledgerHeaderBlob, int size, char* hash);

void
GetTxHashFromLedgerHeader(char* ledgerHeaderBlob, int size, char* hash);

void
GetLedgerHashFromLedgerHeader(char* ledgerHeaderBlob, int size, char* hash);

// Parses a header blob from the ledgers table and recomputes the ledger hash from its fields.
// Each hash output is 32 bytes. Returns 1 on success, 0 if the blob cannot be parsed.
int
ParseLedgerHeader(
    char* ledgerHeaderBlob,
    int size,
    unsigned int* seq,
    unsigned int* closeTime,
    char* storedHash,
    char* computedHash,
    char* parentHash,
    char* txHash,
    char* accountHash
);

void
GetAccountTxnIDFromTx(
    char* txBlob,
    unsigned int txSize,
    char* metaBlob,
    unsigned int metaSize,
    unsigned int maxAccount,
    char* accounts,
    unsigned int* accountCount,
    unsigned int* txnIndex
);

void
GetNFTFromTx(
    char* txBlob,
    unsigned int txSize,
    char* metaBlob,
    unsigned int metaSize,
    unsigned int maxCount,
    unsigned int* count,
    unsigned int* txIdxs,   // index of the tx in its ledger
    char* nftTokenIds,      // affected nft token id list
    char* tokenChanged,     // if has token changed
    char* nftChangedId,     // changed nft token id
    char* issuer,           // nft issuer
    char* uriExists,        // if nft uri exists
    unsigned int* uriSize,  // uri length
    char* isBurned,         // if nft burned
    unsigned int* taxon,
    char* onlyUriChanged,  // if only the uri changed (NFTokenModify)
    char* owner            // nft owner (20 bytes), unset if only the uri changed
);

void
GetUriFromTx(char* txBlob, unsigned int txSize, char* metaBlob, unsigned int metaSize, char* uri);

void
GetDiffFromTx(
    char* txBlob,
    unsigned int txSize,
    char* metaBlob,
    unsigned int metaSize,
    unsigned int maxNode,
    unsigned int* createdNum,
    char* createdIndexes,
    unsigned int* deletedNum,
    char* deletedIndexes,
    unsigned int* updatedNum,
    char* updatedIndexes
);

#ifdef __cplusplus
}
#endif
