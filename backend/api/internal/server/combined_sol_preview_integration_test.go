//go:build integration

package server

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/internal/solanaspl"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/mr-tron/base58"
)

func checkCombinedSolPreviewHTTP(t *testing.T, s *shared.ServiceContext, admin, payer string, payerID int64, origin *string, call orderHTTPCall) {
	t.Helper()
	const path = "/v1/user/merchant-checkout/preview-combined-sol"
	pub, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(privateKey)
	wallet := base58.Encode(pub)
	const share = "46efdfc119224eae9baae7b855e32c80"
	const tokenPath = "/v1/user/merchant-checkout/preview-combined-sol-token"
	const testMint = "2ydN2Tr1FhRmJJcdqATsFCq5Q1t43bfRQD5tKfSxL7d5"
	const testID = chainassets.SolanaDevnetTestUSDTPrefix + testMint
	const usdcPath = "/v1/user/merchant-checkout/preview-combined-usdc"
	const recipient = "7Njq3pBVPhZWEoRh8w22eC2KBcGUhhCvwFFitsyTg7A5"
	var hasDestination, missingSource atomic.Bool
	var funds, fee, tokenAtoms atomic.Uint64
	tokenAtoms.Store(7237113)
	mint, _ := chainassets.SolanaTokenMint(chainassets.SolanaDevnetUSDC)
	transfer, err := solanaspl.New(wallet, recipient, mint, "1", false)
	if err != nil {
		t.Fatal(err)
	}
	testTransfer, err := solanaspl.New(wallet, recipient, testMint, "1", false)
	if err != nil {
		t.Fatal(err)
	}
	funds.Store(3510000)
	fee.Store(10000)
	rpc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string
			Params []json.RawMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		var result any
		switch req.Method {
		case "getGenesisHash":
			result = "EtWTRABZaYq6iMfeYKouRu166VU2xqa1wcaWoxPkrZBG"
		case "getLatestBlockhash":
			result = map[string]any{"context": map[string]int{"slot": 100}, "value": chainassets.SolanaBlock{Blockhash: "F1VvomZpGxaB9taEwSuT1WwAaqP99RYjQXoEkodmvxhA", LastValidBlockHeight: 500}}
		case "getFeeForMessage":
			result = map[string]any{"context": map[string]int{"slot": 100}, "value": fee.Load()}
		case "getBlockHeight":
			result = 499
		case "simulateTransaction":
			result = map[string]any{"context": map[string]int{"slot": 100}, "value": map[string]any{"err": nil}}
		case "getMultipleAccounts":
			var atas []string
			if len(req.Params) == 0 || json.Unmarshal(req.Params[0], &atas) != nil || len(atas) != 2 {
				t.Error("missing requested token accounts")
				return
			}
			requestedMint := mint
			if atas[0] == testTransfer.SourceATA && atas[1] == testTransfer.DestinationATA {
				requestedMint = testMint
			} else if atas[0] != transfer.SourceATA || atas[1] != transfer.DestinationATA {
				t.Error("expected canonical accounts for one mint")
				return
			}
			account := func(owner string, atoms uint64) any {
				return map[string]any{"owner": solanaspl.Program, "data": map[string]any{"parsed": map[string]any{"type": "account", "info": map[string]any{"owner": owner, "mint": requestedMint, "state": "initialized", "tokenAmount": map[string]any{"decimals": 6, "amount": strconv.FormatUint(atoms, 10)}}}}}
			}
			var source, destination any
			if !missingSource.Load() {
				source = account(wallet, tokenAtoms.Load())
			}
			if hasDestination.Load() {
				destination = account(recipient, 0)
			}
			result = map[string]any{"context": map[string]int{"slot": 100}, "value": []any{source, destination}}
		case "getMinimumBalanceForRentExemption":
			result = 754475
		case "getBalance":
			var addr string
			if len(req.Params) == 0 || json.Unmarshal(req.Params[0], &addr) != nil || addr != wallet {
				t.Error("wrong wallet balance request")
				return
			}
			result = map[string]any{"value": funds.Load()}
		default:
			t.Error("unexpected combined preview RPC", req.Method)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result})
	}))
	defer rpc.Close()
	now := time.Now().Unix()
	sponsor, sponsorKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(sponsorKey)
	route := &chainassets.SolanaDepositFeeConfig{FeePayer: base58.Encode(sponsor), Recipient: recipient}
	chain, err := chainassets.New(chainassets.Config{Networks: []chainassets.Endpoint{{Network: chainassets.SolanaDevnet, URL: rpc.URL, TestUSDTContract: testMint}}, DepositQuotes: &chainassets.DepositQuoteConfig{
		Version: "combined-http", AsOf: now - 1, ValidUntil: now + 120, SolanaSOLReviewAfter: time.Minute,
		SolanaSOL: route, SolanaTestUSDT: route, SolanaTestUSDTReviewAfter: time.Minute, SolanaUSDC: route, SolanaUSDCReviewAfter: time.Minute,
		Assets: []chainassets.DepositQuoteRate{{AssetID: testID, USDPerCoin: "0.98", EstimatedGas: "0"}, {AssetID: chainassets.SolanaDevnetSOL, USDPerCoin: "2000", EstimatedGas: "0"}, {AssetID: chainassets.SolanaDevnetUSDC, USDPerCoin: "0.97", EstimatedGas: "0"}}}}, solTestLimit{})
	if err != nil {
		t.Fatal(err)
	}
	defer chain.Close()
	old, oldOrigin := s.ChainAssets, *origin
	defer func() { s.ChainAssets = old; *origin = oldOrigin }()
	s.ChainAssets = chain
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := s.DB.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at) SELECT merchant_id,'combined-sol',merchant_name,title,10.00,15,'combined',?,pay_url,'open',UTC_TIMESTAMP(3)+INTERVAL 1 MINUTE FROM merchant_order WHERE order_no='shop-001' ORDER BY id LIMIT 1", share)
	exec("INSERT INTO user_account(user_id,kind,balance) VALUES(?,'usd_balance',3.00)", payerID)
	defer exec("DELETE FROM user_account WHERE user_id=? AND kind='usd_balance'", payerID)
	checkout := func() types.MerchantCheckoutData {
		t.Helper()
		_, raw := call("POST", "/v1/user/merchant-checkout", payer, map[string]string{"code": share}, 200, "OK")
		var data types.MerchantCheckoutData
		if err := json.Unmarshal(raw, &data); err != nil {
			t.Fatal(err)
		}
		return data
	}
	if view := checkout(); view.CombinedSolPreviewAvailable || view.CombinedUsdcPreviewAvailable || view.CombinedTestUsdtAssetId != "" {
		t.Fatal("exposed App preview to central client origin")
	}
	*origin = httpapi.TestAppOrigin
	order := checkout()
	if !order.CombinedSolPreviewAvailable || !order.CombinedUsdcPreviewAvailable || order.CombinedTestUsdtAssetId != testID || order.SolTestUsdtAssetId != "" || order.SolPaymentAvailable || order.BalancePaymentAvailable {
		t.Fatal("incorrect combined-only availability", order)
	}
	count := func() (n [6]int) {
		t.Helper()
		if err := s.DB.QueryRow("SELECT (SELECT COUNT(*) FROM deposit_quote_confirmation),(SELECT COUNT(*) FROM account_hold),(SELECT COUNT(*) FROM ledger_voucher),(SELECT COUNT(*) FROM sol_deposit_order),(SELECT COUNT(*) FROM merchant_payable),(SELECT COUNT(*) FROM merchant_combined_sol_quote)").Scan(&n[0], &n[1], &n[2], &n[3], &n[4], &n[5]); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := count()
	req := map[string]string{"walletAddress": wallet, "shareToken": share, "amountUsd": "0.01"}
	preview := func(balance string) types.MerchantCombinedSolPreviewData {
		t.Helper()
		req["balanceUsd"] = balance
		_, raw := call("POST", path, payer, req, 200, "OK")
		var q types.MerchantCombinedSolPreviewData
		if err := json.Unmarshal(raw, &q); err != nil {
			t.Fatal(err)
		}
		if q.OrderIdx != order.Idx || q.WalletAddress != wallet || q.AmountUsd != "10.00" || q.UsdPerSol != "2000" || q.ExpiresAt > order.ExpiresAt || q.ExpiresAt <= time.Now().UnixMilli() || strings.Contains(string(raw), "quoteIdx") || strings.Contains(string(raw), "messageBase64") {
			t.Fatal("unexpected preview", q)
		}
		return q
	}
	q := preview("3.00")
	if q.BalanceUsd != "3.00" || q.ChainUsd != "7.00" || q.PrincipalSol != "0.0035" || q.EstimatedFeeSol != "0.00001" || q.MaxFeeSol != q.EstimatedFeeSol || q.TotalSol != "0.00351" || q.RequiredUsd != "3.02" || q.FailureFeeCapUsd != "0.02" || !q.InsufficientUsd || q.InsufficientSol {
		t.Fatal("3 + 7 split", q)
	}
	q = preview("2.98")
	if q.RequiredUsd != "3.00" || q.ChainUsd != "7.02" || q.TotalSol != "0.00352" || q.InsufficientUsd || !q.InsufficientSol {
		t.Fatal("adjusted USD or SOL boundary", q)
	}
	previewUSDC := func() types.MerchantCombinedUsdcPreviewData {
		t.Helper()
		// Extra execution/amount fields from a client must never create an offer.
		_, raw := call("POST", usdcPath, payer, map[string]any{"shareToken": share, "walletAddress": wallet, "balanceUsd": "3.00", "includeOffer": true, "amountUsd": "0.01"}, 200, "OK")
		var v types.MerchantCombinedUsdcPreviewData
		if e := json.Unmarshal(raw, &v); e != nil {
			t.Fatal(e)
		}
		if v.OrderIdx != order.Idx || v.WalletAddress != wallet || v.AmountUsd != "10.00" || v.ChainUsd != "7.00" || v.BalanceUsd != "3.00" || v.ExpiresAt > order.ExpiresAt || v.ExpiresAt <= time.Now().UnixMilli() || strings.Contains(string(raw), "quoteIdx") || strings.Contains(string(raw), "messageBase64") {
			t.Fatal("USDC preview exposed incorrect terms", v)
		}
		return v
	}
	usdc := previewUSDC()
	if usdc.UsdPerUsdc != "0.97" || usdc.UsdPerSol != "2000" || usdc.PrincipalUsdc != "7.216495" || usdc.FeeUsdc != "0.020618" || usdc.TotalUsdc != "7.237113" || usdc.EstimatedFeeSol != "0.00001" || usdc.MaxFeeSol != usdc.EstimatedFeeSol || usdc.FailureFeeCapUsd != "0.02" || usdc.RequiredUsd != "3.02" || !usdc.InsufficientUsd || usdc.InsufficientUsdc || usdc.PlatformFundingSol != "0.000754475" {
		t.Fatal("USDC quote with platform-funded ATA", usdc)
	}
	tokenReq := map[string]any{"assetId": testID, "shareToken": share, "balanceUsd": "3.00", "walletAddress": wallet, "amountUsd": "0.01", "includeOffer": true}
	previewToken := func() types.MerchantCombinedSolTokenPreviewData {
		t.Helper()
		_, raw := call("POST", tokenPath, payer, tokenReq, 200, "OK")
		var v types.MerchantCombinedSolTokenPreviewData
		if e := json.Unmarshal(raw, &v); e != nil {
			t.Fatal(e)
		}
		if v.OrderIdx != order.Idx || v.AmountUsd != "10.00" || v.BalanceUsd != "3.00" || v.ChainUsd != "7.00" || v.AssetId != testID || v.Mint != testMint || v.WalletAddress != wallet || v.ExpiresAt > order.ExpiresAt || v.ExpiresAt <= time.Now().UnixMilli() || strings.Contains(string(raw), "quoteIdx") || strings.Contains(string(raw), "messageBase64") {
			t.Fatal("test token preview lost its binding or exposed execution fields", v)
		}
		return v
	}
	token := previewToken()
	if token.UsdPerToken != "0.98" || token.UsdPerSol != "2000" || token.PrincipalToken != "7.142858" || token.FeeToken != "0.020408" || token.TotalToken != "7.163266" || token.MaxFeeSol != "0.00001" || token.EstimatedFeeSol != token.MaxFeeSol || token.FailureFeeCapUsd != "0.02" || token.RequiredUsd != "3.02" || !token.InsufficientUsd || token.InsufficientToken || token.PlatformFundingSol != "0.000754475" {
		t.Fatal("bad test USDT estimate", token)
	}
	for _, invalid := range []string{chainassets.SolanaDevnetUSDC, chainassets.SolanaDevnetTestUSDTPrefix + mint, chainassets.SolanaDevnetTestUSDTPrefix + wallet} {
		tokenReq["assetId"] = invalid
		call("POST", tokenPath, payer, tokenReq, 400, "INVALID_ARGUMENT")
	}
	tokenReq["assetId"] = testID
	hasDestination.Store(true)
	exec("UPDATE user_account SET balance=3.02 WHERE user_id=? AND kind='usd_balance'", payerID)
	if v := previewUSDC(); v.InsufficientUsd || v.InsufficientUsdc || v.PlatformFundingSol != "0" || count() != before {
		t.Fatal("fully funded USDC preview changed terms or created an executable offer", v)
	}
	tokenAtoms.Store(7163266)
	if v := previewToken(); v.InsufficientToken || v.InsufficientUsd || v.PlatformFundingSol != "0" || count() != before {
		t.Fatal("fully funded test USDT preview must remain read-only", v)
	}
	tokenAtoms.Store(7163265)
	if v := previewToken(); !v.InsufficientToken || v.InsufficientUsd {
		t.Fatal("test USDT one atom below total", v)
	}
	tokenAtoms.Store(7237112)
	usdc = previewUSDC()
	if usdc.PlatformFundingSol != "0" || usdc.TotalUsdc != "7.237113" || !usdc.InsufficientUsdc || usdc.InsufficientUsd {
		t.Fatal("fee pushes wallet one atom below total", usdc)
	}
	missingSource.Store(true)
	if v := previewToken(); !v.InsufficientToken {
		t.Fatal("missing test USDT account", v)
	}
	if v := previewUSDC(); !v.InsufficientUsdc {
		t.Fatal("missing source ATA should show insufficient USDC", v)
	}
	exec("UPDATE user_account SET balance=3.00 WHERE user_id=? AND kind='usd_balance'", payerID)
	fee.Store(1)
	q = preview("3")
	if q.RequiredUsd != "3.00" || q.FailureFeeCapUsd != "0.00" || q.InsufficientUsd {
		t.Fatal("subcent failure fee", q)
	}
	for _, invalid := range []string{"0", "10.00", "10.01", "-1", "1.005"} {
		req["balanceUsd"] = invalid
		call("POST", path, payer, req, 400, "INVALID_ARGUMENT")
	}
	if count() != before || checkout().State != "open" {
		t.Fatal("preview changed order or accounting")
	}
	var intact bool
	if err := s.DB.QueryRow("SELECT balance=3.00 AND held_balance=0 FROM user_account WHERE user_id=? AND kind='usd_balance'", payerID).Scan(&intact); err != nil || !intact {
		t.Fatal("preview changed payer balance", err)
	}
	req["balanceUsd"] = "3"
	exec("UPDATE merchant_order SET methods='chain' WHERE share_token=?", share)
	if view := checkout(); view.CombinedSolPreviewAvailable || view.CombinedUsdcPreviewAvailable || view.CombinedTestUsdtAssetId != "" {
		t.Fatal("combined shown on chain-only order")
	}
	call("POST", path, payer, req, 422, "UNPROCESSABLE")
	call("POST", usdcPath, payer, req, 422, "UNPROCESSABLE")
	call("POST", tokenPath, payer, tokenReq, 422, "UNPROCESSABLE")
	exec("UPDATE merchant_order SET methods='combined', expires_at=UTC_TIMESTAMP(3) WHERE share_token=?", share)
	call("POST", path, payer, req, 422, "UNPROCESSABLE")
	call("POST", usdcPath, payer, req, 422, "UNPROCESSABLE")
	call("POST", tokenPath, payer, tokenReq, 422, "UNPROCESSABLE")

	funds.Store(10000000)
	fee.Store(10000)
	exec("UPDATE merchant_order SET methods='balance,combined', expires_at=UTC_TIMESTAMP(3)+INTERVAL 2 MINUTE WHERE share_token=?", share)
	tokenAtoms.Store(7237113)
	missingSource.Store(false)
	checkCombinedReservations(t, s, call, wallet, share, payer, payerID, &fee, privateKey)
	*origin = oldOrigin
	checkMerchantCreditHTTP(t, s, call, admin, order.Idx, share, sponsorKey)
}

// Complete the original App-authorized 3 + 7 checkout with a local sponsor
// signature and an isolated finality record. No RPC send is involved.
func checkMerchantCreditHTTP(t *testing.T, s *shared.ServiceContext, call orderHTTPCall, admin, idx, share string, sponsor ed25519.PrivateKey) {
	t.Helper()
	var quote, encoded string
	if err := s.DB.QueryRow(`SELECT d.quote_idx,d.message_base64 FROM merchant_order m JOIN sol_deposit_order d ON d.quote_idx=m.sol_quote_idx
	    WHERE m.share_token=? AND m.state='processing' AND d.execution_state='waiting'`, share).Scan(&quote, &encoded); err != nil {
		t.Fatal(err)
	}
	msg, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	sig := base58.Encode(ed25519.Sign(sponsor, msg))
	if _, err = s.DB.Exec(`UPDATE sol_deposit_order SET execution_state='finalized',sponsor_policy='devnet-sol-single-order-v1',
		tx_signature=?,finalized_slot=102,actual_lamports_fee=10000 WHERE quote_idx=?`, sig, quote); err != nil {
		t.Fatal(err)
	}
	path := "/v1/admin/payment-reviews/" + idx
	_, raw := call("GET", path+"?quoteIdx="+quote, admin, nil, 200, "OK")
	var detail types.AdminPaymentReviewData
	if err = json.Unmarshal(raw, &detail); err != nil || detail.SolCreditState != "ready" || detail.AmountUsd != "10.00" || detail.ChainUsd != "7.00" ||
		detail.BalanceUsd != "3.00" || detail.NetworkFeeSol != "0.00001" || detail.FinalizedSlot != 102 || detail.Signature != sig {
		t.Fatal("missing final credit evidence", err, detail)
	}
	req := types.CreditMerchantSolRequest{QuoteIdx: quote, MerchantIdx: detail.MerchantIdx, UserIdx: detail.UserIdx,
		AmountUsd: detail.AmountUsd, Signature: sig, Reason: "checked original signed split"}
	call("POST", path+"/credit-sol", admin, req, 409, "CONFLICT")
	req.BalanceUsd = detail.BalanceUsd
	var original types.CreditMerchantSolData
	for i := range 2 {
		_, raw = call("POST", path+"/credit-sol", admin, req, 200, "OK")
		var receipt types.CreditMerchantSolData
		if err = json.Unmarshal(raw, &receipt); err != nil || receipt.VoucherIdx == "" || receipt.OrderIdx != idx || receipt.MerchantIdx != detail.MerchantIdx ||
			receipt.AmountUsd != "10.00" || receipt.CreditedAt <= 0 || i > 0 && receipt != original {
			t.Fatal("merchant credit receipt", err, receipt)
		}
		original = receipt
	}
	call("GET", path+"?quoteIdx="+quote, admin, nil, 404, "NOT_FOUND")
}
