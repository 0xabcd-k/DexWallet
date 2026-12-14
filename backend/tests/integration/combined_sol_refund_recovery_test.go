//go:build integration

package integration

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/solreturn"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	bm "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/mr-tron/base58"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func signedRecoveryCase(t *testing.T, ctx context.Context, f merchantSolFixture, block refundBlock, rule string) (solreturn.Key, solreturn.Case, *chainassets.Service, *refundNetwork) {
	t.Helper()
	q := f.releaseCombined(t, ctx)
	k := solreturn.Key{Signature: base58.Encode(ed25519.Sign(f.payer, []byte("independent incoming transfer")))}
	proof := refundEvidence(t, q.WalletAddress, q.Recipient, k.Signature, "dexwallet:merchant:"+q.MerchantOrderIdx+":"+q.QuoteIdx, time.Now().Add(time.Second).Unix())
	receipts := chainreceipt.New(sqlx.NewSqlConnFromDB(f.db), f.tx, solReturnProof{f.chain, proof})
	if _, e := receipts.Record(ctx, chainreceipt.Request{Network: chainassets.SolanaDevnet, AssetID: q.AssetID, Signature: k.Signature, Recipient: q.Recipient, Atoms: "100000"}); e != nil {
		t.Fatal(e)
	}
	service := f.service.CombinedSolReturns()
	if _, e := service.Review(ctx, k, bm.CombinedReturnPayer, "operator", "Independent wallet payment"); e != nil {
		t.Fatal(e)
	}
	chain, node := refundRPC(t, q)
	node.block.Store(block)
	actor := user.Actor{UserID: 1, AuthVersion: 1}
	r, e := service.Quote(ctx, chain, actor, combinedTestToken, k)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = service.Authorize(ctx, f.users, actor, combinedTestToken, k, r.FeeQuoteIdx.String, r.FeeCapUsd.Decimal.StringFixed(2), "", rule); e != nil {
		t.Fatal(e)
	}
	other := solreturn.Cumulative
	if rule == solreturn.Cumulative {
		other = solreturn.SuccessOnly
	}
	if _, e = service.Authorize(ctx, f.users, actor, combinedTestToken, k, r.FeeQuoteIdx.String, r.FeeCapUsd.Decimal.StringFixed(2), "", other); e == nil {
		t.Fatal("changed fee rule by replaying an old consent")
	}
	r, e = service.Sign(ctx, chain, k, f.sponsor, solreturn.Limits{Fee: 10000})
	if e != nil {
		t.Fatal(e)
	}
	return k, r, chain, node
}

func refundHash(slot int64) string {
	if slot == 850 {
		return refundTestHash
	}
	sum := sha256.Sum256([]byte(fmt.Sprint("refund archive slot ", slot)))
	return base58.Encode(sum[:])
}

func refundArchive(method string, params []json.RawMessage, gap bool) (any, error) {
	switch method {
	case "getBlocksWithLimit":
		var start, count int64
		json.Unmarshal(params[0], &start)
		json.Unmarshal(params[1], &count)
		slots := make([]int64, 0, count)
		for i := int64(0); i < count; i++ {
			slots = append(slots, start+i)
		}
		if gap && len(slots) > 0 {
			slots = slots[:len(slots)-1]
		}
		return slots, nil
	case "getBlock":
		var slot int64
		json.Unmarshal(params[0], &slot)
		return map[string]any{"parentSlot": slot - 1, "blockHeight": slot - 500, "previousBlockhash": refundHash(slot - 1), "blockhash": refundHash(slot), "signatures": []string{}}, nil
	case "isBlockhashValid":
		return map[string]any{"context": map[string]int{"slot": 2000}, "value": false}, nil
	default:
		return nil, fmt.Errorf("unexpected RPC %s", method)
	}
}

func TestCombinedSolRefundRecovery(t *testing.T) {
	for _, which := range []string{"failure", "expiry", "late_success", "ordinary"} {
		t.Run(which, func(t *testing.T) {
			withMerchantSolFixture(t, false, false, chainassets.SolanaDevnetSOL, "_r"+which[:1], func(f merchantSolFixture, t *testing.T, ctx context.Context, _ int) {
				rule := ""
				if which == "ordinary" {
					rule = solreturn.Cumulative
				}
				k, r, chain, node := signedRecoveryCase(t, ctx, f, refundBlock{refundTestHash, 850, 500}, rule)
				service := f.service.CombinedSolReturns()
				sig := r.PayoutSignature.String
				platform := solreturn.RetryDecision{Bearer: bm.CombinedReturnPlatform, Operator: "auditor", Reason: "Platform execution failure"}
				if _, e := service.Retry(ctx, chain, k, sig, platform, f.sponsor, solreturn.Limits{Fee: 10000}); e == nil {
					t.Fatal("replaced without proof")
				}
				if which == "late_success" {
					if _, e := service.Step(ctx, chain, k); !errors.Is(e, chainsend.ErrOutcomeUnknown) {
						t.Fatal(e)
					}
					got, _, e := service.Check(ctx, chain, k, sig, 0)
					if e != nil || !got.ReturnedAt.Valid || got.PayoutId != r.PayoutId || node.submits.Load() != 1 {
						t.Fatal("late receipt", e)
					}
					if _, e = service.Retry(ctx, chain, k, sig, platform, f.sponsor, solreturn.Limits{Fee: 10000}); e == nil {
						t.Fatal("retried a delivered refund")
					}
					return
				}
				decision := platform
				if which == "failure" || which == "ordinary" {
					node.failedSig.Store(sig)
					_, a, e := service.Check(ctx, chain, k, sig, 0)
					if e != nil || a.Outcome != solreturn.FinalFailure || a.NetworkFee != 5000 || !a.FailureJson.Valid {
						t.Fatal("failed receipt", a.Outcome, e)
					}
					ordinary := platform
					ordinary.Bearer = bm.CombinedReturnPayer
					if which == "ordinary" {
						decision = ordinary
						if _, a, e = service.Assess(ctx, k, sig, decision); e != nil || a.FeeBearer != bm.CombinedReturnPayer {
							t.Fatal("ordinary failure assessment", e)
						}
						if _, _, e = service.Assess(ctx, k, sig, platform); e == nil {
							t.Fatal("overwrote cost attribution")
						}
					} else if _, e = service.Retry(ctx, chain, k, sig, ordinary, f.sponsor, solreturn.Limits{Fee: 10000}); e == nil {
						t.Fatal("legacy consent charged failure")
					}
				} else {
					// Simulate an 88-era refund. A supplied start slot must contain its signed blockhash.
					mustExec(t, f.db, "UPDATE merchant_sol_return_attempt SET blockhash_slot=0 WHERE payout_id=?", r.PayoutId.Int64)
					node.expired.Store(true)
					if _, _, e := service.Check(ctx, chain, k, sig, 0); e == nil {
						t.Fatal("accepted missing legacy slot")
					}
					if _, _, e := service.Check(ctx, chain, k, sig, 849); e == nil {
						t.Fatal("accepted wrong legacy slot")
					}
					_, a, e := service.Check(ctx, chain, k, sig, 850)
					if e != nil || a.Outcome != solreturn.Pending || !a.ScanJson.Valid {
						t.Fatal("checkpoint", e)
					}
					node.gap.Store(true)
					if _, _, e = service.Check(ctx, chain, k, sig, 0); e == nil {
						t.Fatal("accepted incomplete history")
					}
					_, after, e := service.Attempt(ctx, k, sig)
					if e != nil || after.ScanJson != a.ScanJson {
						t.Fatal("lost checkpoint", e)
					}
					decision.Bearer = solreturn.NoFee
					if _, e = service.Retry(ctx, chain, k, sig, decision, f.sponsor, solreturn.Limits{Fee: 10000}); e == nil {
						t.Fatal("replaced across archive gap")
					}
					node.gap.Store(false)
					for i := 0; i < 15 && a.Outcome == solreturn.Pending; i++ {
						_, a, e = f.service.CombinedSolReturns().Check(ctx, chain, k, sig, 0)
						if e != nil {
							t.Fatal(e)
						}
					}
					if a.Outcome != solreturn.ExpiredUnpaid || a.NetworkFee != 0 {
						t.Fatal("incomplete proof", a.Outcome)
					}
				}
				node.expired.Store(false)
				node.block.Store(refundBlock{refundHash(1100), 1100, 850})
				if which == "ordinary" {
					node.fee.Store(5001)
				} else {
					node.fee.Store(11000)
				}
				if _, e := service.Retry(ctx, chain, k, sig, decision, f.sponsor, solreturn.Limits{Fee: 12000}); e == nil {
					t.Fatal("replacement exceeded original cap")
				}
				node.fee.Store(5000)
				// Two reviewers submit the identical original-signature command concurrently.
				results := make(chan error, 2)
				for range 2 {
					go func() {
						_, e := service.Retry(ctx, chain, k, sig, decision, f.sponsor, solreturn.Limits{Fee: 10000})
						results <- e
					}()
				}
				for range 2 {
					if e := <-results; e != nil {
						t.Fatal("retry", e)
					}
				}
				next, old, e := service.Attempt(ctx, k, sig)
				if e != nil || next.PayoutId == r.PayoutId || next.PayoutId != old.ReplacementId || next.FeeHoldId != r.FeeHoldId {
					t.Fatal("duplicate or missing replacement", e)
				}
				if _, e = service.Step(ctx, chain, k); !errors.Is(e, chainsend.ErrOutcomeUnknown) {
					t.Fatal("replacement broadcast", e)
				}
				expected := "0.01"
				balance := "0.99"
				if which == "ordinary" {
					expected = "0.03"
					balance = "0.97"
				}
				for range 2 {
					got, e := service.Step(ctx, chain, k)
					if e != nil || !got.ReturnedAt.Valid || got.ChargedUsd.Decimal.StringFixed(2) != expected {
						t.Fatal("replacement settlement", e)
					}
				}
				if _, e = service.Retry(ctx, chain, k, sig, decision, f.sponsor, solreturn.Limits{Fee: 10000}); e != nil {
					t.Fatal("late command replay", e)
				}
				var ok bool
				if e = f.db.QueryRow(`SELECT balance=? AND held_balance=0 AND (SELECT COUNT(*) FROM solana_payout)=2 AND (SELECT COUNT(*) FROM merchant_payable)=0 FROM user_account WHERE user_id=1 AND kind='usd_balance'`, balance).Scan(&ok); e != nil || !ok || node.submits.Load() != 1 {
					t.Fatal("incorrect fee or duplicate payout", ok, e)
				}
			})
		})
	}
}

// Sign an expired single-transfer refund offline. Its custody, orders and funds
// are fixtures; only the absence proof comes from the real Devnet archive.
func TestCombinedSolRefundArchivedWindow(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_SOL_REFUND_HISTORY") != "1" {
		t.Skip("explicit Devnet archival reads required")
	}
	withMerchantSolFixture(t, false, false, chainassets.SolanaDevnetSOL, "_hist", func(f merchantSolFixture, t *testing.T, _ context.Context, _ int) {
		ctx, cancel := context.WithTimeout(context.Background(), 9*time.Minute)
		defer cancel()
		const start, valid = 531833923, 518860532
		k, r, _, _ := signedRecoveryCase(t, ctx, f, refundBlock{"B4AGNck96c6t2Grp5yU2b8Msqn6yYpzypXX7vF5U99MN", start, valid}, "")
		chain, e := chainassets.New(chainassets.Config{Networks: []chainassets.Endpoint{{Network: chainassets.SolanaDevnet, URL: "https://api.devnet.solana.com"}}, Timeout: 20 * time.Second}, nil)
		if e != nil {
			t.Fatal(e)
		}
		defer chain.Close()
		t.Logf("offline refund %s; start slot %d", r.PayoutSignature.String, start)
		retries := 0
		for {
			_, a, e := f.service.CombinedSolReturns().Check(ctx, chain, k, r.PayoutSignature.String, 0)
			if e != nil {
				if retries < 3 && ctx.Err() == nil && (strings.Contains(e.Error(), "429") || strings.Contains(e.Error(), "timeout")) {
					retries++
					time.Sleep(4 * time.Second)
					continue
				}
				t.Fatal(e)
			}
			var p chainassets.SolExpiryScan
			if e = json.Unmarshal([]byte(a.ScanJson.String), &p); e != nil {
				t.Fatal(e)
			}
			t.Logf("persisted through finalized slot %d, height %d", p.CheckedSlot, p.CheckedHeight)
			if a.Outcome == solreturn.ExpiredUnpaid {
				if !p.Complete() || a.NetworkFee != 0 {
					t.Fatal(a.Outcome, a.NetworkFee)
				}
				return
			}
		}
	})
}
