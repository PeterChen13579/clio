#include "etl/NFTHelpers.hpp"
#include "util/Assert.hpp"

#include <utils.hpp>
#include <xrpl/basics/Slice.h>
#include <xrpl/basics/base_uint.h>
#include <xrpl/protocol/AccountID.h>
#include <xrpl/protocol/LedgerHeader.h>
#include <xrpl/protocol/SField.h>
#include <xrpl/protocol/STObject.h>
#include <xrpl/protocol/STTx.h>
#include <xrpl/protocol/Serializer.h>
#include <xrpl/protocol/TxMeta.h>
#include <xrpl/protocol/nft.h>

#include <cstddef>
#include <cstdint>
#include <cstdlib>
#include <cstring>
#include <exception>
#include <iostream>
#include <stdexcept>
#include <string_view>

// etl::getNFTDataFromTx uses Clio's ASSERT, whose handler lives in clio_util next to the logger.
// Define the handler here so the tool does not have to link clio_util and the logging stack.
// Matches Clio's default behaviour when no logger is set up: print the message and exit.
void
util::impl::OnAssert::call(std::string_view message)
{
    std::cerr << message << std::endl;
    std::exit(EXIT_FAILURE);
}

void
GetStatesHashFromLedgerHeader(char* ledgerHeaderBlob, int size, char* hash)
{
    xrpl::Slice slice{ledgerHeaderBlob, (size_t)size};
    xrpl::LedgerHeader info = xrpl::deserializeHeader(slice);
    xrpl::uint256 h = info.accountHash;
    std::memcpy(hash, h.data(), xrpl::uint256::size());
}

void
GetTxHashFromLedgerHeader(char* ledgerHeaderBlob, int size, char* hash)
{
    xrpl::Slice slice{ledgerHeaderBlob, (size_t)size};
    xrpl::LedgerHeader info = xrpl::deserializeHeader(slice);
    xrpl::uint256 h = info.txHash;
    std::memcpy(hash, h.data(), xrpl::uint256::size());
}

void
GetLedgerHashFromLedgerHeader(char* ledgerHeaderBlob, int size, char* hash)
{
    xrpl::Slice slice{ledgerHeaderBlob, (size_t)size};
    xrpl::LedgerHeader info = xrpl::deserializeHeader(slice, true);
    xrpl::uint256 h = info.hash;
    std::memcpy(hash, h.data(), xrpl::uint256::size());
}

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
)
{
    try {
        // Clio stores the header fields followed by the ledger hash (see util::deserializeHeader)
        xrpl::Slice const slice{ledgerHeaderBlob, static_cast<std::size_t>(size)};
        xrpl::LedgerHeader const info = xrpl::deserializeHeader(slice, true);
        xrpl::uint256 const computed = xrpl::calculateLedgerHash(info);

        *seq = info.seq;
        *closeTime = info.closeTime.time_since_epoch().count();
        std::memcpy(storedHash, info.hash.data(), xrpl::uint256::size());
        std::memcpy(computedHash, computed.data(), xrpl::uint256::size());
        std::memcpy(parentHash, info.parentHash.data(), xrpl::uint256::size());
        std::memcpy(txHash, info.txHash.data(), xrpl::uint256::size());
        std::memcpy(accountHash, info.accountHash.data(), xrpl::uint256::size());
        return 1;
    } catch (std::exception const& e) {
        std::cerr << "Exception: " << e.what() << std::endl;
        return 0;
    }
}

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
)
{
    try {
        xrpl::Slice slice{txBlob, (size_t)txSize};
        xrpl::STTx txn(slice);
        xrpl::SerialIter meta{metaBlob, (size_t)metaSize};
        // no need real ledger index, just set to 0
        xrpl::TxMeta txMeta{txn.getTransactionID(), 0, xrpl::STObject(meta, xrpl::sfMetadata)};
        *txnIndex = txMeta.getIndex();
        auto affectedAccounts = txMeta.getAffectedAccounts();
        uint32_t i = 0;
        for (auto const& account : affectedAccounts) {
            std::memcpy(
                &accounts[i * xrpl::AccountID::size()], account.data(), xrpl::AccountID::size()
            );
            i++;
            if (i >= maxAccount) {
                break;
            }
        }
        *accountCount = i;
    } catch (std::runtime_error const& e) {
        std::cerr << "Exception: " << e.what() << std::endl;
        *accountCount = 0;
        *txnIndex = 0;
    }
}

void
GetNFTFromTx(
    char* txBlob,
    unsigned int txSize,
    char* metaBlob,
    unsigned int metaSize,
    unsigned int maxCount,
    unsigned int* count,
    unsigned int* txIdxs,
    char* nftTokenIds,
    char* tokenChanged,
    char* nftChangedId,
    char* issuer,
    char* uriExists,
    unsigned int* uriSize,
    char* isBurned,
    unsigned int* taxon,
    char* onlyUriChanged,
    char* owner
)
{
    try {
        xrpl::Slice slice{txBlob, (size_t)txSize};
        xrpl::STTx txn(slice);
        xrpl::SerialIter meta{metaBlob, (size_t)metaSize};
        // no need real ledger index, just set to 0
        xrpl::TxMeta txMeta{txn.getTransactionID(), 0, xrpl::STObject(meta, xrpl::sfMetadata)};
        *txIdxs = txMeta.getIndex();
        auto [nftTxData, maybeNft] = etl::getNFTDataFromTx(txMeta, txn);
        *count = nftTxData.size();
        if (*count > maxCount) {
            *count = maxCount;
        }
        for (unsigned int i = 0; i < *count; i++) {
            std::memcpy(
                &nftTokenIds[i * xrpl::uint256::size()],
                nftTxData[i].tokenID.data(),
                xrpl::uint256::size()
            );
        }
        *tokenChanged = maybeNft.has_value() ? 1 : 0;
        if (maybeNft) {
            std::memcpy(nftChangedId, maybeNft->tokenID.data(), xrpl::uint256::size());
            auto const nftIssuer = xrpl::nft::getIssuer(maybeNft->tokenID);
            std::memcpy(issuer, nftIssuer.data(), xrpl::AccountID::size());
            *uriExists = maybeNft->uri.has_value() ? 1 : 0;
            if (maybeNft->uri) {
                *uriSize = maybeNft->uri->size();
            }
            *isBurned = maybeNft->isBurned ? 1 : 0;
            *taxon = static_cast<uint32_t>(xrpl::nft::getTaxon(maybeNft->tokenID));
            *onlyUriChanged = maybeNft->onlyUriChanged ? 1 : 0;
            std::memcpy(owner, maybeNft->owner.data(), xrpl::AccountID::size());
        }
    } catch (std::exception& e) {
        std::cerr << "Exception: " << e.what() << std::endl;
    }
}

void
GetUriFromTx(char* txBlob, unsigned int txSize, char* metaBlob, unsigned int metaSize, char* uri)
{
    xrpl::Slice slice{txBlob, (size_t)txSize};
    xrpl::STTx txn(slice);
    xrpl::SerialIter meta{metaBlob, (size_t)metaSize};
    xrpl::TxMeta txMeta{txn.getTransactionID(), 0, xrpl::STObject(meta, xrpl::sfMetadata)};
    auto [nftTxData, maybeNft] = etl::getNFTDataFromTx(txMeta, txn);
    if (maybeNft && maybeNft->uri) {
        std::memcpy(uri, maybeNft->uri->data(), maybeNft->uri->size());
    }
}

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
)
{
    xrpl::Slice slice{txBlob, (size_t)txSize};
    xrpl::STTx txn(slice);
    xrpl::SerialIter meta{metaBlob, (size_t)metaSize};
    xrpl::TxMeta txMeta{txn.getTransactionID(), 0, xrpl::STObject(meta, xrpl::sfMetadata)};

    *createdNum = 0;
    *deletedNum = 0;
    *updatedNum = 0;
    for (auto const& node : txMeta.getNodes()) {
        auto const index = node.getFieldH256(xrpl::sfLedgerIndex);
        if ((*createdNum) < maxNode && node.getFName() == xrpl::sfCreatedNode) {
            std::memcpy(
                &createdIndexes[*createdNum * xrpl::uint256::size()],
                index.data(),
                xrpl::uint256::size()
            );
            (*createdNum)++;
        } else if ((*deletedNum) < maxNode && node.getFName() == xrpl::sfDeletedNode) {
            std::memcpy(
                &deletedIndexes[*deletedNum * xrpl::uint256::size()],
                index.data(),
                xrpl::uint256::size()
            );
            (*deletedNum)++;
        } else if ((*updatedNum) < maxNode && node.getFName() == xrpl::sfModifiedNode) {
            std::memcpy(
                &updatedIndexes[*updatedNum * xrpl::uint256::size()],
                index.data(),
                xrpl::uint256::size()
            );
            (*updatedNum)++;
        }
    }
}
