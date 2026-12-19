//go:build integration

package integration

import (
	"context"
	"math/big"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// Verify the payment, change and full refund separately, then reprice the principal.
// This test needs no keys, local order, approval or broadcast.
func TestMerchantBaseUSDCRefundSepoliaPreview(t *testing.T) {
	rpc := os.Getenv("DEXWALLET_TEST_BASE_MERCHANT_QUOTE_RPC")
	if rpc == "" {
		t.Skip("explicit Base Sepolia quote RPC required")
	}
	f := readBaseOrder(t, "usdc")
	q := f.Quote
	now := time.Now().Unix()
	cfg := chainassets.DepositQuoteConfig{Version: "test-refund", AsOf: now - 10, ValidUntil: now + 300, BaseUSDCExecutionWindow: 5 * time.Minute,
		BaseUSDC: &chainassets.BaseDepositFeeConfig{FeePayer: q.FeePayer, Recipient: q.FeePayer},
		Assets:   []chainassets.DepositQuoteRate{{AssetID: baseusdc.AssetID, USDPerCoin: "1.02", EstimatedGas: "0"}, {AssetID: chainassets.BaseSepoliaETH, USDPerCoin: "2400", EstimatedGas: "0"}}}
	chain, err := chainassets.New(chainassets.Config{Timeout: 30 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.BaseSepolia, URL: rpc}}, DepositQuotes: &cfg}, wdTestLimiter{})
	if err != nil {
		t.Fatal(err)
	}
	defer chain.Close()
	ctx := context.Background()
	evidence, err := chain.ReadBaseEvidence(ctx, chainassets.BaseSepolia, f.tx.Hash().Hex())
	if err != nil {
		t.Fatal(err)
	}
	payment, err := chainreceipt.VerifyBaseDeposit(evidence, &f.tx, q, f.Signature)
	if err != nil || payment.Transaction.Slot != 65980922 || payment.Transaction.FeeAtoms != "634018506060" || payment.Event.Atoms != "12094" {
		t.Fatal("original merchant payment", err, payment.Transaction)
	}
	terms, err := q.MerchantBasePayment()
	if err != nil {
		t.Fatal(err)
	}
	charged, change, _ := terms.Settle(big.NewInt(634018506060))
	const changeHash = "0x676888f50d21772a575d7c17a86d4399ad97304b2941d641e6921e22831c69cb"
	index := 48
	returned, err := chainreceipt.NewBaseVerifier(chain).Verify(ctx, chainreceipt.BaseRequest{
		Network: chainassets.BaseSepolia, AssetID: baseusdc.AssetID, Hash: changeHash, LogIndex: &index, Recipient: q.WalletAddress, Atoms: change.Shift(terms.Decimals).String(),
	})
	if err != nil || returned.Transaction.Slot != 65988372 || !strings.EqualFold(returned.Event.SourceOwner, q.FeePayer) || returned.Transaction.FeeAtoms != "268118933263" || returned.Event.Atoms != "596" {
		t.Fatal("original change", returned.Transaction, err)
	}
	t.Logf("payment=%s gross_atoms=%s charged_usdc=%s change=%s returned_atoms=%s change_gas_wei=%s", payment.Transaction.Signature, payment.Event.Atoms, charged, changeHash, returned.Event.Atoms, returned.Transaction.FeeAtoms)
	const refundHash = "0xc77fb0d869bd9500e8b412363d3c6c8159c259dbdc4f5e8489e1366c16628f41"
	refundIndex := 25
	refund, err := chainreceipt.NewBaseVerifier(chain).Verify(ctx, chainreceipt.BaseRequest{
		Network: chainassets.BaseSepolia, AssetID: baseusdc.AssetID, Hash: refundHash, LogIndex: &refundIndex,
		Recipient: q.WalletAddress, Atoms: terms.Principal.Shift(terms.Decimals).String(),
	})
	if err != nil || refund.Transaction.Slot != 72856905 || !strings.EqualFold(refund.Event.SourceOwner, q.FeePayer) ||
		refund.Transaction.ExecutionFeeAtoms != "270282000000" || refund.Transaction.L1FeeAtoms != "174" ||
		refund.Transaction.OperatorFeeAtoms != "0" || refund.Transaction.FeeAtoms != "270282000174" {
		t.Fatal("original USDC refund", refund.Transaction, err)
	}
	t.Logf("refund=%s returned_atoms=%s fee_wei=%s", refundHash, refund.Event.Atoms, refund.Transaction.FeeAtoms)
	v, err := chain.EstimateMerchantBaseRefund(ctx, 1, q)
	if err != nil {
		t.Fatal("simulate return to original wallet", err)
	}
	if v.AssetRate.String() != "1.02" || v.ETHRate.String() != "2400" || terms.Principal.String() != "0.010205" || !v.Expires.After(time.Now()) || decimal.RequireFromString(v.Fee.EstimateETH).Sign() <= 0 {
		t.Fatal("unexpected quote", v)
	}
	t.Logf("principal_usdc=%s value_usd=%s block=%s fee_eth=%s cap_eth=%s fee_usd=%s cap_usd=%s expires=%s", terms.Principal, terms.Principal.Mul(v.AssetRate), v.BlockHash, v.Fee.EstimateETH, v.Fee.BudgetETH, v.Fee.EstimateUSD, v.Fee.BudgetUSD, v.Expires.UTC())
}

func TestMerchantBaseUSDCRefundPreview(t *testing.T) {
	f := readBaseOrder(t, "usdc")
	db, svc, ctx, q, disabled := merchantBaseOrderFixture(t, "base_usdc_refund", f)
	var reject atomic.Bool
	wantData := hexutil.Encode(baseusdc.TransferData(common.HexToAddress(q.WalletAddress), big.NewInt(10205)))
	chain := baseReturnFeeRPC(t, q.FeePayer, new(atomic.Uint64), func(call map[string]string) bool {
		if !strings.EqualFold(call["from"], q.FeePayer) || call["value"] != "0x0" || call["data"] != wantData {
			t.Error("refund must simulate exactly the original USDC principal to the original wallet", call)
			return false
		}
		return !reject.Load()
	})
	order, err := svc.FindOrder(ctx, "book")
	if err != nil {
		t.Fatal(err)
	}
	if asset, err := svc.MerchantBaseRefundAsset(ctx, chain, order); err != nil || asset != baseusdc.AssetID {
		t.Fatal("eligible asset", asset, err)
	}
	if _, err = svc.PreviewMerchantBaseETHRefund(ctx, chain, "book"); err == nil {
		t.Fatal("USDC order accepted for ETH")
	}
	if _, err = svc.PreviewMerchantBaseUSDCRefund(context.Background(), chain, "book"); err == nil {
		t.Fatal("unauthenticated quote")
	}
	if _, err = svc.PreviewMerchantBaseUSDCRefund(ctx, baseReturnFeeNode(t, q.WalletAddress, new(atomic.Uint64)), "book"); err == nil {
		t.Fatal("different platform wallet")
	}
	mixed := order
	mixed.CombinedBaseId.Valid = true
	if _, err = deposit.ReadMerchantBaseRefundSource(ctx, sqlx.NewSqlConnFromDB(db), mixed, q.MerchantOrderIdx, baseusdc.AssetID); err == nil {
		t.Fatal("combined payment")
	}
	reject.Store(true)
	if _, err = svc.PreviewMerchantBaseUSDCRefund(ctx, chain, "book"); err == nil {
		t.Fatal("quoted a rejected USDC transfer")
	}
	reject.Store(false)
	for range 2 {
		v, err := svc.PreviewMerchantBaseUSDCRefund(ctx, chain, "book")
		if err != nil || v.Contract != baseusdc.SepoliaContract || v.OrderNo != "book" || v.WalletHint != "0xecd1…86A8" || v.PaymentIdx == "" ||
			v.PaidUSDC != "0.012094" || v.OriginalFeeUSDC != "0.001293" || v.ChangeUSDC != "0.000596" || v.PrincipalUSDC != "0.010205" ||
			v.OriginalUSDPerUSDC != "0.98" || v.RefundUSDPerUSDC != "0.98" || v.RefundUSDPerETH != "2000" || v.PrincipalValueUSD != "0.0100009" ||
			!v.ExecutionEnabled || v.QuoteIdx != "" || v.ShortfallUSD != "0.04" || v.EstimatedDebitUSD != "0.05" || v.Fee.EstimateUSD != "0.021" || v.Fee.BudgetUSD != "0.0462" || v.ExpiresAt <= time.Now().UnixMilli() {
			t.Fatal("USDC refund quote", v, err)
		}
	}
	for _, tc := range []struct{ bad, undo string }{
		{"UPDATE merchant_base_payment SET refund_atoms='595'", "UPDATE merchant_base_payment SET refund_atoms='596'"},
		{"UPDATE merchant_base_payment SET charged_atoms='1292'", "UPDATE merchant_base_payment SET charged_atoms='1293'"},
		{"UPDATE base_deposit_order SET signed_wire='0x00'", "UPDATE base_deposit_order SET signed_wire='" + f.Wire + "'"},
		{"UPDATE deposit_quote_confirmation SET snapshot_json=JSON_SET(snapshot_json,'$.AssetID','base-sepolia:eth')", "UPDATE deposit_quote_confirmation SET snapshot_json=JSON_SET(snapshot_json,'$.AssetID','base-sepolia:usdc')"},
	} {
		mustExec(t, db, tc.bad)
		if _, err = svc.PreviewMerchantBaseUSDCRefund(ctx, chain, "book"); err == nil {
			t.Fatal("accepted", tc.bad)
		}
		mustExec(t, db, tc.undo)
	}
	if _, err = svc.PreviewMerchantBaseUSDCRefund(ctx, chain, "book"); err != nil {
		t.Fatal("restored order", err)
	}
	var untouched bool
	err = db.QueryRow(`SELECT balance_usd=0.01 AND refund_held_usd=0 AND (SELECT COUNT(*) FROM base_payout)=0
 AND (SELECT COUNT(*) FROM merchant_base_refund)=0 AND (SELECT COUNT(*) FROM ledger_voucher)=1 FROM merchant_payable WHERE merchant_id=1`).Scan(&untouched)
	if err != nil || !untouched {
		t.Fatal("preview changed merchant funds or created a refund", err)
	}
	mustExec(t, db, "UPDATE merchant_payable SET balance_usd=1")
	view, err := disabled.PreviewMerchantBaseUSDCRefund(ctx, chain, "book")
	if err != nil || view.ExecutionEnabled || view.QuoteIdx != "" || view.PrincipalUSDC != "0.010205" || view.ShortfallUSD != "0.00" {
		t.Fatal("default USDC preview with sufficient funds", view, err)
	}
	active, err := svc.PreviewMerchantBaseUSDCRefund(ctx, chain, "book")
	if err != nil || active.QuoteIdx == "" {
		t.Fatal("enabled quote", err)
	}
	in := baseUSDCRefundApplication(active)
	if _, err = disabled.ApplyBaseRefund(ctx, in); err == nil {
		t.Fatal("new request after disabling USDC refunds")
	}
	if _, err = svc.ApplyBaseRefund(ctx, in); err != nil {
		t.Fatal(err)
	}
	if _, err = disabled.ApplyBaseRefund(ctx, in); err != nil {
		t.Fatal("lost accepted refund after disabling new requests", err)
	}
}

func baseUSDCRefundApplication(v bo.MerchantBaseUSDCRefundPreview) bo.ApplyBaseRefund {
	return bo.ApplyBaseRefund{BalanceUSD: v.BalanceUSD, OrderNo: v.OrderNo, QuoteIdx: v.QuoteIdx, PaymentIdx: v.PaymentIdx, Reason: "return to original payer",
		PrincipalUSDC: v.PrincipalUSDC, RefundUSDPerUSDC: v.RefundUSDPerUSDC, PrincipalUSD: v.PrincipalUSD,
		FeeCapETH: v.Fee.BudgetETH, FeeBudgetUSD: v.FeeBudgetUSD, RefundUSDPerETH: v.RefundUSDPerETH}
}
