//go:build integration

package integration

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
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

type solReturnProof struct {
	*chainassets.Service
	transaction chainassets.SolanaEvidence
}

func (s solReturnProof) ReadSolanaEvidence(context.Context, string, string) (chainassets.SolanaEvidence, error) {
	return s.transaction, nil
}

const refundTestHash = "F1VvomZpGxaB9taEwSuT1WwAaqP99RYjQXoEkodmvxhA"

func refundEvidence(t *testing.T, src, dst, sig, memo string, when int64) chainassets.SolanaEvidence {
	t.Helper()
	return solTransferEvidence(t, src, dst, sig, memo, when, 900, 100000)
}

func solTransferEvidence(t *testing.T, src, dst, sig, memo string, when int64, slot, lamports int) chainassets.SolanaEvidence {
	t.Helper()
	key := func(owner string, signer, writable bool) any {
		return map[string]any{"pubkey": owner, "signer": signer, "writable": writable}
	}
	keys := []any{key(src, true, true), key(dst, false, true), key(solanaspl.SystemProgram, false, false)}
	pre, post := []int{4000000, 1000000, 1}, []int{4000000 - 5000 - lamports, 1000000 + lamports, 1}
	ix := []any{map[string]any{"programId": solanaspl.SystemProgram, "parsed": map[string]any{"type": "transfer", "info": map[string]any{"source": src, "destination": dst, "lamports": lamports}}}}
	if memo != "" {
		keys = append(keys, key(solanaspl.MemoProgram, false, false))
		pre = append(pre, 1)
		post = append(post, 1)
		ix = append(ix, map[string]any{"programId": solanaspl.MemoProgram, "parsed": memo})
	}
	msg := map[string]any{"accountKeys": keys, "instructions": ix, "recentBlockhash": refundTestHash}
	raw, e := json.Marshal(map[string]any{"slot": slot, "version": "legacy", "blockTime": when, "meta": map[string]any{"err": nil, "fee": 5000, "preBalances": pre, "postBalances": post}, "transaction": map[string]any{"signatures": []string{sig}, "message": msg}})
	if e != nil {
		t.Fatal(e)
	}
	return chainassets.SolanaEvidence{Transaction: raw, Status: json.RawMessage(`{"context":{"slot":910},"value":[{"slot":` + strconv.Itoa(slot) + `,"err":null,"confirmationStatus":"finalized"}]}`)}
}

type refundBlock struct {
	hash        string
	slot, valid int64
}
type refundNetwork struct {
	url                     string
	principal               atomic.Int64
	fee, submits            atomic.Int64
	gap, expired            atomic.Bool
	missingATA, restoredATA atomic.Bool
	funding                 atomic.Int64
	block                   atomic.Value // refundBlock
	failedSig               atomic.Value // signature of the observed failed transaction
}

func refundRPC(t *testing.T, q chainassets.DepositPreview) (*chainassets.Service, *refundNetwork) {
	t.Helper()
	mint, token := chainassets.SolanaTokenMint(q.AssetID)
	node := new(refundNetwork)
	node.principal.Store(100000)
	node.block.Store(refundBlock{refundTestHash, 850, 500})
	node.failedSig.Store("")
	var signed atomic.Value
	node.fee.Store(10000)
	node.funding.Store(890880)
	signed.Store("")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string
			Params []json.RawMessage
		}
		if e := json.NewDecoder(r.Body).Decode(&req); e != nil {
			t.Error(e)
			return
		}
		var result any
		switch req.Method {
		case "getGenesisHash":
			result = "EtWTRABZaYq6iMfeYKouRu166VU2xqa1wcaWoxPkrZBG"
		case "getLatestBlockhash":
			b := node.block.Load().(refundBlock)
			result = map[string]any{"context": map[string]int64{"slot": b.slot}, "value": chainassets.SolanaBlock{Blockhash: b.hash, LastValidBlockHeight: b.valid}}
		case "getBlockHeight":
			if node.expired.Load() {
				result = 600
			} else {
				result = 400
			}
		case "getFeeForMessage":
			result = map[string]any{"context": map[string]int{"slot": 850}, "value": node.fee.Load()}
		case "getMultipleAccounts":
			var opts struct{ Encoding string }
			json.Unmarshal(req.Params[1], &opts)
			if opts.Encoding == "jsonParsed" && token {
				account := func(owner string) any {
					return map[string]any{"owner": solanaspl.Program, "data": map[string]any{"parsed": map[string]any{"type": "account", "info": map[string]any{"owner": owner, "mint": mint, "state": "initialized", "tokenAmount": map[string]any{"amount": "1000000", "decimals": 6}}}}}
				}
				dest := account(q.WalletAddress)
				if node.missingATA.Load() {
					dest = nil
				}
				result = map[string]any{"context": map[string]int{"slot": 850}, "value": []any{account(q.FeePayer), dest}}
				break
			}
			a := map[string]any{"owner": solanaspl.SystemProgram, "lamports": 1000000000, "executable": false, "space": 0}
			result = map[string]any{"context": map[string]int{"slot": 850}, "value": []any{a, a}}
		case "getMinimumBalanceForRentExemption":
			result = node.funding.Load()
		case "sendTransaction":
			var data string
			if e := json.Unmarshal(req.Params[0], &data); e != nil {
				t.Error(e)
				return
			}
			wire, e := base64.StdEncoding.DecodeString(data)
			pk, _ := base58.Decode(q.FeePayer)
			if e != nil || len(wire) < 66 || !ed25519.Verify(pk, wire[65:], wire[1:65]) {
				t.Error("invalid outgoing signature")
				return
			}
			signed.Store(base58.Encode(wire[1:65]))
			node.submits.Add(1)
			http.Error(w, "lost acknowledgement", http.StatusBadGateway)
			return
		case "getTransaction", "getSignatureStatuses":
			var signature string
			if req.Method == "getTransaction" {
				json.Unmarshal(req.Params[0], &signature)
			} else {
				var ids []string
				json.Unmarshal(req.Params[0], &ids)
				if len(ids) > 0 {
					signature = ids[0]
				}
			}
			failed := signature != "" && signature == node.failedSig.Load().(string)
			if signature != "" && (failed || signature == signed.Load().(string)) {
				if token {
					transfer, e := solanaspl.New(q.FeePayer, q.WalletAddress, mint, strconv.FormatInt(node.principal.Load(), 10), node.missingATA.Load())
					if e != nil {
						t.Error(e)
						return
					}
					funding := int64(0)
					if transfer.CreateATA && !node.restoredATA.Load() && !failed {
						funding = node.funding.Load()
					}
					proof := refundTokenEvidence(transfer, signature, "", node.block.Load().(refundBlock).hash, time.Now().Unix(), funding, failed)
					if req.Method == "getTransaction" {
						result = proof.Transaction
					} else {
						result = proof.Status
					}
					break
				}
				proof := refundEvidence(t, q.FeePayer, q.WalletAddress, signature, "", time.Now().Unix())
				var tx map[string]any
				json.Unmarshal(proof.Transaction, &tx)
				msg := tx["transaction"].(map[string]any)["message"].(map[string]any)
				amount := node.principal.Load()
				msg["instructions"].([]any)[0].(map[string]any)["parsed"].(map[string]any)["info"].(map[string]any)["lamports"] = amount
				tx["meta"].(map[string]any)["postBalances"] = []int64{3995000 - amount, 1000000 + amount, 1}
				if !failed {
					msg["recentBlockhash"] = node.block.Load().(refundBlock).hash
				}
				if failed {
					meta := tx["meta"].(map[string]any)
					meta["err"] = "AccountNotFound"
					meta["postBalances"] = []int{3995000, 1000000, 1}
					proof.Status = json.RawMessage(`{"context":{"slot":910},"value":[{"slot":900,"err":"AccountNotFound","confirmationStatus":"finalized"}]}`)
				}
				proof.Transaction, _ = json.Marshal(tx)
				if req.Method == "getTransaction" {
					result = proof.Transaction
				} else {
					result = proof.Status
				}
			} else if req.Method == "getSignatureStatuses" {
				result = json.RawMessage(`{"context":{"slot":850},"value":[null]}`)
			}
		default:
			var e error
			result, e = refundArchive(req.Method, req.Params, node.gap.Load())
			if e != nil {
				t.Error(e)
				return
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result})
	}))
	t.Cleanup(server.Close)
	node.url = server.URL
	now := time.Now().Unix()
	config := chainassets.Config{Networks: []chainassets.Endpoint{{Network: chainassets.SolanaDevnet, URL: server.URL}}, Timeout: 5 * time.Second, DepositQuotes: &chainassets.DepositQuoteConfig{Version: "return-rate", AsOf: now - 20, ValidUntil: now + 300, SolanaSOL: &chainassets.SolanaDepositFeeConfig{Recipient: q.Recipient, FeePayer: q.FeePayer}, SolanaSOLReviewAfter: time.Minute, Assets: []chainassets.DepositQuoteRate{{AssetID: chainassets.SolanaDevnetSOL, USDPerCoin: "3000", EstimatedGas: "0"}}}}
	if q.AssetID == chainassets.SolanaDevnetUSDC {
		config.DepositQuotes.SolanaUSDC = config.DepositQuotes.SolanaSOL
		config.DepositQuotes.SolanaUSDCReviewAfter = time.Minute
		config.DepositQuotes.Assets = append(config.DepositQuotes.Assets, chainassets.DepositQuoteRate{AssetID: q.AssetID, USDPerCoin: "0.97", EstimatedGas: "0"})
	}
	if q.AssetID == merchantTestUSDT {
		config.Networks[0].TestUSDTContract = mint
		config.DepositQuotes.SolanaTestUSDT = config.DepositQuotes.SolanaSOL
		config.DepositQuotes.SolanaTestUSDTReviewAfter = time.Minute
		config.DepositQuotes.Assets = append(config.DepositQuotes.Assets, chainassets.DepositQuoteRate{AssetID: q.AssetID, USDPerCoin: "0.98", EstimatedGas: "0"})
	}
	svc, e := chainassets.New(config, wdTestLimiter{})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { svc.Close() })
	return svc, node
}

func TestCombinedSolLateReturn(t *testing.T) {
	withMerchantSolFixture(t, false, false, chainassets.SolanaDevnetSOL, "_refund", func(f merchantSolFixture, t *testing.T, ctx context.Context, _ int) {
		q := f.releaseCombined(t, ctx)
		conn := sqlx.NewSqlConnFromDB(f.db)
		returns := f.service.CombinedSolReturns()
		actor := user.Actor{UserID: 1, AuthVersion: 1}
		memo := "dexwallet:merchant:" + q.MerchantOrderIdx + ":" + q.QuoteIdx
		future := time.Now().Add(time.Second).Unix()
		record := func(label, src, ref string, when int64) solreturn.Key {
			t.Helper()
			sig := base58.Encode(ed25519.Sign(f.payer, []byte(label)))
			proof := refundEvidence(t, src, q.Recipient, sig, ref, when)
			receipts := chainreceipt.New(conn, f.tx, solReturnProof{f.chain, proof})
			for i := 0; i < 2; i++ {
				row, err := receipts.Record(ctx, chainreceipt.Request{Network: chainassets.SolanaDevnet, AssetID: q.AssetID, Recipient: q.Recipient, Atoms: "100000", Signature: sig})
				if err != nil || (i > 0 && !row.Reused) {
					t.Fatal("record", err)
				}
			}
			return solreturn.Key{Signature: sig}
		}
		for _, tc := range []struct {
			name, source, ref, eligibility string
			when                           int64
		}{
			{"unrelated origin", q.FeePayer, memo, bm.CombinedReturnSourceReview, future},
			{"before release", q.WalletAddress, memo, bm.CombinedReturnTimingReview, time.Now().Add(-time.Minute).Unix()},
			{"other quote", q.WalletAddress, strings.Replace(memo, q.QuoteIdx, strings.Repeat("f", 32), 1), "", future},
		} {
			key := record(tc.name, tc.source, tc.ref, tc.when)
			row, e := returns.Find(ctx, key)
			if tc.eligibility == "" {
				if e == nil {
					t.Fatal("unrelated return attached")
				}
				continue
			}
			if e != nil || row.Eligibility != tc.eligibility {
				t.Fatal(tc.name, e, row.Eligibility)
			}
			if _, e = returns.Review(ctx, key, bm.CombinedReturnPlatform, "operator", "test"); e == nil {
				t.Fatal("approved unresolved receipt")
			}
		}
		// Discover the shared collector directly from the block. No ordinary receive request exists.
		signature := base58.Encode(ed25519.Sign(f.payer, []byte("late receipt")))
		key := solreturn.Key{Signature: signature}
		proof := refundEvidence(t, q.WalletAddress, q.Recipient, signature, memo, future)
		f.scanReturn(t, ctx, q, signature, proof, future)
		// Backfilling the same finalized event preserves its original case.
		record("late receipt", q.WalletAddress, memo, future)
		changed := refundEvidence(t, q.WalletAddress, q.Recipient, signature, memo, future+3)
		contradicted := chainreceipt.New(conn, f.tx, solReturnProof{f.chain, changed})
		if _, e := contradicted.Record(ctx, chainreceipt.Request{Network: chainassets.SolanaDevnet, AssetID: q.AssetID, Recipient: q.Recipient, Atoms: "100000", Signature: signature}); !errors.Is(e, chainreceipt.ErrConflict) {
			t.Fatal("replayed receipt changed original timing", e)
		}
		chain, node := refundRPC(t, q)
		fee, submits := &node.fee, &node.submits
		if row, e := returns.List(ctx, 2, combinedTestToken); e != nil || len(row) != 0 {
			t.Fatal("payer isolation", len(row), e)
		}
		if row, e := returns.List(ctx, 1, combinedTestToken); e != nil || len(row) != 3 {
			t.Fatal("replay or receipt missing", len(row), e)
		}
		attr := chainreceipt.NewAttribution(conn, f.chain.Catalog())
		if _, e := attr.Match(ctx, chainreceipt.EventKey{Network: chainassets.SolanaDevnet, Signature: key.Signature, Kind: chainreceipt.SolanaInstruction}); !errors.Is(e, chainreceipt.ErrReceiveConflict) {
			t.Fatal("generic receipt claim", e)
		}
		if _, e := returns.Sign(ctx, chain, key, f.sponsor, solreturn.Limits{Fee: 10000}); e == nil {
			t.Fatal("signed before review")
		}
		if _, e := returns.Review(ctx, key, bm.CombinedReturnPayer, "operator", "Wallet initiated an independent second transfer"); e != nil {
			t.Fatal(e)
		}
		if _, e := returns.Sign(ctx, chain, key, f.sponsor, solreturn.Limits{Fee: 10000}); e == nil {
			t.Fatal("reused old order fee consent")
		}
		if _, e := returns.Quote(ctx, chain, user.Actor{UserID: 2}, combinedTestToken, key); e == nil {
			t.Fatal("cross-user quote")
		}
		r, e := returns.Quote(ctx, chain, actor, combinedTestToken, key)
		if e != nil || r.FeeCapUsd.Decimal.StringFixed(2) != "0.03" {
			t.Fatal("return quote", r.FeeCapUsd, e)
		}
		if _, e = returns.Authorize(ctx, f.users, actor, combinedTestToken, key, r.FeeQuoteIdx.String, "0.04", "", ""); e == nil {
			t.Fatal("altered fee cap")
		}
		authorize := func() error {
			_, e := returns.Authorize(ctx, f.users, actor, combinedTestToken, key, r.FeeQuoteIdx.String, "0.03", "", "")
			return e
		}
		for range 2 {
			if e = authorize(); e != nil {
				t.Fatal("consent", e)
			}
		}
		fee.Store(20000)
		if _, e = returns.Sign(ctx, chain, key, f.sponsor, solreturn.Limits{Fee: 20000}); e == nil {
			t.Fatal("over-budget signing")
		}
		fee.Store(5000)
		mustExec(t, f.db, "UPDATE user_account SET balance=0.02 WHERE user_id=1 AND kind='usd_balance'")
		if _, e = returns.Sign(ctx, chain, key, f.sponsor, solreturn.Limits{Fee: 10000}); e == nil {
			t.Fatal("signed without funds")
		}
		mustExec(t, f.db, "UPDATE user_account SET balance=1.00 WHERE user_id=1 AND kind='usd_balance'")
		r, e = returns.Sign(ctx, chain, key, f.sponsor, solreturn.Limits{Fee: 10000})
		if e != nil || !r.FeeHoldId.Valid {
			t.Fatal("sign", e)
		}
		signed := r.PayoutId
		if r, e = returns.Sign(ctx, chain, key, f.sponsor, solreturn.Limits{Fee: 10000}); e != nil || r.PayoutId != signed {
			t.Fatal("repeat sign", e)
		}
		if _, e = returns.Step(ctx, chain, key); !errors.Is(e, chainsend.ErrOutcomeUnknown) {
			t.Fatal("lost acknowledgement", e)
		}
		for range 2 {
			recovered := solreturn.New(conn, f.tx, f.ledger)
			r, e = recovered.Step(ctx, chain, key)
			if e != nil || !r.ReturnedAt.Valid || r.ChargedUsd.Decimal.StringFixed(2) != "0.01" || r.PaidFeeLamports.Int64 != 5000 || r.PayoutId != signed {
				t.Fatal("settlement", r.ChargedUsd, e)
			}
		}
		var ok bool
		if e = f.db.QueryRow(`SELECT balance=0.99 AND held_balance=0 AND
   (SELECT COUNT(*) FROM merchant_payable)=0 AND (SELECT COUNT(*) FROM solana_payout)=1 AND
   (SELECT state FROM merchant_order WHERE id=1)='open' AND
   (SELECT COUNT(*) FROM event_outbox WHERE kind='merchant.sol_paid')=0 FROM user_account WHERE user_id=1 AND kind='usd_balance'`).Scan(&ok); e != nil || !ok || submits.Load() != 1 {
			t.Fatal("refund affected original order or duplicated", ok, submits.Load(), e)
		}
	})
}

func (f merchantSolFixture) scanReturn(t *testing.T, ctx context.Context, q chainassets.DepositPreview, signature string, proof chainassets.SolanaEvidence, future int64) {
	t.Helper()
	conn := sqlx.NewSqlConnFromDB(f.db)
	history := &solHistoryFake{receiptSource: &receiptSource{catalog: f.chain.Catalog(), proof: proof}}
	var balances []any
	wallet := q.Recipient
	if _, token := chainassets.SolanaTokenMint(q.AssetID); token {
		wallet = q.WalletAddress
		balances = []any{map[string]any{"owner": q.Recipient, "programId": solanaspl.Program}}
	} else {
		balances = []any{}
	}
	blockHash := base58.Encode(ed25519.PublicKey(f.sponsor[32:]))
	summary := map[string]any{"parentSlot": 899, "previousBlockhash": refundTestHash, "blockhash": blockHash, "blockTime": future, "transactions": []any{map[string]any{
		"version": "legacy", "meta": map[string]any{"err": nil, "postTokenBalances": balances}, "transaction": map[string]any{"signatures": []string{signature}, "accountKeys": []any{map[string]any{"pubkey": wallet}}}}}}
	raw, e := json.Marshal(summary)
	if e != nil {
		t.Fatal(e)
	}
	history.blocks = []historicalSolBlock{{Slot: 900, Block: raw}}
	mustExec(t, f.db, "INSERT INTO solana_receive_cursor(id,last_slot,last_hash) VALUES(1,899,?)", refundTestHash)
	listener := chainreceipt.NewSolanaListener(f.db, history, chainreceipt.New(conn, f.tx, history), chainreceipt.NewAttribution(conn, f.chain.Catalog()))
	if _, e = listener.Scan(ctx, 899); e != nil {
		t.Fatal("collector discovery", e)
	}
	if processed, e := listener.Process(ctx, time.Second); e != nil || !processed {
		t.Fatal("shared collector receipt", e)
	}
	if another, e := listener.Process(ctx, time.Second); e != nil || another {
		t.Fatal("queued twice", e)
	}
}
