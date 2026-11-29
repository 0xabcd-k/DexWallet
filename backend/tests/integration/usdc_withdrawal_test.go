//go:build integration

package integration

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/solanaspl"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	wd "github.com/0xabcd-k/DexWallet/backend/logic/withdrawal"
	"github.com/mr-tron/base58"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type usdcRequote struct {
	terms chainassets.WithdrawalTerms
	err   error
}

func (q *usdcRequote) QuoteWithdrawal(context.Context, int64, string, string, string, decimal.Decimal) (chainassets.WithdrawalTerms, error) {
	return q.terms, q.err
}

// Start from an observed single TransferChecked. Substitute the test order's
// signed identities and simulate finalized failure without moving either token balance.
func syntheticUSDCFailure(t *testing.T, c payoutCapture, sender, sig, amount string, closed bool) chainassets.SolanaEvidence {
	t.Helper()
	i := c.Intent
	before, err := solanaspl.New(i.Sender, i.Recipient, i.Mint, i.TokenAtoms, false)
	if err != nil {
		t.Fatal(err)
	}
	after, err := solanaspl.New(sender, i.Recipient, i.Mint, amount, false)
	if err != nil {
		t.Fatal(err)
	}
	raw := strings.NewReplacer(i.Sender, sender, i.Signature, sig, before.SourceATA, after.SourceATA).Replace(string(c.Evidence.Transaction))
	var tx, st map[string]any
	if json.Unmarshal([]byte(raw), &tx) != nil || json.Unmarshal(c.Evidence.Status, &st) != nil {
		t.Fatal("invalid captured USDC evidence")
	}
	msg := tx["transaction"].(map[string]any)["message"].(map[string]any)
	info := msg["instructions"].([]any)[0].(map[string]any)["parsed"].(map[string]any)["info"].(map[string]any)
	info["tokenAmount"].(map[string]any)["amount"] = amount
	meta := tx["meta"].(map[string]any)
	fail := map[string]any{"InstructionError": []any{0, map[string]any{"Custom": 1}}}
	meta["err"], meta["status"], meta["logMessages"] = fail, map[string]any{"Err": fail}, []string{"Simulated token transfer failure"}
	if closed {
		// The receiving account was closed after the original signature was committed.
		for _, name := range []string{"preBalances", "postBalances"} {
			meta[name].([]any)[2] = 0
		}
		rows := meta["preTokenBalances"].([]any)
		var remaining []any
		for _, row := range rows {
			if row.(map[string]any)["accountIndex"].(float64) != 2 {
				remaining = append(remaining, row)
			}
		}
		meta["preTokenBalances"] = remaining
	}
	meta["postTokenBalances"] = meta["preTokenBalances"]
	st["value"].([]any)[0].(map[string]any)["err"] = fail
	result := chainassets.SolanaEvidence{}
	result.Transaction, err = json.Marshal(tx)
	if err != nil {
		t.Fatal(err)
	}
	result.Status, err = json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestUSDCWithdrawalSettlement(t *testing.T) {
	raw, err := os.ReadFile("../../logic/chainreceipt/testdata/spl-payout-usdc-existing.json")
	if err != nil {
		t.Fatal(err)
	}
	var capture payoutCapture
	if err = json.Unmarshal(raw, &capture); err != nil {
		t.Fatal(err)
	}
	const assetID = chainassets.SolanaDevnetUSDC
	for _, tc := range []struct{ name, decision, returned string }{
		{"ordinary", wd.OrdinaryFailure, "4.98"}, {"platform", wd.PlatformFault, "5.00"}, {"closed_before_sign", "", "5.00"}, {"gas_repriced", "", "5.00"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			db, _ := userDatabase(t, "usdc_wd_"+tc.name)
			pub, key, e := ed25519.GenerateKey(nil)
			if e != nil {
				t.Fatal(e)
			}
			sender := base58.Encode(pub)
			c := capture.Intent
			q := &usdcRequote{terms: chainassets.WithdrawalTerms{Rate: decimal.NewFromInt(1), GasRate: decimal.NewFromInt(4000), NetAtoms: decimal.NewFromInt(4980000), FeeAtoms: decimal.NewFromInt(5000), RateSource: "test_sheet", RateVersion: "usdc-withdrawal-test", ExpiresAt: time.Now().Add(time.Minute), Block: chainassets.SolanaBlock{Blockhash: c.Blockhash, LastValidBlockHeight: c.LastValidHeight}}}
			s, tx := withdrawalFixture(t, db, q, sender)
			a := user.Actor{UserID: 1, AuthVersion: 1}
			r, e := s.QuoteAsset(ctx, a, assetID, c.Recipient, "5")
			if e != nil {
				t.Fatal(e)
			}
			r, e = s.Confirm(ctx, a, r.Id, wd.USDCFailedFeeRule)
			if e != nil {
				t.Fatal(e)
			}
			_, src := receiptFixtureSource(t, "sol")
			conn := sqlx.NewSqlConnFromDB(db)
			engine, e := chainsend.NewSolana(conn, sender, &payoutRPC{block: q.terms.Block, submit: func([]byte) error { t.Fatal("unexpected broadcast"); return nil }}, chainreceipt.New(conn, tx, src))
			if e != nil {
				t.Fatal(e)
			}
			engine.WithWithdrawalSettlement(s.SettleSolana, s.FailSolana)
			if tc.name == "closed_before_sign" {
				q.err = apperror.New(apperror.WithdrawalUsdcAccountRequired, nil)
			}
			if tc.name == "gas_repriced" {
				q.terms.GasRate = decimal.NewFromInt(3999)
			}
			r, e = s.AuthorizeAsset(ctx, r.Id, assetID, c.Recipient, "5.00", key, engine)
			if e != nil {
				t.Fatal(e)
			}
			check := func(avail, held string) {
				t.Helper()
				var x, y decimal.Decimal
				e := db.QueryRow("SELECT balance,held_balance FROM user_account WHERE user_id=1 AND kind='usd_balance'").Scan(&x, &y)
				if e != nil || x.StringFixed(2) != avail || y.StringFixed(2) != held {
					t.Fatal(x, y, e)
				}
			}
			if tc.decision == "" {
				if r.Status != wd.Requote || r.SolanaPayoutId.Valid || r.TxSignature != "" {
					t.Fatal("not released before signing", r.Status)
				}
				check(tc.returned, "0.00")
				return
			}
			check("0.00", "5.00")
			proof := syntheticUSDCFailure(t, capture, sender, r.TxSignature, r.NetAtoms.String(), tc.decision == wd.PlatformFault)
			// A contradicted token balance must keep the full USD hold.
			var damaged map[string]any
			if json.Unmarshal(proof.Transaction, &damaged) != nil {
				t.Fatal("fixture")
			}
			damaged["meta"].(map[string]any)["postTokenBalances"] = []any{}
			src.proof = proof
			src.proof.Transaction, _ = json.Marshal(damaged)
			k := chainsend.SolanaWithdrawalKey(r.Id)
			if _, e = engine.Step(ctx, k); !errors.Is(e, chainreceipt.ErrInvalidEvidence) {
				t.Fatal(e)
			}
			check("0.00", "5.00")
			src.proof = proof
			for range 2 {
				if _, e = engine.Step(ctx, k); e != nil {
					t.Fatal(e)
				}
			}
			check("4.98", "0.02")
			mustExec(t, db, "INSERT INTO admin_user(id,email,password_hash) VALUES(1,'usdc-review@example.test','unused')")
			for i := range 2 {
				e = tx.TransactCtx(ctx, func(ctx context.Context, st sqlx.Session) error {
					result, changed, err := s.ReviewInSession(ctx, st, r.Id, 1, tc.decision, "Reviewed original USDC transfer")
					if err == nil && (changed != (i == 0) || result.FailureDecision != tc.decision) {
						t.Fatal("review replay changed")
					}
					return err
				})
				if e != nil {
					t.Fatal(e)
				}
			}
			check(tc.returned, "0.00")
		})
	}
}
