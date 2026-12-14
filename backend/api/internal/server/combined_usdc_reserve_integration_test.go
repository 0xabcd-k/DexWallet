//go:build integration

package server

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
)

func checkCombinedUSDCReservations(t *testing.T, s *shared.ServiceContext, call orderHTTPCall, wallet, template, payer, other string, userID int64, fee *atomic.Uint64) {
	t.Helper()
	const prefix = "/v1/user/merchant-checkout/"
	const share = "18181818181818181818181818181818"
	if _, err := s.DB.Exec(`INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at)
    SELECT merchant_id,'combined-usdc-reserve',merchant_name,title,amount_usd,valid_minutes,methods,?,pay_url,'open',expires_at FROM merchant_order WHERE share_token=?`, share, template); err != nil {
		t.Fatal(err)
	}
	offer := func() types.MerchantCombinedUsdcPreviewData {
		t.Helper()
		_, raw := call("POST", prefix+"offer-combined-usdc", payer, types.MerchantCombinedUsdcPreviewRequest{ShareToken: share, WalletAddress: wallet, BalanceUsd: "3.00"}, 200, "OK")
		var q types.MerchantCombinedUsdcPreviewData
		if err := json.Unmarshal(raw, &q); err != nil || q.QuoteIdx == "" || q.TotalUsdc != "7.237113" || q.FailureFeeCapUsd != "0.02" {
			t.Fatal("USDC offer", q, err)
		}
		return q
	}
	funds := func(available, held string) {
		t.Helper()
		var ok bool
		if err := s.DB.QueryRow("SELECT balance=? AND held_balance=? FROM user_account WHERE user_id=? AND kind='usd_balance'", available, held, userID).Scan(&ok); err != nil || !ok {
			t.Fatalf("expected available %s and held %s: %v", available, held, err)
		}
	}
	checkout := func(token string) types.MerchantCheckoutData {
		t.Helper()
		_, raw := call("POST", "/v1/user/merchant-checkout", token, map[string]string{"code": share}, 200, "OK")
		var row types.MerchantCheckoutData
		if err := json.Unmarshal(raw, &row); err != nil {
			t.Fatal(err)
		}
		return row
	}
	// One SOL offer and one USDC offer compete for the very same merchant order.
	_, raw := call("POST", prefix+"preview-combined-sol", other, types.MerchantCombinedSolPreviewRequest{ShareToken: share, WalletAddress: wallet, BalanceUsd: "3.00", IncludeOffer: true}, 200, "OK")
	var sol types.MerchantCombinedSolPreviewData
	if err := json.Unmarshal(raw, &sol); err != nil || sol.QuoteIdx == "" {
		t.Fatal(sol, err)
	}
	solConsent := types.MerchantCombinedSolReserveRequest{ShareToken: share, QuoteIdx: sol.QuoteIdx, BalanceUsd: sol.BalanceUsd, FailureFeeCapUsd: sol.FailureFeeCapUsd}
	call("POST", prefix+"reserve-combined-usdc", other, solConsent, 409, "CONFLICT")
	for _, expire := range []bool{false, true} {
		q := offer()
		consent := types.MerchantCombinedSolReserveRequest{ShareToken: share, QuoteIdx: q.QuoteIdx, BalanceUsd: q.BalanceUsd, FailureFeeCapUsd: q.FailureFeeCapUsd}
		ref := types.MerchantCombinedSolReleaseRequest{ShareToken: share, QuoteIdx: q.QuoteIdx}
		if !expire {
			wrong := consent
			wrong.FailureFeeCapUsd = "0.00"
			call("POST", prefix+"reserve-combined-usdc", payer, wrong, 409, "CONFLICT")
			call("POST", prefix+"reserve-combined-usdc", other, consent, 404, "NOT_FOUND")
			call("POST", prefix+"reserve-combined-sol", payer, consent, 409, "CONFLICT")
			fee.Store(11000)
			call("POST", prefix+"reserve-combined-usdc", payer, consent, 409, "CONFLICT")
			fee.Store(10000)
			if _, err := s.DB.Exec("UPDATE user_account SET balance=3.00 WHERE user_id=? AND kind='usd_balance'", userID); err != nil {
				t.Fatal(err)
			}
			call("POST", prefix+"reserve-combined-usdc", payer, consent, 422, "INSUFFICIENT_BALANCE")
			funds("3.00", "0")
			if _, err := s.DB.Exec("UPDATE user_account SET balance=3.02 WHERE user_id=? AND kind='usd_balance'", userID); err != nil {
				t.Fatal(err)
			}
		}
		readReceipt := func(path string, body any, state string) {
			t.Helper()
			_, data := call("POST", prefix+path, payer, body, 200, "OK")
			var r types.MerchantCombinedUsdcReservationData
			if err := json.Unmarshal(data, &r); err != nil || r.State != state || r.QuoteIdx != q.QuoteIdx || r.TotalUsdc != q.TotalUsdc || r.ExpiresAt != q.ExpiresAt && state != "released" || r.WalletAddress != wallet || r.FailureFeeCapUsd != "0.02" || r.BalanceUsd != "3.00" {
				t.Fatal(r, err)
			}
		}
		readReceipt("reserve-combined-usdc", consent, "reserved_unsigned")
		fee.Store(12000)
		readReceipt("reserve-combined-usdc", consent, "reserved_unsigned")
		fee.Store(10000)
		funds("0", "3.02")
		row := checkout(payer)
		if row.State != "processing" || row.CombinedUsdcState != "reserved_unsigned" || row.CombinedUsdcReservedQuoteIdx != q.QuoteIdx || row.CombinedUsdcReservedTotalUsdc != q.TotalUsdc || row.CombinedSolReservedQuoteIdx != "" || row.PaymentIdx != "" {
			t.Fatal("payer checkout", row)
		}
		if v := checkout(other); v.CombinedUsdcReservedQuoteIdx != "" || v.CombinedUsdcReservedWallet != "" {
			t.Fatal("other payer saw USDC reserve", v)
		}
		call("POST", prefix+"reserve-combined-sol", other, solConsent, 409, "CONFLICT")
		call("POST", prefix+"pay-balance", other, map[string]string{"shareToken": share, "orderIdx": row.Idx, "amountUsd": "10.00"}, 409, "CONFLICT")
		call("POST", prefix+"prepare-combined-sol-signing", payer, ref, 409, "CONFLICT")
		call("POST", prefix+"authorize-combined-sol", payer, types.AuthorizeMerchantSolRequest{ShareToken: share, QuoteIdx: q.QuoteIdx, UserSignature: "unused", SolFailureFeeCapUsd: q.FailureFeeCapUsd}, 409, "CONFLICT")
		call("POST", prefix+"release-combined-sol", payer, ref, 409, "CONFLICT")
		call("POST", prefix+"release-combined-usdc", other, ref, 404, "NOT_FOUND")
		if expire {
			// Reservations created by the previous App have no stored blockhash slot.
			if _, err := s.DB.Exec("UPDATE merchant_combined_sol_quote SET snapshot_json=JSON_REMOVE(snapshot_json,'$.SolBlockhashSlot') WHERE quote_idx=?", q.QuoteIdx); err != nil {
				t.Fatal(err)
			}
			if checkout(payer).CombinedUsdcSigningMessageSha256 != "" {
				t.Fatal("legacy reservation exposed signing")
			}
			call("POST", prefix+"prepare-combined-usdc-signing", payer, ref, 409, "CONFLICT")
			if _, err := s.DB.Exec("UPDATE merchant_order SET expires_at=UTC_TIMESTAMP(3) WHERE share_token=?", share); err != nil {
				t.Fatal(err)
			}
			if _, err := s.DB.Exec("UPDATE merchant_combined_sol_quote SET reserved_at=UTC_TIMESTAMP(3)-INTERVAL 2 SECOND,expires_at=UTC_TIMESTAMP(3)-INTERVAL 1 SECOND WHERE quote_idx=?", q.QuoteIdx); err != nil {
				t.Fatal(err)
			}
			for _, want := range []bool{true, false} {
				if worked, err := s.Backoffice.ExpireUnsignedCombinedSol(context.Background()); err != nil || worked != want {
					t.Fatal("USDC expiry", worked, err)
				}
			}
		}
		readReceipt("release-combined-usdc", ref, "released")
		readReceipt("reserve-combined-usdc", consent, "released")
		funds("3.02", "0")
		wantState := "open"
		if expire {
			wantState = "expired"
		}
		if current := checkout(payer); current.State != wantState || current.CombinedUsdcReservedQuoteIdx != "" {
			t.Fatal("released order", current)
		}
		var executions int
		if err := s.DB.QueryRow("SELECT COUNT(*) FROM sol_deposit_order WHERE quote_idx=?", q.QuoteIdx).Scan(&executions); err != nil || executions != 0 {
			t.Fatal("unsigned USDC execution", executions, err)
		}
	}
}
