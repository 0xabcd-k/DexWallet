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
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	wd "github.com/0xabcd-k/DexWallet/backend/logic/withdrawal"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/mr-tron/base58"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// Start from an observed single TransferChecked. Substitute the test order's
// signed identities and simulate finalized failure without moving either token balance.
func syntheticTokenFailure(t *testing.T, c payoutCapture, sender, sig, amount string, closed bool) chainassets.SolanaEvidence {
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
		t.Fatal("invalid captured token evidence")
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
	checkTokenWithdrawalSettlement(t, "usdc", "spl-payout-usdc-existing", chainassets.SolanaDevnetUSDC, wd.USDCFailedFeeRule)
}
func TestSolanaTestUSDTWithdrawalSettlement(t *testing.T) {
	checkTokenWithdrawalSettlement(t, "usdt", "spl-payout-usdt-fixture-existing", chainassets.SolanaDevnetTestUSDTPrefix+liveTestUSDTMint, wd.TestUSDTFailedFeeRule)
}
func checkTokenWithdrawalSettlement(t *testing.T, symbol, fixture, assetID, rule string) {
	t.Helper()
	raw, err := os.ReadFile("../../logic/chainreceipt/testdata/" + fixture + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var capture payoutCapture
	if err = json.Unmarshal(raw, &capture); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, decision, returned string }{
		{"ordinary", wd.OrdinaryFailure, "4.98"}, {"platform", wd.PlatformFault, "5.00"}, {"closed_before_sign", "", "5.00"}, {"gas_repriced", "", "5.00"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			db, _ := userDatabase(t, symbol+"_wd_"+tc.name)
			pub, key, e := ed25519.GenerateKey(nil)
			if e != nil {
				t.Fatal(e)
			}
			sender := base58.Encode(pub)
			c := capture.Intent
			q := &executionQuote{terms: chainassets.WithdrawalTerms{Rate: decimal.NewFromInt(1), GasRate: decimal.NewFromInt(4000), NetAtoms: decimal.NewFromInt(4980000), FeeAtoms: decimal.NewFromInt(5000), RateSource: "test_sheet", RateVersion: "token-withdrawal-test", ExpiresAt: time.Now().Add(time.Minute), Block: chainassets.SolanaBlock{Blockhash: c.Blockhash, LastValidBlockHeight: c.LastValidHeight}}}
			s, tx := withdrawalFixture(t, db, q, sender)
			a := user.Actor{UserID: 1, AuthVersion: 1}
			r, e := s.QuoteAsset(ctx, a, assetID, c.Recipient, "5")
			if e != nil {
				t.Fatal(e)
			}
			if tc.name == "ordinary" {
				mustExec(t, db, "UPDATE usd_withdrawal SET failure_fee_rule='' WHERE id=?", r.Id)
				var conflict *apperror.Error
				if _, err := s.Confirm(ctx, a, r.Id, ""); !errors.As(err, &conflict) || conflict.Code != apperror.Conflict {
					t.Fatal("token order treated as a legacy SOL order", err)
				}
				mustExec(t, db, "UPDATE usd_withdrawal SET failure_fee_rule=? WHERE id=?", rule, r.Id)
			}
			r, e = s.Confirm(ctx, a, r.Id, rule)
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
				q.terms.CreateATA = true
				q.terms.FirstReceiptFeeAtoms = decimal.NewFromInt(100000)
				q.terms.NetAtoms = decimal.NewFromInt(4580000)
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
			// A retired catalog must still allow the original signed order to settle.
			src.catalog = nil
			proof := syntheticTokenFailure(t, capture, sender, r.TxSignature, r.NetAtoms.String(), tc.decision == wd.PlatformFault)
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
					result, changed, err := s.ReviewInSession(ctx, st, r.Id, 1, tc.decision, "Reviewed original transfer")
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

// Replays the finalized Devnet receipt after the old test mint has left the catalog.
func TestRetiredTestUSDTWithdrawalReceipt(t *testing.T) {
	ctx := context.Background()
	db, _ := userDatabase(t, "wd_usdt_retired")
	raw, err := os.ReadFile("../../logic/chainreceipt/testdata/test-usdt-withdrawal-devnet.json")
	if err != nil {
		t.Fatal(err)
	}
	source := &receiptSource{}
	if err = json.Unmarshal(raw, &source.proof); err != nil {
		t.Fatal(err)
	}
	receipts := chainreceipt.New(sqlx.NewSqlConnFromDB(db), transaction.New(db), source)
	const block = "Cr7LerGv3VGtyfseALfr2rih464NBC2w4dLhsaWZM5p8"
	req := chainreceipt.Request{Network: chainassets.SolanaDevnet, AssetID: chainassets.SolanaDevnetTestUSDTPrefix + liveTestUSDTMint, Signature: "5sMSWe4t3fxGiHKSEP8yBfF46dQK8TP23eQ8PqPvYE4CPn7Jg2doFj4Xu2mBCsvufFHfSSYUxe2Gh5wLu8rAxY67", Recipient: wdTreasury, Atoms: "5101530"}
	if _, _, err = receipts.RecordSolanaTokenPayout(ctx, req, wdRecipient, block, liveTestUSDTMint); !errors.Is(err, chainreceipt.ErrInvalidRequest) {
		t.Fatal("standalone request accepted retired mint", err)
	}
	if _, _, err = receipts.RecordWithdrawalTokenPayout(ctx, req, wdRecipient, block, chainassets.DevnetUSDCMint); !errors.Is(err, chainreceipt.ErrInvalidRequest) {
		t.Fatal("substituted mint accepted", err)
	}
	for range 2 {
		receipt, funding, err := receipts.RecordWithdrawalTokenPayout(ctx, req, wdRecipient, block, liveTestUSDTMint)
		if err != nil || receipt.Receipt.Event.AssetID != req.AssetID || funding != 0 {
			t.Fatal("signed withdrawal after mint retirement", err)
		}
	}
}

// The user confirmed a $5 maximum including $0.20 of ATA funding. Another
// transfer opens the ATA before signing. Deliver the original token amount and
// release the entire unused $0.20 even if settlement runs again after a crash.
func TestWithdrawalRefundWhenRecipientOpensATA(t *testing.T) {
	ctx := context.Background()
	db, _ := userDatabase(t, "wd_ata_refund")
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	sender := base58.Encode(pub)
	q := &executionQuote{terms: chainassets.WithdrawalTerms{
		CreateATA: true, FirstReceiptFeeAtoms: decimal.NewFromInt(2000000), NetAtoms: decimal.NewFromInt(4799500),
		Rate: decimal.NewFromInt(1), GasRate: decimal.NewFromInt(100), FeeAtoms: decimal.NewFromInt(5000),
		RateVersion: "ata-test", RateSource: "test_sheet", ExpiresAt: time.Now().Add(time.Minute),
		Block: chainassets.SolanaBlock{Blockhash: "FpKeFt8tSdJtu8ai2oraSLqGiHh1vzZ4oXPhXayGXKKE", LastValidBlockHeight: 511386479},
	}}
	s, tx := withdrawalFixture(t, db, q, sender)
	id := originalWithdrawal(t, db, s, chainassets.SolanaDevnetUSDC, wdRecipient, wd.USDCFailedFeeRule)
	actor := user.Actor{UserID: 1, AuthVersion: 1}
	second, err := s.QuoteAsset(ctx, actor, chainassets.SolanaDevnetUSDC, wdRecipient, "5")
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Confirm(ctx, actor, second.Id, wd.USDCFailedFeeRule)
	if !errors.Is(err, account.ErrInsufficientBalance) {
		t.Fatal("second authorization while first holds USD", err)
	}
	q.terms.CreateATA = false
	q.terms.FirstReceiptFeeAtoms = decimal.Zero
	q.terms.NetAtoms = decimal.NewFromInt(4999500)
	conn := sqlx.NewSqlConnFromDB(db)
	_, src := receiptFixtureSource(t, "sol")
	engine, err := chainsend.NewSolana(conn, sender, &payoutRPC{block: q.terms.Block}, chainreceipt.New(conn, tx, src))
	if err != nil {
		t.Fatal(err)
	}
	engine.WithWithdrawalSettlement(s.SettleSolana, s.FailSolana)
	row, err := s.AuthorizeAsset(ctx, id, chainassets.SolanaDevnetUSDC, wdRecipient, "5.00", key, engine)
	if err != nil || row.Status != wd.Executing || row.NetAtoms.String() != "4799500" {
		t.Fatal(row, err)
	}
	p, err := engine.Find(ctx, chainsend.SolanaWithdrawalKey(id))
	if err != nil || p.CreateAta != 1 {
		t.Fatal(p, err)
	}
	proof := chainreceipt.Receipt{
		Transaction: chainreceipt.Transaction{Network: chainassets.SolanaDevnet, Signature: p.Signature, FeePayer: sender, Slot: 1, FeeAtoms: "5000"},
		Event:       chainreceipt.Event{AssetID: p.AssetId, Mint: p.Mint, Kind: chainreceipt.SolanaInstruction, Instruction: 1, ProgramID: chainreceipt.TokenProgram, SourceOwner: sender, RecipientOwner: p.Recipient, Atoms: p.TokenAtoms},
	}
	for range 2 {
		if err = s.SettleSolana(ctx, p, proof); err != nil {
			t.Fatal(err)
		}
	}
	var available, held decimal.Decimal
	if err = db.QueryRow("SELECT balance,held_balance FROM user_account WHERE user_id=1 AND kind='usd_balance'").Scan(&available, &held); err != nil || available.StringFixed(2) != "0.20" || !held.IsZero() {
		t.Fatal(available, held, err)
	}
	saved, err := s.Detail(ctx, 1, id)
	if err != nil || saved.Status != wd.Completed || !saved.ActualAtaFunding.Valid || saved.ActualAtaFunding.Int64 != 0 {
		t.Fatal(saved, err)
	}
}
