//go:build integration

package server

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/mr-tron/base58"
)

func checkCombinedTestUSDT(t *testing.T, s *shared.ServiceContext, call orderHTTPCall, template, payer string, key ed25519.PrivateKey) {
	t.Helper()
	const prefix = "/v1/user/merchant-checkout/"
	const share = "93939393939393939393939393939393"
	if _, err := s.DB.Exec(`INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at)
      SELECT merchant_id,'test-usdt-sign',merchant_name,title,amount_usd,valid_minutes,methods,?,pay_url,'open',expires_at FROM merchant_order WHERE share_token=?`, share, template); err != nil {
		t.Fatal(err)
	}
	id := s.ChainAssets.MerchantTestUSDTAssetID()
	mint, _ := chainassets.SolanaTokenMint(id)
	wallet := base58.Encode(key.Public().(ed25519.PublicKey))
	for _, cancel := range []bool{true, false} {
		_, raw := call("POST", prefix+"offer-combined-sol-token", payer, types.MerchantCombinedSolTokenPreviewRequest{ShareToken: share, AssetId: id, WalletAddress: wallet, BalanceUsd: "3.00"}, 200, "OK")
		var offer types.MerchantCombinedSolTokenPreviewData
		if err := json.Unmarshal(raw, &offer); err != nil || offer.QuoteIdx == "" || offer.AssetId != id || offer.Mint != mint || offer.TotalToken != "7.163266" || offer.RequiredUsd != "3.02" {
			t.Fatal("unexpected offer", offer, err)
		}
		consent := types.MerchantCombinedSolReserveRequest{ShareToken: share, QuoteIdx: offer.QuoteIdx, BalanceUsd: offer.BalanceUsd, FailureFeeCapUsd: offer.FailureFeeCapUsd}
		call("POST", prefix+"reserve-combined-usdc", payer, consent, 409, "CONFLICT")
		for range 2 {
			_, raw = call("POST", prefix+"reserve-combined-sol-token", payer, consent, 200, "OK")
			var receipt types.MerchantCombinedSolTokenReservationData
			if err := json.Unmarshal(raw, &receipt); err != nil || receipt.AssetId != id || receipt.TotalToken != offer.TotalToken || receipt.State != "reserved_unsigned" || receipt.QuoteIdx != offer.QuoteIdx {
				t.Fatal("token reservation", receipt, err)
			}
		}
		release := types.MerchantCombinedSolTokenReleaseRequest{ShareToken: share, AssetId: id, QuoteIdx: offer.QuoteIdx}
		if cancel {
			wrong := release
			wrong.AssetId = chainassets.SolanaDevnetTestUSDTPrefix + wallet
			call("POST", prefix+"release-combined-sol-token", payer, wrong, 409, "CONFLICT")
			call("POST", prefix+"release-combined-sol-token", payer, release, 200, "OK")
			continue
		}
		_, raw = call("POST", "/v1/user/merchant-checkout", payer, map[string]string{"code": share}, 200, "OK")
		var row types.MerchantCheckoutData
		if err := json.Unmarshal(raw, &row); err != nil || row.CombinedTokenReservedAssetId != id || row.CombinedTokenReservedTotalToken != offer.TotalToken || row.CombinedTokenSigningMessageSha256 == "" || row.CombinedUsdcReservedQuoteIdx != "" {
			t.Fatal("unexpected recovery", row, err)
		}
		ref := types.MerchantCombinedSolSigningRequest{ShareToken: share, QuoteIdx: offer.QuoteIdx}
		call("POST", prefix+"prepare-combined-usdc-signing", payer, ref, 409, "CONFLICT")
		_, raw = call("POST", prefix+"prepare-combined-sol-token-signing", payer, ref, 200, "OK")
		var q types.MerchantSolTokenQuoteData
		if err := json.Unmarshal(raw, &q); err != nil || q.Mint != mint || q.AssetId != id || q.QuoteIdx != ref.QuoteIdx || q.WalletAddress != wallet || q.TotalToken != offer.TotalToken || q.MessageSha256 != row.CombinedTokenSigningMessageSha256 || q.AmountUsd != "7.00" || q.SolFailureFeeCapUsd != "0.02" {
			t.Fatal("different signing terms", q, err)
		}
		message, err := base64.StdEncoding.DecodeString(q.MessageBase64)
		if err != nil {
			t.Fatal(err)
		}
		req := types.AuthorizeMerchantSolRequest{ShareToken: share, QuoteIdx: q.QuoteIdx, UserSignature: base58.Encode(ed25519.Sign(key, message)), SolFailureFeeCapUsd: q.SolFailureFeeCapUsd}
		call("POST", prefix+"authorize-combined-usdc", payer, req, 409, "CONFLICT")
		for range 2 {
			_, raw = call("POST", prefix+"authorize-combined-sol-token", payer, req, 200, "OK")
			var got types.MerchantCheckoutData
			if err := json.Unmarshal(raw, &got); err != nil || got.CombinedTokenState != "accepted" || got.CombinedTokenSigningMessageSha256 != "" || got.SolAttemptStatus != "waiting" || got.PaymentIdx != "" {
				t.Fatal("token admission", got, err)
			}
		}
		call("POST", prefix+"release-combined-sol-token", payer, release, 409, "CONFLICT")
	}
}
