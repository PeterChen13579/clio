package main

import (
	"fmt"
	"sync/atomic"
)

// stat counts how many items one check looked at and how many of them were wrong.
// The --tx check runs ledgers concurrently, so all counters are atomic.
type stat struct {
	name        string
	checked     atomic.Uint64
	wrong       atomic.Uint64
	firstWrong  atomic.Uint64 // smallest ledger with a wrong item, 0 if none
	perLedger   bool          // one item per ledger: compared with the number of ledgers requested
	cascadeNote string        // printed when wrong > 0
}

func (s *stat) record(correct bool, ledger uint64) {
	s.checked.Add(1)
	if correct {
		return
	}
	s.wrong.Add(1)
	for {
		cur := s.firstWrong.Load()
		if (cur != 0 && cur <= ledger) || s.firstWrong.CompareAndSwap(cur, ledger) {
			return
		}
	}
}

var (
	statHeader       = &stat{name: "ledgers (header hash + parent link)", perLedger: true}
	statLedgerHashes = &stat{name: "ledger_hashes rows (hash -> sequence)", perLedger: true}
	statTxHash       = &stat{name: "transactions + ledger_transactions (tx hash)", perLedger: true}
	statTxRead       = &stat{name: "transactions rows (hash, ledger_seq, date)"}
	statAcctTx       = &stat{name: "account_tx rows (exist + tx hash)"}
	statNFTTx        = &stat{name: "nf_token_transactions rows (exist + tx hash)"}
	statNFT          = &stat{name: "nf_tokens rows (owner, is_burned)"}
	statNFTURI       = &stat{name: "nf_token_uris rows (uri)"}
	statIssuer       = &stat{name: "issuer_nf_tokens_v2 rows"}
	statDiff         = &stat{name: "diff rows (keys in tx metadata)"}
	statState        = &stat{
		name:      "objects + successor/diff (state hash)",
		perLedger: true,
		cascadeNote: "In --diff mode a wrong ledger keeps every later ledger wrong until the bad key " +
			"changes again: start investigating at the first wrong ledger.",
	}

	allStats = []*stat{statHeader, statLedgerHashes, statTxHash, statTxRead, statAcctTx, statNFTTx, statNFT, statNFTURI, statIssuer, statDiff, statState}

	// Transactions touching more items than the tool inspects: only the first part was checked.
	truncatedTxs atomic.Uint64

	// Set by the --tx check: the last ledger and the hash its header fields hash to. Every checked header
	// links to it, so it is the one value to compare with the real XRPL network.
	anchorLedger uint64
	anchorHash   string
)

// printSummary prints one line per check and an overall verdict. It returns true when nothing
// wrong was found and every requested ledger was checked.
func printSummary(from, to uint64) bool {
	requested := to - from + 1
	fmt.Println()
	fmt.Println("==================================== SUMMARY ====================================")
	fmt.Printf("Ledgers requested: %d - %d (%d ledgers)\n\n", from, to, requested)
	fmt.Printf("%-46s %12s %12s %10s  %s\n", "CHECK", "CHECKED", "CORRECT", "WRONG", "FIRST WRONG LEDGER")

	var totalChecked, totalWrong uint64
	complete := true
	var notes []string
	for _, s := range allStats {
		checked, wrong := s.checked.Load(), s.wrong.Load()
		if checked == 0 {
			continue
		}
		first := "-"
		if wrong > 0 {
			first = fmt.Sprint(s.firstWrong.Load())
			if s.cascadeNote != "" {
				notes = append(notes, s.cascadeNote)
			}
		}
		fmt.Printf("%-46s %12d %12d %10d  %s\n", s.name, checked, checked-wrong, wrong, first)
		totalChecked += checked
		totalWrong += wrong
		if s.perLedger && checked < requested {
			complete = false
			notes = append(notes, fmt.Sprintf("%s: only %d of %d requested ledgers were checked.", s.name, checked, requested))
		}
	}
	if n := truncatedTxs.Load(); n > 0 {
		notes = append(notes, fmt.Sprintf("%d transactions touched more items than the tool inspects; only the first part of each was checked (see \"Warning:\" lines).", n))
	}

	fmt.Println()
	for _, n := range notes {
		fmt.Println("NOTE: " + n)
	}

	// The header chain proves the headers link to each other, not that they are the real ones:
	// that needs one hash from outside the database.
	action := anchorHash != "" && statHeader.wrong.Load() == 0
	if action {
		fmt.Printf("ACTION: compare the last ledger with a public XRPL server (this tool only reads the database):\n")
		fmt.Printf("  curl -s -X POST https://s1.ripple.com:51234/ -H 'Content-Type: application/json' -d '{\"method\":\"ledger\",\"params\":[{\"ledger_index\":%d}]}' | grep -o '\"ledger_hash\":\"[0-9A-F]*\"' | head -1\n", anchorLedger)
		fmt.Printf("  must print \"ledger_hash\":\"%s\"\n", anchorHash)
		fmt.Printf("  If it does, the stored headers of all checked ledgers are the real ones. If not, treat the result as FAIL.\n")
	}

	ok := totalWrong == 0 && complete && totalChecked > 0
	switch {
	case totalChecked == 0:
		fmt.Println("RESULT: FAIL - nothing was checked")
	case totalWrong > 0:
		fmt.Printf("RESULT: FAIL - %d of %d checked items are wrong. Search this log for \"Error:\" for details.\n", totalWrong, totalChecked)
	case !complete:
		fmt.Printf("RESULT: INCOMPLETE - %d items checked and all correct, but not every requested ledger was checked.\n", totalChecked)
	case action:
		fmt.Printf("RESULT: PASS - %d items checked, %d correct, 0 wrong (do the ACTION above too)\n", totalChecked, totalChecked)
	default:
		fmt.Printf("RESULT: PASS - %d items checked, %d correct, 0 wrong\n", totalChecked, totalChecked)
	}
	fmt.Println("=================================================================================")
	return ok
}
