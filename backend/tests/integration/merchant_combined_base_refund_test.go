//go:build integration

package integration

import (
	"context"
	"database/sql"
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
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func checkCombinedBaseRefund(t *testing.T, db *sql.DB, payer, merchant, held string, completed int) {
	t.Helper()
	var ok bool
	err := db.QueryRow(`SELECT balance_usd=? AND refund_held_usd=? AND
 (SELECT balance=? AND held_balance=0 FROM user_account WHERE user_id=1 AND kind='usd_balance') AND
 (SELECT COUNT(*) FROM ledger_voucher WHERE business_type='merchant_base_refund')=? AND
 (SELECT COUNT(*) FROM event_outbox WHERE kind='merchant.base_refunded' AND version=2 AND payload->>'$.balanceUsd'='0.01')=? AND
 (SELECT COUNT(*) FROM merchant_delivery WHERE base_refund_id IS NOT NULL AND event_version=2 AND amount_usd=0.02)=?
 FROM merchant_payable WHERE merchant_id=1`, merchant, held, payer, completed, completed, completed).Scan(&ok)
	if err != nil || !ok {
		t.Fatal("combined refund settlement", payer, merchant, held, completed, err)
	}
	if completed == 0 {
		return
	}
	rows, err := am.NewUserAccountModel(sqlx.NewSqlConnFromDB(db)).ListEntries(context.Background(), 1, am.StatementFilter{Kind: am.KindUSD}, 0, 1)
	if err != nil || len(rows) != 1 || rows[0].MerchantOrderToken != strings.Repeat("a", 32) || rows[0].BusinessType != "merchant_base_refund" || rows[0].Amount.String() != "0.01" {
		t.Fatal("original payer's statement", rows, err)
	}
}

func TestMerchantCombinedBaseETHRefund(t *testing.T) {
	db, svc, ctx, q, disabled := merchantBaseOrderFixture(t, "combined_eth_refund", readBaseOrder(t, "combined-eth"))
	original := baseReturnFeeNode(t, q.FeePayer, new(atomic.Uint64))
	checkCombinedHistory(t, ctx, svc, "book", "0.01")
	order, err := svc.FindOrder(ctx, "book")
	if err != nil {
		t.Fatal(err)
	}
	if asset, e := svc.MerchantBaseRefundAsset(ctx, original, order); e != nil || asset != chainassets.BaseSepoliaETH {
		t.Fatal("combined refund eligibility", asset, e)
	}
	v, err := svc.PreviewMerchantBaseETHRefund(ctx, original, "book")
	if err != nil || v.QuoteIdx != "" || v.ShortfallUSD != "0.04" || v.EstimatedDebitUSD != "0.06" || v.BalanceUSD != "0.01" || v.PrincipalUSD != "0.01" || v.PrincipalETH != "0.000005" || v.OriginalFeeETH != "0.000001633495340077" || v.ChangeETH != "0.00000071665691488" {
		t.Fatal("separate ETH principal, fee and change", v, err)
	}
	mustExec(t, db, "UPDATE merchant_payable SET balance_usd=1")
	mustExec(t, db, "INSERT INTO merchant_webhook(merchant_id,version,endpoint) VALUES(1,1,'https://shop.example/receive')")
	v, err = disabled.PreviewMerchantBaseETHRefund(ctx, original, "book")
	if err != nil || v.ExecutionEnabled || v.QuoteIdx != "" || v.ShortfallUSD != "0.00" {
		t.Fatal("default estimate only", v, err)
	}
	if _, err = svc.PreviewMerchantBaseUSDCRefund(ctx, original, "book"); err == nil {
		t.Fatal("cross-asset quote")
	}
	const debit = "UPDATE ledger_entry e JOIN account_hold h ON h.resolved_voucher_id=e.voucher_id SET e.amount=? WHERE h.business_type='combined_base_principal' AND e.side='debit'"
	mustExec(t, db, debit, "0.02")
	if _, err = svc.PreviewMerchantBaseETHRefund(ctx, original, "book"); err == nil {
		t.Fatal("accepted different USD debit")
	}
	mustExec(t, db, debit, "0.01")
	exerciseCombinedBaseRefund(t, db, svc, disabled, ctx, q)
}

func TestMerchantCombinedBaseUSDCRefund(t *testing.T) {
	db, svc, ctx, q, disabled := merchantBaseOrderFixture(t, "combined_usdc_refund", readBaseOrder(t, "combined-usdc"))
	original := baseReturnFeeNode(t, q.FeePayer, new(atomic.Uint64))
	order, err := svc.FindOrder(ctx, "book")
	if err != nil {
		t.Fatal(err)
	}
	if asset, e := svc.MerchantBaseRefundAsset(ctx, original, order); e != nil || asset != baseusdc.AssetID {
		t.Fatal("combined USDC refund eligibility", asset, e)
	}
	if _, err = svc.PreviewMerchantBaseETHRefund(ctx, original, "book"); err == nil {
		t.Fatal("USDC payment accepted as ETH")
	}
	preview := func() (bo.MerchantBaseUSDCRefundPreview, error) {
		return svc.PreviewMerchantBaseUSDCRefund(ctx, original, "book")
	}
	v, err := preview()
	if err != nil || v.QuoteIdx != "" || v.ShortfallUSD != "0.04" || v.EstimatedDebitUSD != "0.06" || v.BalanceUSD != "0.01" ||
		v.PaidUSDC != "0.011746" || v.PrincipalUSDC != "0.010205" || v.OriginalFeeUSDC != "0.001117" || v.ChangeUSDC != "0.000424" ||
		v.Contract != baseusdc.SepoliaContract || v.RefundUSDPerUSDC != "0.98" || v.RefundUSDPerETH != "2000" || v.PrincipalValueUSD != "0.0100009" {
		t.Fatal("incorrect USDC split, change or Gas", v, err)
	}
	mustExec(t, db, "UPDATE merchant_payable SET balance_usd=1")
	mustExec(t, db, "INSERT INTO merchant_webhook(merchant_id,version,endpoint) VALUES(1,1,'https://shop.example/receive')")
	v, err = disabled.PreviewMerchantBaseUSDCRefund(ctx, original, "book")
	if err != nil || v.ExecutionEnabled || v.QuoteIdx != "" || v.ShortfallUSD != "0.00" {
		t.Fatal("other Base routes cannot authorize combined USDC", v, err)
	}
	mustExec(t, db, "UPDATE merchant_base_payment SET refund_atoms='423'")
	if _, err = preview(); err == nil {
		t.Fatal("accepted different change")
	}
	mustExec(t, db, "UPDATE merchant_base_payment SET refund_atoms='424'")
	mustExec(t, db, "UPDATE merchant_combined_base_quote SET balance_usd=0.02")
	if _, err = preview(); err == nil {
		t.Fatal("accepted different balance")
	}
	mustExec(t, db, "UPDATE merchant_combined_base_quote SET balance_usd=0.01")
	exerciseCombinedBaseRefund(t, db, svc, disabled, ctx, q)
}

func exerciseCombinedBaseRefund(t *testing.T, db *sql.DB, svc, disabled *bo.Service, ctx context.Context, q chainassets.DepositPreview) {
	t.Helper()
	sponsor := offlineBaseRefundKeys(t, db, q)
	nonce := new(atomic.Uint64)
	chain := baseReturnFeeNode(t, strings.ToLower(crypto.PubkeyToAddress(sponsor.PublicKey).Hex()), nonce)
	preview := func() (bo.ApplyBaseRefund, error) {
		if q.AssetID == baseusdc.AssetID {
			v, e := svc.PreviewMerchantBaseUSDCRefund(ctx, chain, "book")
			return baseUSDCRefundApplication(v), e
		}
		v, e := svc.PreviewMerchantBaseETHRefund(ctx, chain, "book")
		return baseRefundApplication(v), e
	}
	in, err := preview()
	if err != nil || in.QuoteIdx == "" || in.BalanceUSD != "0.01" || in.PrincipalUSD != "0.01" || in.FeeBudgetUSD != "0.04" {
		t.Fatal(in, err)
	}
	if q.AssetID == baseusdc.AssetID {
		for _, field := range []string{"principal", "token rate", "gas rate"} {
			bad := in
			switch field {
			case "principal":
				bad.PrincipalUSDC = "0.011746"
			case "token rate":
				bad.RefundUSDPerUSDC = "1"
			case "gas rate":
				bad.RefundUSDPerETH = "2400"
			}
			if _, err = svc.ApplyBaseRefund(ctx, bad); err == nil {
				t.Fatal("accepted altered", field)
			}
		}
	}
	if _, err = disabled.ApplyBaseRefund(ctx, in); err == nil {
		t.Fatal("disabled application")
	}
	for _, bal := range []string{"", "0.02"} {
		bad := in
		bad.BalanceUSD = bal
		if _, err = svc.ApplyBaseRefund(ctx, bad); err == nil {
			t.Fatal("incorrect balance authorization")
		}
	}
	mustExec(t, db, "UPDATE merchant_payable SET balance_usd=0.05")
	if _, err = svc.ApplyBaseRefund(ctx, in); err == nil {
		t.Fatal("omitted original USD share from hold")
	}
	mustExec(t, db, "UPDATE merchant_payable SET balance_usd=1")
	checkCombinedBaseRefund(t, db, "0.99", "1", "0", 0)
	approveBaseRefund(t, svc, ctx, in)
	checkCombinedBaseRefund(t, db, "0.99", "1", "0.06", 0)
	// Already approved refunds must remain recoverable after disabling new requests.
	exec := disabled.BasePayouts()
	limit := big.NewInt(100000000000000)
	first, err := exec.Sign(ctx, chain, in.QuoteIdx, "", sponsor, limit)
	if err != nil {
		t.Fatal(err)
	}
	observeBaseRefund(t, db, ctx, exec, in.QuoteIdx, false)
	checkCombinedBaseRefund(t, db, "0.99", "1", "0.06", 0)
	if _, err = exec.Assess(ctx, in.QuoteIdx, first.PayoutHash, bo.BaseRefundDecision{Bearer: bo.BaseFeeMerchant, Operator: "reviewer", Reason: "verified revert"}); err != nil {
		t.Fatal(err)
	}
	nonce.Add(1)
	fee, err := disabled.PreviewBaseRefundFee(ctx, chain, "book")
	if err != nil || fee.AddedUSD != "0.01" || fee.QuoteIdx == "" {
		t.Fatal(fee, err)
	}
	if _, err = disabled.AuthorizeBaseRefundFee(ctx, "book", fee.BaseRefundFeeConsent); err != nil {
		t.Fatal(err)
	}
	checkCombinedBaseRefund(t, db, "0.99", "1", "0.07", 0)
	retry, err := exec.Sign(ctx, chain, in.QuoteIdx, first.PayoutHash, sponsor, limit)
	if err != nil || retry.PayoutHash == first.PayoutHash {
		t.Fatal(err)
	}
	settle := baseRefundObservation(t, db, ctx, exec, in.QuoteIdx, true)
	mustExec(t, db, "ALTER TABLE event_outbox ADD CONSTRAINT reject_base_refund CHECK(kind<>'merchant.base_refunded')")
	if err = settle(); err == nil || !strings.Contains(err.Error(), "reject_base_refund") {
		t.Fatal("missing atomic rollback", err)
	}
	checkCombinedBaseRefund(t, db, "0.99", "1", "0.07", 0)
	mustExec(t, db, "ALTER TABLE event_outbox DROP CHECK reject_base_refund")
	// Restart after the failed commit. The pricing node cannot return a
	// transaction or accept a broadcast. Recovery must use the stored evidence.
	reopened, err := bo.NewSepoliaBasePayouts(db, strings.Repeat("i", 32))
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		r, err := reopened.Advance(ctx, chain, in.QuoteIdx, retry.PayoutHash)
		if err != nil || r.State != bo.RefundCompleted || r.ChargedFeeUsd.Decimal.String() != "0.01" {
			t.Fatal("original hash recovery", r.State, err)
		}
	}
	if _, err = disabled.ApplyBaseRefund(ctx, in); err != nil {
		t.Fatal("application replay", err)
	}
	if _, err = preview(); err == nil {
		t.Fatal("second refund")
	}
	checkCombinedBaseRefund(t, db, "1", "0.97", "0", 1)
}

const combinedBaseETHOriginalHash = "0x5c55efc23440150afa48b8fddd31a15bfeeff412ba9c5d7db616f3a4aeee67dd"

// Read-only replay of the purchase and both returns. The original transaction
// needs the archived call trace. Each outgoing transfer has its own final proof.
func TestMerchantCombinedBaseETHRefundSepoliaHistory(t *testing.T) {
	rpc := os.Getenv("DEXWALLET_TEST_BASE_MERCHANT_QUOTE_RPC")
	if rpc == "" {
		t.Skip("explicit Base Sepolia RPC required")
	}
	f := readBaseOrder(t, "combined-eth")
	q := f.Quote
	purchase, err := chainreceipt.VerifyBaseDeposit(f.Evidence, &f.tx, q, f.Signature)
	if err != nil || purchase.Transaction.Signature != combinedBaseETHOriginalHash || purchase.Transaction.Slot != 71505854 || purchase.Transaction.FeeAtoms != "1633495340077" || q.CombinedBalanceUSD != "0.01" {
		t.Fatal("original combined payment", purchase.Transaction, err)
	}
	terms, err := q.MerchantBasePayment()
	if err != nil {
		t.Fatal(err)
	}
	_, change, _ := terms.Settle(big.NewInt(1633495340077))
	node, err := chainassets.New(chainassets.Config{Timeout: 30 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.BaseSepolia, URL: rpc}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer node.Close()
	verifier := chainreceipt.NewBaseVerifier(node)
	for _, tc := range []struct {
		hash, atoms, fee string
		height           int64
	}{
		{"0x42baa70cc9b158887c3fe2fe16df870116ab4dbb915f8ad7ce8a827b1da782a3", change.Shift(terms.Decimals).String(), "142789146757", 71512832},
		{"0x2de46bf5eca7383f9916907cfb94efba760e5d8980574700774a5277c4e4d720", terms.Principal.Shift(terms.Decimals).String(), "210550000165", 73685612},
	} {
		proof, e := verifier.Verify(context.Background(), chainreceipt.BaseRequest{Network: chainassets.BaseSepolia, AssetID: q.AssetID, Hash: tc.hash, Recipient: q.WalletAddress, Atoms: tc.atoms})
		tx := proof.Transaction
		if e != nil || tx.Slot != tc.height || tx.FeeAtoms != tc.fee || !strings.EqualFold(proof.Event.SourceOwner, q.FeePayer) {
			t.Fatal("final return to payment wallet", tc.hash, tx, e)
		}
		t.Logf("block=%d refunded_wei=%s execution_wei=%s l1_wei=%s operator_wei=%s", tx.Slot, proof.Event.Atoms, tx.ExecutionFeeAtoms, tx.L1FeeAtoms, tx.OperatorFeeAtoms)
	}
}

// Read-only proof of the original authorization, change and full principal.
// Use the payment's USDC contract and the separate Transfer log on each receipt.
func TestMerchantCombinedBaseUSDCRefundSepoliaHistory(t *testing.T) {
	rpc := os.Getenv("DEXWALLET_TEST_BASE_MERCHANT_QUOTE_RPC")
	if rpc == "" {
		t.Skip("explicit Base Sepolia RPC required")
	}
	node, err := chainassets.New(chainassets.Config{Timeout: 30 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.BaseSepolia, URL: rpc}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer node.Close()
	ctx := context.Background()
	f := readBaseOrder(t, "combined-usdc")
	q := f.Quote
	evidence, err := node.ReadBaseEvidence(ctx, chainassets.BaseSepolia, combinedBaseUSDCOriginalHash)
	if err != nil {
		t.Fatal(err)
	}
	payment, err := chainreceipt.VerifyBaseDeposit(evidence, &f.tx, q, f.Signature)
	if err != nil || q.AssetID != baseusdc.AssetID || q.CombinedBalanceUSD != "0.01" || payment.Transaction.Slot != 71921403 || payment.Transaction.FeeAtoms != "547518037443" || payment.Event.Atoms != "11746" || payment.Event.Instruction != 16 {
		t.Fatal("original combined USDC payment", payment.Transaction, payment.Event, err)
	}
	terms, err := q.MerchantBasePayment()
	if err != nil {
		t.Fatal(err)
	}
	charged, change, _ := terms.Settle(big.NewInt(547518037443))
	if charged.String() != "0.001117" || change.String() != "0.000424" || terms.Principal.String() != "0.010205" {
		t.Fatal("wrong USDC breakdown", charged, change, terms.Principal)
	}
	verifier := chainreceipt.NewBaseVerifier(node)
	for _, tc := range []struct {
		hash, atoms, fee string
		height           int64
		index            int
	}{
		{"0xb36d5150facd566febdb4e5f59994cc83ba237ffdc3853db0b028c20eef52c9c", change.Shift(terms.Decimals).String(), "270288200862", 71926747, 6},
		{"0x5bbc3bc469148efb8d9ca43911897fcd83db4ffdac84eaf79f334ba7ddfdcaa8", terms.Principal.Shift(terms.Decimals).String(), "270356462793", 73703446, 0},
	} {
		proof, e := verifier.Verify(ctx, chainreceipt.BaseRequest{Network: chainassets.BaseSepolia, AssetID: q.AssetID, Hash: tc.hash, LogIndex: &tc.index, Recipient: q.WalletAddress, Atoms: tc.atoms})
		tx := proof.Transaction
		if e != nil || tx.Slot != tc.height || tx.FeeAtoms != tc.fee || !strings.EqualFold(proof.Event.SourceOwner, q.FeePayer) {
			t.Fatal("return to original USDC wallet", tc.hash, tx, e)
		}
		t.Logf("block=%d log=%d usdc_atoms=%s execution_wei=%s l1_wei=%s operator_wei=%s", tx.Slot, tc.index, proof.Event.Atoms, tx.ExecutionFeeAtoms, tx.L1FeeAtoms, tx.OperatorFeeAtoms)
	}
}
