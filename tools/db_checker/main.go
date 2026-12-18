// To check the transactions :  ./tools/db_checker/db_checker --tx --username xxx --password xxx --keyspace xxx --fromLedgerIdx 86562170 --toLedgerIdx 86562172
package main

import (
	"log"
	"os"
	"strings"
	"time"

	"github.com/alecthomas/kingpin/v2"
	"github.com/gocql/gocql"
	//	_ "net/http/pprof"
	//
	// "net/http/pprof"
)

func getLedgerRange(cluster *gocql.ClusterConfig) (uint64, uint64, error) {
	var (
		firstLedgerIdx  uint64
		latestLedgerIdx uint64
	)

	session, err := cluster.CreateSession()
	if err != nil {
		log.Fatalf("Failed to create session: %v", err)
	}

	defer session.Close()

	if err := session.Query("select sequence from ledger_range where is_latest = ?", false).Scan(&firstLedgerIdx); err != nil {
		return 0, 0, err
	}

	if err := session.Query("select sequence from ledger_range where is_latest = ?", true).Scan(&latestLedgerIdx); err != nil {
		return 0, 0, err
	}
	return firstLedgerIdx, latestLedgerIdx, nil
}

var (
	clusterHosts  = kingpin.Arg("hosts", "Your database nodes, comma separated (IPs for ScyllaDB, AWS endpoint for Keyspaces)").Required().String()
	fromLedgerIdx = kingpin.Flag("fromLedgerIdx", "Sets the smallest ledger_index to validate").Short('f').Required().Uint64()
	toLedgerIdx   = kingpin.Flag("toLedgerIdx", "Sets the largest ledger_index to validate").Short('e').Default("0").Uint64()
	//----------------transactions table----------------
	tx            = kingpin.Flag("tx", "Whether to do tx validation").Default("false").Bool()
	txSkipSha     = kingpin.Flag("txSkipSha", "Whether to skip SHA hash for tx validation").Default("false").Bool()
	step          = kingpin.Flag("step", "Set the tx numbers to be validated concurrently").Short('s').Default("50").Int()
	txSkipNFT     = kingpin.Flag("txSkipNFT", "Whether to skip NFT check for tx validation").Default("false").Bool()
	txSkipAccount = kingpin.Flag("txSkipAccount", "Whether to skip account_tx check for tx validation").Default("false").Bool()
	NFTUriFix     = kingpin.Flag("NFTUriFix", "Whether to fix NFT uri").Default("false").Bool()

	//----------------objects + successor----------------
	cursors = kingpin.Flag("cursors", "Set the diff numbers to be used to loading ledger in parallel").Short('d').Default("16").Uint32()
	objects = kingpin.Flag("objects", "Whether to do objects validation").Default("false").Bool()

	//----------------diff table---------------
	diff   = kingpin.Flag("diff", "Whether to do diff table validation").Default("false").Bool()
	txDiff = kingpin.Flag("txDiff", "Whether to do diff table validation from Tx").Default("false").Bool()

	//----------------ledger_hash table----------------
	ledgerHash    = kingpin.Flag("ledgerHash", "Whether to do ledger_hash table validation").Default("false").Bool()
	ledgerHashFix = kingpin.Flag("ledgerHashFix", "Whether to do ledger_hash table validation and fix it in place").Default("false").Bool()
	allowWrites   = kingpin.Flag("allow-writes", "Required with --NFTUriFix or --ledgerHashFix, which write to the database").Default("false").Bool()

	clusterTimeout    = kingpin.Flag("timeout", "Maximum duration for query execution in millisecond").Short('t').Default("90000").Int()
	clusterCQLVersion = kingpin.Flag("cql-version", "The CQL version to use").Short('l').Default("3.0.0").String()
	keyspace          = kingpin.Flag("keyspace", "Keyspace to use").Short('k').Required().String()
	userName          = kingpin.Flag("username", "Username to use when connecting to the cluster").String()
	password          = kingpin.Flag("password", "Password to use when connecting to the cluster (or set DB_CHECKER_PASSWORD to keep it out of the shell history)").Envar("DB_CHECKER_PASSWORD").String()

	awsKeyspaces = kingpin.Flag("aws-keyspaces", "Enable AWS Keyspaces specific connection settings (TLS, port 9142).").Default("false").Bool()
	certPath     = kingpin.Flag("cert-path", "Path to the Amazon Keyspaces certificate file (e.g., sf-class2-root.crt). Required if --aws-keyspaces is set.").String()
)

func main() {
	log.SetOutput(os.Stdout)
	log.SetFlags(log.LstdFlags | log.Lshortfile)
	kingpin.Parse()

	if (*NFTUriFix || *ledgerHashFix) && !*allowWrites {
		log.Fatalf("--NFTUriFix and --ledgerHashFix write to the database: add --allow-writes if you really want that")
	}

	if *tx && *objects && (*ledgerHash || *ledgerHashFix) {
		log.Fatalf("Can't check transactions / objects / ledger_hash at the same time")
	}

	hosts := strings.Split(*clusterHosts, ",")
	cluster := gocql.NewCluster(hosts...)
	cluster.Timeout = time.Duration(*clusterTimeout * 1000 * 1000)
	cluster.NumConns = 1
	cluster.CQLVersion = *clusterCQLVersion
	cluster.Keyspace = *keyspace
	// Retry failed reads instead of aborting: a single timeout would otherwise end a long run
	// (the checks call log.Fatal on any read error other than "not found").
	cluster.RetryPolicy = &gocql.ExponentialBackoffRetryPolicy{NumRetries: 5, Min: 200 * time.Millisecond, Max: 10 * time.Second}

	if *awsKeyspaces {
		log.Println("AWS Keyspaces mode enabled. Applying TLS and specific port settings.")
		cluster.Port = 9142
		cluster.Consistency = gocql.LocalQuorum
		cluster.DisableInitialHostLookup = false

		if *certPath == "" {
			log.Fatal("Error: --cert-path must be provided when using the --aws-keyspaces flag.")
		}

		cluster.SslOpts = &gocql.SslOptions{
			CaPath:                 *certPath,
			EnableHostVerification: false,
		}
	} else {
		log.Println("ScyllaDB mode enabled.")
		cluster.Port = 9042
	}

	if *userName != "" {
		cluster.Authenticator = gocql.PasswordAuthenticator{
			Username: *userName,
			Password: *password,
		}
	}

	earliestLedgerIdxInDB, latestLedgerIdxInDB, err := getLedgerRange(cluster)
	if err != nil {
		log.Fatalf("DB is not available: %v", err)
	}

	log.Printf("Available ledgers in DB: [%d, %d]\n", earliestLedgerIdxInDB, latestLedgerIdxInDB)

	if *toLedgerIdx == 0 {
		*toLedgerIdx = latestLedgerIdxInDB
	}

	if *fromLedgerIdx == 0 {
		*fromLedgerIdx = earliestLedgerIdxInDB
	}

	if *fromLedgerIdx > *toLedgerIdx {
		log.Fatalf("Invalid range: fromLedgerIdx %d > toLedgerIdx %d\n", *fromLedgerIdx, *toLedgerIdx)
	}

	if earliestLedgerIdxInDB > *fromLedgerIdx || latestLedgerIdxInDB < *fromLedgerIdx || earliestLedgerIdxInDB > *toLedgerIdx || latestLedgerIdxInDB < *toLedgerIdx {
		log.Fatalf("Requested sequence [%d,%d] not in the DB range %d-%d\n", *fromLedgerIdx, *toLedgerIdx, earliestLedgerIdxInDB, latestLedgerIdxInDB)
	}

	//start checking from ledgerIndex, stop when the process ends
	mismatchCh := make(chan uint64)
	cluster.NumConns = 50

	if *objects {
		go func() {
			log.Printf("Checking objects from range: %d to %d\n", *fromLedgerIdx, *toLedgerIdx)
			session, err := cluster.CreateSession()
			if err != nil {
				log.Fatal(err)
			}
			defer session.Close()
			seq := checkingStatesFromLedger(session, *fromLedgerIdx, *toLedgerIdx, *cursors)
			mismatchCh <- seq
		}()
	} else if *tx {
		go func() {
			log.Printf("Checking tx from range: %d to %d\n", *fromLedgerIdx, *toLedgerIdx)
			session, err := cluster.CreateSession()
			if err != nil {
				log.Fatal(err)
			}
			defer session.Close()
			mismatch := checkingTransactionsFromLedger(session, *fromLedgerIdx, *toLedgerIdx, *step, *txSkipSha, *txSkipAccount, *txSkipNFT, *NFTUriFix, !*txDiff)
			log.Printf("Checking ledger hash from range: %d to %d\n", *fromLedgerIdx, *toLedgerIdx)
			mismatchCh <- mismatch
		}()
	} else if *diff {
		go func() {
			log.Printf("Checking diff from range: %d to %d\n", *fromLedgerIdx, *toLedgerIdx)
			session, err := cluster.CreateSession()
			if err != nil {
				log.Fatal(err)
			}
			defer session.Close()
			mismatch := checkingDiff(session, *fromLedgerIdx, *toLedgerIdx, *cursors)
			mismatchCh <- mismatch
		}()
	} else {
		log.Fatalf("No validation type is selected")
	}
	mismatch := <-mismatchCh
	log.Printf("Finish check from %d to %d : mismatches %d", *fromLedgerIdx, *toLedgerIdx, mismatch)
	if !printSummary(*fromLedgerIdx, *toLedgerIdx) {
		os.Exit(1)
	}
}
