//go:build integration

package integration

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/withdrawalprobe"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/xssnick/tonutils-go/ton/wallet"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// Explicit testnet-only exercise. Supply a finalized payment to the dedicated
// V4R2 treasury. Keep the same hash marker after any ambiguous broadcast.
func TestTONSurplusLive(t *testing.T) {
	marker := os.Getenv("DEXWALLET_TEST_TON_SURPLUS_HASH_FILE")
	if marker == "" {
		t.Skip("explicit isolated TON testnet refund required")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("existing signed refund, check original hash")
	}
	const owner = "0:a393a594688a53f6138d88f3447a8991093cc387f0463d0acd955289fadbef7a"
	const sponsor = "0:946a8fab314a8d2b92104dc2f3a8253bc6ccbdf7a964148ab895d6faa6bf2212"
	const name = "ton_surplus_live"
	incoming := os.Getenv("DEXWALLET_TEST_TON_SURPLUS_INCOMING")
	raw, err := os.ReadFile(os.Getenv("DEXWALLET_TEST_TON_SURPLUS_USER_FILE"))
	if err != nil {
		t.Fatal(err)
	}
	defer clear(raw)
	var secrets struct{ UserMnemonic []string }
	if err = json.Unmarshal(raw, &secrets); err != nil {
		t.Fatal(err)
	}
	payer, err := wallet.SeedToPrivateKey(secrets.UserMnemonic, "", false)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(payer)
	key, err := withdrawalprobe.ReadTONTestKey(os.Getenv("DEXWALLET_TEST_TON_SURPLUS_KEY_FILE"))
	if err != nil {
		t.Fatal(err)
	}
	defer clear(key)
	jetton := os.Getenv("DEXWALLET_TEST_TON_SURPLUS_USDT") == "1"
	asset, amount, principal, master := chainassets.TONTestnetNative, "12000000", "7000000", ""
	send, capAtoms, budget := int64(4000000), int64(1000000), int64(1000000)
	var prices *chainassets.DepositQuoteConfig
	if jetton {
		asset, amount, principal, master = chainassets.TONDepositTestUSDT, "60000", "10000", chainassets.TONDepositTestMaster
		send, capAtoms, budget = 25000, 25000, 10000000
		now := time.Now().Unix()
		prices = &chainassets.DepositQuoteConfig{Version: "surplus-test", AsOf: now - 5, ValidUntil: now + 600, Assets: []chainassets.DepositQuoteRate{
			{AssetID: chainassets.TONTestnetNative, USDPerCoin: "2.5", EstimatedGas: "0"},
			{AssetID: asset, USDPerCoin: "1", EstimatedGas: "0"},
		}}
	}
	chain, err := chainassets.New(chainassets.Config{Timeout: 30 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.TONTestnet, TestUSDTContract: master, URL: "https://testnet.toncenter.com", APIKey: os.Getenv("DEXWALLET_CHAIN_TON_TESTNET_API_KEY")}}, DepositQuotes: prices}, wdTestLimiter{})
	if err != nil {
		t.Fatal(err)
	}
	defer chain.Close()
	ctx, db, _, s, _ := settlementFixture(t, name, false)
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'ton-test')")
	admin := reviewAdmin(t, db, s, testRun.Name("redis", name))
	// A saved pair is useful when the public adjacentTransactions index times out.
	// Both transactions and their block still go through the real verifier.
	var source chainreceipt.TONSource = chain
	if path := os.Getenv("DEXWALLET_TEST_TON_SURPLUS_EVIDENCE_FILE"); path != "" {
		evidence, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		archived := &tonReceiptSource{catalog: chain.Catalog()}
		if e = json.Unmarshal(evidence, &archived.proof); e != nil {
			t.Fatal(e)
		}
		source = archived
	}
	receipts := chainreceipt.NewTON(sqlx.NewSqlConnFromDB(db), transaction.New(db), source)
	entry, err := receipts.Record(ctx, chainreceipt.TONRequest{Network: chainassets.TONTestnet, Hash: incoming, AssetID: asset, Recipient: sponsor, Atoms: amount})
	if err != nil || entry.Receipt.Event.SourceOwner != owner {
		t.Fatal("payment", err)
	}
	cmd := prepareSurplusReview(t, ctx, db, s, admin, entry.Receipt, principal)
	if err = s.ReviewSurplus(ctx, admin, cmd, "", bo.SurplusPayer); err != nil {
		t.Fatal("review", err)
	}
	actor := user.Actor{UserID: 1, AuthVersion: 1}
	idx, err := s.Idx(bo.Product, 1)
	if err != nil {
		t.Fatal(err)
	}
	proof := bo.TONSurplusAccess{Asset: asset, Wallet: owner, PublicKey: hex.EncodeToString(payer.Public().(ed25519.PublicKey)), Until: time.Now().Add(5 * time.Minute).Unix()}
	proof.Signature = hex.EncodeToString(ed25519.Sign(payer, []byte(proof.Message(idx))))
	cfg := chainassets.TONWithdrawalConfig{Treasury: sponsor, TonAPIURL: "https://testnet.tonapi.io", FeeBudgetNano: 1000000, JettonFeeBudgetNano: budget}
	q, err := s.QuoteTONSurplus(ctx, chain, cfg, actor, proof, cmd.EventIdx)
	if err != nil || q.Wallet != owner || q.Asset != asset || q.Send != send || q.TotalCap != capAtoms || q.Incoming != incoming {
		t.Fatal("quote", err)
	}
	t.Log("quote", q.Send, q.EstimatedGain, q.Budget, q.EstimatedFee, q.EstimatedFunding)
	_, err = s.AuthorizeTONSurplus(ctx, actor, q.EventIdx, q.QuoteIdx, hex.EncodeToString(ed25519.Sign(payer, []byte(q.Message()))), q.NeedsFundingConsent())
	if err != nil {
		t.Fatal("authorize", err)
	}
	time.Sleep(2 * time.Second)
	v, err := s.TONSurplusReturns().Sign(ctx, chain, incoming, q.QuoteIdx, key, budget, cfg.TonAPIURL)
	if err != nil || v.State != bo.SurplusPaying || v.Outgoing == "" {
		t.Fatal("sign", err)
	}
	hash := v.Outgoing
	f, err := os.OpenFile(marker, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString(hash + "\n")
	if closeErr := f.Close(); err != nil || closeErr != nil {
		t.Fatal(err, closeErr)
	}
	t.Log("signed", hash)
	ctx, cancel := context.WithTimeout(ctx, 7*time.Minute)
	defer cancel()
	// This fresh intent has never been submitted. Broadcast exactly once,
	// then use only the observation path, including on a lost response.
	exec := bo.NewTestnetTONSurplusReturns(db)
	sender, err := chainsend.NewTON(chainsend.NewStore(sqlx.NewSqlConnFromDB(db), transaction.New(db)), chainsend.Wallet{PublicKey: key.Public().(ed25519.PublicKey), SubwalletID: wallet.DefaultSubwallet, JettonMaster: master}, nil, chain)
	if err != nil {
		t.Fatal(err)
	}
	sender.WithTONSurplus(exec)
	if _, err = sender.Execute(ctx, chainsend.TONSurplusPrefix+q.QuoteIdx); err != nil {
		t.Log("submit", err)
	}
	observer := &tonSurplusObserver{Service: chain, marker: marker}
	for {
		v, err = exec.Step(ctx, observer, incoming, q.QuoteIdx, hash, true)
		if err == nil && v.State != bo.SurplusPaying {
			break
		}
		if ctx.Err() != nil {
			t.Fatal("observe", hash, err)
		}
		t.Log("observing original", err)
		time.Sleep(8 * time.Second)
	}
	expectedCharge := v.LastFee.Int64
	if jetton {
		if q.EstimatedFunding > 0 {
			expectedCharge += v.LastFunding
		}
		expectedCharge = expectedCharge * 25 / 10000
		if v.Gain != send {
			t.Fatal("token delivery differs", v.Gain)
		}
	}
	if v.State != bo.SurplusResidual || v.Sent != strconv.FormatInt(send, 10) || v.Gain <= 0 || v.Gain > q.Send || !v.LastFee.Valid || v.Charged != expectedCharge || v.Pending != strconv.FormatInt(capAtoms-v.Charged, 10) {
		t.Fatal("unexpected settlement", v)
	}
	again, err := bo.NewTestnetTONSurplusReturns(db).Step(ctx, chain, incoming, q.QuoteIdx, hash, false)
	if err != nil || again != v {
		t.Fatal("recovery", err)
	}
	var receipt string
	var submits, storage, vouchers int64
	err = db.QueryRow(`SELECT p.recovery_receipt_hash,p.attempts,a.storage_nano,(SELECT COUNT(*) FROM ledger_voucher) FROM chain_send_intent p JOIN chain_ton_surplus_attempt a ON a.intent_id=p.id WHERE p.body_hash=?`, hash).Scan(&receipt, &submits, &storage, &vouchers)
	if err != nil || submits != 1 || vouchers != 0 {
		t.Fatal("duplicate or USD change", err, submits, vouchers)
	}
	t.Log("verified", receipt, "network", v.LastFee.Int64, "funding", v.LastFunding, "gain", v.Gain, "fee", v.Charged, "storage", storage, "pending", v.Pending, "submits", submits)
}

type tonSurplusObserver struct {
	*chainassets.Service
	marker string
}

func (o *tonSurplusObserver) ReadTONSurplusEvidence(ctx context.Context, q chainassets.TONSurplusLookup) (chainassets.TONEvidence, error) {
	raw, err := os.ReadFile(o.marker + ".evidence.json")
	if os.IsNotExist(err) {
		return o.Service.ReadTONSurplusEvidence(ctx, q)
	}
	var e chainassets.TONEvidence
	if err != nil {
		return e, err
	}
	err = json.Unmarshal(raw, &e)
	return e, err
}

// Re-read the Dec 24 testnet transfer through direct transaction lookups.
// This probe accepts no seed and never constructs an outgoing message.
type verifiedSurplusPair struct{ *chainassets.Service }

func (s verifiedSurplusPair) ReadTONSurplusEvidence(ctx context.Context, q chainassets.TONSurplusLookup) (chainassets.TONEvidence, error) {
	if q.AssetID == chainassets.TONDepositTestUSDT {
		return s.ReadTONJettonPair(ctx, "fdc53ba45b44a84caabf52d1cc57a35cf01a27b18a3ae5cc93d0787282c8bd5b", "caa8935aa5adcac3775e1f468600604d7b026c9f9b41b3f350356122c3ab2807", q.Recipient)
	}
	return s.ReadTONNativePair(ctx, "3d4b3bacee10387b370d5cabd469eddb5f939e9c471e4b8fef6f96b3deef9694", "6098d2d5d9eae58d87cf669603ffb3c2758288c923b12368c451cadf9d246639")
}

func readOnlyTONSurplus(t *testing.T, name string, pair bool) *chainreceipt.TONService {
	t.Helper()
	flag := "DEXWALLET_TEST_TON_SURPLUS_READ_WINDOW"
	if pair {
		flag = "DEXWALLET_TEST_TON_SURPLUS_READ_PAIR"
	}
	if os.Getenv(flag) != "1" {
		t.Skip("explicit public TON Testnet queries only")
	}
	chain, err := chainassets.New(chainassets.Config{Timeout: 30 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.TONTestnet, TestUSDTContract: chainassets.TONDepositTestMaster, URL: "https://testnet.toncenter.com", APIKey: os.Getenv("DEXWALLET_CHAIN_TON_TESTNET_API_KEY")}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { chain.Close() })
	var source chainreceipt.TONSource = chain
	if pair {
		source = verifiedSurplusPair{chain}
	}
	db, _ := userDatabase(t, name)
	return chainreceipt.NewTON(sqlx.NewSqlConnFromDB(db), transaction.New(db), source)
}

func TestTONSurplusReadPair(t *testing.T) {
	verifyNativeSurplus(t, readOnlyTONSurplus(t, "ton_surplus_pair", true))
}

func TestTONSurplusReadWindow(t *testing.T) {
	verifyNativeSurplus(t, readOnlyTONSurplus(t, "ton_surplus_window", false))
}

func verifyNativeSurplus(t *testing.T, receipts *chainreceipt.TONService) {
	t.Helper()
	ctx := context.Background()
	req := chainreceipt.TONSentRequest{Sender: "0:946a8fab314a8d2b92104dc2f3a8253bc6ccbdf7a964148ab895d6faa6bf2212", Recipient: "0:a393a594688a53f6138d88f3447a8991093cc387f0463d0acd955289fadbef7a", Atoms: "4000000", BodyHash: "d19c395e075e7a7e9114f3bb57d97e021bef35a37dff80cc91f8d537658a4e23"}
	stored, _, err := receipts.RecordSurplus(ctx, chainreceipt.TONJettonSentRequest{TONSentRequest: req, AssetID: chainassets.TONTestnetNative}, chainreceipt.TONWithdrawalWallet{ValidUntil: 1798097769})
	if err != nil {
		t.Fatal(err)
	}
	cost, err := receipts.StoredNativeWithdrawalCost(ctx, req, stored.Receipt.Transaction.Signature)
	if err != nil || cost.RecipientTx != "6098d2d5d9eae58d87cf669603ffb3c2758288c923b12368c451cadf9d246639" || cost.ChargeableNano != "387735" || cost.RecipientGainNano != "3963572" || cost.StorageNano != "27" {
		t.Fatal(cost, err)
	}
	req.BodyHash = req.Sender[2:]
	if _, err = receipts.StoredNativeWithdrawalCost(ctx, req, stored.Receipt.Transaction.Signature); err == nil {
		t.Fatal("substituted refund body")
	}
}

func TestTONUSDTSurplusReadPair(t *testing.T) {
	verifyUSDTSurplus(t, readOnlyTONSurplus(t, "ton_usdt_pair", true))
}

func TestTONUSDTSurplusReadWindow(t *testing.T) {
	verifyUSDTSurplus(t, readOnlyTONSurplus(t, "ton_usdt_window", false))
}

func verifyUSDTSurplus(t *testing.T, receipts *chainreceipt.TONService) {
	t.Helper()
	ctx := context.Background()
	req := chainreceipt.TONJettonSentRequest{TONSentRequest: chainreceipt.TONSentRequest{Sender: "0:946a8fab314a8d2b92104dc2f3a8253bc6ccbdf7a964148ab895d6faa6bf2212", Recipient: "0:a393a594688a53f6138d88f3447a8991093cc387f0463d0acd955289fadbef7a", Atoms: "25000", BodyHash: "2542e71936c48d8be27c1a32db8d0d055ceaa9326a4fc27d3c6d5bf2cc007ab8"},
		Master: chainassets.TONDepositTestMaster, AssetID: chainassets.TONDepositTestUSDT, Wallet: "0:67e3cb5a0100716f20507fac834c6a96b2f146c72411ec57ee7416a5bd8f1325", AttachTON: "50000000", ForwardTON: "1", QueryID: "1798100096"}
	_, cost, err := receipts.RecordSurplus(ctx, req, chainreceipt.TONWithdrawalWallet{ValidUntil: 1798100096})
	if err != nil || cost.RecipientTx != "caa8935aa5adcac3775e1f468600604d7b026c9f9b41b3f350356122c3ab2807" || cost.NetworkNano != "2769816" || cost.FundingNano != "14129" || cost.PlatformStorageNano != "18" {
		t.Fatal("Jetton refund cost", cost.NetworkNano, cost.FundingNano, cost.PlatformStorageNano, err)
	}
	if _, _, err = receipts.StoredJettonWithdrawal(ctx, req, cost.Evidence()); err != nil {
		t.Fatal(err)
	}
	req.Atoms = "25001"
	if _, _, err = receipts.StoredJettonWithdrawal(ctx, req, cost.Evidence()); err == nil {
		t.Fatal("changed Jetton principal accepted")
	}
}
