//go:build integration

package server

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/mr-tron/base58"
)

func checkCombinedUSDCSigning(t *testing.T, s *shared.ServiceContext, call orderHTTPCall, template, payer, other string, actor user.Actor, key ed25519.PrivateKey, fee *atomic.Uint64, race bool) {
	t.Helper()
	const prefix = "/v1/user/merchant-checkout/"
	share := "91919191919191919191919191919191"
	if race {
		share = "92929292929292929292929292929292"
	}
	if _, err := s.DB.Exec(`INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at)
      SELECT merchant_id,?,merchant_name,title,amount_usd,valid_minutes,methods,?,pay_url,'open',expires_at FROM merchant_order WHERE share_token=?`, fmt.Sprintf("usdc-sign-%t", race), share, template); err != nil {
		t.Fatal(err)
	}
	wallet := base58.Encode(key.Public().(ed25519.PublicKey))
	_, raw := call("POST", prefix+"offer-combined-usdc", payer, types.MerchantCombinedUsdcPreviewRequest{ShareToken: share, WalletAddress: wallet, BalanceUsd: "3.00"}, 200, "OK")
	var offer types.MerchantCombinedUsdcPreviewData
	if err := json.Unmarshal(raw, &offer); err != nil || offer.QuoteIdx == "" {
		t.Fatal(offer, err)
	}
	ref := types.MerchantCombinedSolSigningRequest{ShareToken: share, QuoteIdx: offer.QuoteIdx}
	call("POST", prefix+"prepare-combined-usdc-signing", payer, ref, 409, "CONFLICT")
	call("POST", prefix+"reserve-combined-usdc", payer, types.MerchantCombinedSolReserveRequest{ShareToken: share, QuoteIdx: ref.QuoteIdx, BalanceUsd: offer.BalanceUsd, FailureFeeCapUsd: offer.FailureFeeCapUsd}, 200, "OK")
	call("POST", prefix+"prepare-combined-usdc-signing", other, ref, 404, "NOT_FOUND")
	_, raw = call("POST", prefix+"prepare-combined-usdc-signing", payer, ref, 200, "OK")
	var q types.MerchantUsdcQuoteData
	if err := json.Unmarshal(raw, &q); err != nil || q.QuoteIdx != ref.QuoteIdx || q.WalletAddress != wallet || q.AmountUsd != offer.ChainUsd || q.TotalUsdc != offer.TotalUsdc || q.Mint != chainassets.DevnetUSDCMint || q.ExpiresAt != offer.ExpiresAt {
		t.Fatal("different SPL signing terms", q, err)
	}
	_, raw = call("POST", "/v1/user/merchant-checkout", payer, map[string]string{"code": share}, 200, "OK")
	var row types.MerchantCheckoutData
	if err := json.Unmarshal(raw, &row); err != nil || q.MessageSha256 == "" || row.CombinedUsdcSigningMessageSha256 != q.MessageSha256 {
		t.Fatal("wallet message not bound to reservation", err)
	}
	msg, err := base64.StdEncoding.DecodeString(q.MessageBase64)
	if err != nil {
		t.Fatal(err)
	}
	req := types.AuthorizeMerchantSolRequest{QuoteIdx: q.QuoteIdx, ShareToken: share, UserSignature: base58.Encode(ed25519.Sign(key, msg)), SolFailureFeeCapUsd: q.SolFailureFeeCapUsd}
	call("POST", prefix+"authorize-combined-usdc", other, req, 404, "NOT_FOUND")
	wrong := req
	wrong.UserSignature = base58.Encode(ed25519.Sign(key, append(msg, 0)))
	call("POST", prefix+"authorize-combined-usdc", payer, wrong, 400, "INVALID_ARGUMENT")
	accepted := true
	if race {
		ctx := context.Background()
		gate := make(chan struct{})
		sign, release := make(chan error, 1), make(chan error, 1)
		go func() {
			<-gate
			_, err := s.Backoffice.AuthorizeCombinedSolana(ctx, s.ChainAssets, actor, share, q.QuoteIdx, req.UserSignature, req.SolFailureFeeCapUsd, chainassets.SolanaDevnetUSDC)
			sign <- err
		}()
		go func() {
			<-gate
			_, err := s.Backoffice.ReleaseCombinedSolana(ctx, actor, share, q.QuoteIdx, chainassets.SolanaDevnetUSDC)
			release <- err
		}()
		close(gate)
		signErr, releaseErr := <-sign, <-release
		accepted = signErr == nil
		if accepted == (releaseErr == nil) {
			t.Fatal("signature and release", signErr, releaseErr)
		}
	} else {
		call("POST", prefix+"authorize-combined-sol", payer, req, 409, "CONFLICT")
		wrong = req
		wrong.SolFailureFeeCapUsd = "0.00"
		call("POST", prefix+"authorize-combined-usdc", payer, wrong, 409, "CONFLICT")
		fee.Store(11000)
		call("POST", prefix+"authorize-combined-usdc", payer, req, 409, "CONFLICT")
		fee.Store(10000)
		call("POST", prefix+"authorize-combined-usdc", payer, req, 200, "OK")
		fee.Store(11000)
		_, raw = call("POST", prefix+"authorize-combined-usdc", payer, req, 200, "OK")
		fee.Store(10000)
		var got types.MerchantCheckoutData
		if err := json.Unmarshal(raw, &got); err != nil || got.CombinedUsdcState != "accepted" || got.CombinedUsdcReservedQuoteIdx != q.QuoteIdx || got.SolAttemptStatus != "waiting" || got.PaymentIdx != "" || got.CombinedUsdcSigningMessageSha256 != "" {
			t.Fatal("acceptance/replay", got, err)
		}
		call("POST", prefix+"release-combined-usdc", payer, ref, 409, "CONFLICT")
	}
	var count int
	wantAvailable, wantHeld, wantCount := "3.02", "0.00", 0
	if accepted {
		wantAvailable, wantHeld, wantCount = "0.00", "3.02", 1
	}
	var fundsMatch bool
	err = s.DB.QueryRow(`SELECT balance=? AND held_balance=?,(SELECT COUNT(*) FROM sol_deposit_order WHERE quote_idx=? AND user_signature=? AND message_sha256=? AND tx_signature IS NULL)
      FROM user_account WHERE user_id=? AND kind='usd_balance'`, wantAvailable, wantHeld, q.QuoteIdx, req.UserSignature, q.MessageSha256, actor.UserID).Scan(&fundsMatch, &count)
	if err != nil || !fundsMatch || count != wantCount {
		t.Fatal("admission funds or execution", accepted, count, fundsMatch, err)
	}
}
