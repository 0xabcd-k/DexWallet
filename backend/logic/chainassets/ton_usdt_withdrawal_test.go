package chainassets

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/shopspring/decimal"
)

func TestTONUSDTWithdrawalPreview(t *testing.T) {
	raw, err := os.ReadFile("testdata/ton-usdt-withdrawal-preview.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name, Recipient, PublicKey string
		Replies                    map[string]json.RawMessage
	}
	if err = json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	expected := map[string]struct {
		network, funding, debit string
		first                   bool
	}{
		"first":     {"0.002771941", "0.000974433", "0.23", true},
		"repeat":    {"0.002771942", "0", "0.22", false},
		"active":    {"0.002771968", "0.000002352", "0.22", false},
		"empty":     {"0.002771941", "0.000974433", "0.23", true},
		"prefunded": {"0.002771941", "0", "0.22", true},
	}
	if len(cases) != len(expected) {
		t.Fatal("missing TON USDT scenario")
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			var head struct {
				Time int64 `json:"gen_utime"`
			}
			if err := json.Unmarshal(c.Replies["/v2/blockchain/masterchain-head"], &head); err != nil {
				t.Fatal(err)
			}
			now := time.Unix(head.Time+1, 0)
			s := service(t, TONTestnet, func(w http.ResponseWriter, r *http.Request) {
				raw, ok := c.Replies[r.URL.RequestURI()]
				if !ok {
					t.Errorf("unexpected RPC %s", r.URL)
					w.WriteHeader(500)
					return
				}
				var metadata struct{ Status int }
				_ = json.Unmarshal(raw, &metadata)
				if metadata.Status == 404 {
					w.WriteHeader(404)
				}
				_, _ = w.Write(raw)
			}, func(cfg *Config) {
				cfg.Networks[0].TestUSDTContract = TONDepositTestMaster
				cfg.DepositQuotes = &DepositQuoteConfig{Version: "jetton-test", AsOf: head.Time - 1, ValidUntil: head.Time + 90, Assets: []DepositQuoteRate{{TONTestnetNative, "10", "0"}, {TONDepositTestUSDT, "2", "0"}}}
			})
			cfg := TONWithdrawalConfig{Treasury: "0:946a8fab314a8d2b92104dc2f3a8253bc6ccbdf7a964148ab895d6faa6bf2212", TonAPIURL: s.endpoints[TONTestnet].URL, FeeBudgetNano: 1000000, JettonFeeBudgetNano: 5000000}
			quote := func(total, key string) (TONUSDTWithdrawalPreview, error) {
				return s.previewTONUSDTTransfer(context.Background(), 1, cfg, c.Recipient, key, decimal.RequireFromString(total), func() time.Time { return now }, depositPreviewTTL)
			}
			q, err := quote("0.25", c.PublicKey)
			if err != nil {
				t.Fatal(err)
			}
			if q.ExpiresAt.Unix() != head.Time+30 {
				t.Fatal("withdrawal expiry", q.ExpiresAt)
			}
			merchant, err := s.previewTONUSDTTransfer(context.Background(), -1, cfg, c.Recipient, c.PublicKey, decimal.RequireFromString("0.25"), func() time.Time { return now }, tonUSDTSettlementQuoteTTL)
			if err != nil || merchant.ExpiresAt.Unix() != head.Time+90 || !merchant.NetUSDT.Equal(q.NetUSDT) {
				t.Fatal("merchant quote must respect the source expiry", merchant, err)
			}
			want := expected[c.Name]
			if q.NetUSDT.String() != "0.1" || q.FirstReceipt != want.first || q.NetworkFee.String() != want.network ||
				q.AccountFunding.String() != want.funding || q.DebitUSD.StringFixed(2) != want.debit || q.Budget.String() != "0.005" {
				t.Fatal(q)
			}
			requireCode := func(err error, code apperror.Code) {
				t.Helper()
				var app *apperror.Error
				if !errors.As(err, &app) || app.Code != code {
					t.Fatalf("expected %s, got %v", code, err)
				}
			}
			_, err = quote("0.05", c.PublicKey)
			requireCode(err, apperror.WithdrawalBudgetTooLow)
			if c.PublicKey != "" {
				_, err = quote("0.25", "")
				requireCode(err, apperror.InvalidArgument)
			}
			if c.Name != "first" {
				return
			}
			_, err = quote("0.26", c.PublicKey)
			requireCode(err, apperror.ServiceUnavailable) // trace from a different amount
			_, err = quote("4.00", c.PublicKey)
			requireCode(err, apperror.ServiceUnavailable) // platform inventory
			cfg.JettonFeeBudgetNano = 3000000
			_, err = quote("0.23", c.PublicKey)
			if !errors.Is(err, ErrTONWithdrawalFeeBudget) {
				t.Fatal("unfunded creation budget", err)
			}
			cfg.JettonFeeBudgetNano = 5000000
			const path = "/v2/traces/emulate?ignore_signature_check=true"
			var tr tonDepositTrace
			if err = json.Unmarshal(c.Replies[path], &tr); err != nil {
				t.Fatal(err)
			}
			tr.Children[0].Children[0].Children = tr.Children[0].Children[0].Children[:1]
			c.Replies[path], _ = json.Marshal(tr)
			_, err = quote("0.25", c.PublicKey)
			requireCode(err, apperror.ServiceUnavailable)
		})
	}
}
