package chainassets

import (
	"context"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseeth"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
)

// Both funding and the refund are expressed in the contract's indivisible USDC units.
func TestMerchantBaseFeeSettlement(t *testing.T) {
	q := DepositPreview{MerchantOrderIdx: "04677764173951804", AssetID: baseusdc.AssetID, GasAssetID: BaseSepoliaETH, TargetUSD: "0.01", NetUSD: "0.01", GasUSDPerCoin: "2000", USDPerCoin: "0.98", MaxGas: "0.000001140662324822", EstimatedGas: "0.000001140662324822", GasUSD: "0.002281324649644", PayQuantity: "0.012533"}
	m, err := q.MerchantBasePayment()
	if err != nil {
		t.Fatal(err)
	}
	if m.Principal.String() != "0.010205" || m.FeeCap.String() != "0.002328" {
		t.Fatal(m)
	}
	for _, tc := range []struct {
		wei             int64
		charged, change string
	}{
		{0, "0", "0.002328"}, {864249394174, "0.001763", "0.000565"},
		{1140662324822, "0.002327", "0.000001"}, {2140662324822, "0.002327", "0.000001"},
	} {
		fee, refund, _ := m.Settle(big.NewInt(tc.wei))
		if fee.String() != tc.charged || refund.String() != tc.change {
			t.Errorf("%d wei: fee=%s refund=%s", tc.wei, fee, refund)
		}
	}
	outside, rounding := m.FeeDifference(big.NewInt(2140662324822))
	if outside.String() != "1000000000000" || rounding.String() != "0.000000864649644" {
		t.Fatal(outside, rounding)
	}
	q.PayQuantity = "0.012532"
	if _, err = q.MerchantBasePayment(); err == nil {
		t.Fatal("accepted a different gross authorization")
	}
}

func TestMerchantETHSettlementAtWeiPrecision(t *testing.T) {
	// $0.01 / $3000 has a nonzero sub-wei remainder.
	q := DepositPreview{MerchantOrderIdx: "04677764173951804", AssetID: BaseSepoliaETH, GasAssetID: BaseSepoliaETH,
		TargetUSD: "0.01", NetUSD: "0.01", USDPerCoin: "3000", GasUSDPerCoin: "3000",
		MaxGas: "0.000000000000000009", EstimatedGas: "0.000000000000000009", GasUSD: "0.000000000000027",
		PayQuantity: "0.000003333333333343"}
	m, err := q.MerchantBasePayment()
	if err != nil || m.Principal.Shift(18).String() != "3333333333334" {
		t.Fatal(m, err)
	}
	for _, c := range []struct {
		spent       int64
		fee, change string
	}{{0, "0", "9"}, {8, "8", "1"}, {9, "9", "0"}, {10, "9", "0"}} {
		fee, refund, usd := m.Settle(big.NewInt(c.spent))
		if fee.Shift(18).String() != c.fee || refund.Shift(18).String() != c.change || !usd.Equal(fee.Mul(m.ethRate)) {
			t.Fatal(c, fee, refund, usd)
		}
	}
	q.GasUSDPerCoin = "2999"
	if _, err = q.MerchantBasePayment(); err == nil {
		t.Fatal("accepted conflicting ETH rates")
	}
}

// The period enforcer indexes its storage by the delegation struct hash,
// not the EIP-712 wallet signing digest. Replay the calls around a real payment.
func TestMerchantETHAllowanceHistory(t *testing.T) {
	var f struct {
		Quote     DepositPreview
		Allowance struct{ Enforcer, Selector, GrantHash, PreviousBlock, PaymentBlock, Before, After string }
	}
	raw, err := os.ReadFile("../chainreceipt/testdata/base-merchant-eth.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	a := f.Allowance
	data := "0x" + a.Selector + strings.Repeat("0", 24) + strings.ToLower(baseeth.Manager[2:]) + a.GrantHash[2:]
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string
			Params []json.RawMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		result := "0x14a34"
		switch req.Method {
		case "eth_chainId":
		case "eth_call":
			var call map[string]string
			var block struct {
				BlockHash        string
				RequireCanonical bool
			}
			if len(req.Params) != 2 || json.Unmarshal(req.Params[0], &call) != nil || json.Unmarshal(req.Params[1], &block) != nil ||
				!block.RequireCanonical || !strings.EqualFold(call["to"], a.Enforcer) || call["data"] != data {
				t.Error("unexpected allowance query", req.Params)
				return
			}
			switch block.BlockHash {
			case a.PreviousBlock:
				result = a.Before
			case a.PaymentBlock:
				result = a.After
			default:
				t.Error("wrong allowance block", block.BlockHash)
				return
			}
		default:
			t.Error(req.Method)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result})
	}))
	defer server.Close()
	chain, err := New(Config{Networks: []Endpoint{{Network: BaseSepolia, URL: server.URL}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer chain.Close()
	for _, c := range []struct {
		block string
		used  bool
	}{{a.PreviousBlock, false}, {a.PaymentBlock, true}} {
		used, err := chain.MerchantBaseNonceUsed(context.Background(), f.Quote, c.block)
		if err != nil || used != c.used {
			t.Fatal(c, used, err)
		}
	}
}
