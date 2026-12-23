//go:build integration

package integration

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/mr-tron/base58"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// Only disposable project Devnet accounts. A new invocation spends test SOL.
func TestDevnetSurplusLive(t *testing.T) {
	testSurplusLive(t, "surplus_live", chainassets.SolanaDevnetSOL, "DEXWALLET_TEST_SOL_SURPLUS_EXECUTE")
}

func TestDevnetUSDCSurplusLive(t *testing.T) {
	testSurplusLive(t, "usdc_surplus_live", chainassets.SolanaDevnetUSDC, "DEXWALLET_TEST_USDC_SURPLUS_EXECUTE")
}

func TestDevnetTestUSDTSurplusLive(t *testing.T) {
	testSurplusLive(t, "usdt_surplus_live", merchantTestUSDT, "DEXWALLET_TEST_USDT_SURPLUS_EXECUTE")
}

func testSurplusLive(t *testing.T, name, asset, execute string) {
	t.Helper()
	if os.Getenv(execute) != "1" {
		t.Skip("requires explicit Devnet execution")
	}
	const (
		wallet    = "9ucco3Ath4uS71gyfHggdo9jXzUnhkRr5oPHp8qVUVGf"
		sponsor   = "DcfKLiLsSsoJrrf3t6QXwkjfUarE4yW5sKjzF7xBQkPN"
		collector = "7Njq3pBVPhZWEoRh8w22eC2KBcGUhhCvwFFitsyTg7A5"
		gross     = "150000"
		principal = "100000"
	)
	raw, err := os.ReadFile(os.Getenv("DEXWALLET_TEST_SOL_SURPLUS_KEYS"))
	if err != nil {
		t.Fatal(err)
	}
	defer clear(raw)
	var keys struct{ User, Sponsor ed25519.PrivateKey }
	if json.Unmarshal(raw, &keys) != nil {
		t.Fatal("invalid Devnet key file")
	}
	defer clear(keys.User)
	defer clear(keys.Sponsor)
	for address, key := range map[string]ed25519.PrivateKey{wallet: keys.User, sponsor: keys.Sponsor} {
		if len(key) != ed25519.PrivateKeySize || !key.Equal(ed25519.NewKeyFromSeed(key.Seed())) || base58.Encode(key.Public().(ed25519.PublicKey)) != address {
			t.Fatal("wrong Devnet fixture")
		}
	}
	root, db, _, s, _ := settlementTreasuryFixture(t, name, false, settlementTreasury, asset)
	ctx, cancel := context.WithTimeout(root, 3*time.Minute)
	defer cancel()
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer'),(2,'second')")
	actor := reviewAdmin(t, db, s, testRun.Name("redis", name))
	now := time.Now().Unix()
	chain, err := chainassets.New(chainassets.Config{
		Networks: []chainassets.Endpoint{{Network: chainassets.SolanaDevnet, TestUSDTContract: liveTestUSDTMint, URL: "https://api.devnet.solana.com"}}, Timeout: 12 * time.Second,
		DepositQuotes: &chainassets.DepositQuoteConfig{
			Version: "app-refund", AsOf: now - 20, ValidUntil: now + 300,
			SolanaSOL: &chainassets.SolanaDepositFeeConfig{Recipient: collector, FeePayer: sponsor}, SolanaSOLReviewAfter: time.Minute,
			SolanaTestUSDT: &chainassets.SolanaDepositFeeConfig{Recipient: collector, FeePayer: sponsor}, SolanaTestUSDTReviewAfter: time.Minute,
			SolanaUSDC: &chainassets.SolanaDepositFeeConfig{Recipient: collector, FeePayer: sponsor}, SolanaUSDCReviewAfter: time.Minute,
			Assets: []chainassets.DepositQuoteRate{{AssetID: chainassets.SolanaDevnetSOL, USDPerCoin: "150", EstimatedGas: "0"},
				{AssetID: merchantTestUSDT, USDPerCoin: "0.98", EstimatedGas: "0"},
				{AssetID: chainassets.SolanaDevnetUSDC, USDPerCoin: "0.99", EstimatedGas: "0"}},
		},
	}, wdTestLimiter{})
	if err != nil {
		t.Fatal(err)
	}
	defer chain.Close()
	conn := sqlx.NewSqlConnFromDB(db)
	a := chainreceipt.NewAttribution(conn, chain.Catalog())
	if err = a.Register(ctx, chainassets.SolanaDevnet, collector, chainreceipt.SingleUseAddress); err != nil {
		t.Fatal(err)
	}
	q, err := a.Open(ctx, chainreceipt.ReceiveTerms{Key: "devnet-surplus", Purpose: chainreceipt.ReceiveMerchantPayment, BeneficiaryID: 1, Network: chainassets.SolanaDevnet, AssetID: asset, Payer: wallet, Recipient: collector, Atoms: principal, ExpiresAt: time.Now().Add(10 * time.Minute).Unix()})
	if err != nil {
		t.Fatal(err)
	}
	transfer, err := chain.SolReturnTransfer(ctx, q.AssetID, wallet, collector, gross)
	if err != nil || transfer.Fee > 10000 || transfer.CreateATA {
		t.Fatal("incoming fee", transfer.Fee, err)
	}
	sig := ed25519.Sign(keys.User, transfer.Message)
	k := bo.SurplusKey{Signature: base58.Encode(sig)}
	t.Log("Incoming", k.Signature)
	if err = chain.SubmitSolana(ctx, append(append([]byte{1}, sig...), transfer.Message...)); err != nil {
		t.Fatal(err)
	}
	receipts := chainreceipt.New(conn, transaction.New(db), chain)
	for {
		_, err = receipts.Record(ctx, chainreceipt.Request{Network: q.Network, Signature: k.Signature, AssetID: q.AssetID, Recipient: collector, Atoms: gross})
		if err == nil {
			break
		}
		if ctx.Err() != nil || !errors.Is(err, chainreceipt.ErrUnconfirmed) {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Second)
	}
	rows, _, _, err := s.AdminExceptions(ctx, actor, bo.ExceptionReceipts, 1, false)
	if err != nil || len(rows) != 1 || !rows[0].CanAllocate {
		t.Fatal(rows, err)
	}
	cmd := bo.ReceiptMatch{EventIdx: rows[0].Idx, RequestIdx: rows[0].RequestIdx, Signature: k.Signature, Reason: "verified test merchant overpayment"}
	if err = s.AllocateReceipt(ctx, actor, cmd); err != nil {
		t.Fatal(err)
	}
	if err = s.ReviewSurplus(ctx, actor, cmd, "", bo.SurplusPayer); err != nil {
		t.Fatal(err)
	}
	returns := s.SolSurplusReturns()
	account, access := surplusReader(t, s, keys.User)
	access.Asset = asset
	idx, _ := s.Idx(bo.Product, account.UserID)
	access.Signature = base58.Encode(ed25519.Sign(keys.User, []byte(access.Message(idx))))
	pending, more, err := s.ListSolSurplus(ctx, account, access, 1)
	if err != nil || more || len(pending) != 1 || pending[0].State != bo.SurplusReady || pending[0].Incoming != k {
		t.Fatal(pending, err)
	}
	request, err := s.QuoteSolSurplus(ctx, chain, account, access, pending[0].EventIdx)
	quote := request.Quote
	if err != nil || quote == nil || quote.Sponsor != sponsor || quote.Wallet != wallet || quote.Pending != "50000" || quote.Asset != asset || quote.NetworkFee > 10000 || quote.Funding != 0 {
		t.Fatal(quote, err)
	}
	want := quote.NetworkFee
	if asset == chainassets.SolanaDevnetUSDC {
		want = quote.NetworkFee * 150 / 990
	} else if asset == merchantTestUSDT {
		want = quote.NetworkFee * 150 / 980
	}
	if quote.TotalCap != want {
		t.Fatal("incorrect atomic fee", quote)
	}
	consent := base58.Encode(ed25519.Sign(keys.User, []byte(quote.Message())))
	accepted, err := s.AuthorizeSolSurplus(ctx, account, request.EventIdx, request.QuoteIdx, consent, false)
	if err != nil || accepted.State != bo.SurplusAuthorized {
		t.Fatal(accepted, err)
	}
	signed, err := returns.SignAccepted(ctx, chain, k, keys.Sponsor, 10000, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Log("Outgoing", signed.Outgoing, "Net", quote.Net, "Fee", quote.TotalCap)
	for {
		result, err := returns.Step(ctx, chain, k, signed.Outgoing)
		if err == nil && result.State == bo.SurplusReturned {
			break
		}
		if ctx.Err() != nil || result.State != bo.SurplusPaying || err != nil && !errors.Is(err, chainreceipt.ErrUnconfirmed) && !errors.Is(err, chainsend.ErrOutcomeUnknown) {
			t.Fatal(result, err)
		}
		time.Sleep(2 * time.Second)
	}
	again, err := bo.NewDevnetSurplusReturns(db).Step(ctx, chain, k, signed.Outgoing)
	if err != nil || again.Pending != "0" || again.ChargedAtoms != want || again.Outgoing != signed.Outgoing {
		t.Fatal(again, err)
	}
	paid, err := receipts.Find(ctx, q.Network, signed.Outgoing, 0)
	mint, _ := chainassets.SolanaTokenMint(asset)
	if err != nil || paid.Event.Mint != mint || paid.Event.AssetID != asset || paid.Event.Atoms != quote.Net || paid.Event.RecipientOwner != wallet {
		t.Fatal(paid, err)
	}
	items, _, err := s.ListSolSurplus(ctx, account, access, 1)
	if err != nil || len(items) != 1 || items[0].State != bo.SurplusReturned || items[0].Sent != quote.Net || items[0].LastFee.Int64 != quote.NetworkFee || items[0].Outgoing != signed.Outgoing {
		t.Fatal(items, err)
	}
	var payouts, vouchers int
	if err = db.QueryRow("SELECT (SELECT COUNT(*) FROM solana_payout),(SELECT COUNT(*) FROM ledger_voucher)").Scan(&payouts, &vouchers); err != nil || payouts != 1 || vouchers != 0 {
		t.Fatal(payouts, vouchers, err)
	}
	t.Log("Verified", paid.Transaction.Slot, paid.Event.Atoms, paid.Transaction.FeeAtoms, "pending", again.Pending, "payouts", payouts)
}
