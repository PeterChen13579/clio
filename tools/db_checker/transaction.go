package main

import (
	"bytes"
	"crypto/sha512"
	"encoding/hex"
	"internal/shamap"
	"internal/utils"
	"log"
	"slices"
	"sync"

	"github.com/gocql/gocql"
)

// txIDFromBlob returns the transaction hash: SHA-512Half of the "TXN\0" prefix and the serialized transaction.
func txIDFromBlob(tx []byte) []byte {
	h := sha512.New()
	h.Write([]byte{'T', 'X', 'N', 0})
	h.Write(tx)
	return h.Sum(nil)[:32]
}

// TraverseTxHashFromDB checks the rows written for the transactions of one ledger and returns the hash of
// the ledger's transaction tree built from them. header is nil if the ledger header could not be read.
func TraverseTxHashFromDB(session *gocql.Session, ledgerIndex uint64, header *utils.LedgerHeader, skipSha bool, skipAccountTxCheck bool, skipNFT bool, fixNFTUri bool, skipDiff bool) string {
	var hashes [][]byte
	scanner := session.Query("select hash from ledger_transactions where ledger_sequence = ?", ledgerIndex).Iter().Scanner()
	for scanner.Next() {
		var hash []byte
		err := scanner.Scan(&hash)
		if err != nil {
			log.Printf("Error: ledger_transactions reading %d", ledgerIndex)
			log.Println(err)
		}
		hashes = append(hashes, hash)
	}

	var ptrTxMap *shamap.GoSHAMap
	if !skipSha {
		txMap := shamap.MakeSHAMapTxMeta()
		ptrTxMap = &txMap
	}
	var createdIndexes [][]byte
	var deletedIndexes [][]byte
	var updatedIndexes [][]byte
	var nftChanges []utils.NFTData
	for _, hash := range hashes {
		var tx, metadata []byte
		var ledgerSeq, date int64
		err := session.Query(`select transaction,metadata,ledger_sequence,date from transactions where hash = ?`,
			hash).Scan(&tx, &metadata, &ledgerSeq, &date)
		if err != nil {
			statTxRead.record(false, ledgerIndex)
			log.Printf("Error: Transactions reading %x %v", hash, err)
			continue
		}
		txID := txIDFromBlob(tx)
		rowCorrect := true
		if !bytes.Equal(txID, hash) {
			rowCorrect = false
			log.Printf("Error: transactions row %X in ledger %d holds a transaction whose hash is %X\n", hash, ledgerIndex, txID)
		}
		if uint64(ledgerSeq) != ledgerIndex {
			rowCorrect = false
			log.Printf("Error: transactions row %X has ledger_sequence %d, expected %d\n", hash, ledgerSeq, ledgerIndex)
		}
		if header != nil && date != int64(header.CloseTime) {
			rowCorrect = false
			log.Printf("Error: transactions row %X has date %d, expected the close time of ledger %d: %d\n", hash, date, ledgerIndex, header.CloseTime)
		}
		statTxRead.record(rowCorrect, ledgerIndex)

		if !skipSha {
			ptrTxMap.AddTxItem(tx, uint32(len(tx)), metadata, uint32(len(metadata)))
		}
		if !skipAccountTxCheck {
			checkAccountTx(session, ledgerIndex, txID, tx, metadata)
		}
		if !skipNFT {
			nftChanges = append(nftChanges, checkNFTTx(session, ledgerIndex, txID, tx, metadata)...)
		}
		if !skipDiff {
			diff := checkDiff(session, ledgerIndex, tx, metadata)
			createdIndexes = append(createdIndexes, diff.CreatedIndexes...)
			deletedIndexes = append(deletedIndexes, diff.DeletedIndexes...)
			updatedIndexes = append(updatedIndexes, diff.UpdatedIndexes...)
		}
	}

	if !skipNFT {
		// Clio writes only the last change of each NFT in a ledger (etl::getUniqueNFTsDatas)
		lastChange := make(map[[32]byte]utils.NFTData)
		for _, nft := range nftChanges {
			if prev, ok := lastChange[[32]byte(nft.TokenId)]; !ok || nft.TxIdx > prev.TxIdx {
				lastChange[[32]byte(nft.TokenId)] = nft
			}
		}
		for _, nft := range lastChange {
			checkNFTState(session, ledgerIndex, nft, fixNFTUri)
		}
	}

	//diff check
	if !skipDiff {
		// find the indexes created and deleted in the same ledger , these are not diffs
		notExistIndexes := make(map[[32]byte]int)
		for _, created := range createdIndexes {
			for _, deleted := range deletedIndexes {
				if slices.Compare(created, deleted) == 0 {
					log.Printf("Index created and deleted in ledger %d: %x\n", ledgerIndex, created)
					notExistIndexes[[32]byte(created)] = 1
				}
			}
		}

		allIndexes := append(append(createdIndexes, deletedIndexes...), updatedIndexes...)
		checkedIndexes := make(map[[32]byte]bool)
		for _, index := range allIndexes {
			if _, ok := notExistIndexes[[32]byte(index)]; !ok && !checkedIndexes[[32]byte(index)] {
				checkedIndexes[[32]byte(index)] = true
				var result []byte
				err := session.Query(`select key from diff where seq = ? and key = ?`, ledgerIndex, index).Scan(&result)

				if err != nil {
					// If the error is gocql.ErrNotFound, it means the row doesn't exist.
					if err == gocql.ErrNotFound {
						statDiff.record(false, ledgerIndex)
						log.Printf("Error: diff not found for index %x in ledger %d\n", index, ledgerIndex)
					} else {
						log.Fatalf("Error: %v diff reading ledger %d index %x", err, ledgerIndex, index)
					}
				} else {
					statDiff.record(true, ledgerIndex)
				}
			}
		}
	}

	hashFromMap := ""
	if !skipSha {
		hashFromMap = ptrTxMap.GetHash()
		ptrTxMap.Free()
	}
	return hashFromMap
}

func checkDiff(session *gocql.Session, ledgerIndex uint64, tx []byte, metadata []byte) utils.Diffs {
	const MAX_ITEM = 2000
	diffData := utils.GetDiffs(tx, uint32(len(tx)), metadata, uint32(len(metadata)), MAX_ITEM)
	if len(diffData.CreatedIndexes) == MAX_ITEM || len(diffData.DeletedIndexes) == MAX_ITEM || len(diffData.UpdatedIndexes) == MAX_ITEM {
		truncatedTxs.Add(1)
		log.Printf("Warning: more than %d affected nodes in a tx from ledger %d, only the first %d were checked", MAX_ITEM, ledgerIndex, MAX_ITEM)
	}
	return diffData
}

// checkNFTTx checks the nf_token_transactions rows of one transaction and returns the NFT change it makes, if any.
func checkNFTTx(session *gocql.Session, ledgerIndex uint64, txID []byte, tx []byte, metadata []byte) []utils.NFTData {
	// It may have multiple nft tx in one transaction, eg cancel offers
	const MAX_ITEM = 1000
	nftTxData, nftData := utils.GetNFT(tx, uint32(len(tx)), metadata, uint32(len(metadata)), MAX_ITEM)

	if len(nftTxData) == MAX_ITEM {
		truncatedTxs.Add(1)
		log.Printf("Warning: more than %d NFT rows in a tx from ledger %d, only the first %d were checked\n", MAX_ITEM, ledgerIndex, MAX_ITEM)
	}

	for _, nft := range nftTxData {
		var rowHash []byte
		err := session.Query(`select hash from nf_token_transactions where token_id = ? and seq_idx = (?,?)`, nft.TokenId, ledgerIndex, nft.TxIdx).Scan(&rowHash)

		if err != nil {
			// If the error is gocql.ErrNotFound, it means the row doesn't exist.
			if err == gocql.ErrNotFound {
				statNFTTx.record(false, ledgerIndex)
				log.Printf("Error: nf_token_transactions not found for nft %x ledger %d txId %d\n", nft.TokenId, ledgerIndex, nft.TxIdx)
			} else {
				log.Fatalf("Error: %v nf_token_transactions reading %x ledger %d txId %d", err, nft.TokenId, ledgerIndex, nft.TxIdx)
			}
		} else if !bytes.Equal(rowHash, txID) {
			statNFTTx.record(false, ledgerIndex)
			log.Printf("Error: nf_token_transactions for nft %x ledger %d txId %d has hash %X, expected %X\n", nft.TokenId, ledgerIndex, nft.TxIdx, rowHash, txID)
		} else {
			statNFTTx.record(true, ledgerIndex)
		}
	}
	return nftData
}

// checkNFTState checks the nf_tokens, nf_token_uris and issuer_nf_tokens_v2 rows written for the last change
// of one NFT in a ledger, as Clio's CassandraBackendFamily::writeNFTs writes them.
func checkNFTState(session *gocql.Session, ledgerIndex uint64, nft utils.NFTData, fixUri bool) {
	// --- nf_tokens check: not written when only the uri changed ---
	if !nft.OnlyUriChanged {
		var owner []byte
		var isBurned bool
		err := session.Query(`select owner, is_burned from nf_tokens where token_id = ? and sequence = ?`, nft.TokenId, ledgerIndex).Scan(&owner, &isBurned)

		if err != nil {
			if err == gocql.ErrNotFound {
				statNFT.record(false, ledgerIndex)
				log.Printf("Error: nf_tokens not found for nft %x ledger %d\n", nft.TokenId, ledgerIndex)
			} else {
				log.Fatalf("Error: %v nf_tokens reading %x ledger %d", err, nft.TokenId, ledgerIndex)
			}
		} else if !bytes.Equal(owner, nft.Owner) || isBurned != nft.IsBurn {
			statNFT.record(false, ledgerIndex)
			log.Printf("Error: nf_tokens for nft %x ledger %d has owner %X is_burned %t, expected owner %X is_burned %t\n",
				nft.TokenId, ledgerIndex, owner, isBurned, nft.Owner, nft.IsBurn)
		} else {
			statNFT.record(true, ledgerIndex)
		}
	}

	if !nft.UriExists {
		return
	}

	// --- nf_token_uris check ---
	var uri []byte
	err := session.Query(`select uri from nf_token_uris where token_id = ? and sequence = ?`, nft.TokenId, ledgerIndex).Scan(&uri)

	if err != nil {
		if err == gocql.ErrNotFound {
			statNFTURI.record(false, ledgerIndex)
			log.Printf("Error: nf_token_uris not found for nft %x ledger %d\n", nft.TokenId, ledgerIndex)

			if fixUri {
				err = session.Query("insert into nf_token_uris (token_id, sequence, uri) values (?, ?, ?)", nft.TokenId, ledgerIndex, nft.Uri).Exec()
				if err != nil {
					log.Fatalf("Error: nf_token_uris insert %x uri: %x : %d, %v", nft.TokenId, nft.Uri, ledgerIndex, err)
				}

				// Double confirm the insert was successful by re-querying.
				var result []byte
				confirmErr := session.Query(`select token_id from nf_token_uris where token_id = ? and sequence = ?`, nft.TokenId, ledgerIndex).Scan(&result)
				if confirmErr == nil {
					log.Printf("Success: nf_token_uris fixed %x uri: %x : %d", nft.TokenId, nft.Uri, ledgerIndex)
				} else {
					log.Printf("Failed: nf_token_uris fixed %x uri: %x : %d", nft.TokenId, nft.Uri, ledgerIndex)
				}
			}
		} else {
			log.Fatalf("Error: %v nf_token_uris reading %x ledger %d", err, nft.TokenId, ledgerIndex)
		}
	} else if !bytes.Equal(uri, nft.Uri) {
		statNFTURI.record(false, ledgerIndex)
		log.Printf("Error: nf_token_uris for nft %x ledger %d has uri %X, expected %X\n", nft.TokenId, ledgerIndex, uri, nft.Uri)
	} else {
		statNFTURI.record(true, ledgerIndex)
	}

	// --- issuer_nf_tokens_v2 check: written for a new NFT (mint), not when only the uri changed ---
	if nft.OnlyUriChanged {
		return
	}
	var result []byte
	err = session.Query(`select token_id from issuer_nf_tokens_v2 where issuer = ? and taxon = ? and token_id = ?`,
		nft.Issuer, nft.Taxon, nft.TokenId).Scan(&result)

	if err != nil {
		if err == gocql.ErrNotFound {
			statIssuer.record(false, ledgerIndex)
			log.Printf("Error: issuer_nf_tokens_v2 not found for issuer %x taxon %d token_id %x\n", nft.Issuer, nft.Taxon, nft.TokenId)
		} else {
			log.Fatalf("Error: %v issuer_nf_tokens_v2 reading issuer %x taxon %d token_id %x", err, nft.Issuer, nft.Taxon, nft.TokenId)
		}
	} else {
		statIssuer.record(true, ledgerIndex)
	}
}

func checkAccountTx(session *gocql.Session, ledgerIndex uint64, txID []byte, tx []byte, metadata []byte) {
	const MAX_ACCOUNTS = 5000
	accounts, txIdx := utils.GetAffectAccountsFromTx(tx, uint32(len(tx)), metadata, uint32(len(metadata)), MAX_ACCOUNTS)
	if len(accounts) == MAX_ACCOUNTS {
		truncatedTxs.Add(1)
		log.Printf("Warning: more than %d accounts in ledger %d tx %d, only the first %d were checked\n", MAX_ACCOUNTS, ledgerIndex, txIdx, MAX_ACCOUNTS)
	}
	for _, account := range accounts {
		var rowHash []byte
		err := session.Query(`select hash from account_tx where account = ? and seq_idx = (?,?)`, account, ledgerIndex, txIdx).Scan(&rowHash)

		if err != nil {
			// Check for the specific "not found" error.
			if err == gocql.ErrNotFound {
				statAcctTx.record(false, ledgerIndex)
				log.Printf("Error: account_tx not found for account %x ledger %d txId %d\n", account, ledgerIndex, txIdx)
			} else {
				// Any other error is a fatal problem with the database connection or query.
				log.Fatalf("Error: %v account_tx reading %x ledger %d txId %d", err, account, ledgerIndex, txIdx)
			}
		} else if !bytes.Equal(rowHash, txID) {
			statAcctTx.record(false, ledgerIndex)
			log.Printf("Error: account_tx for account %x ledger %d txId %d has hash %X, expected %X\n", account, ledgerIndex, txIdx, rowHash, txID)
		} else {
			statAcctTx.record(true, ledgerIndex)
		}
	}
}

func getHashesFromLedgerHeader(session *gocql.Session, ledgerIndex uint64) (string, string) {

	var header []byte
	err := session.Query("select header from ledgers where sequence = ?", ledgerIndex).Scan(&header)

	if err != nil {
		log.Printf("Error: %v ledgers reading %d", err, ledgerIndex)
		return "", ""
	}

	txHash := utils.GetTxHashFromLedgerHeader(header, uint32(len(header)))
	stateHash := utils.GetStatesHashFromLedgerHeader(header, uint32(len(header)))
	return stateHash, txHash
}

// readLedgerHeader reads and parses the header of one ledger. ok is false if it is missing or cannot be parsed.
func readLedgerHeader(session *gocql.Session, ledgerIndex uint64) (utils.LedgerHeader, bool) {
	var blob []byte
	err := session.Query("select header from ledgers where sequence = ?", ledgerIndex).Scan(&blob)
	if err != nil {
		log.Printf("Error: %v ledgers reading %d", err, ledgerIndex)
		return utils.LedgerHeader{}, false
	}
	header, ok := utils.ParseLedgerHeader(blob)
	if !ok {
		log.Printf("Error: the header of ledger %d cannot be parsed (%d bytes)\n", ledgerIndex, len(blob))
	}
	return header, ok
}

// checkLedgerHashRow checks that ledger_hashes maps the ledger's hash to its sequence.
func checkLedgerHashRow(session *gocql.Session, ledgerIndex uint64, header utils.LedgerHeader) {
	hash, _ := hex.DecodeString(header.Hash)
	var seq int64
	err := session.Query("select sequence from ledger_hashes where hash = ?", hash).Scan(&seq)
	if err != nil {
		if err == gocql.ErrNotFound {
			statLedgerHashes.record(false, ledgerIndex)
			log.Printf("Error: ledger_hashes not found for ledger %d hash %s\n", ledgerIndex, header.Hash)
		} else {
			log.Fatalf("Error: %v ledger_hashes reading %s", err, header.Hash)
		}
	} else if uint64(seq) != ledgerIndex {
		statLedgerHashes.record(false, ledgerIndex)
		log.Printf("Error: ledger_hashes maps hash %s to ledger %d, expected %d\n", header.Hash, seq, ledgerIndex)
	} else {
		statLedgerHashes.record(true, ledgerIndex)
	}
}

// checkHeaderChain checks that every header in [from, to] hashes to the hash stored with it and that each
// header's parent hash is the hash of the previous ledger. The headers then form one chain, so comparing the
// hash of ledger `to` with a public XRPL server proves all of them are the real ledger headers.
func checkHeaderChain(headers map[uint64]utils.LedgerHeader, from uint64, to uint64) {
	for seq := from; seq <= to; seq++ {
		header, ok := headers[seq]
		if !ok {
			statHeader.record(false, seq) // the error was logged when the header was read
			continue
		}
		correct := true
		if uint64(header.Seq) != seq {
			correct = false
			log.Printf("Error: the header stored for ledger %d is the header of ledger %d\n", seq, header.Seq)
		}
		if header.Hash != header.ComputedHash {
			correct = false
			log.Printf("Error: the header of ledger %d hashes to %s, but its stored hash is %s\n", seq, header.ComputedHash, header.Hash)
		}
		if prev, ok := headers[seq-1]; seq > from && ok && header.ParentHash != prev.ComputedHash {
			correct = false
			log.Printf("Error: the parent hash of ledger %d is %s, but ledger %d hashes to %s\n", seq, header.ParentHash, seq-1, prev.ComputedHash)
		}
		statHeader.record(correct, seq)
	}
	if top, ok := headers[to]; ok {
		anchorLedger, anchorHash = to, top.ComputedHash
	}
}

func checkingTransactionsFromLedger(session *gocql.Session, startLedgerIndex uint64, endLedgerIndex uint64, step int, skipSHA bool, skipAccount bool, skipNFT bool, fixNFTUri bool, skipDiff bool) uint64 {
	ledgerIndex := endLedgerIndex
	headers := make(map[uint64]utils.LedgerHeader)
	var headersMutex sync.Mutex

	for ledgerIndex >= startLedgerIndex {
		thisStep := min(step, int(ledgerIndex-startLedgerIndex+1))
		var wg sync.WaitGroup
		wg.Add(thisStep)

		for i := 0; i < thisStep; i++ {
			seq := ledgerIndex - uint64(i)
			go func() {
				var headerPtr *utils.LedgerHeader
				header, headerOk := readLedgerHeader(session, seq)
				if headerOk {
					headerPtr = &header
					headersMutex.Lock()
					headers[seq] = header
					headersMutex.Unlock()
					checkLedgerHashRow(session, seq, header)
				}

				txHashFromDB := TraverseTxHashFromDB(session, seq, headerPtr, skipSHA, skipAccount, skipNFT, fixNFTUri, skipDiff)

				if !skipSHA {
					correct := headerOk && header.TxHash == txHashFromDB
					statTxHash.record(correct, seq)
					if !correct {
						log.Printf("Error: Tx hash mismatch for ledger %d: %s != %s\n", seq, header.TxHash, txHashFromDB)
					} else {
						log.Printf("Tx hash for ledger %d is correct: %s\n", seq, header.TxHash)
					}
				} else {
					log.Printf("Finish checking tx existence for ledger %d\n", seq)
				}
				wg.Done()
			}()
		}
		wg.Wait()
		ledgerIndex -= uint64(thisStep)
	}

	checkHeaderChain(headers, startLedgerIndex, endLedgerIndex)
	return statTxHash.wrong.Load() + statHeader.wrong.Load()
}
