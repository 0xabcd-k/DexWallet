//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/shopspring/decimal"
	"github.com/xssnick/tonutils-go/ton/wallet"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type tonRefundArchive struct {
	Attempt  model.MerchantTonRefundAttempt
	Evidence chainassets.TONEvidence
}

func tonRefundApplication(v bo.MerchantTONRefundPreview) bo.ApplyTONRefund {
	return bo.ApplyTONRefund{BalanceUSD: v.BalanceUSD, OrderNo: v.OrderNo, PaymentIdx: v.PaymentIdx, QuoteIdx: v.QuoteIdx, Reason: "returned book",
		PrincipalTON: v.PrincipalTON, PrincipalUSD: v.PrincipalUSD, RefundUSDPerTON: v.Estimate.Rate.String(), FeeCapTON: v.Estimate.Cap.String(), FeeBudgetUSD: v.FeeBudgetUSD}
}

func (f tonPaidFixture) approve(t *testing.T, in bo.ApplyTONRefund) {
	t.Helper()
	if _, err := f.svc.ApplyTONRefund(f.ctx, in); err != nil {
		t.Fatal(err)
	}
	admin := bo.Actor{Realm: bo.Super}
	r, err := f.svc.ReviewTONRefund(f.ctx, admin, bo.ReviewTONRefund{RefundIdx: in.QuoteIdx, PaymentIdx: in.PaymentIdx, Decision: bo.Approve, Reason: "verified original receipt", ExpectedState: bo.RefundPending})
	if err != nil || r.State != bo.TONRefundApproved {
		t.Fatal("approval", r.State, err)
	}
}

type tonRefundRecorder struct {
	*chainassets.Service
	saved tonRefundArchive
}

func (n *tonRefundRecorder) ReadTONSendEvidence(ctx context.Context, network, hash string) (chainassets.TONEvidence, error) {
	v, err := n.Service.ReadTONSendEvidence(ctx, network, hash)
	if err == nil {
		n.saved.Evidence = v
	}
	return v, err
}

func (n *tonRefundRecorder) ReadTONJettonWithdrawalEvidence(ctx context.Context, hash, recipient string) (chainassets.TONEvidence, error) {
	v, err := n.Service.ReadTONJettonWithdrawalEvidence(ctx, hash, recipient)
	if err == nil {
		n.saved.Evidence = v
	}
	return v, err
}

func tonUSDTRefundApplication(v bo.MerchantTONUSDTRefundPreview) bo.ApplyTONRefund {
	return bo.ApplyTONRefund{OrderNo: v.OrderNo, PaymentIdx: v.PaymentIdx, QuoteIdx: v.QuoteIdx, Reason: "returned book", BalanceUSD: v.BalanceUSD, PrincipalUSDT: v.PrincipalUSDT, PrincipalUSD: v.PrincipalUSD, RefundUSDPerUSDT: v.Estimate.USDPerUSDT.String(), RefundUSDPerTON: v.Estimate.USDPerTON.String(), FeeCapTON: v.Estimate.NetworkCap.String(), FundingCapTON: v.Estimate.FundingCap.String(), FeeBudgetUSD: v.FeeBudgetUSD}
}

func TestMerchantTONUSDTRefundTestnetExecution(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_TON_USDT_REFUND_SEND") != "original-2-usdt-seq41" {
		t.Skip("requires explicit one-shot TON Testnet USDT refund")
	}
	executeTONUSDTRefund(t, creditedTONOrder(t, "ton_usdt_refund_send", chainassets.TONDepositTestUSDT, true))
}

func TestMerchantCombinedTONUSDTRefundTestnetExecution(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_COMBINED_TON_USDT_REFUND_SEND") != "original-0.016-usdt-seq43" {
		t.Skip("requires explicit one-shot combined TON Testnet USDT refund")
	}
	executeTONUSDTRefund(t, combinedTONUSDTOrder(t, "ton_mix_token_send"))
}

func executeTONUSDTRefund(t *testing.T, f tonPaidFixture) {
	t.Helper()
	now := time.Now().Unix()
	route := &chainassets.TONDepositFeeConfig{PlatformWallet: f.q.FeePayer, TonAPIURL: "https://testnet.tonapi.io"}
	cfg := chainassets.DepositQuoteConfig{Version: "refund-test", AsOf: now - 1, ValidUntil: now + 900,
		Assets: []chainassets.DepositQuoteRate{{AssetID: chainassets.TONTestnetNative, USDPerCoin: "1000", EstimatedGas: "0.001"}, {AssetID: chainassets.TONDepositTestUSDT, USDPerCoin: "1.02", EstimatedGas: "0.001"}}, TONNative: route, TONTestUSDT: route}
	node, err := chainassets.New(chainassets.Config{Timeout: 30 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.TONTestnet, URL: "https://testnet.toncenter.com", TestUSDTContract: chainassets.TONDepositTestMaster}}, DepositQuotes: &cfg}, wdTestLimiter{})
	if err != nil {
		t.Fatal(err)
	}
	defer node.Close()
	limit := bo.TONRefundLimit{Sender: "0:100769e6dae579cfbc5ca1637c88d6c83a6c2195b3e571f1e35f20b45b2fa4d0", Recipient: "0:a393a594688a53f6138d88f3447a8991093cc387f0463d0acd955289fadbef7a", PrincipalUSDTAtoms: 2000000, MaxFeeNano: 4000000, MaxFundingNano: 1000000, Seqno: 41}
	qty, usd := "2", "2.04"
	if f.q.CombinedBalanceUSD != "" {
		qty, usd = "0.016", "0.01"
		limit.PrincipalUSDTAtoms, limit.Seqno = 16000, 43
	}
	v, err := f.svc.PreviewMerchantTONUSDTRefund(f.ctx, node, "book")
	if err != nil || v.QuoteIdx == "" || v.PrincipalUSDT != qty || v.PrincipalUSD != usd || v.BalanceUSD != f.q.CombinedBalanceUSD {
		t.Fatal("preview", v, err)
	}
	t.Log("preview", v)
	f.approve(t, tonUSDTRefundApplication(v))
	f.runTONRefund(t, node, limit, v.QuoteIdx)
}

// A one-shot test for this archived payment, restricted to one W5 sequence.
// Store the original signed attempt before any broadcast so a timeout can
// be investigated by body hash without access to the signing key.
func TestMerchantTONRefundTestnetExecution(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_TON_REFUND_SEND") != "original-0.01-ton-seq40" {
		t.Skip("requires explicit one-shot TON Testnet refund")
	}
	executeTONRefund(t, tonPaidOrder(t, "ton_refund_send"))
}

func TestMerchantCombinedTONRefundTestnetExecution(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_COMBINED_TON_REFUND_SEND") != "original-0.0076-ton-seq42" {
		t.Skip("requires explicit one-shot combined TON Testnet refund")
	}
	executeTONRefund(t, combinedTONOrder(t, "ton_combo_send"))
}

func executeTONRefund(t *testing.T, f tonPaidFixture) {
	t.Helper()
	s, ctx := f.svc, f.ctx
	now := time.Now().Unix()
	cfg := chainassets.DepositQuoteConfig{Version: "refund-test", AsOf: now - 1, ValidUntil: now + 900,
		Assets: []chainassets.DepositQuoteRate{{AssetID: chainassets.TONTestnetNative, USDPerCoin: "1000", EstimatedGas: "0.001"}}, TONNative: &chainassets.TONDepositFeeConfig{PlatformWallet: f.q.FeePayer, TonAPIURL: "https://testnet.tonapi.io"}}
	node, err := chainassets.New(chainassets.Config{Timeout: 30 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.TONTestnet, URL: "https://testnet.toncenter.com"}}, DepositQuotes: &cfg}, wdTestLimiter{})
	if err != nil {
		t.Fatal(err)
	}
	defer node.Close()
	limit := bo.TONRefundLimit{Sender: "0:100769e6dae579cfbc5ca1637c88d6c83a6c2195b3e571f1e35f20b45b2fa4d0", Recipient: "0:a393a594688a53f6138d88f3447a8991093cc387f0463d0acd955289fadbef7a", PrincipalNano: 10000000, MaxFeeNano: 750000, Seqno: 40}
	usd := "10.00"
	if f.q.CombinedBalanceUSD != "" {
		limit.PrincipalNano, limit.Seqno, usd = 7600000, 42, "7.60"
	}
	v, err := s.PreviewMerchantTONRefund(ctx, node, "book")
	if err != nil || v.QuoteIdx == "" || v.PrincipalUSD != usd || v.BalanceUSD != f.q.CombinedBalanceUSD {
		t.Fatal("preview", v, err)
	}
	t.Log("preview", v)
	f.approve(t, tonRefundApplication(v))
	f.runTONRefund(t, node, limit, v.QuoteIdx)
}

func (f tonPaidFixture) runTONRefund(t *testing.T, node *chainassets.Service, limit bo.TONRefundLimit, id string) {
	t.Helper()
	ctx, payouts := f.ctx, f.payouts(t)
	dir := os.Getenv("DEXWALLET_TEST_TON_REFUND_ARCHIVE")
	if !filepath.IsAbs(dir) {
		t.Fatal("absolute private archive directory required")
	}
	n := &tonRefundRecorder{Service: node}
	data, err := os.ReadFile(os.Getenv("DEXWALLET_TEST_TON_MERCHANT_KEYS"))
	if err != nil {
		t.Fatal(err)
	}
	var keys struct{ PlatformMnemonic []string }
	if err = json.Unmarshal(data, &keys); err != nil {
		t.Fatal(err)
	}
	key, err := wallet.SeedToPrivateKey(keys.PlatformMnemonic, "", false)
	if err != nil {
		t.Fatal(err)
	}

	// Space the two Testnet emulation batches on the public endpoint.
	time.Sleep(3 * time.Second)
	row, err := payouts.SignTONRefund(ctx, n, id, "", key, limit)
	if err != nil {
		t.Fatal("sign", err)
	}
	a, err := model.NewMerchantTonRefundAttemptModel(sqlx.NewSqlConnFromDB(f.db)).FindOne(ctx, row.BodyHash)
	if err != nil {
		t.Fatal(err)
	}
	n.saved.Attempt = *a
	save := func(name string) {
		file, e := os.OpenFile(filepath.Join(dir, name), os.O_EXCL|os.O_WRONLY|os.O_CREATE, 0600)
		if e != nil {
			t.Fatal(e)
		}
		defer file.Close()
		if e = json.NewEncoder(file).Encode(n.saved); e != nil {
			t.Fatal(e)
		}
		if e = file.Sync(); e != nil {
			t.Fatal(e)
		}
	}
	save("original.json")
	t.Log("signed", row.BodyHash, a.SentNano, a.BudgetNano, a.ValidUntil)
	if _, err = payouts.AdvanceTONRefund(ctx, n, id, row.BodyHash, true); err != nil {
		t.Log("broadcast uncertain", err)
	}
	for range 12 {
		time.Sleep(4 * time.Second)
		r, e := payouts.AdvanceTONRefund(ctx, n, id, row.BodyHash, false)
		if e != nil {
			t.Log("original trace", e)
			continue
		}
		if r.State != bo.RefundCompleted || !r.VoucherId.Valid || !r.ReceiveHash.Valid {
			t.Fatal(r.State)
		}
		save("receipt.json")
		t.Log("settled", r.ReceiveHash.String, r.MerchantNano, r.FundingNano, r.ChargedFeeUsd.Decimal.String())
		again, e := payouts.AdvanceTONRefund(ctx, n, id, row.BodyHash, true)
		if e != nil || again.VoucherId != r.VoucherId {
			t.Fatal("recovery", e)
		}
		if f.q.CombinedBalanceUSD != "" {
			remaining := decimal.RequireFromString("12.50").Sub(r.PrincipalUsd).Sub(r.BalanceUsd).Sub(r.ChargedFeeUsd.Decimal)
			f.check(t, remaining.String(), "0", 1)
			f.checkCombinedTONCredit(t, true)
		}
		return
	}
	t.Fatal(errors.New("receipt not verified; retain original signed attempt"))
}
