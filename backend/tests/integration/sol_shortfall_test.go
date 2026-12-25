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
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	transferlogic "github.com/0xabcd-k/DexWallet/backend/logic/transfer"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	usermodel "github.com/0xabcd-k/DexWallet/backend/model/user"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/mr-tron/base58"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type shortfallNode struct {
	solReturnProof
	sponsor, asset string
	wire           []byte
	broadcasts     int
	result         chainassets.SolDepositObservation
}

func (n *shortfallNode) PriceSolShortfall(context.Context, int64, chainassets.SolShortfallTransfer) (chainassets.SolShortfallPrice, error) {
	rate := ""
	if n.asset != chainassets.SolanaDevnetSOL {
		rate = "1.012"
	}
	return chainassets.SolShortfallPrice{TokenUSD: rate, Sponsor: n.sponsor, Blockhash: refundTestHash, SOLUSD: "1250", Fee: 10000, ValidUntil: time.Now().Unix() + 60}, nil
}
func (n *shortfallNode) CheckSolShortfall(_ context.Context, _ []byte, payment chainassets.SolShortfallTransfer, sponsor string, fee int64) error {
	if sponsor != n.sponsor || payment.AssetID != n.asset || payment.Atoms != 1000000 || fee != 10000 {
		return errors.New("wrong payment")
	}
	return nil
}
func (n *shortfallNode) SubmitSolDeposit(_ context.Context, wire []byte) error {
	n.broadcasts++
	n.wire = wire
	return errors.New("lost response")
}
func (n *shortfallNode) ObserveSolShortfall(_ context.Context, wire []byte, payment chainassets.SolShortfallTransfer, fee int64) (chainassets.SolDepositObservation, error) {
	if string(wire) != string(n.wire) || payment.AssetID != n.asset || payment.Atoms != 1000000 || fee != 10000 {
		return chainassets.SolDepositObservation{}, errors.New("changed wire")
	}
	return n.result, nil
}
func (n *shortfallNode) delivery(t *testing.T, wallet, collector string, when int64) {
	t.Helper()
	sig := base58.Encode(n.wire[1:65])
	proof := solTransferEvidence(t, wallet, collector, sig, string(n.wire[len(n.wire)-73:]), when, 903, 1000000)
	token := n.asset != chainassets.SolanaDevnetSOL
	if token {
		mint, _ := chainassets.SolanaTokenMint(n.asset)
		transfer, e := solanaspl.New(wallet, collector, mint, "1000000", false)
		if e != nil {
			t.Fatal(e)
		}
		proof = tokenTransferEvidence(transfer, sig, string(n.wire[len(n.wire)-73:]), refundTestHash, when, 0, false, 903)
	}
	var tx map[string]any
	if err := json.Unmarshal(proof.Transaction, &tx); err != nil {
		t.Fatal(err)
	}
	meta := tx["meta"].(map[string]any)
	meta["fee"], meta["preBalances"], meta["postBalances"] = 10000, []int{2000000, 4000000, 1000000, 1, 1}, []int{1990000, 3000000, 2000000, 1, 1}
	if token {
		meta["preBalances"] = []int{2000000, 0, 890880, 890880, 1, 1, 1}
		meta["postBalances"] = []int{1990000, 0, 890880, 890880, 1, 1, 1}
		for _, name := range []string{"preTokenBalances", "postTokenBalances"} {
			for i, bal := range meta[name].([]any) {
				bal.(map[string]any)["accountIndex"] = 2 + i
			}
		}
	}
	transaction := tx["transaction"].(map[string]any)
	transaction["signatures"] = []string{sig, base58.Encode(n.wire[65:129])}
	msg := transaction["message"].(map[string]any)
	msg["accountKeys"] = append([]any{map[string]any{"pubkey": n.sponsor, "signer": true, "writable": true}}, msg["accountKeys"].([]any)...)
	if token {
		msg["accountKeys"].([]any)[1].(map[string]any)["writable"] = false
	}
	raw, err := json.Marshal(tx)
	if err != nil {
		t.Fatal(err)
	}
	proof.Transaction = raw
	n.transaction = proof
	n.result = chainassets.SolDepositObservation{Seen: true, Finalized: true, Slot: 903, Fee: 10000}
}
func TestSolShortfall(t *testing.T) {
	for _, tc := range []struct{ name, asset, mode string }{
		{"refund", chainassets.SolanaDevnetSOL, "refund"},
		{"retry", chainassets.SolanaDevnetSOL, "retry"}, {"late", chainassets.SolanaDevnetSOL, "late"}, {"platform", chainassets.SolanaDevnetSOL, "platform"}, {"competing", chainassets.SolanaDevnetSOL, "competing"},
		{"usdc_retry", chainassets.SolanaDevnetUSDC, "retry"}, {"usdc_late", chainassets.SolanaDevnetUSDC, "late"},
		{"usdt_retry", merchantTestUSDT, "retry"}, {"usdt_platform", merchantTestUSDT, "platform"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mode, asset := tc.mode, tc.asset
			mint, token := chainassets.SolanaTokenMint(asset)
			name := "short_" + tc.name
			ctx, db, ledger, s, preview := settlementTreasuryFixture(t, name, false, settlementTreasury, asset)
			limit, firstAmount, total, liability := "1.25", 2000000, "3000000", "0.003"
			if token {
				limit, firstAmount, total, liability = "1.02", 700001, "1700001", "1.700001"
			}
			mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer')")
			admin := reviewAdmin(t, db, s, testRun.Name("redis", name))
			actor := user.Actor{UserID: 1, AuthVersion: 1}
			idx, e := s.Idx(bo.Product, 1)
			if e != nil {
				t.Fatal(e)
			}
			preview.UserIdx = s.UserIdx
			pub, key, _ := ed25519.GenerateKey(nil)
			recipient, _, _ := ed25519.GenerateKey(nil)
			treasury, sk, _ := ed25519.GenerateKey(nil)
			wallet, collector := base58.Encode(pub), base58.Encode(recipient)
			sign := func(b []byte) string { return base58.Encode(ed25519.Sign(key, b)) }
			chain, _ := refundRPC(t, chainassets.DepositPreview{AssetID: asset, WalletAddress: wallet, FeePayer: base58.Encode(treasury), Recipient: collector})
			node := &shortfallNode{asset: asset, solReturnProof: solReturnProof{Service: chain}, sponsor: base58.Encode(treasury)}
			conn := sqlx.NewSqlConnFromDB(db)
			checkUsed := func(want string) {
				t.Helper()
				u, err := usermodel.NewUserModel(conn).FindOne(ctx, actor.UserID)
				if err != nil {
					t.Fatal(err)
				}
				policy, _, err := transferlogic.ReadPolicy(ctx, conn, u)
				if err != nil || policy.Used.StringFixed(2) != want {
					t.Fatal("unexpected shortfall usage", want, policy, err)
				}
			}
			record := func(slot, n int) chainreceipt.Receipt {
				sig := sign([]byte(strconv.Itoa(slot)))
				proof := solReturnProof{chain, solTransferEvidence(t, wallet, collector, sig, "", time.Now().Unix()-1, slot, n)}
				instruction := 0
				if token {
					tr, e := solanaspl.New(wallet, collector, mint, strconv.Itoa(n), true)
					if e != nil {
						t.Fatal(e)
					}
					proof.transaction = tokenTransferEvidence(tr, sig, "", refundTestHash, time.Now().Unix()-1, 890880, false, slot)
					instruction = tr.TransferIndex()
				}
				stored, e := chainreceipt.New(conn, transaction.New(db), proof).Record(ctx, chainreceipt.Request{Network: chainassets.SolanaDevnet, AssetID: asset, Instruction: instruction, Recipient: collector, Signature: sig, Atoms: strconv.Itoa(n)})
				if e != nil {
					t.Fatal(e)
				}
				return stored.Receipt
			}
			first := record(900, firstAmount)
			a, q, _ := collectionSetup(db, first)
			q.Purpose, q.BeneficiaryID, q.Atoms = chainreceipt.ReceiveMerchantPayment, 1, total
			if e = a.Register(ctx, q.Network, q.Recipient, chainreceipt.SingleUseAddress); e != nil {
				t.Fatal(e)
			}
			if _, e = a.Open(ctx, q); e != nil {
				t.Fatal(e)
			}
			mustExec(t, db, "UPDATE chain_receive_request SET opens_at=1")
			rows, _, _, e := s.AdminExceptions(ctx, admin, bo.ExceptionReceipts, 1, false)
			if e != nil || len(rows) != 1 || !rows[0].CanReviewShortfall {
				t.Fatal("eligibility", rows, e)
			}
			in := bo.ReceiptMatch{EventIdx: rows[0].Idx, RequestIdx: rows[0].RequestIdx, Signature: rows[0].Signature, Reason: "verified original payment"}
			refund := in
			refund.ReturnKind = bo.IssueUnder
			assertRefundBlocked := func() {
				t.Helper()
				if s.ReviewSurplus(ctx, admin, refund, "", bo.SurplusPayer) == nil {
					t.Fatal("pending shortfall permitted a refund")
				}
				items, _, _, err := s.AdminExceptions(ctx, admin, bo.ExceptionReceipts, 1, false)
				if err != nil || len(items) != 1 || items[0].CanReviewReturn {
					t.Fatal("pending shortfall offered a refund", err, items)
				}
			}
			fault := bo.SurplusPayer
			if mode == "platform" {
				fault = bo.SurplusPlatform
			}
			if e = s.ReviewSolShortfall(ctx, admin, in, "", "", fault); e != nil {
				t.Fatal("review", e)
			}
			if s.ReviewSolShortfall(ctx, admin, in, "", "", fault) == nil {
				t.Fatal("second simultaneous attempt")
			}
			read := bo.ShortfallAccess{Wallet: wallet, Until: time.Now().Unix() + 240}
			if token {
				read.AssetID = asset
			}
			read.Signature = sign([]byte(bo.ShortfallInquiry(idx, wallet, read.AssetID, read.Until)))
			if token {
				wrong := read
				wrong.AssetID = ""
				if _, _, err := s.ListSolShortfalls(ctx, actor, wrong, 1); err == nil {
					t.Fatal("token inquiry reused for SOL")
				}
			}
			get := func() bo.Shortfall {
				t.Helper()
				rows, more, e := s.ListSolShortfalls(ctx, actor, read, 1)
				if e != nil || more || len(rows) != 1 || (!token && rows[0].DueLamports != "1000000") || token && (rows[0].Mint != mint || rows[0].DueAtoms != "1000000" || rows[0].FirstInstruction != 1 || rows[0].DueLamports != "") {
					t.Fatal("missing shortfall", e, rows)
				}
				return rows[0]
			}
			attempt := get().AttemptIdx
			estimate, e := preview.QuoteSolShortfall(ctx, node, actor, read, attempt)
			if asset == merchantTestUSDT {
				if e == nil {
					t.Fatal("retired mint allowed new quotes")
				}
			} else if e != nil || estimate.ExecutionEnabled {
				t.Fatal("preview", e)
			}
			exec := bo.NewDevnetSolShortfalls(db)
			approve := func() bo.Shortfall {
				t.Helper()
				v, e := s.QuoteSolShortfall(ctx, node, actor, read, attempt)
				if e != nil || !v.ExecutionEnabled || v.FeeUSD != "0.01" && fault == bo.SurplusPayer || v.FeeUSD != "0.00" && fault == bo.SurplusPlatform {
					t.Fatal("price", e, v)
				}
				msg, e := v.Message()
				if e != nil {
					t.Fatal(e)
				}
				if _, e = s.AuthorizeSolShortfall(ctx, actor, attempt, read.Signature); e == nil {
					t.Fatal("inquiry accepted")
				}
				if _, e = preview.AuthorizeSolShortfall(ctx, actor, attempt, sign(msg)); e == nil {
					t.Fatal("disabled authorization")
				}
				if node.broadcasts == 0 && fault == bo.SurplusPayer {
					if _, e = s.AuthorizeSolShortfall(ctx, actor, attempt, sign(msg)); e == nil {
						t.Fatal("missing USD accepted")
					}
					if _, e = ledger.post(funding(1, 1, "1.00")); e != nil {
						t.Fatal(e)
					}
				}
				if mode == "refund" {
					if e = s.ReviewSurplus(ctx, admin, refund, "", fault); e != nil {
						t.Fatal("refund instead of unsigned shortfall", e)
					}
					if _, e = s.AuthorizeSolShortfall(ctx, actor, attempt, sign(msg)); e == nil || get().State != bo.ShortfallExpired {
						t.Fatal("old shortfall signature accepted")
					}
					if s.ReviewSolShortfall(ctx, admin, in, attempt, "", fault) == nil {
						t.Fatal("reopened shortfall on refund")
					}
					items, _, _, err := s.AdminExceptions(ctx, admin, bo.ExceptionReceipts, 1, false)
					if err != nil || len(items) != 1 || items[0].CanPrepareSupplement || items[0].CanReviewShortfall || items[0].ReturnState != bo.SurplusReady {
						t.Fatal("refunded receipt still eligible for supplement", err, items)
					}
					second := record(901, 1000000)
					items, _, _, err = s.AdminExceptions(ctx, admin, bo.ExceptionReceipts, 1, false)
					if err != nil || len(items) != 2 {
						t.Fatal("second receipt", err, items)
					}
					for _, item := range items {
						if item.Signature == second.Transaction.Signature &&
							(s.PrepareSolSupplement(ctx, admin, in, item.Idx) == nil ||
								s.PrepareSolSupplement(ctx, admin, bo.ReceiptMatch{RequestIdx: in.RequestIdx, EventIdx: item.Idx, Signature: item.Signature, Reason: in.Reason}, in.EventIdx) == nil) {
							t.Fatal("refunded receipt paired with another payment")
						}
					}
					checkUsed("0.00")
					return v
				}
				for range 2 {
					accepted, e := s.AuthorizeSolShortfall(ctx, actor, attempt, sign(msg))
					if e != nil || accepted.State != bo.ShortfallAuthorized {
						t.Fatal("approval", e)
					}
				}
				checkUsed(limit)
				return v
			}
			v := approve()
			if mode == "refund" {
				return
			}
			assertRefundBlocked()
			if mode == "competing" {
				record(901, 1000000)
				state, err := exec.Step(ctx, node, attempt, sk, 10000)
				if err != nil || state != bo.ShortfallExpired || node.broadcasts != 0 {
					t.Fatal("call did not stop for an existing receipt", state, err)
				}
				var count int
				if err = db.QueryRow("SELECT COUNT(*) FROM account_hold WHERE status='held'").Scan(&count); err != nil || count != 0 || get().ChargedUSD != "0.00" {
					t.Fatal("unsubmitted fee not released", err, count)
				}
				checkUsed("0.00")
				return
			}
			submit := func() {
				t.Helper()
				count := node.broadcasts
				if _, e := exec.Step(ctx, node, attempt, sk, 9999); e == nil {
					t.Fatal("operator fee ceiling")
				}
				if state, e := exec.Step(ctx, node, attempt, sk, 10000); !errors.Is(e, chainsend.ErrOutcomeUnknown) || state != bo.ShortfallSubmitted {
					t.Fatal("lost acknowledgement", state, e)
				}
				node.result = chainassets.SolDepositObservation{}
				if _, e := exec.Step(ctx, node, attempt, nil, 0); !errors.Is(e, chainreceipt.ErrUnconfirmed) || node.broadcasts != count+1 {
					t.Fatal("duplicate submission", e)
				}
			}
			submit()
			assertRefundBlocked()
			if mode == "retry" {
				node.result = chainassets.SolDepositObservation{Seen: true, Finalized: true, Failed: true, Slot: 902, Fee: 10000}
				if state, e := exec.Step(ctx, node, attempt, nil, 0); e != nil || state != bo.ShortfallFeeReview {
					t.Fatal(state, e)
				}
				checkUsed("0.00")
				assertRefundBlocked()
				tx := get().TxSignature
				if e = s.ReviewSolShortfall(ctx, admin, in, attempt, "wrong", fault); e == nil {
					t.Fatal("wrong failure signature")
				}
				if e = s.ReviewSolShortfall(ctx, admin, in, attempt, tx, fault); e != nil {
					t.Fatal("failure fee", e)
				}
				if s.ReviewSolShortfall(ctx, admin, in, attempt, tx, fault) == nil {
					t.Fatal("failure decision replayed as retry")
				}
				if e = s.ReviewSolShortfall(ctx, admin, in, attempt, "", fault); e != nil {
					t.Fatal("retry", e)
				}
				old, _ := v.Message()
				attempt = get().AttemptIdx
				v = approve()
				fresh, _ := v.Message()
				if v.PriorUSD != "0.01" || string(old) == string(fresh) {
					t.Fatal("lost previous fee or replayed consent")
				}
				submit()
			}
			when := time.Now().Unix()
			want := chainreceipt.ShortfallApplied
			if mode == "late" {
				when = q.ExpiresAt
				want = bo.ShortfallUnapplied
			}
			node.delivery(t, wallet, collector, when)
			if token {
				node.result.Funding = 1
				if _, err := exec.Step(ctx, node, attempt, nil, 0); !errors.Is(err, chainreceipt.ErrReceiveMismatch) {
					t.Fatal("unexpected storage", err)
				}
				node.result.Funding = 0
			}
			for range 2 {
				state, err := exec.Step(ctx, node, attempt, nil, 0)
				if err != nil || state != want {
					t.Fatal("delivery", state, err)
				}
			}
			after, err := a.Find(ctx, q.Key)
			if err != nil {
				t.Fatal(err)
			}
			bal, err := chainreceipt.PendingLiabilities(ctx, conn)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "late" {
				if after.Event != nil || len(bal) != 1 || bal[0].Quantity != liability {
					t.Fatal("late applied", after, bal)
				}
			} else if after.Event == nil || after.Supplement == nil || after.Supplement.Signature != get().TxSignature || len(bal) != 0 {
				t.Fatal("wrong pair", after, bal)
			}
			var count int
			if err = db.QueryRow("SELECT COUNT(*) FROM account_hold WHERE status='held'").Scan(&count); err != nil || count != 0 {
				t.Fatal("remaining hold", err, count)
			}
			checkUsed(limit)
			if get().ChargedUSD != v.FeeUSD {
				t.Fatal("wrong realized fee")
			}
		})
	}
}
