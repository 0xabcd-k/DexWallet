//go:build integration

package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseeth"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
)

func checkCombinedBaseETHPreviewHTTP(t *testing.T, s *shared.ServiceContext, payer string, payerID int64, origin *string, call orderHTTPCall) {
	t.Helper()
	const share = "816b93106336462bada33e04b9f931dc"
	const path = "/v1/user/merchant-checkout/preview-combined-base-eth"
	const exactWei = 3_578_334_600_000_002 // $7 at 2000 USD/ETH plus the main fee
	var funds, price atomic.Uint64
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
			if len(req.Params) != 2 || json.Unmarshal(req.Params[1], &tag) != nil || tag.BlockHash != baseFeeHash || !tag.RequireCanonical {
				t.Error("expected one canonical fee block", req.Method)
				return
			}
			wallet := strings.EqualFold(string(req.Params[0]), fmt.Sprintf("%q", baseFeeWallet))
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
			case "eth_call":
				var msg struct{ From, To string }
				if err := json.Unmarshal(req.Params[0], &msg); err != nil {
					t.Error(err)
					return
				}
				if strings.EqualFold(msg.To, chainassets.BaseGasPriceOracle) {
					result = fmt.Sprintf("0x%064x", 1)
				} else {
					if !strings.EqualFold(msg.To, baseFeeWallet) || !strings.EqualFold(msg.From, baseFeePayer) {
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
		Version: "combined-eth", AsOf: now - 10, ValidUntil: now + 300, BaseETHExecutionWindow: time.Minute,
		BaseETH: &chainassets.BaseDepositFeeConfig{FeePayer: baseFeePayer, Recipient: baseFeePayer},
		Assets:  []chainassets.DepositQuoteRate{{AssetID: chainassets.BaseSepoliaETH, USDPerCoin: "2000", EstimatedGas: "0"}},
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
	if checkout().CombinedBaseEthPreviewAvailable {
		t.Fatal("ETH preview available outside App")
	}
	*origin = httpapi.TestAppOrigin
	order := checkout()
	if !order.CombinedBaseEthPreviewAvailable || order.BaseEthAvailable || order.BalancePaymentAvailable {
		t.Fatal("wrong methods on combined-only order", order)
	}
	count := func() (n [5]int) {
		if err := s.DB.QueryRow("SELECT (SELECT COUNT(*) FROM deposit_quote_confirmation),(SELECT COUNT(*) FROM account_hold),(SELECT COUNT(*) FROM ledger_voucher),(SELECT COUNT(*) FROM base_deposit_order),(SELECT COUNT(*) FROM merchant_payable)").Scan(&n[0], &n[1], &n[2], &n[3], &n[4]); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := count()
	req := map[string]any{"walletAddress": baseFeeWallet, "shareToken": share, "amountUsd": "0.01", "includeOffer": true, "balanceUsd": "3"}
	preview := func() types.MerchantCombinedBaseEthPreviewData {
		t.Helper()
		_, raw := call("POST", path, payer, req, 200, "OK")
		var q types.MerchantCombinedBaseEthPreviewData
		if err := json.Unmarshal(raw, &q); err != nil {
			t.Fatal(err)
		}
		if q.OrderIdx != order.Idx || q.AmountUsd != "10.00" || q.BalanceUsd != "3.00" || q.ChainUsd != "7.00" || q.WalletAddress != baseFeeWallet || q.UsdPerEth != "2000" || q.PrincipalEth != "0.0035" || q.ExpiresAt != order.ExpiresAt || strings.Contains(string(raw), "quoteIdx") || strings.Contains(string(raw), "digest") {
			t.Fatal("unexpected ETH estimate", q)
		}
		return q
	}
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
	}
	req["balanceUsd"] = "3"
	req["walletAddress"] = baseFeePayer
	call("POST", path, payer, req, 400, "INVALID_ARGUMENT")
	req["walletAddress"] = baseFeeWallet
	var intact bool
	if err := s.DB.QueryRow("SELECT balance=3.16 AND held_balance=0 FROM user_account WHERE user_id=? AND kind='usd_balance'", payerID).Scan(&intact); err != nil || !intact || before != count() || checkout().State != "open" {
		t.Fatal("preview changed accounting or order state", err)
	}
	for _, change := range []string{"methods='chain'", "methods='combined',amount_usd=0.01", "amount_usd=10.00,expires_at=UTC_TIMESTAMP(3)"} {
		exec("UPDATE merchant_order SET "+change+" WHERE share_token=?", share)
		if checkout().CombinedBaseEthPreviewAvailable {
			t.Fatal("unexpected offer", change)
		}
		call("POST", path, payer, req, 422, "UNPROCESSABLE")
	}
}
