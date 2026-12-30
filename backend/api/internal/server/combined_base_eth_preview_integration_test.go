//go:build integration

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseeth"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	"github.com/0xabcd-k/DexWallet/backend/session"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/crypto"
)

func checkCombinedBasePreviewHTTP(t *testing.T, s *shared.ServiceContext, other string, origin *string, call orderHTTPCall) {
	t.Helper()
	u, err := s.Users.ResolveOrCreateVerifiedEmail(context.Background(), normalizedEmail(t, "combined-eth@example.com"))
	if err != nil {
		t.Fatal(err)
	}
	payerID := u.User.Id
	payer, _, err := s.Tokens.IssueForClient(payerID, u.User.AuthVersion, session.TestAppClient)
	if err != nil {
		t.Fatal(err)
	}
	if err = testRun.Record("redis", s.RedisKey("user", fmt.Sprint(payerID))); err != nil {
		t.Fatal(err)
	}
	const share = "816b93106336462bada33e04b9f931dc"
	const path = "/v1/user/merchant-checkout/preview-combined-base-eth"
	const usdcPath = "/v1/user/merchant-checkout/preview-combined-base-usdc"
	const exactUsdc = 7194215
	const exactWei = 3_578_334_600_000_002 // $7 at 2000 USD/ETH plus the main fee
	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	address := crypto.PubkeyToAddress(key.PublicKey).Hex()
	var pauseSimulation atomic.Bool
	started, resume := make(chan struct{}), make(chan struct{})
	var funds, price, tokens atomic.Uint64
	tokens.Store(exactUsdc)
	funds.Store(exactWei)
	price.Store(200_000_000)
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
		gas := fmt.Sprintf("0x%x", price.Load())
		switch req.Method {
		case "eth_chainId":
			result = "0x14a34"
		case "eth_getBlockByNumber":
			result = map[string]string{"hash": baseFeeHash, "number": "0x123", "timestamp": fmt.Sprintf("0x%x", time.Now().Unix()), "baseFeePerGas": gas}
		case "eth_feeHistory":
			result = map[string]any{"oldestBlock": "0x123", "baseFeePerGas": []string{gas, gas}, "reward": [][]string{{"0x0"}}}
		case "eth_getCode", "eth_getBalance", "eth_getTransactionCount", "eth_estimateGas", "eth_call":
			var tag struct {
				BlockHash        string
				RequireCanonical bool
			}
			pending := len(req.Params) == 2 && string(req.Params[1]) == `"pending"` && (req.Method == "eth_getCode" || req.Method == "eth_call" || req.Method == "eth_getTransactionCount")
			estimate := req.Method == "eth_estimateGas" && len(req.Params) == 1
			emptyUSDC := len(req.Params) == 3 && strings.Contains(string(req.Params[2]), "stateDiff") && strings.Contains(string(req.Params[2]), "0x"+strings.Repeat("0", 64))
			if !pending && !estimate && (len(req.Params) != 2 && !emptyUSDC || json.Unmarshal(req.Params[1], &tag) != nil || tag.BlockHash != baseFeeHash || !tag.RequireCanonical) {
				t.Error("expected one canonical fee block", req.Method)
				return
			}
			wallet := strings.EqualFold(string(req.Params[0]), fmt.Sprintf("%q", address))
			switch req.Method {
			case "eth_getCode":
				result = "0x"
				if wallet {
					result = baseeth.AccountCode
				}
			case "eth_getBalance":
				result = "0xde0b6b3a7640000"
				if wallet {
					result = fmt.Sprintf("0x%x", funds.Load())
				}
			case "eth_getTransactionCount":
				result = "0x1"
			case "eth_estimateGas":
				result = "0x5208"
				var msg struct{ To string }
				if json.Unmarshal(req.Params[0], &msg) == nil && strings.EqualFold(msg.To, baseusdc.SepoliaContract) {
					result = hexutil.EncodeUint64(39000)
					if emptyUSDC {
						result = hexutil.EncodeUint64(56500)
					}
				}
			case "eth_call":
				var msg struct{ From, To, Data string }
				if err := json.Unmarshal(req.Params[0], &msg); err != nil {
					t.Error(err)
					return
				}
				if strings.EqualFold(msg.To, chainassets.BaseGasPriceOracle) {
					result = fmt.Sprintf("0x%064x", 1)
				} else if strings.EqualFold(msg.To, baseusdc.SepoliaContract) {
					switch {
					case pending && strings.EqualFold(msg.From, baseFeePayer) && strings.HasPrefix(msg.Data, hexutil.Encode(crypto.Keccak256([]byte("receiveWithAuthorization(address,address,uint256,uint256,uint256,bytes32,uint8,bytes32,bytes32)"))[:4])):
						result = "0x"
					case strings.EqualFold(msg.Data, "0x70a08231"+strings.Repeat("0", 24)+address[2:]):
						result = fmt.Sprintf("0x%064x", tokens.Load())
						if emptyUSDC {
							result = fmt.Sprintf("0x%064x", 0)
						}
					case strings.EqualFold(msg.From, baseFeePayer) && strings.EqualFold(msg.Data, "0xa9059cbb"+strings.Repeat("0", 24)+address[2:]+fmt.Sprintf("%064x", 51357)):
						result = fmt.Sprintf("0x%064x", 1)
					default:
						t.Error("USDC quote must check payer balance and simulate exact maximum change to that wallet", msg)
					}
				} else if pending && strings.EqualFold(msg.To, baseeth.Manager) && strings.EqualFold(msg.From, baseFeePayer) {
					if pauseSimulation.CompareAndSwap(true, false) {
						close(started)
						select {
						case <-resume:
						case <-r.Context().Done():
							return
						}
					}
					result = "0x"
				} else {
					if !strings.EqualFold(msg.To, address) || !strings.EqualFold(msg.From, baseFeePayer) {
						t.Error("change simulation must return ETH to the original wallet")
					}
					result = "0x"
				}
			}
		default:
			t.Error("unexpected RPC during ETH preview", req.Method)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result})
	}))
	defer rpc.Close()
	now := time.Now().Unix()
	chain, err := chainassets.New(chainassets.Config{Networks: []chainassets.Endpoint{{Network: chainassets.BaseSepolia, URL: rpc.URL}}, DepositQuotes: &chainassets.DepositQuoteConfig{
		Version: "combined-eth", AsOf: now - 10, ValidUntil: now + 300, BaseETHExecutionWindow: time.Minute, BaseUSDCExecutionWindow: time.Minute,
		BaseUSDC: &chainassets.BaseDepositFeeConfig{FeePayer: baseFeePayer, Recipient: baseFeePayer},
		BaseETH:  &chainassets.BaseDepositFeeConfig{FeePayer: baseFeePayer, Recipient: baseFeePayer},
		Assets:   []chainassets.DepositQuoteRate{{AssetID: baseusdc.AssetID, USDPerCoin: "0.98", EstimatedGas: "0"}, {AssetID: chainassets.BaseSepoliaETH, USDPerCoin: "2000", EstimatedGas: "0"}},
	}}, solTestLimit{})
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
	exec("INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at) SELECT merchant_id,'combined-eth',merchant_name,title,10.00,15,'combined',?,pay_url,'open',UTC_TIMESTAMP(3)+INTERVAL 20 SECOND FROM merchant_order WHERE order_no='shop-001' ORDER BY id LIMIT 1", share)
	exec("INSERT INTO user_account(user_id,kind,balance) VALUES(?,'usd_balance',3.15)", payerID)

	checkout := func() types.MerchantCheckoutData {
		t.Helper()
		_, raw := call("POST", "/v1/user/merchant-checkout", payer, map[string]string{"code": share}, 200, "OK")
		var data types.MerchantCheckoutData
		if err := json.Unmarshal(raw, &data); err != nil {
			t.Fatal(err)
		}
		return data
	}
	if v := checkout(); v.CombinedBaseEthPreviewAvailable || v.CombinedBaseUsdcPreviewAvailable {
		t.Fatal("ETH preview available outside App")
	}
	*origin = httpapi.TestAppOrigin
	order := checkout()
	if !order.CombinedBaseEthPreviewAvailable || !order.CombinedBaseUsdcPreviewAvailable || order.BaseUsdcAvailable || order.BaseEthAvailable || order.BalancePaymentAvailable {
		t.Fatal("wrong methods on combined-only order", order)
	}
	count := func() (n [6]int) {
		if err := s.DB.QueryRow("SELECT (SELECT COUNT(*) FROM deposit_quote_confirmation),(SELECT COUNT(*) FROM account_hold),(SELECT COUNT(*) FROM ledger_voucher),(SELECT COUNT(*) FROM base_deposit_order),(SELECT COUNT(*) FROM merchant_payable),(SELECT COUNT(*) FROM merchant_combined_base_quote)").Scan(&n[0], &n[1], &n[2], &n[3], &n[4], &n[5]); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := count()
	req := map[string]any{"walletAddress": address, "shareToken": share, "amountUsd": "0.01", "includeOffer": true, "balanceUsd": "3"}
	preview := func() types.MerchantCombinedBaseEthPreviewData {
		t.Helper()
		_, raw := call("POST", path, payer, req, 200, "OK")
		var q types.MerchantCombinedBaseEthPreviewData
		if err := json.Unmarshal(raw, &q); err != nil {
			t.Fatal(err)
		}
		if q.OrderIdx != order.Idx || q.AmountUsd != "10.00" || q.BalanceUsd != "3.00" || q.ChainUsd != "7.00" || q.WalletAddress != address || q.UsdPerEth != "2000" || q.PrincipalEth != "0.0035" || q.ExpiresAt != order.ExpiresAt || strings.Contains(string(raw), "quoteIdx") || strings.Contains(string(raw), "digest") {
			t.Fatal("unexpected ETH estimate", q)
		}
		return q
	}
	// Normal USDC wallets do not need ETH for a sponsored payment.
	// With these rates, rounding the combined USDC amount would underquote
	// by one atom. Adding the USD fee limits before truncation would overhold by one cent.
	tokenPreview := func() types.MerchantCombinedBaseUsdcPreviewData {
		t.Helper()
		_, raw := call("POST", usdcPath, payer, req, 200, "OK")
		var v types.MerchantCombinedBaseUsdcPreviewData
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatal(err)
		}
		if v.OrderIdx != order.Idx || v.WalletAddress != address || v.AmountUsd != "10.00" || v.BalanceUsd != "3.00" || v.ChainUsd != "7.00" ||
			v.UsdPerEth != "2000" || v.UsdPerUsdc != "0.98" || v.PrincipalUsdc != "7.142858" || v.FeeCapUsdc != "0.051357" || v.TotalUsdc != "7.194215" ||
			v.FeeCapEth != "0.000025164600000002" || v.BasePaymentCapUsd != "0.05" || v.ExpiresAt != order.ExpiresAt ||
			strings.Contains(string(raw), "quoteIdx") || strings.Contains(string(raw), "digest") {
			t.Fatal("unexpected Base USDC estimate", v)
		}
		if tokens.Load() == exactUsdc {
			if v.ChangeGasEstimateEth != "0.000011300000000002" || v.ChangeGasBudgetEth != "0.000024860000000002" || v.RequiredUsd != "3.09" || v.BaseChangeCapUsd != "0.04" {
				t.Fatal("return to an emptied USDC wallet must include the higher gas cost", v)
			}
		} else if v.RequiredUsd != "3.08" || v.BaseChangeCapUsd != "0.03" {
			t.Fatal("unexpected empty-wallet charge", v)
		}
		return v
	}
	funds.Store(0)
	exec("UPDATE user_account SET balance=3.08 WHERE user_id=? AND kind='usd_balance'", payerID)
	if v := tokenPreview(); !v.InsufficientUsd || v.InsufficientUsdc {
		t.Fatal("one cent short", v)
	}
	exec("UPDATE user_account SET balance=3.09 WHERE user_id=? AND kind='usd_balance'", payerID)
	if v := tokenPreview(); v.InsufficientUsd || v.InsufficientUsdc {
		t.Fatal("exact USD and USDC should suffice", v)
	}
	tokens.Store(exactUsdc + 1)
	if v := tokenPreview(); v.InsufficientUsd || v.InsufficientUsdc {
		t.Fatal("wallet retains one USDC atom", v)
	}
	tokens.Store(exactUsdc - 1)
	if v := tokenPreview(); v.InsufficientUsd || !v.InsufficientUsdc {
		t.Fatal("one USDC atom short", v)
	}
	var unchanged bool
	if err := s.DB.QueryRow("SELECT balance=3.09 AND held_balance=0 FROM user_account WHERE user_id=? AND kind='usd_balance'", payerID).Scan(&unchanged); err != nil || !unchanged || before != count() || checkout().State != "open" {
		t.Fatal("USDC preview created a grant or changed funds", err)
	}
	exec("UPDATE user_account SET balance=3.15 WHERE user_id=? AND kind='usd_balance'", payerID)
	funds.Store(exactWei)
	q := preview()
	// $0.1566692... and $0.01848... truncate independently. Adding before truncation would reserve $0.17.
	if q.BasePaymentCapUsd != "0.15" || q.BaseChangeCapUsd != "0.01" || q.RequiredUsd != "3.16" || !q.InsufficientUsd || q.InsufficientEth || q.TotalEth != "0.003578334600000002" || q.FeeCapEth != "0.000078334600000002" || q.ChangeGasBudgetEth != "0.000009240000000002" || q.ChangeGasEstimateEth != "0.000004200000000002" {
		t.Fatal("independent caps or wallet threshold", q)
	}
	exec("UPDATE user_account SET balance=3.16 WHERE user_id=? AND kind='usd_balance'", payerID)
	funds.Store(exactWei - 1)
	if q = preview(); q.InsufficientUsd || !q.InsufficientEth {
		t.Fatal("one wei short", q)
	}
	price.Store(5_000_000)
	if q = preview(); q.RequiredUsd != "3.00" || q.BasePaymentCapUsd != "0.00" || q.BaseChangeCapUsd != "0.00" || q.InsufficientUsd || q.InsufficientEth {
		t.Fatal("subcent fees", q)
	}
	for _, invalid := range []string{"0", "-1", "10.00", "10.01", "3.001"} {
		req["balanceUsd"] = invalid
		call("POST", path, payer, req, 400, "INVALID_ARGUMENT")
		call("POST", usdcPath, payer, req, 400, "INVALID_ARGUMENT")
	}
	req["balanceUsd"] = "3"
	req["walletAddress"] = baseFeePayer
	call("POST", path, payer, req, 400, "INVALID_ARGUMENT")
	call("POST", usdcPath, payer, req, 400, "INVALID_ARGUMENT")
	req["walletAddress"] = address
	var intact bool
	if err := s.DB.QueryRow("SELECT balance=3.16 AND held_balance=0 FROM user_account WHERE user_id=? AND kind='usd_balance'", payerID).Scan(&intact); err != nil || !intact || before != count() || checkout().State != "open" {
		t.Fatal("preview changed accounting or order state", err)
	}
	const prefix = "/v1/user/merchant-checkout/"
	offer := func() types.MerchantCombinedBaseEthPreviewData {
		t.Helper()
		_, raw := call("POST", prefix+"offer-combined-base-eth", payer, req, 200, "OK")
		var v types.MerchantCombinedBaseEthPreviewData
		if err := json.Unmarshal(raw, &v); err != nil || strings.Contains(string(raw), "digest") {
			t.Fatal("unexpected offer", err)
		}
		return v
	}
	price.Store(200_000_000)
	if v := offer(); !v.InsufficientEth || v.QuoteIdx != "" {
		t.Fatal("insufficient wallet offered payment", v)
	}
	funds.Store(exactWei)
	exec("UPDATE user_account SET balance=3.15 WHERE user_id=? AND kind='usd_balance'", payerID)
	if v := offer(); !v.InsufficientUsd || v.QuoteIdx != "" {
		t.Fatal("insufficient USD offered payment", v)
	}
	exec("UPDATE user_account SET balance=3.16 WHERE user_id=? AND kind='usd_balance'", payerID)
	q = offer()
	if q.QuoteIdx == "" || q.InsufficientEth || q.InsufficientUsd {
		t.Fatal("missing combined offer")
	}
	before[5]++ // Only the funded ETH offer may persist a quote.
	reserve := prefix + "reserve-combined-base-eth"
	release := prefix + "release-combined-base-eth"
	prepare := prefix + "prepare-combined-base-eth-signing"
	consent := types.MerchantCombinedBaseEthReserveRequest{ShareToken: share, QuoteIdx: q.QuoteIdx, BalanceUsd: "3.00", BasePaymentCapUsd: "0.15", BaseChangeCapUsd: "0.01"}
	attempt := types.MerchantCombinedBaseEthAttemptRequest{ShareToken: share, QuoteIdx: q.QuoteIdx}
	call("POST", reserve, other, consent, 404, "NOT_FOUND")
	call("POST", prepare, payer, attempt, 409, "CONFLICT")
	for i := 0; i < 3; i++ {
		wrong := consent
		switch i {
		case 0:
			wrong.BalanceUsd = "2.99"
		case 1:
			wrong.BasePaymentCapUsd = "0.14"
		case 2:
			wrong.BaseChangeCapUsd = "0.00"
		}
		call("POST", reserve, payer, wrong, 409, "CONFLICT")
	}
	funds.Store(exactWei - 1)
	call("POST", reserve, payer, consent, 422, "INSUFFICIENT_BALANCE")
	funds.Store(exactWei)
	exec("UPDATE user_account SET balance=3.15 WHERE user_id=? AND kind='usd_balance'", payerID)
	call("POST", reserve, payer, consent, 422, "INSUFFICIENT_BALANCE")
	if before != count() || checkout().State != "open" {
		t.Fatal("failed third hold should roll back all postings")
	}
	exec("UPDATE user_account SET balance=3.16 WHERE user_id=? AND kind='usd_balance'", payerID)
	for i := 0; i < 2; i++ {
		call("POST", reserve, payer, consent, 200, "OK")
	}
	_, private := call("POST", "/v1/user/merchant-checkout", other, map[string]string{"code": share}, 200, "OK")
	if strings.Contains(string(private), q.QuoteIdx) || strings.Contains(string(private), address) {
		t.Fatal("leaked reservation to another payer")
	}
	view := checkout()
	if view.State != "processing" || view.CombinedBaseEthQuoteIdx != q.QuoteIdx || view.CombinedBaseEthBalanceUsd != "3.00" || view.CombinedBaseEthWallet != address || view.CombinedBaseEthTotal != q.TotalEth || view.BasePaymentCapUsd != "0.15" || view.BaseChangeCapUsd != "0.01" || view.CombinedBaseEthState != "reserved_unsigned" {
		t.Fatal("reservation lookup", view)
	}
	if err := s.DB.QueryRow("SELECT held_balance=3.16 AND balance=0 FROM user_account WHERE user_id=? AND kind='usd_balance'", payerID).Scan(&intact); err != nil || !intact || count()[1] != before[1]+3 {
		t.Fatal("three holds required once", err)
	}
	_, raw := call("POST", prepare, payer, attempt, 200, "OK")
	var grant types.MerchantBaseEthQuoteData
	if err := json.Unmarshal(raw, &grant); err != nil || grant.QuoteIdx != q.QuoteIdx || grant.AmountUsd != "7.00" || grant.TotalEth != q.TotalEth || grant.Digest == "" {
		t.Fatal("expected ETH grant for the remainder", err)
	}
	sig := types.AuthorizeMerchantSolRequest{ShareToken: share, QuoteIdx: q.QuoteIdx, BasePaymentCapUsd: "0.15", BaseChangeCapUsd: "0.01", UserSignature: "0x" + strings.Repeat("0", 130)}
	call("POST", prefix+"authorize-combined-base-eth", payer, sig, 400, "INVALID_ARGUMENT")
	call("POST", prefix+"authorize-base-eth", payer, sig, 404, "NOT_FOUND")
	for i := 0; i < 2; i++ {
		call("POST", release, payer, attempt, 200, "OK")
	}
	call("POST", prepare, payer, attempt, 409, "CONFLICT")
	call("POST", reserve, payer, consent, 200, "OK")
	if checkout().State != "open" {
		t.Fatal("old consent reused")
	}
	consent.QuoteIdx = offer().QuoteIdx
	call("POST", reserve, payer, consent, 200, "OK")
	exec("UPDATE merchant_combined_base_quote SET expires_at=UTC_TIMESTAMP(3)-INTERVAL 1 SECOND,reserved_at=UTC_TIMESTAMP(3)-INTERVAL 2 SECOND WHERE quote_idx=?", consent.QuoteIdx)
	if _, err := s.Backoffice.ExpireUnsignedCombinedBase(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.QueryRow("SELECT held_balance=0 AND balance=3.16 FROM user_account WHERE user_id=? AND kind='usd_balance'", payerID).Scan(&intact); err != nil || !intact || checkout().State != "open" || count()[3] != before[3] {
		t.Fatal("unsigned expiry should return all reserves", err)
	}
	for _, change := range []string{"methods='chain'", "methods='combined',amount_usd=0.01", "amount_usd=10.00,expires_at=UTC_TIMESTAMP(3)"} {
		exec("UPDATE merchant_order SET "+change+" WHERE share_token=?", share)
		if v := checkout(); v.CombinedBaseEthPreviewAvailable || v.CombinedBaseUsdcPreviewAvailable {
			t.Fatal("unexpected offer", change)
		}
		call("POST", path, payer, req, 422, "UNPROCESSABLE")
		call("POST", usdcPath, payer, req, 422, "UNPROCESSABLE")
	}

	exec("UPDATE merchant_order SET methods='combined',amount_usd=10.00,expires_at=UTC_TIMESTAMP(3)+INTERVAL 20 SECOND WHERE share_token=?", share)
	signedAttempt := func() types.AuthorizeMerchantSolRequest {
		t.Helper()
		consent.QuoteIdx = offer().QuoteIdx
		call("POST", reserve, payer, consent, 200, "OK")
		attempt.QuoteIdx = consent.QuoteIdx
		_, raw := call("POST", prepare, payer, attempt, 200, "OK")
		var g types.MerchantBaseEthQuoteData
		if err := json.Unmarshal(raw, &g); err != nil {
			t.Fatal(err)
		}
		digest, err := hexutil.Decode(g.Digest)
		if err != nil {
			t.Fatal(err)
		}
		signed, err := crypto.Sign(digest, key)
		if err != nil {
			t.Fatal(err)
		}
		signed[64] += 27
		return types.AuthorizeMerchantSolRequest{ShareToken: share, QuoteIdx: g.QuoteIdx, UserSignature: hexutil.Encode(signed), BasePaymentCapUsd: consent.BasePaymentCapUsd, BaseChangeCapUsd: consent.BaseChangeCapUsd}
	}

	// Cancel after the wallet signature was verified but before the RPC returns.
	cancelled := signedAttempt()
	pauseSimulation.Store(true)
	done := make(chan error, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	go func() {
		_, err := s.Backoffice.AuthorizeCombinedBase(ctx, chain, user.Actor{UserID: payerID, AuthVersion: u.User.AuthVersion}, chainassets.BaseSepoliaETH, share, cancelled.QuoteIdx, cancelled.UserSignature, chainassets.BaseGasConsent{PaymentUSD: cancelled.BasePaymentCapUsd, ChangeUSD: cancelled.BaseChangeCapUsd})
		done <- err
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatal("admission ended before simulation", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	call("POST", release, payer, attempt, 200, "OK")
	close(resume)
	var conflict *apperror.Error
	if err := <-done; !errors.As(err, &conflict) || conflict.Code != apperror.Conflict || count()[3] != before[3] || checkout().State != "open" {
		t.Fatal("cancelled quote admitted", err)
	}

	if len(checkout().CombinedReturns) != 0 {
		t.Fatal("release without an incoming transfer created a refund")
	}
	// Seed a verified post-release event. Chain proof and ownership are tested
	// separately with signed ETH evidence in TestCombinedBaseReturn.
	incoming := "0x" + strings.Repeat("8", 64)
	exec(`INSERT INTO chain_observed_transaction(network,signature,slot,fee_payer,fee_atoms,fingerprint,evidence_json)
	 VALUES(?,?,1,?,'10',REPEAT('8',64),'{}')`, chainassets.BaseSepolia, incoming, strings.ToLower(address))
	exec(`INSERT INTO chain_transfer_event(transaction_id,event_kind,instruction_index,asset_id,program_id,mint,decimals,source_account,source_owner,recipient_account,recipient_owner,amount_atoms)
	SELECT id,'evm_value',0,?,'evm','',18,fee_payer,fee_payer,?,?,'987654321' FROM chain_observed_transaction WHERE signature=?`,
		chainassets.BaseSepoliaETH, baseFeePayer, baseFeePayer, incoming)
	exec(`INSERT INTO merchant_combined_base_return(event_id,attempt_id,eligibility)
	SELECT e.id,c.id,'verified' FROM chain_transfer_event e JOIN chain_observed_transaction t ON t.id=e.transaction_id
	JOIN merchant_combined_base_quote c ON c.quote_idx=? WHERE t.signature=?`, cancelled.QuoteIdx, incoming)
	checkReturnHistory(t, call, payer, other, share, "3.00", 1, 0)
	returns := s.Backoffice.CombinedBaseReturns()
	if err = returns.Review(context.Background(), incoming, "payer", "test", "independent transfer"); err != nil {
		t.Fatal(err)
	}
	shareReq := types.CombinedBaseReturnsRequest{ShareToken: share}
	_, otherData := call("POST", prefix+"combined-base-returns", other, shareReq, 200, "OK")
	if strings.Contains(string(otherData), incoming) {
		t.Fatal("private refund history leaked")
	}
	quotePath, authPath := prefix+"quote-combined-base-return", prefix+"authorize-combined-base-return"
	refundReq := types.CombinedBaseReturnRequest{ShareToken: share, IncomingHash: incoming}
	call("POST", quotePath, other, refundReq, 404, "NOT_FOUND")
	_, reply := call("POST", quotePath, payer, refundReq, 200, "OK")
	var list types.CombinedBaseReturnsData
	if err = json.Unmarshal(reply, &list); err != nil || len(list.Items) != 1 || list.Items[0].AssetId != chainassets.BaseSepoliaETH || list.Items[0].UsdcAtoms != "" || list.Items[0].AmountWei != "987654321" || list.Items[0].FeeCapUsd != "0.01" || list.Items[0].State != "needs_consent" {
		t.Fatal("independent quote", list, err)
	}
	refundReq.FeeQuoteIdx, refundReq.FeeCapUsd = list.Items[0].FeeQuoteIdx, list.Items[0].FeeCapUsd
	call("POST", authPath, payer, refundReq, 409, "CONFLICT")
	refundReq.FeeRule = "cumulative_v1"
	call("POST", authPath, other, refundReq, 404, "NOT_FOUND")
	for range 2 {
		_, reply = call("POST", authPath, payer, refundReq, 200, "OK")
		if err = json.Unmarshal(reply, &list); err != nil || len(list.Items) != 1 || list.Items[0].State != "authorized" {
			t.Fatal("refund authorization", list, err)
		}
	}

	valid := signedAttempt()
	endpoint := prefix + "authorize-combined-base-eth"
	cancelled.QuoteIdx = valid.QuoteIdx
	call("POST", endpoint, payer, cancelled, 400, "INVALID_ARGUMENT")
	altered := valid
	altered.BaseChangeCapUsd = "0.00"
	call("POST", endpoint, payer, altered, 409, "CONFLICT")
	for i := 0; i < 2; i++ {
		call("POST", endpoint, payer, valid, 200, "OK")
	}
	call("POST", release, payer, attempt, 409, "CONFLICT")
	if view := checkout(); view.CombinedBaseEthState != "accepted" || view.CombinedBaseEthQuoteIdx != valid.QuoteIdx || count()[3] != before[3]+1 {
		t.Fatal("only one execution may be admitted")
	}
	// A second order exercises the token route with no ETH in the user's wallet.
	const tokenShare = "12ba93106336462bada33e04b9f931dc"
	exec("INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at) SELECT merchant_id,'combined-usdc-base',merchant_name,title,10.00,15,'combined',?,pay_url,'open',UTC_TIMESTAMP(3)+INTERVAL 20 SECOND FROM merchant_order WHERE share_token=?", tokenShare, share)
	funds.Store(0)
	req["shareToken"] = tokenShare
	// The order now has a new payment attempt. An old return still has its own state.
	checkReturnHistory(t, call, payer, other, share, "3.00", 1, 0)
	tokenOffer := func() types.MerchantCombinedBaseUsdcPreviewData {
		t.Helper()
		_, raw := call("POST", prefix+"offer-combined-base-usdc", payer, req, 200, "OK")
		var v types.MerchantCombinedBaseUsdcPreviewData
		if err := json.Unmarshal(raw, &v); err != nil || strings.Contains(string(raw), "digest") {
			t.Fatal("unexpected USDC offer", err)
		}
		return v
	}
	const tokenReserve = prefix + "reserve-combined-base-usdc"
	const tokenPrepare = prefix + "prepare-combined-base-usdc-signing"
	const tokenRelease = prefix + "release-combined-base-usdc"
	const tokenAuthorize = prefix + "authorize-combined-base-usdc"
	exec("UPDATE user_account SET balance=3.08 WHERE user_id=? AND kind='usd_balance'", payerID)
	before = count()
	tokens.Store(exactUsdc - 1)
	if v := tokenOffer(); !v.InsufficientUsdc || v.QuoteIdx != "" {
		t.Fatal("token shortage allowed reservation", v)
	}
	tokens.Store(exactUsdc)
	if v := tokenOffer(); !v.InsufficientUsd || v.QuoteIdx != "" || count() != before {
		t.Fatal("USD shortage allowed reservation", v)
	}
	tokens.Store(exactUsdc + 1)
	offerWithRemainder := tokenOffer()
	tokenConsent := types.MerchantCombinedBaseUsdcReserveRequest{ShareToken: tokenShare, QuoteIdx: offerWithRemainder.QuoteIdx, BalanceUsd: "3.00", BasePaymentCapUsd: "0.05", BaseChangeCapUsd: "0.03"}
	tokens.Store(exactUsdc - 1)
	call("POST", tokenReserve, payer, tokenConsent, 422, "INSUFFICIENT_BALANCE")
	tokens.Store(exactUsdc)
	call("POST", tokenReserve, payer, tokenConsent, 409, "CONFLICT") // Returning to a zero token balance now costs more.
	exec("UPDATE user_account SET balance=3.09 WHERE user_id=? AND kind='usd_balance'", payerID)
	tokenQuote := tokenOffer()
	tokenConsent.QuoteIdx, tokenConsent.BaseChangeCapUsd = tokenQuote.QuoteIdx, "0.04"
	tokenAttempt := types.MerchantCombinedBaseUsdcAttemptRequest{ShareToken: tokenShare, QuoteIdx: tokenConsent.QuoteIdx}
	call("POST", reserve, payer, tokenConsent, 409, "CONFLICT")
	call("POST", tokenReserve, other, tokenConsent, 404, "NOT_FOUND")
	call("POST", tokenPrepare, payer, tokenAttempt, 409, "CONFLICT")
	exec("UPDATE user_account SET balance=3.08 WHERE user_id=? AND kind='usd_balance'", payerID)
	before = count()
	call("POST", tokenReserve, payer, tokenConsent, 422, "INSUFFICIENT_BALANCE")
	if count() != before {
		t.Fatal("USDC third reserve failed without rolling back principal and failure fee")
	}
	exec("UPDATE user_account SET balance=3.09 WHERE user_id=? AND kind='usd_balance'", payerID)
	call("POST", tokenReserve, payer, tokenConsent, 200, "OK")
	call("POST", release, payer, tokenAttempt, 409, "CONFLICT")
	for range 2 {
		call("POST", tokenRelease, payer, tokenAttempt, 200, "OK")
	}
	call("POST", tokenPrepare, payer, tokenAttempt, 409, "CONFLICT")
	// An independent receipt on the released token quote is returned in
	// USDC. Its separate ETH network fee needs a new USD authorization.
	incoming = "0x" + strings.Repeat("9", 64)
	contract := strings.ToLower(baseusdc.SepoliaContract)
	exec(`INSERT INTO chain_observed_transaction(network,signature,slot,fee_payer,fee_atoms,fingerprint,evidence_json)
  VALUES(?,?,2,?,'10',REPEAT('9',64),'{}')`, chainassets.BaseSepolia, incoming, strings.ToLower(address))
	exec(`INSERT INTO chain_transfer_event(transaction_id,event_kind,instruction_index,asset_id,program_id,mint,decimals,source_account,source_owner,recipient_account,recipient_owner,amount_atoms)
 SELECT id,'evm_log',6,?,?,?,6,fee_payer,fee_payer,?,?,'51357' FROM chain_observed_transaction WHERE signature=?`, baseusdc.AssetID, contract, contract, baseFeePayer, baseFeePayer, incoming)
	exec(`INSERT INTO merchant_combined_base_return(event_id,attempt_id,eligibility)
 SELECT e.id,c.id,'verified' FROM chain_transfer_event e JOIN chain_observed_transaction t ON t.id=e.transaction_id
 JOIN merchant_combined_base_quote c ON c.quote_idx=? WHERE t.signature=?`, tokenAttempt.QuoteIdx, incoming)
	checkReturnHistory(t, call, payer, other, tokenShare, "3.00", 1, 0)
	first := businessHistory(t, call, payer, "account&status=processing&limit=1")
	if len(first.Items) != 1 || first.Items[0].MerchantOrderToken != tokenShare || first.NextCursor == "" {
		t.Fatal("newest independent return", first)
	}
	second := businessHistory(t, call, payer, "account&status=processing&limit=1&before="+first.NextCursor)
	if len(second.Items) != 1 || second.Items[0].MerchantOrderToken != share || second.NextCursor != "" {
		t.Fatal("earlier return lost or repeated", second)
	}
	if err = returns.Review(context.Background(), incoming, "payer", "test", "independent USDC transfer"); err != nil {
		t.Fatal(err)
	}
	refundReq = types.CombinedBaseReturnRequest{ShareToken: tokenShare, IncomingHash: incoming}
	call("POST", quotePath, other, refundReq, 404, "NOT_FOUND")
	_, reply = call("POST", quotePath, payer, refundReq, 200, "OK")
	var tokenList types.CombinedBaseReturnsData
	if err = json.Unmarshal(reply, &tokenList); err != nil || len(tokenList.Items) != 1 {
		t.Fatal("USDC quote", err)
	}
	item := tokenList.Items[0]
	if item.AssetId != baseusdc.AssetID || item.IncomingHash != incoming || item.UsdcAtoms != "51357" || item.AmountWei != "" || item.FeeCapUsd != "0.03" || item.State != "needs_consent" {
		t.Fatal("wrong USDC principal or fee", item)
	}
	refundReq.FeeQuoteIdx, refundReq.FeeCapUsd, refundReq.FeeRule = item.FeeQuoteIdx, item.FeeCapUsd, "cumulative_v1"
	call("POST", authPath, other, refundReq, 404, "NOT_FOUND")
	for range 2 {
		_, reply = call("POST", authPath, payer, refundReq, 200, "OK")
		if err = json.Unmarshal(reply, &tokenList); err != nil || len(tokenList.Items) != 1 || tokenList.Items[0].State != "authorized" {
			t.Fatal("USDC return authorization", err)
		}
	}
	tokenQuote = tokenOffer()
	tokenConsent.QuoteIdx, tokenAttempt.QuoteIdx = tokenQuote.QuoteIdx, tokenQuote.QuoteIdx
	before = count()
	for range 2 {
		call("POST", tokenReserve, payer, tokenConsent, 200, "OK")
	}
	_, raw = call("POST", "/v1/user/merchant-checkout", payer, map[string]string{"code": tokenShare}, 200, "OK")
	var usdcView types.MerchantCheckoutData
	if err = json.Unmarshal(raw, &usdcView); err != nil || usdcView.CombinedBaseUsdcState != "reserved_unsigned" || usdcView.CombinedBaseUsdcQuoteIdx != tokenQuote.QuoteIdx ||
		usdcView.CombinedBaseUsdcBalanceUsd != "3.00" || usdcView.CombinedBaseUsdcTotal != "7.194215" || usdcView.CombinedBaseUsdcWallet != address ||
		usdcView.CombinedBaseUsdcExpiresAt != tokenQuote.ExpiresAt || usdcView.BaseAssetId != baseusdc.AssetID || usdcView.CombinedBaseEthQuoteIdx != "" || count()[1] != before[1]+3 {
		t.Fatal("expected one USDC reservation", err, usdcView)
	}
	call("POST", prepare, payer, tokenAttempt, 409, "CONFLICT")
	_, raw = call("POST", tokenPrepare, payer, tokenAttempt, 200, "OK")
	var tokenGrant types.MerchantBaseUsdcQuoteData
	if err = json.Unmarshal(raw, &tokenGrant); err != nil || tokenGrant.AmountUsd != "7.00" || tokenGrant.QuoteIdx != tokenQuote.QuoteIdx || tokenGrant.TotalUsdc != tokenQuote.TotalUsdc || tokenGrant.Digest == "" {
		t.Fatal("wrong USDC grant", err)
	}
	signed, err := crypto.Sign(hexutil.MustDecode(tokenGrant.Digest), key)
	if err != nil {
		t.Fatal(err)
	}
	signed[64] += 27
	auth := types.AuthorizeMerchantSolRequest{ShareToken: tokenShare, QuoteIdx: tokenGrant.QuoteIdx, UserSignature: hexutil.Encode(signed), BasePaymentCapUsd: "0.05", BaseChangeCapUsd: "0.03"}
	call("POST", tokenAuthorize, payer, auth, 409, "CONFLICT")
	auth.BaseChangeCapUsd = "0.04"
	call("POST", endpoint, payer, auth, 409, "CONFLICT")
	call("POST", prefix+"authorize-base-usdc", payer, auth, 404, "NOT_FOUND")
	for range 2 {
		_, raw = call("POST", tokenAuthorize, payer, auth, 200, "OK")
		var accepted types.MerchantCheckoutData
		if err := json.Unmarshal(raw, &accepted); err != nil || accepted.CombinedBaseUsdcState != "accepted" || accepted.State != "processing" || count()[3] != before[3]+1 || count()[4] != before[4] {
			t.Fatal("expected one USDC execution and no early credit", err)
		}
	}
	call("POST", tokenRelease, payer, tokenAttempt, 409, "CONFLICT")

}
