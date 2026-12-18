package chainassets

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"
)

func TestMerchantTONUSDTRefundPreview(t *testing.T) {
	raw, err := os.ReadFile("testdata/ton-merchant-usdt-refund.json")
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile("../chainreceipt/testdata/ton-merchant-usdt-return.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		mutate func(*tonCapture, *DepositPreview)
	}{
		{"signed principal and current rates", nil},
		{"native TON", func(_ *tonCapture, q *DepositPreview) { q.AssetID = TONTestnetNative }},
		{"combination", func(_ *tonCapture, q *DepositPreview) { q.CombinedBalanceUSD = "0.01" }},
		{"original price changed", func(_ *tonCapture, q *DepositPreview) { q.USDPerCoin = "1.02" }},
		{"fee mistaken for principal", func(_ *tonCapture, q *DepositPreview) { q.PayQuantity = "2" }},
		{"original wallet changed", func(_ *tonCapture, q *DepositPreview) { q.WalletAddress = tonDepositPlatform }},
		{"wrong token master", func(f *tonCapture, _ *DepositPreview) {
			f.Accounts[TONDepositTestMaster]["code"] = f.Accounts[tonDepositPlatform]["code"]
		}},
		{"insufficient platform TON", func(f *tonCapture, _ *DepositPreview) {
			f.Accounts[tonDepositPlatform]["balance"] = TONJettonTransferNano
		}},
		{"platform token account absent", func(f *tonCapture, q *DepositPreview) {
			r, _ := q.TONRelay(nil, nil)
			f.Accounts[r.Jetton.ReceiverWallet]["status"] = "uninit"
		}},
		{"missing active account storage", func(f *tonCapture, q *DepositPreview) {
			r, _ := q.TONRelay(nil, nil)
			delete(f.Accounts[r.Jetton.SenderWallet], "storage")
		}},
		{"recipient account changed after lookup", func(f *tonCapture, q *DepositPreview) {
			r, _ := q.TONRelay(nil, nil)
			f.Accounts[r.Jetton.SenderWallet]["status"] = "uninit"
		}},
		{"missing return of excess TON", func(f *tonCapture, _ *DepositPreview) { f.Attempts[0].Trace.Children[0].Children[0].Children = nil }},
		{"expired block", func(f *tonCapture, _ *DepositPreview) {
			f.Head["gen_utime"] = f.Head["gen_utime"].(float64) - depositPreviewTTL.Seconds()
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var f tonCapture
			var payment struct{ Original DepositPreview }
			if err := json.Unmarshal(raw, &f); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(original, &payment); err != nil {
				t.Fatal(err)
			}
			now := time.Unix(int64(f.Head["gen_utime"].(float64)), 0)
			q := payment.Original
			if tc.mutate != nil {
				tc.mutate(&f, &q)
			}
			s := service(t, TONTestnet, f.replay(t), func(c *Config) {
				c.Networks[0].TestUSDTContract = TONDepositTestMaster
				c.DepositQuotes = &DepositQuoteConfig{Version: "test-refund", AsOf: now.Unix() - 1, ValidUntil: now.Unix() + 15,
					Assets: []DepositQuoteRate{{TONTestnetNative, "1000", "0.001"}, {TONDepositTestUSDT, "1.02", "0.001"}}, TONTestUSDT: &TONDepositFeeConfig{tonDepositPlatform, c.Networks[0].URL}}
			})
			v, err := s.estimateMerchantTONUSDTRefund(context.Background(), 1, q, func() time.Time { return now })
			if tc.mutate != nil {
				if err == nil {
					t.Fatal("unsafe estimate", v)
				}
				return
			}
			principal, e := q.MerchantTONUSDTPrincipal()
			if err != nil || e != nil || principal.String() != "2" || v.FirstReceipt || v.USDPerTON.String() != "1000" || v.USDPerUSDT.String() != "1.02" || v.NetworkFee.String() != "0.00288871" || !v.AccountFunding.IsZero() || v.ExpiresAt != now.Add(15*time.Second).UnixMilli() {
				t.Fatal("incorrect TON refund", principal, v, e, err)
			}
			if !v.NetworkCap.GreaterThan(v.NetworkFee) || !v.FundingCap.IsZero() {
				t.Fatal("receiver rent must be covered by the network limit", v)
			}
			plan := TONMerchantReturn{JettonAtoms: principal.Shift(tonJettonDecimals).IntPart(), FullUSDTRefund: true}
			change, err := q.MerchantReturnQuery()
			if err != nil {
				t.Fatal(err)
			}
			refund, err := plan.JettonQuery(q)
			if err != nil || change == refund {
				t.Fatal("indistinguishable payment change and merchandise refund", err)
			}
			plan.JettonAtoms++
			if _, err = plan.JettonQuery(q); err == nil {
				t.Fatal("authorized more than the original principal")
			}
		})
	}
}
