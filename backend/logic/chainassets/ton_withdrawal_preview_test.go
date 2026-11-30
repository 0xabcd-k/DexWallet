package chainassets

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/shopspring/decimal"
)

func TestTONWithdrawalPreview(t *testing.T) {
	raw, err := os.ReadFile("testdata/ton-withdrawal-emulation.json")
	if err != nil {
		t.Fatal(err)
	}
	type capture struct {
		PublicKey, Gain  string
		Sender, Receiver tonQuoteAccount
		Head             map[string]int64
		Trace            tonDepositTrace
	}
	var cases []capture
	if err = json.Unmarshal(raw, &cases); err != nil || len(cases) != 3 {
		t.Fatal("missing TON emulations", err)
	}
	for _, f := range cases {
		t.Run(f.Receiver.Status, func(t *testing.T) {
			now := time.Unix(f.Head["gen_utime"]+1, 0)
			s := service(t, TONTestnet, func(w http.ResponseWriter, r *http.Request) {
				var reply any
				switch {
				case r.Method == "GET" && r.URL.Path == "/v2/blockchain/masterchain-head":
					reply = f.Head
				case r.Method == "GET" && r.URL.Path == "/v2/blockchain/accounts/"+f.Sender.Address:
					reply = f.Sender
				case r.Method == "GET" && r.URL.Path == "/v2/blockchain/accounts/"+f.Receiver.Address:
					reply = f.Receiver
				case r.Method == "POST" && r.URL.RequestURI() == "/v2/traces/emulate?ignore_signature_check=true":
					reply = f.Trace
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
					w.WriteHeader(404)
					return
				}
				json.NewEncoder(w).Encode(reply)
			}, func(c *Config) {
				c.DepositQuotes = &DepositQuoteConfig{Version: "test-withdrawal", AsOf: now.Unix() - 1, ValidUntil: now.Unix() + 300, Assets: []DepositQuoteRate{{tonDepositAsset, "1000", "0"}}}
			})
			c := TONWithdrawalConfig{Treasury: f.Sender.Address, TonAPIURL: s.endpoints[TONTestnet].URL, FeeBudgetNano: 1_000_000}
			preview := func(key string, total decimal.Decimal) (TONWithdrawalPreview, error) {
				return s.previewTONWithdrawal(context.Background(), 1, c, f.Receiver.Address, key, total, func() time.Time { return now })
			}
			total := decimal.NewFromInt(11)
			q, err := preview(f.PublicKey, total)
			if err != nil {
				t.Fatal(err)
			}
			if q.RecipientState != f.Receiver.Status || q.Sent.String() != "0.01" || q.EstimatedGain.String() != f.Gain || !q.EstimatedGain.Add(q.RecipientFee).Equal(q.Sent) ||
				q.PlatformFee.String() != "0.000387735" || q.FeeBudget.String() != "0.001" || q.EstimatedDebitUSD.StringFixed(2) != "10.38" {
				t.Fatal(q)
			}
			requireCode := func(err error, code apperror.Code) {
				t.Helper()
				var app *apperror.Error
				if !errors.As(err, &app) || app.Code != code {
					t.Fatalf("expected %s, got %v", code, err)
				}
			}
			if f.Receiver.Status != "active" {
				_, err = preview("", total)
				requireCode(err, apperror.InvalidArgument)
				_, err = preview(strings.Repeat("00", 32), total)
				requireCode(err, apperror.InvalidArgument)
			}
			// Keep the message value unchanged but authorize less than its platform fee.
			c.FeeBudgetNano = 10_000
			_, err = preview(f.PublicKey, decimal.New(1001, -2))
			requireCode(err, apperror.ServiceUnavailable)
			c.FeeBudgetNano = 1_000_000
			// A stale trace is unusable for a new quantity or a different recipient transaction.
			_, err = preview(f.PublicKey, total.Add(decimal.New(1, -2)))
			requireCode(err, apperror.ServiceUnavailable)
			f.Trace.Children = nil
			_, err = preview(f.PublicKey, total)
			requireCode(err, apperror.ServiceUnavailable)
		})
	}
}
