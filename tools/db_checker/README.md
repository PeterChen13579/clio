# db_checker

Checks Clio's Cassandra/ScyllaDB data cryptographically against the ledger headers. It only reads the
database unless a fix flag is given together with `--allow-writes`.

## Modes

- `--tx`: for each ledger in the range:
  - `ledgers`: each header hashes to the hash stored with it, and its parent hash is the hash of the
    previous ledger, so the headers form one chain.
  - `ledger_hashes` maps the ledger hash to its sequence.
  - `ledger_transactions` + `transactions`: the transactions build a tree whose hash is the header's
    `tx_hash`. Each `transactions` row has the right hash, `ledger_sequence` and `date`.
  - `account_tx`, `nf_token_transactions`, `nf_tokens`, `nf_token_uris` and `issuer_nf_tokens_v2`
    hold the rows the transactions produce.
  - With `--txDiff`, `diff` holds every key the transactions touched.
- `--diff`: builds the full state of the first ledger from `objects` and `successor`, then applies
  each later ledger's `diff` rows, and compares every ledger with the header's `account_hash`.
- `--objects`: builds the full state of every ledger in the range. This is slow on mainnet.

The run ends with a summary of every check and `RESULT: PASS`, `FAIL` or `INCOMPLETE`. The exit code
is 1 unless the result is PASS. Search the log for `Error:` to find what is wrong.

The header chain only proves that the stored headers link to each other. In `--tx` mode the summary
prints an `ACTION` line: compare the last ledger's hash with a public XRPL server to prove that all
the checked headers are the real ones.

## Usage

```bash
export DB_CHECKER_PASSWORD=xxxxxx   # or --password, which ends up in the shell history
./db_checker --tx --txDiff --username scylla --keyspace clio \
    --fromLedgerIdx 109015817 --toLedgerIdx 109081934 127.0.0.1
./db_checker --diff --cursors 16 --username scylla --keyspace clio \
    --fromLedgerIdx 109015817 --toLedgerIdx 109081934 127.0.0.1
```

`--toLedgerIdx 0` (the default) means the latest ledger in the database.
