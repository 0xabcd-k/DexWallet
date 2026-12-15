package chainassets

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseeth"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/shopspring/decimal"
)

func TestMerchantChangeL1MovementBeforeBroadcast(t *testing.T) {
	// A signed Sepolia return previously used almost the entire cap for L2.
	const gas = 23342
	const capWei = 256767534112
	const laterL1 = 10694646
	const minPrice = 8000000
	const l1 = 9688988
	simulate := func() baseChangeSimulation {
		return baseChangeSimulation{
			tx:   &types.DynamicFeeTx{Gas: gas, GasFeeCap: big.NewInt(15000000), GasTipCap: big.NewInt(1000000)},
			next: big.NewInt(7000000), l1Budget: big.NewInt(l1), operator: new(big.Int),
		}
	}
	sim := simulate()
	cap := big.NewInt(capWei)
	if err := sim.limitFee(cap); err != nil {
		t.Fatal(err)
	}
	price := sim.tx.GasFeeCap.Int64()
	if price < minPrice || price*gas+laterL1 > capWei || cap.Int64() != capWei {
		t.Fatal("signed return cannot accommodate the observed L1 increase within authorization", price)
	}
	exact := simulate()
	exact.operator = big.NewInt(123)
	const minimum = minPrice*gas + l1 + 123
	if err := exact.limitFee(big.NewInt(minimum)); err != nil || exact.tx.GasFeeCap.Int64() != minPrice {
		t.Fatal("optional margin must not prevent an affordable return", err)
	}
	if err := exact.limitFee(big.NewInt(minimum - 1)); !errors.Is(err, ErrBaseWithdrawalTermsChanged) {
		t.Fatal("cannot cover even the quoted fees", err)
	}
}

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

func TestMerchantBaseChangeQuote(t *testing.T) {
	from := common.HexToAddress("0xf00").Hex()
	to := common.HexToAddress("0xabc").Hex()
	block := baseFeeBlock{Hash: common.HexToHash("0x123"), Number: 12, BaseFeePerGas: (*hexutil.Big)(big.NewInt(100))}
	tag := map[string]any{"blockHash": block.Hash.Hex(), "requireCanonical": true}
	for _, asset := range []string{BaseSepoliaETH, baseusdc.AssetID} {
		t.Run(asset, func(t *testing.T) {
			q := DepositPreview{AssetID: asset, FeePayer: from, WalletAddress: to}
			terms := MerchantBaseTerms{Decimals: 18, FeeCap: decimal.New(15, -18), ethRate: decimal.NewFromInt(2000)}
			if asset == baseusdc.AssetID {
				terms.Decimals, terms.FeeCap = 6, decimal.New(15, -6)
			}
			node := baseFeeSnapshot{block: block, tag: tag}
			allow := true
			node.rpc = func(method string, params, out any) error {
				args := params.([]any)
				if method == "eth_feeHistory" {
					if args[1] != "0xc" {
						t.Fatal("fee block", args)
					}
					return json.Unmarshal([]byte(`{"oldestBlock":"0xc","baseFeePerGas":["0x64","0x64"],"reward":[["0x1"]]}`), out)
				}
				if !reflect.DeepEqual(args[1], tag) {
					t.Fatal("noncanonical call", method, args)
				}
				if method == "eth_getTransactionCount" {
					*out.(*hexutil.Uint64) = 1
					return nil
				}
				msg := args[0].(map[string]string)
				if msg["from"] != "" {
					target, value, data := to, "0xf", "0x"
					if asset == baseusdc.AssetID {
						target, value, data = baseusdc.SepoliaContract, "0x0", hexutil.Encode(baseusdc.TransferData(common.HexToAddress(to), big.NewInt(15)))
					}
					if msg["from"] != from || !strings.EqualFold(msg["to"], target) || msg["value"] != value || msg["data"] != data {
						t.Fatal("unexpected refund", msg)
					}
					if method == "eth_estimateGas" {
						*out.(*hexutil.Uint64) = 30000
						return nil
					}
					if method != "eth_call" || msg["gas"] != "0x80e8" {
						t.Fatal(method, msg)
					}
					if asset == baseusdc.AssetID {
						*out.(*hexutil.Bytes) = common.LeftPadBytes([]byte{1}, 32)
					}
					return nil
				}
				if method != "eth_call" || msg["to"] != BaseGasPriceOracle {
					t.Fatal(method, msg)
				}
				var fee int64
				switch {
				case strings.HasPrefix(msg["data"], hexutil.Encode(crypto.Keccak256([]byte("getL1Fee(bytes)"))[:4])):
					if !allow {
						return errors.New("estimate unavailable")
					}
					fee = 900
				case strings.HasPrefix(msg["data"], baseOracleCall("getL1FeeUpperBound(uint256)", big.NewInt(1))[:10]):
					fee = 1000
				case msg["data"] == baseOracleCall("getOperatorFee(uint256)", big.NewInt(30000)):
					fee = 30
				case msg["data"] == baseOracleCall("getOperatorFee(uint256)", big.NewInt(33000)):
					fee = 33
				default:
					t.Fatal("unexpected gas query", msg)
				}
				*out.(*common.Hash) = common.BigToHash(big.NewInt(fee))
				return nil
			}
			quote, err := node.merchantChangeQuote(q, terms, big.NewInt(100))
			if err != nil {
				t.Fatal(err)
			}
			want := BaseChangeGasQuote{EstimateETH: "0.00000000000303093", BudgetETH: "0.000000000006634033", EstimateUSD: "0.00000000606186", BudgetUSD: "0.000000013268066"}
			if *quote != want {
				t.Fatal("change fee components", quote, want)
			}
			allow = false
			if quote, err = node.merchantChangeQuote(q, terms, big.NewInt(100)); err == nil || quote != nil {
				t.Fatal("missing L1 fee produced a quote", quote, err)
			}
		})
	}
}
