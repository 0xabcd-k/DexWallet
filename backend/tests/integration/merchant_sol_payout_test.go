//go:build integration

package integration

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	bm "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func approveSolRefund(t *testing.T, ctx context.Context, f merchantSolFixture, chain *chainassets.Service) (bo.ReviewSolRefund, bo.ApplySolRefund) {
	t.Helper()
	v, e := f.service.PreviewMerchantSolRefund(ctx, chain, "book-1")
	if e != nil || v.QuoteIdx == "" {
		t.Fatal(v, e)
	}
	application := bo.ApplySolRefund{OrderNo: v.OrderNo, PaymentIdx: v.PaymentIdx, QuoteIdx: v.QuoteIdx, PrincipalSOL: v.PrincipalSOL, PrincipalUSD: v.PrincipalUSD, FeeCapSOL: v.NetworkFeeSOL, FeeCapUSD: v.FeeCapUSD, RefundUSDPerSOL: v.RefundUSDPerSOL, Reason: "duplicate purchase"}
	_, e = f.service.ApplySolRefund(ctx, application)
	if e != nil {
		t.Fatal(e)
	}
	cmd := bo.ReviewSolRefund{PaymentIdx: v.PaymentIdx, RefundIdx: v.QuoteIdx, ExpectedState: bo.RefundPending, Decision: bo.Approve, Reason: "original wallet verified"}
	if _, e = f.service.ReviewSolRefund(ctx, bo.Actor{Realm: bo.Super}, cmd); e != nil {
		t.Fatal(e)
	}
	return cmd, application
}

func verifySolRefundSettlement(t *testing.T, f merchantSolFixture, r bm.MerchantSolRefund, balance, fee string) {
	t.Helper()
	if r.State != bo.RefundCompleted || !r.ReturnedAt.Valid || !r.ChargedFeeUsd.Valid || r.ChargedFeeUsd.Decimal.StringFixed(2) != fee {
		t.Fatal(r)
	}
	var ok bool
	err := f.db.QueryRow(`SELECT p.balance_usd=? AND p.refund_held_usd=0 AND o.state='paid' AND
 (SELECT COUNT(*) FROM ledger_voucher WHERE business_type='merchant_sol_refund')=1 AND
 (SELECT COUNT(*) FROM ledger_entry WHERE voucher_id=r.voucher_id AND amount=r.principal_usd+r.charged_fee_usd+r.charged_funding_usd)=2 AND
 (SELECT COUNT(*) FROM ledger_voucher v JOIN sol_deposit_order s ON s.credit_voucher_id=v.original_voucher_id WHERE v.id=r.voucher_id AND v.business_id=r.id)=1 AND
 (SELECT COUNT(*) FROM event_outbox WHERE kind='merchant.sol_refunded' AND version=2)=1 AND
 (SELECT COUNT(*) FROM merchant_delivery WHERE sol_refund_id=r.id AND amount_usd=o.amount_usd AND event_version=2)=1 AND
 (SELECT COUNT(*) FROM solana_payout WHERE state='confirmed' AND signature=r.payout_signature)=1
 FROM merchant_sol_refund r JOIN merchant_order o ON o.id=r.order_id JOIN merchant_payable p ON p.merchant_id=o.merchant_id WHERE r.id=?`, balance, r.Id).Scan(&ok)
	if err != nil || !ok {
		t.Fatal("incorrect merchant settlement", err)
	}
}

func TestMerchantSolRefundExecution(t *testing.T) {
	for _, scenario := range []string{"ordinary", "platform", "expiry", "insufficient", "partial"} {
		t.Run(scenario, func(t *testing.T) {
			withMerchantSolFixture(t, false, false, chainassets.SolanaDevnetSOL, "_p"+scenario[:2], func(f merchantSolFixture, t *testing.T, ctx context.Context, n int) {
				f.checkOrder(t, ctx, n)
				ctx = merchantRefundContext(t, ctx, f)
				cap := int64(10000)
				if scenario == "insufficient" {
					cap = 5000
				} else if scenario == "partial" {
					cap = 7000
				}
				original := merchantRefundRPC(t, f, cap)
				quote := refundPricing(t, original.endpoint, original.treasury, original.recipient, "3600")
				mustExec(t, f.db, "UPDATE merchant_payable SET balance_usd=0.05")
				mustExec(t, f.db, "INSERT INTO merchant_webhook(merchant_id,version,endpoint) VALUES(1,1,'https://shop.example/receive')")
				cmd, application := approveSolRefund(t, ctx, f, quote)
				idx := cmd.RefundIdx
				chain, node := refundRPC(t, chainassets.DepositPreview{AssetID: chainassets.SolanaDevnetSOL, FeePayer: original.treasury, WalletAddress: original.source, Recipient: original.recipient})
				node.principal.Store(5556)
				node.fee.Store(5000)
				exec := f.service.SolPayouts()
				if _, e := exec.Sign(ctx, chain, idx, "", f.payer, 5000); e == nil {
					t.Fatal("wrong signer")
				}
				if _, e := exec.Sign(ctx, chain, idx, "", f.sponsor, 4999); e == nil {
					t.Fatal("ignored operator limit")
				}
				first, e := exec.Sign(ctx, chain, idx, "", f.sponsor, 5000)
				if e != nil {
					t.Fatal(e)
				}
				sig := first.PayoutSignature
				if _, e = f.service.PreviewSolRefundFee(ctx, chain, "book-1"); e == nil {
					t.Fatal("fee increase while payout unresolved")
				}
				var applied bo.SolRefundFeeConsent
				if again, e := exec.Sign(ctx, chain, idx, "", f.sponsor, 5000); e != nil || sig == "" || again.PayoutSignature != sig {
					t.Fatal("changed original signature", e)
				}
				cmd.ExpectedState, cmd.Decision = bo.SolRefundApproved, bo.RejectRefund
				if _, e = f.service.ReviewSolRefund(ctx, bo.Actor{Realm: bo.Super}, cmd); e == nil {
					t.Fatal("cancelled signed refund")
				}
				if _, e = exec.Sign(ctx, chain, idx, sig, f.sponsor, 5000); e == nil {
					t.Fatal("unknown result replaced")
				}
				if _, e = exec.Advance(ctx, chain, idx, sig, true); !errors.Is(e, chainreceipt.ErrUnconfirmed) || node.submits.Load() != 0 {
					t.Fatal("check sent a payment", e)
				}
				wantBalance, wantFee := "0.02", "0.01"
				if scenario == "expiry" {
					node.expired.Store(true)
					node.gap.Store(true)
					if _, e = exec.Advance(ctx, chain, idx, sig, true); e == nil {
						t.Fatal("accepted incomplete block history")
					}
					node.gap.Store(false)
					for i := 0; i < 16; i++ {
						r, e := exec.Advance(ctx, chain, idx, sig, true)
						if e != nil {
							t.Fatal(e)
						}
						if r.State == bo.SolRefundRetryReady {
							break
						}
					}
					node.expired.Store(false)
				} else {
					node.failedSig.Store(sig)
					r, e := exec.Advance(ctx, chain, idx, sig, false)
					if e != nil || r.State != bo.SolRefundFeeReview {
						t.Fatal("missing failure proof", r.State, e)
					}
					if _, e = exec.Sign(ctx, chain, idx, sig, f.sponsor, 5000); e == nil {
						t.Fatal("retry before assessment")
					}
					if _, e = f.service.PreviewSolRefundFee(ctx, chain, "book-1"); e == nil {
						t.Fatal("fee increase before assessment")
					}
					d := bo.SolRefundDecision{Bearer: bo.SolFeeMerchant, Operator: "test", Reason: "finalized transaction evidence"}
					if scenario == "platform" {
						d.Bearer = bo.SolFeePlatform
					} else {
						wantBalance, wantFee = "0.00", "0.03"
					}
					for range 2 {
						r, e = exec.Assess(ctx, idx, sig, d)
						if e != nil {
							t.Fatal(e)
						}
					}
					d.Reason = "changed"
					if _, e = exec.Assess(ctx, idx, sig, d); e == nil {
						t.Fatal("replaced assessment")
					}
					if scenario == "insufficient" {
						if r.State != bo.SolRefundExhausted {
							t.Fatal(r)
						}
						if _, e = exec.Sign(ctx, chain, idx, sig, f.sponsor, 5000); e == nil {
							t.Fatal("exceeded shared cap")
						}
					}
					if scenario == "insufficient" || scenario == "partial" {
						applied = extendRefundFee(t, ctx, f, chain, r)
					} else if v, e := f.service.PreviewSolRefundFee(ctx, chain, "book-1"); e != nil || v.QuoteIdx != "" || v.AddedSOL != "0" {
						t.Fatal("unnecessary fee increase", v, e)
					}
				}
				node.block.Store(refundBlock{refundHash(1100), 1100, 850})
				if scenario == "ordinary" {
					node.fee.Store(5001)
					if _, e = exec.Sign(ctx, chain, idx, sig, f.sponsor, 10000); e == nil {
						t.Fatal("reset retry budget")
					}
					v, e := f.service.PreviewSolRefundFee(ctx, chain, "book-1")
					if e != nil || v.AddedSOL != "0.000000001" || v.AddedUSD != "0.00" || v.QuoteIdx == "" {
						t.Fatal("missing zero-cent increase", v, e)
					}
					applied = v.SolRefundFeeConsent
					if _, e = f.service.AuthorizeSolRefundFee(ctx, "book-1", applied); e != nil {
						t.Fatal(e)
					}
					node.fee.Store(5000)
				}
				replacement, e := exec.Sign(ctx, chain, idx, sig, f.sponsor, 5000)
				if e != nil || replacement.PayoutSignature == sig {
					t.Fatal(replacement.State, e)
				}
				if _, e = exec.Advance(ctx, chain, idx, sig, false); e == nil {
					t.Fatal("stale operator broadcast")
				}
				sig = replacement.PayoutSignature
				if _, e = exec.Advance(ctx, chain, idx, sig, false); !errors.Is(e, chainsend.ErrOutcomeUnknown) {
					t.Fatal(e)
				}
				// Force a rollback after chain evidence is durable. Reopen without any key.
				mustExec(t, f.db, "ALTER TABLE event_outbox ADD CONSTRAINT reject_refund CHECK (kind<>'merchant.sol_refunded')")
				if _, e = exec.Advance(ctx, chain, idx, sig, false); e == nil || !strings.Contains(e.Error(), "reject_refund") {
					t.Fatal("missing settlement fault", e)
				}
				var held bool
				if e = f.db.QueryRow("SELECT balance_usd=0.05 AND refund_held_usd=0.05 AND (SELECT COUNT(*) FROM ledger_voucher WHERE business_type='merchant_sol_refund')=0 FROM merchant_payable").Scan(&held); e != nil || !held {
					t.Fatal("partial debit", e)
				}
				mustExec(t, f.db, "ALTER TABLE event_outbox DROP CHECK reject_refund")
				reopened, e := bo.NewDevnetSolPayouts(f.db, strings.Repeat("i", 32))
				if e != nil {
					t.Fatal(e)
				}
				receipts := chainreceipt.New(sqlx.NewSqlConnFromDB(f.db), f.tx, chain)
				worker, e := chainsend.NewSolanaRecovery(f.db, chain, receipts, chainsend.SolanaRecoveryConfig{Sender: original.treasury, RecoveryPolicy: chainsend.DefaultRecoveryPolicy()})
				if e != nil {
					t.Fatal(e)
				}
				worker.WithMerchantRefund(reopened)
				if worked, e := worker.RunOne(ctx); !worked || e != nil {
					t.Fatal("background recovery failed", worked, e)
				}
				if worked, e := worker.RunOne(ctx); worked || e != nil {
					t.Fatal("terminal payout reclaimed", worked, e)
				}
				for range 2 {
					result, e := reopened.Advance(ctx, chain, idx, sig, false)
					if e != nil {
						t.Fatal(e)
					}
					verifySolRefundSettlement(t, f, result, wantBalance, wantFee)
				}
				checkRefundStatement(t, ctx, f.service, "0", 1)
				if applied.QuoteIdx != "" {
					v, e := f.service.OwnMerchantStatement(ctx, bo.Actor{Realm: bo.Merchant, ID: 1, Version: 1}, bo.StatementFilter{Page: 1, Mode: bo.StatementPage, View: bo.StatementRefund})
					if e != nil || len(v.Items) != 3 || v.Items[1].Kind != bo.StatementRefundIncrease || v.Items[1].RefundHeld.StringFixed(2) != applied.AddedUSD {
						t.Fatal("expected one additional consent", v, e)
					}
					if _, e = f.service.AuthorizeSolRefundFee(ctx, "book-1", applied); e != nil {
						t.Fatal("replay after settlement", e)
					}
					if _, e = f.service.PreviewSolRefundFee(ctx, chain, "book-1"); e == nil {
						t.Fatal("increase after settlement")
					}
					if _, e = f.service.ApplySolRefund(ctx, application); e != nil {
						t.Fatal("original refund request no longer idempotent", e)
					}
					application.FeeCapSOL, application.FeeCapUSD = applied.FeeCapSOL, applied.FeeCapUSD
					if _, e = f.service.ApplySolRefund(ctx, application); e == nil {
						t.Fatal("mistook an increased limit for the original consent")
					}
					final, e := reopened.Find(ctx, idx)
					if e != nil {
						t.Fatal(e)
					}
					verifySolRefundSettlement(t, f, final, wantBalance, wantFee)
				}
				if node.submits.Load() != 1 {
					t.Fatal("duplicate broadcast")
				}
			})
		})
	}
}

func extendRefundFee(t *testing.T, ctx context.Context, f merchantSolFixture, chain *chainassets.Service, r bm.MerchantSolRefund) bo.SolRefundFeeConsent {
	t.Helper()
	preview := func() bo.SolRefundFeePreview {
		t.Helper()
		v, e := f.service.PreviewSolRefundFee(ctx, chain, "book-1")
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	apply := func(in bo.SolRefundFeeConsent) error {
		_, e := f.service.AuthorizeSolRefundFee(ctx, "book-1", in)
		return e
	}
	wantAdded, wantUSD, remaining := "0.000005", "0.02", "0"
	if r.State == bo.SolRefundRetryReady {
		wantAdded, wantUSD, remaining = "0.000003", "0.01", "0.000002"
	}
	mustExec(t, f.db, "UPDATE merchant_payable SET balance_usd=refund_held_usd")
	if v := preview(); v.ShortfallUSD != wantUSD || v.QuoteIdx != "" {
		t.Fatal("quoted without funds", v)
	}
	mustExec(t, f.db, "UPDATE merchant_payable SET balance_usd=0.05")
	expired := preview()
	mustExec(t, f.db, "UPDATE merchant_sol_refund_fee SET expires_at=UTC_TIMESTAMP(6)-INTERVAL 1 SECOND")
	if apply(expired.SolRefundFeeConsent) == nil {
		t.Fatal("accepted expired quote")
	}
	v := preview()
	if v.QuoteIdx == "" || v.RefundUSDPerSOL != "3600" || v.PayoutSignature != r.PayoutSignature || v.RemainingSOL != remaining ||
		v.AddedSOL != wantAdded || v.AddedUSD != wantUSD || v.RetryFeeSOL != "0.000005" || v.FeeCapSOL != "0.00001" || v.FeeCapUSD != "0.03" {
		t.Fatal("incorrect incremental quote", v)
	}
	in := v.SolRefundFeeConsent
	other := preview().SolRefundFeeConsent
	bad := in
	bad.AddedUSD = "0.00"
	if apply(bad) == nil {
		t.Fatal("ignored changed fee")
	}
	bad = in
	bad.PayoutSignature = "unrelated"
	if apply(bad) == nil {
		t.Fatal("ignored changed signature")
	}
	if _, err := f.service.AuthorizeSolRefundFee(ctx, "book-2", in); err == nil {
		t.Fatal("unrelated order")
	}
	mustExec(t, f.db, "UPDATE merchant_payable SET balance_usd=refund_held_usd")
	var app *apperror.Error
	if err := apply(in); !errors.As(err, &app) || app.Code != apperror.InsufficientBalance {
		t.Fatal("insufficient funds after preview", err)
	}
	mustExec(t, f.db, "UPDATE merchant_payable SET balance_usd=0.05")
	errs := make(chan error, 2)
	for range 2 {
		go func() { errs <- apply(in) }()
	}
	for range 2 {
		if e := <-errs; e != nil {
			t.Fatal("concurrent consent", e)
		}
	}
	if apply(other) == nil {
		t.Fatal("accepted competing quote")
	}
	var ok bool
	e := f.db.QueryRow(`SELECT balance_usd=0.05 AND refund_held_usd=0.05 AND
 (SELECT COUNT(*) FROM merchant_sol_refund_fee WHERE authorized_by=1 AND authorized_at IS NOT NULL)=1 AND
 (SELECT COUNT(*) FROM solana_payout)=1 FROM merchant_payable`).Scan(&ok)
	if e != nil || !ok {
		t.Fatal("duplicate reservation or automatic signing", e)
	}
	updated, e := f.service.SolPayouts().Find(ctx, in.RefundIdx)
	if e != nil || updated.State != bo.SolRefundRetryReady || updated.PayoutSignature != r.PayoutSignature ||
		updated.MerchantLamports != 5000 || updated.FeeCapLamports != 10000 || updated.PrincipalLamports != r.PrincipalLamports {
		t.Fatal("changed obligation", updated, e)
	}
	return in
}

func TestMerchantSolRefundDevnetExecution(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_MERCHANT_SOL_REFUND_EXECUTE") != "1" {
		t.Skip("explicit Devnet payment and refund required")
	}
	withMerchantSolFixture(t, true, false, chainassets.SolanaDevnetSOL, "_payout", func(f merchantSolFixture, t *testing.T, ctx context.Context, n int) {
		if err := testRun.Record("redis", "rate:"+f.ns+":chain_assets:query:merchant:1"); err != nil {
			t.Fatal(err)
		}
		f.checkOrder(t, ctx, n)
		ctx = merchantRefundContext(t, ctx, f)
		mustExec(t, f.db, "INSERT INTO merchant_webhook(merchant_id,version,endpoint) VALUES(1,1,'https://shop.example/receive')")
		cmd, _ := approveSolRefund(t, ctx, f, f.chain)
		exec := f.service.SolPayouts()
		r, err := exec.Find(ctx, cmd.RefundIdx)
		if err != nil || r.PrincipalLamports != 100000 || r.FeeCapLamports != 5000 || !r.FeeCapUsd.IsZero() {
			t.Fatal("unexpected Devnet terms", err)
		}
		r, err = exec.Sign(ctx, f.chain, cmd.RefundIdx, "", f.sponsor, 5000)
		if err != nil {
			t.Fatal(err)
		}
		sig := r.PayoutSignature
		t.Logf("original=%s refund=%s recipient=%s principal=%d", r.PaymentSignature, sig, r.Recipient, r.PrincipalLamports)
		for {
			r, err = exec.Advance(ctx, f.chain, cmd.RefundIdx, sig, false)
			if err != nil && !errors.Is(err, chainreceipt.ErrUnconfirmed) && !errors.Is(err, chainsend.ErrOutcomeUnknown) {
				t.Fatal(err)
			}
			if r.State != bo.SolRefundPaying {
				break
			}
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(2 * time.Second):
			}
		}
		verifySolRefundSettlement(t, f, r, "0.00", "0.00")
		again, err := exec.Advance(ctx, f.chain, cmd.RefundIdx, sig, false)
		if err != nil || again.VoucherId != r.VoucherId || again.PayoutSignature != sig {
			t.Fatal("recovery differs", err)
		}
		t.Logf("final=%s merchant_gas_lamports=%d fee_usd=%s voucher=%d", r.State, r.MerchantLamports, r.ChargedFeeUsd.Decimal.StringFixed(2), r.VoucherId.Int64)
	})
}
