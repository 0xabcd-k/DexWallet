//go:build integration

package integration

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/solanaspl"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/solreturn"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	bm "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/mr-tron/base58"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// The late transfer is independent of the original payment. Only this transfer
// carries the order memo. A signed refund must pay out its entire amount.
func refundTokenEvidence(tr solanaspl.Transfer, sig, memo, hash string, when, funding int64, failed bool) chainassets.SolanaEvidence {
	return tokenTransferEvidence(tr, sig, memo, hash, when, funding, failed, 900)
}

func tokenTransferEvidence(tr solanaspl.Transfer, sig, memo, hash string, when, funding int64, failed bool, slot int) chainassets.SolanaEvidence {
	type fields = map[string]any
	keys := tr.Keys()
	var instructions []any
	if tr.CreateATA {
		instructions = append(instructions, fields{"programId": solanaspl.AssociatedProgram, "parsed": fields{"type": "createIdempotent", "info": fields{
			"account": tr.DestinationATA, "mint": tr.Mint, "wallet": tr.Recipient, "source": tr.Sender, "systemProgram": solanaspl.SystemProgram, "tokenProgram": solanaspl.Program}}})
	}
	quantity := func(amount uint64) fields {
		return fields{"amount": strconv.FormatUint(amount, 10), "decimals": solanaspl.Decimals}
	}
	instructions = append(instructions, fields{"programId": solanaspl.Program, "parsed": fields{"type": "transferChecked", "info": fields{
		"source": tr.SourceATA, "destination": tr.DestinationATA, "authority": tr.Sender, "mint": tr.Mint, "tokenAmount": quantity(tr.Amount)}}})
	if memo != "" {
		keys = append(keys, solanaspl.MemoProgram)
		instructions = append(instructions, fields{"programId": solanaspl.MemoProgram, "parsed": memo})
	}
	accounts := make([]fields, len(keys))
	for i, key := range keys {
		accounts[i] = fields{"pubkey": key, "signer": i == 0, "writable": i < 3}
	}
	src, dst := 1+tr.TransferIndex(), 2-tr.TransferIndex()
	balance := func(index int, owner string, amount uint64) fields {
		return fields{"accountIndex": index, "owner": owner, "mint": tr.Mint, "programId": solanaspl.Program, "uiTokenAmount": quantity(amount)}
	}
	pre := make([]int64, len(keys))
	pre[0], pre[src] = 10000000, 890880
	before := []fields{balance(src, tr.Sender, 1000000)}
	if funding == 0 && !(failed && tr.CreateATA) {
		pre[dst] = 890880
		before = append(before, balance(dst, tr.Recipient, 0))
	}
	post := append([]int64(nil), pre...)
	post[0] -= 5000 + funding
	post[dst] += funding
	after := []fields{balance(src, tr.Sender, 1000000-tr.Amount), balance(dst, tr.Recipient, tr.Amount)}
	var failure any
	if failed {
		failure = "AccountNotFound"
		after = before
	}
	meta := fields{"err": failure, "fee": 5000, "preBalances": pre, "postBalances": post, "preTokenBalances": before, "postTokenBalances": after}
	msg := fields{"accountKeys": accounts, "instructions": instructions, "recentBlockhash": hash}
	raw, _ := json.Marshal(fields{"slot": slot, "version": "legacy", "blockTime": when, "meta": meta, "transaction": fields{"signatures": []string{sig}, "message": msg}})
	status, _ := json.Marshal(fields{"context": fields{"slot": 910}, "value": []fields{{"slot": slot, "err": failure, "confirmationStatus": "finalized"}}})
	return chainassets.SolanaEvidence{Transaction: raw, Status: status}
}

func TestCombinedUSDCLateReturn(t *testing.T) {
	checkCombinedTokenLateReturn(t, chainassets.SolanaDevnetUSDC)
}
func TestCombinedTestUSDTLateReturn(t *testing.T) {
	checkCombinedTokenLateReturn(t, merchantTestUSDT)
}

func checkCombinedTokenLateReturn(t *testing.T, asset string) {
	t.Helper()
	mint, _ := chainassets.SolanaTokenMint(asset)
	for _, tc := range []struct {
		name                              string
		create, restored, retry, platform bool
		wantFee, wantStorage, wantBalance string
	}{
		{"reuse", false, false, false, false, "0.01", "0.00", "4.99"},
		{"rebuild", true, false, true, false, "0.03", "2.40", "2.57"},
		{"restored", true, true, false, false, "0.01", "0.00", "4.99"},
		{"platform", true, false, false, true, "0.00", "0.00", "5.00"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withMerchantSolFixture(t, false, false, asset, "_"+tc.name, func(f merchantSolFixture, t *testing.T, ctx context.Context, _ int) {
				q := f.releaseCombined(t, ctx)
				svc := f.service.CombinedSolReturns()
				actor := user.Actor{UserID: 1, AuthVersion: 1}
				when := time.Now().Add(time.Second).Unix()
				memo := "dexwallet:merchant:" + q.MerchantOrderIdx + ":" + q.QuoteIdx
				transfer, e := solanaspl.New(q.WalletAddress, q.Recipient, mint, "100000", tc.create)
				if e != nil {
					t.Fatal(e)
				}
				k := solreturn.Key{Signature: base58.Encode(ed25519.Sign(f.payer, []byte("independent token receipt"))), Instruction: transfer.TransferIndex()}
				rent := int64(0)
				if tc.create {
					rent = 890880
				}
				proof := refundTokenEvidence(transfer, k.Signature, memo, refundTestHash, when, rent, false)
				f.scanReturn(t, ctx, q, k.Signature, proof, when)
				conn := sqlx.NewSqlConnFromDB(f.db)
				req := chainreceipt.Request{Network: chainassets.SolanaDevnet, AssetID: q.AssetID, Recipient: q.Recipient, Signature: k.Signature, Instruction: k.Instruction, Atoms: "100000"}
				if stored, e := chainreceipt.New(conn, f.tx, solReturnProof{f.chain, proof}).Record(ctx, req); e != nil || !stored.Reused {
					t.Fatal("replayed receipt", e)
				}
				if rows, e := svc.List(ctx, 1, combinedTestToken); e != nil || len(rows) != 1 || rows[0].AssetID != q.AssetID || rows[0].Atoms != "100000" || rows[0].Eligibility != bm.CombinedReturnVerified {
					t.Fatal("late token receipt", len(rows), e)
				}
				attr := chainreceipt.NewAttribution(conn, f.chain.Catalog())
				if _, e = attr.Match(ctx, chainreceipt.EventKey{Network: req.Network, Signature: k.Signature, Kind: chainreceipt.SolanaInstruction, Index: k.Instruction}); !errors.Is(e, chainreceipt.ErrReceiveConflict) {
					t.Fatal("second claim", e)
				}
				if !tc.create {
					// A real transfer instruction and a valid memo do not authorize
					// repayment when the collector did not receive that full amount.
					badKey := solreturn.Key{Signature: base58.Encode(ed25519.Sign(f.payer, []byte("mismatched net receipt")))}
					bad := refundTokenEvidence(transfer, badKey.Signature, memo, refundTestHash, when, 0, false)
					var tx map[string]any
					if e = json.Unmarshal(bad.Transaction, &tx); e != nil {
						t.Fatal(e)
					}
					dest := tx["meta"].(map[string]any)["postTokenBalances"].([]any)[1].(map[string]any)
					dest["uiTokenAmount"].(map[string]any)["amount"] = "99999"
					bad.Transaction, _ = json.Marshal(tx)
					req.Signature = badKey.Signature
					if _, e = chainreceipt.New(conn, f.tx, solReturnProof{f.chain, bad}).Record(ctx, req); e != nil {
						t.Fatal(e)
					}
					if observed, e := svc.Find(ctx, badKey); e != nil || observed.Eligibility != bm.CombinedReturnTransferReview {
						t.Fatal("unverified token amount", e)
					}
					if _, e = svc.Review(ctx, badKey, bm.CombinedReturnPlatform, "ops", "mismatched amount"); e == nil {
						t.Fatal("approved a mismatched token transfer")
					}
				}
				responsibility := bm.CombinedReturnPayer
				if tc.platform {
					responsibility = bm.CombinedReturnPlatform
				}
				if _, e = svc.Review(ctx, k, responsibility, "ops", "verified independent token"); e != nil {
					t.Fatal(e)
				}
				chain, node := refundRPC(t, q)
				node.missingATA.Store(tc.create)
				limits := solreturn.Limits{Fee: 10000, Funding: rent}
				check := func(available, held string) {
					t.Helper()
					var ok bool
					e := f.db.QueryRow(`SELECT balance=? AND held_balance=? AND
						(SELECT status FROM account_hold h JOIN merchant_combined_sol_quote c ON c.principal_hold_id=h.id WHERE c.quote_idx=?)='released'
						AND NOT EXISTS(SELECT 1 FROM merchant_payable) AND NOT EXISTS(SELECT 1 FROM event_outbox WHERE kind='merchant.sol_paid')
						FROM user_account WHERE kind='usd_balance' AND user_id=1`, available, held, q.QuoteIdx).Scan(&ok)
					if e != nil || !ok {
						t.Fatal("wrong balance or merchant was paid", available, held, e)
					}
				}
				check("1.00", "0")
				if !tc.platform {
					quoted, e := svc.Quote(ctx, chain, actor, combinedTestToken, k)
					if e != nil || quoted.FeeCapUsd.Decimal.StringFixed(2) != "0.03" || quoted.FundingCapLamports != rent {
						t.Fatal("quote", e)
					}
					authorize := func(cap, rule string) error {
						_, e := svc.Authorize(ctx, f.users, actor, combinedTestToken, k, quoted.FeeQuoteIdx.String, "0.03", cap, rule)
						return e
					}
					if authorize("", solreturn.Cumulative) == nil || authorize("0.00", solreturn.SuccessOnly) == nil {
						t.Fatal("incomplete consent accepted")
					}
					cap := "0.00"
					if tc.create {
						cap = "2.67"
						if authorize(cap, solreturn.Cumulative) == nil {
							t.Fatal("accepted unaffordable account creation")
						}
					}
					mustExec(t, f.db, "UPDATE user_account SET balance=5 WHERE user_id=1 AND kind='usd_balance'")
					if e = authorize(cap, solreturn.Cumulative); e != nil {
						t.Fatal("consent", e)
					}
					node.missingATA.Store(true)
					node.funding.Store(rent + 1)
					if _, e = svc.Sign(ctx, chain, k, f.sponsor, solreturn.Limits{Fee: 10000, Funding: rent + 1}); e == nil {
						t.Fatal("payer ATA ceiling ignored")
					}
					node.missingATA.Store(tc.create)
					node.funding.Store(890880)
				} else {
					mustExec(t, f.db, "UPDATE user_account SET balance=5 WHERE user_id=1 AND kind='usd_balance'")
				}
				if tc.create {
					if _, e = svc.Sign(ctx, chain, k, f.sponsor, solreturn.Limits{Fee: 10000}); e == nil {
						t.Fatal("operator ATA ceiling ignored")
					}
				}
				check("5.00", "0")
				row, e := svc.Sign(ctx, chain, k, f.sponsor, limits)
				if e != nil {
					t.Fatal("sign", e)
				}
				if tc.platform {
					check("5.00", "0")
				} else if tc.create {
					check("2.30", "2.70")
				} else {
					check("4.97", "0.03")
				}
				if tc.retry {
					original := row.PayoutSignature.String
					node.failedSig.Store(original)
					if _, e = svc.Step(ctx, chain, k); !errors.Is(e, chainreceipt.ErrExecutionFailed) {
						t.Fatal("original failure", e)
					}
					check("2.30", "2.70")
					d := solreturn.RetryDecision{Bearer: bm.CombinedReturnPayer, Operator: "ops", Reason: "ordinary failure"}
					node.block.Store(refundBlock{refundHash(901), 901, 550})
					if _, e = svc.Retry(ctx, chain, k, original, d, f.sponsor, limits); e == nil {
						t.Fatal("retry above remaining Gas cap")
					}
					node.fee.Store(5000)
					node.funding.Store(rent + 1)
					if _, e = svc.Retry(ctx, chain, k, original, d, f.sponsor, solreturn.Limits{Fee: 10000, Funding: rent + 1}); e == nil {
						t.Fatal("retry above storage cap")
					}
					node.funding.Store(800000)
					row, e = svc.Retry(ctx, chain, k, original, d, f.sponsor, limits)
					if e != nil || row.PayoutSignature.String == original || row.PriorPayerFee != 5000 {
						t.Fatal("retry", e)
					}
					check("2.30", "2.70")
				}
				node.restoredATA.Store(tc.restored)
				if _, e = svc.Step(ctx, chain, k); !errors.Is(e, chainsend.ErrOutcomeUnknown) {
					t.Fatal("lost ack", e)
				}
				if tc.restored {
					if _, _, e = svc.Check(ctx, chain, k, row.PayoutSignature.String, 0); e != nil {
						t.Fatal("read-only refund recovery", e)
					}
				}
				for range 2 {
					got, e := svc.Step(ctx, chain, k)
					if e != nil || !got.ReturnedAt.Valid || got.PayoutId != row.PayoutId || got.ChargedUsd.Decimal.StringFixed(2) != tc.wantFee || got.ChargedFundingUsd.StringFixed(2) != tc.wantStorage || node.submits.Load() != 1 {
						t.Fatal("settlement", e, got.ChargedUsd, got.ChargedFundingUsd, node.submits.Load())
					}
					check(tc.wantBalance, "0")
				}
			})
		})
	}
}
