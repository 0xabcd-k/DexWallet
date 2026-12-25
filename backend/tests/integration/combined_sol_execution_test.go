//go:build integration

package integration

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/mr-tron/base58"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func TestCombinedSolExecution(t *testing.T) {
	testCombinedExecution(t, chainassets.SolanaDevnetSOL)
}

func TestCombinedUSDCExecution(t *testing.T) {
	testCombinedExecution(t, chainassets.SolanaDevnetUSDC)
}

func TestCombinedTestUSDTExecution(t *testing.T) {
	testCombinedExecution(t, merchantTestUSDT)
}

func testCombinedExecution(t *testing.T, asset string) {
	t.Helper()
	for _, tc := range []struct{ name, decision string }{
		{"success", ""}, {"ordinary", deposit.SolGasOrdinaryFailure}, {"platform", deposit.SolGasPlatformFault},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withMerchantSolFixture(t, false, tc.decision != "", asset, "_"+tc.name, func(f merchantSolFixture, t *testing.T, ctx context.Context, _ int) {
				mustExec(t, f.db, "INSERT INTO merchant_webhook(merchant_id,version,endpoint) VALUES(1,1,'https://shop.example/receive')")
				f.checkCombined(t, ctx, tc.decision, asset != chainassets.SolanaDevnetSOL)
				var deliveries, expected int
				if tc.decision == "" {
					expected = 1
				}
				if err := f.db.QueryRow("SELECT COUNT(*) FROM merchant_delivery WHERE order_no='combined' AND amount_usd=0.03 AND state='pending' AND endpoint_version=1").Scan(&deliveries); err != nil || deliveries != expected {
					t.Fatal("combined payment must notify once for the full order only on success", deliveries, err)
				}
			})
		})
	}
}

func TestCombinedSolDevnet(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_COMBINED_SOL_EXECUTE") != "1" {
		t.Skip("requires a dedicated Devnet transfer")
	}
	withMerchantSolFixture(t, true, false, chainassets.SolanaDevnetSOL, "_mix", func(f merchantSolFixture, t *testing.T, ctx context.Context, _ int) {
		f.checkCombined(t, ctx, "", false)
	})
}

func TestCombinedUSDCDevnetExecution(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_COMBINED_USDC_EXECUTE") != "1" {
		t.Skip("requires a dedicated Devnet collection wallet and real test USDC transfers")
	}
	testCombinedTokenDevnet(t, chainassets.SolanaDevnetUSDC)
}

func TestCombinedTestUSDTDevnetExecution(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_COMBINED_TEST_USDT_EXECUTE") != "1" {
		t.Skip("requires dedicated Devnet test USDT wallets")
	}
	testCombinedTokenDevnet(t, merchantTestUSDT)
}

func testCombinedTokenDevnet(t *testing.T, asset string) {
	t.Helper()
	// Both orders pay the same wallet. A fixed test SOL rate makes the failure
	// reserve a full cent, so its release is observable even on a small order.
	for _, name := range []string{"open", "reuse"} {
		if !t.Run(name, func(t *testing.T) {
			merchantSolFixtureRounds(t, true, false, asset, "_x"+name, 1, "1800", func(f merchantSolFixture, t *testing.T, ctx context.Context, _ int) {
				f.checkCombined(t, ctx, "", name == "open")
			})
		}) {
			return
		}
	}
}

// The live variant signs only as the payer. The node simulates the reserved message;
// the sponsor never signs, submits or broadcasts it.
func TestCombinedUSDCDevnetAdmission(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_COMBINED_USDC_ADMISSION") != "1" {
		t.Skip("requires dedicated Devnet payer and RPC")
	}
	for _, tc := range []struct {
		name, owner string
		create      bool
	}{
		{"reuse", "BS8ixAGFJDWJT5i92GSUw5zWt1x2TtENQG4HTQaHMkvr", false},
		{"open", "ChgLxYVNZWx1PJMxwT7WLaGtFhme7jgM4bo6uGwieinR", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DEXWALLET_TEST_MERCHANT_USDC_RECIPIENT", tc.owner)
			withMerchantSolFixture(t, true, false, chainassets.SolanaDevnetUSDC, "_"+tc.name, func(f merchantSolFixture, t *testing.T, ctx context.Context, _ int) {
				q := f.acceptCombined(t, ctx)
				if q.SolBlockhashSlot <= 0 || (q.AccountFunding != "0") != tc.create {
					t.Fatal("unexpected USDC payment window or ATA", q.SolBlockhashSlot, q.AccountFunding)
				}
				var state string
				if err := f.db.QueryRow("SELECT execution_state FROM sol_deposit_order WHERE quote_idx=? AND tx_signature IS NULL", q.QuoteIdx).Scan(&state); err != nil || state != deposit.SolWaiting {
					t.Fatal(state, err)
				}
				t.Logf("quote=%s slot=%d amount_usdc=%s platform_funding_sol=%s state=%s", q.QuoteIdx, q.SolBlockhashSlot, q.PayQuantity, q.AccountFunding, state)
			})
		})
	}
}

func TestCombinedUSDCOriginalWindow(t *testing.T) {
	testCombinedTokenWindow(t, chainassets.SolanaDevnetUSDC)
}

func TestCombinedTestUSDTOriginalWindow(t *testing.T) {
	testCombinedTokenWindow(t, merchantTestUSDT)
}

func testCombinedTokenWindow(t *testing.T, asset string) {
	t.Helper()
	withMerchantSolFixture(t, false, false, asset, "_window", func(f merchantSolFixture, t *testing.T, ctx context.Context, _ int) {
		q := f.acceptCombined(t, ctx)
		msg, err := base64.StdEncoding.DecodeString(q.SolMessage)
		if err != nil {
			t.Fatal(err)
		}
		userSig, sponsorSig := ed25519.Sign(f.payer, msg), ed25519.Sign(f.sponsor, msg)
		wire, hash, err := q.CombinedSolExpiryWire(base58.Encode(userSig), base58.Encode(sponsorSig))
		if err != nil || hash != "F1VvomZpGxaB9taEwSuT1WwAaqP99RYjQXoEkodmvxhA" || q.SolBlockhashSlot != 1000 || !bytes.Equal(wire, append(append(append([]byte{2}, sponsorSig...), userSig...), msg...)) {
			t.Fatal("wrong signed SPL expiry window", hash, err)
		}
	})
}

const combinedTestToken = "21f3bc708baf1291abff90346901d803"

func (f merchantSolFixture) fundPayer(t *testing.T) {
	t.Helper()
	ledger := ledgerFixture{db: f.db, accounts: f.ledger, tx: f.tx}
	if _, err := ledger.post(funding(900, 1, "1.00")); err != nil {
		t.Fatal(err)
	}
}

func (f merchantSolFixture) reserveCombined(t *testing.T, ctx context.Context) chainassets.DepositPreview {
	t.Helper()
	const token = combinedTestToken
	const principal = "0.01"
	db, s := f.db, f.service
	mustExec(t, db, `INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at)
 VALUES(1,'combined','Shop','Book',0.03,15,'combined',?,'https://example.test','open',UTC_TIMESTAMP(3)+INTERVAL 15 MINUTE)`, token)
	f.fundPayer(t)
	actor := user.Actor{UserID: 1, AuthVersion: 1}
	wallet := base58.Encode(f.payer.Public().(ed25519.PublicKey))
	offer, err := s.PreviewCombinedSol(ctx, f.chain, actor, token, principal, wallet, f.asset, true)
	if err != nil || offer.QuoteIdx == "" {
		t.Fatal("combined offer", err)
	}
	idx, cap := offer.QuoteIdx, offer.Estimate.FailureCapUSD.StringFixed(2)
	_, err = s.PrepareCombinedSigning(ctx, actor, token, idx, f.asset)
	if err == nil {
		t.Fatal("issued signing terms before reservation")
	}
	if _, err = s.ReserveCombinedSolana(ctx, f.chain, actor, token, idx, principal, cap, f.asset); err != nil {
		t.Fatal(err)
	}
	q, err := s.PrepareCombinedSigning(ctx, actor, token, idx, f.asset)
	if err != nil || q.TargetUSD != "0.02" || q.CombinedBalanceUSD != principal || q.SolFailureFeeCapUSD != cap || q.WalletAddress != wallet || q.PayQuantity != offer.Estimate.Snapshot.PayQuantity {
		t.Fatal("wrong signing terms", err)
	}
	if _, err = s.PrepareCombinedSigning(ctx, user.Actor{UserID: 2}, token, idx, f.asset); err == nil {
		t.Fatal("disclosed original message to another payer")
	}
	return q
}
func (f merchantSolFixture) acceptCombined(t *testing.T, ctx context.Context) chainassets.DepositPreview {
	t.Helper()
	q := f.reserveCombined(t, ctx)
	s, db, idx, cap := f.service, f.db, q.QuoteIdx, q.SolFailureFeeCapUSD
	actor := user.Actor{UserID: 1, AuthVersion: 1}
	const token = combinedTestToken
	msg, err := base64.StdEncoding.DecodeString(q.SolMessage)
	if err != nil {
		t.Fatal(err)
	}
	sig := base58.Encode(ed25519.Sign(f.payer, msg))
	wrong := base58.Encode(ed25519.Sign(f.payer, []byte("other order")))
	if _, err = s.AuthorizeCombinedSolana(ctx, f.chain, actor, token, idx, wrong, cap, f.asset); err == nil {
		t.Fatal("accepted another order signature")
	}
	if _, err = s.AuthorizeCombinedSolana(ctx, f.chain, actor, token, idx, sig, "", f.asset); err == nil {
		t.Fatal("accepted missing fee consent")
	}
	for range 2 {
		row, e := s.AuthorizeCombinedSolana(ctx, f.chain, actor, token, idx, sig, cap, f.asset)
		if e != nil || row.SolQuoteIdx.String != idx || row.State != model.OrderProcessing {
			t.Fatal("admission or replay", e)
		}
	}
	if _, err = s.AuthorizeSol(ctx, f.chain, actor, token, idx, sig, cap); err == nil {
		t.Fatal("combined signature accepted by standalone checkout")
	}
	if _, err = s.ReleaseCombinedSolana(ctx, actor, token, idx, f.asset); err == nil {
		t.Fatal("released accepted signature")
	}
	if !f.live {
		var reservedAt, expiresAt time.Time
		if err = db.QueryRow("SELECT reserved_at,expires_at FROM merchant_combined_sol_quote WHERE quote_idx=?", idx).Scan(&reservedAt, &expiresAt); err != nil {
			t.Fatal(err)
		}
		// Move just the reservation deadline past the scanner clock; execution terms are immutable.
		mustExec(t, db, "UPDATE merchant_combined_sol_quote SET expires_at=UTC_TIMESTAMP(3)-INTERVAL 1 SECOND,reserved_at=UTC_TIMESTAMP(3)-INTERVAL 2 SECOND WHERE quote_idx=?", idx)
		if found, e := s.ExpireUnsignedCombinedSol(ctx); e != nil || found {
			t.Fatal("expiry released accepted signature", found, e)
		}
		mustExec(t, db, "UPDATE merchant_combined_sol_quote SET reserved_at=?,expires_at=? WHERE quote_idx=?", reservedAt, expiresAt, idx)
	}
	return q
}

func (f merchantSolFixture) checkCombined(t *testing.T, ctx context.Context, decision string, createATA bool) {
	t.Helper()
	q := f.acceptCombined(t, ctx)
	db, s, idx := f.db, f.service, q.QuoteIdx
	actor := user.Actor{UserID: 1, AuthVersion: 1}
	payment, err := q.MerchantSolPayment()
	if err != nil {
		t.Fatal(err)
	}
	checkFunds := func(avail, held string) {
		t.Helper()
		var ok bool
		if e := db.QueryRow("SELECT balance=? AND held_balance=? FROM user_account WHERE user_id=1 AND kind='usd_balance'", avail, held).Scan(&ok); e != nil || !ok {
			t.Fatal("incorrect balance", avail, held, e)
		}
	}
	if f.asset != chainassets.SolanaDevnetSOL {
		expectedAtoms := uint64(39175)
		if f.asset == merchantTestUSDT {
			expectedAtoms = 38776
		}
		if payment.Terms.TokenAssetID != f.asset || payment.Terms.TokenAtoms != expectedAtoms || payment.Terms.FeeLamports != 10000 ||
			(payment.Terms.MaxFundingLamports > 0) != createATA || q.SolFailureFeeCapUSD != "0.01" {
			t.Fatal("unexpected SPL authorization", payment.Terms, q.SolFailureFeeCapUSD)
		}
		checkFunds("0.98", "0.02")
	}
	net := deposit.SolDepositNetwork(&merchantTestNetwork{Service: f.chain, failed: f.failed})
	if f.live {
		net = &lostDevnetAck{Service: f.chain}
	}
	worker := func() *deposit.SolExecution {
		t.Helper()
		w, e := deposit.NewSolExecution(sqlx.NewSqlConnFromDB(db), net, idx, payment.Terms, f.sponsor)
		if e != nil {
			t.Fatal(e)
		}
		return w
	}
	work := worker()
	first, err := work.Step(ctx)
	if err != nil || !first.TxSignature.Valid || first.ExecutionState != deposit.SolSigned {
		t.Fatal("sponsor signature", err)
	}
	original := first.TxSignature.String
	t.Logf("quote=%s merchant=%s original_tx=%s", idx, q.MerchantOrderIdx, original)
	if _, err = work.Step(ctx); !errors.Is(err, errLostDevnetAck) {
		if !f.live || err == nil {
			t.Fatal("missing lost broadcast acknowledgement", err)
		}
		t.Logf("broadcast uncertain, recovering original transaction: %v", err)
	}
	if err = deposit.SettleMerchantSol(ctx, f.tx, f.ledger, idx, q.MerchantOrderIdx); !errors.Is(err, deposit.ErrSolNotFinalized) {
		t.Fatal("settled pending receipt", err)
	}
	work = worker()
	for {
		rec, e := work.Step(ctx)
		if rec == nil || rec.TxSignature.String != original {
			t.Fatal("changed original transaction", e)
		}
		if e == nil && (rec.ExecutionState == deposit.SolFinalized || rec.ExecutionState == deposit.SolFailed) {
			if f.failed != (rec.ExecutionState == deposit.SolFailed) {
				t.Fatal("wrong outcome", rec.ExecutionState)
			}
			funding := payment.Terms.MaxFundingLamports
			if f.failed {
				funding = 0
			}
			if rec.ActualFundingLamports != funding || rec.ActualLamportsFee != payment.Terms.FeeLamports {
				t.Fatal("unexpected account funding or network fee", rec.ActualFundingLamports, rec.ActualLamportsFee)
			}
			t.Logf("slot=%d fee_lamports=%d funding_lamports=%d asset=%s total=%s", rec.FinalizedSlot, rec.ActualLamportsFee, rec.ActualFundingLamports, f.asset, q.PayQuantity)
			break
		}
		if !f.live || ctx.Err() != nil {
			t.Fatal("lost original result", e)
		}
		time.Sleep(2 * time.Second)
	}
	if f.failed {
		if e := deposit.ResolveSolGas(ctx, f.tx, f.ledger, idx, original, decision, "verified test failure"); e == nil {
			t.Fatal("charged failure fee before the merchant transaction released principal")
		}
	}
	checkMerchant := func(state, total string, events int) {
		t.Helper()
		var ok bool
		if e := db.QueryRow(`SELECT state=? AND (SELECT COALESCE(SUM(balance_usd),0) FROM merchant_payable)=?
    AND (SELECT COUNT(*) FROM event_outbox WHERE kind='merchant.sol_paid')=? FROM merchant_order WHERE share_token=?`, state, total, events, combinedTestToken).Scan(&ok); e != nil || !ok {
			t.Fatal("merchant state, payable or outbox", state, total, events, e)
		}
	}
	checkMerchant("processing", "0", 0)
	if f.asset != chainassets.SolanaDevnetSOL {
		checkFunds("0.98", "0.02")
	}
	if !f.live && !f.failed {
		checkSolCreditAttribution(t, db, sqlx.NewSqlConnFromDB(db), q, original, payment.Terms, func() error {
			return deposit.SettleMerchantSol(ctx, f.tx, f.ledger, idx, q.MerchantOrderIdx)
		})
		checkFunds("0.98", "0.02")
		checkMerchant("processing", "0", 0)
		mustExec(t, db, "ALTER TABLE event_outbox ADD CONSTRAINT test_combined_rollback CHECK(kind<>'merchant.sol_paid')")
		if err = deposit.SettleMerchantSol(ctx, f.tx, f.ledger, idx, q.MerchantOrderIdx); err == nil {
			t.Fatal("settled without outbox")
		}
		checkFunds("0.98", "0.02")
		checkMerchant("processing", "0", 0)
		mustExec(t, db, "ALTER TABLE event_outbox DROP CHECK test_combined_rollback")
	}
	for range 2 {
		if err = deposit.SettleMerchantSol(ctx, f.tx, f.ledger, idx, q.MerchantOrderIdx); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = deposit.CreditSol(ctx, f.tx, f.ledger, idx, f.service.UserIdx.Encode); err == nil {
		t.Fatal("merchant receipt also credited as deposit")
	}
	if f.failed {
		checkFunds("0.99", "0.01")
		checkMerchant("open", "0", 0)
		for range 2 {
			if e := deposit.ResolveSolGas(ctx, f.tx, f.ledger, idx, original, decision, "verified test failure"); e != nil {
				t.Fatal(e)
			}
		}
		if decision == deposit.SolGasPlatformFault {
			checkFunds("1.00", "0")
		} else {
			checkFunds("0.99", "0")
		}
	} else {
		checkFunds("0.99", "0")
		checkMerchant("paid", "0.03", 1)
		var amount string
		if err = db.QueryRow("SELECT JSON_UNQUOTE(JSON_EXTRACT(payload,'$.amountUsd')) FROM event_outbox WHERE kind='merchant.sol_paid'").Scan(&amount); err != nil || amount != "0.03" {
			t.Fatal("wrong merchant notification amount", amount, err)
		}
	}
	row, err := s.Checkout(ctx, combinedTestToken)
	if err != nil {
		t.Fatal(err)
	}
	status, err := s.CheckoutStatus(ctx, row, actor)
	if err != nil || status.SolTxSignature != original || (!f.failed && status.PaymentIdx == "") {
		t.Fatal("payer receipt", status, err)
	}
	outcome, charged := deposit.SolGasCoveredOnChain, "0.00"
	if f.failed {
		outcome = decision
		if decision == deposit.SolGasOrdinaryFailure {
			charged = "0.01"
		}
		if status.PaymentIdx != "" || status.SolPaidToken != "" || status.SolChargedFeeToken != "" {
			t.Fatal("failed transfer reported as paid", status)
		}
	} else if f.asset == merchantTestUSDT {
		if status.SolTokenAssetID != f.asset || status.SolPaidToken != "0.038776" || status.SolChargedFeeToken != "0.018367" || row.PaidFeeUsd != "0.01799966" {
			t.Fatal("wrong test USDT total or fee", status, row.PaidFeeUsd)
		}
	} else if f.asset == chainassets.SolanaDevnetUSDC {
		if status.SolTokenAssetID != f.asset || status.SolPaidToken != "0.039175" || status.SolChargedFeeToken != "0.018556" || row.PaidFeeUsd != "0.01799932" {
			t.Fatal("wrong USDC total or fee", status, row.PaidFeeUsd)
		}
	}
	if status.SolFailureFeeOutcome != outcome || status.SolFailureFeeChargedUSD != charged || status.SolFailureFeeCapUSD != q.SolFailureFeeCapUSD || status.SolNetworkFee != "0.00001" {
		t.Fatal("wrong gas outcome", status)
	}
}
