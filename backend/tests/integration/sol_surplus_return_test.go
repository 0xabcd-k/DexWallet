//go:build integration

package integration

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"testing"
	"time"

	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/mr-tron/base58"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func prepareSurplusReview(t *testing.T, ctx context.Context, db *sql.DB, s *bo.Service, actor bo.Actor, receipt chainreceipt.Receipt, principal string) bo.ReceiptMatch {
	t.Helper()
	a, q, _ := collectionSetup(db, receipt)
	q.Atoms, q.Purpose = principal, chainreceipt.ReceiveMerchantPayment
	if err := a.Register(ctx, q.Network, q.Recipient, chainreceipt.SingleUseAddress); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Open(ctx, q); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, "UPDATE chain_receive_request SET opens_at=1 WHERE request_key=?", q.Key)
	rows, _, _, err := s.AdminExceptions(ctx, actor, bo.ExceptionReceipts, 1, false)
	if err != nil || len(rows) != 1 || !rows[0].CanAllocate {
		t.Fatal(rows, err)
	}
	r := rows[0]
	cmd := bo.ReceiptMatch{EventIdx: r.Idx, RequestIdx: r.RequestIdx, Signature: r.Signature, Reason: "original wallet and amount verified"}
	if err = s.AllocateReceipt(ctx, actor, cmd); err != nil {
		t.Fatal(err)
	}
	return cmd
}

func prepareWholeReturn(t *testing.T, ctx context.Context, db *sql.DB, s *bo.Service, actor bo.Actor, receipt chainreceipt.Receipt,
	kind, quantity string, when int64, firstSignature string, firstProof solReturnProof) (bo.ReceiptMatch, func()) {
	t.Helper()
	return prepareWholeReceipt(t, ctx, db, s, actor, receipt, kind, quantity, when, "", func() chainreceipt.EventKey {
		conn := sqlx.NewSqlConnFromDB(db)
		tx, ev := receipt.Transaction, receipt.Event
		if _, err := chainreceipt.New(conn, transaction.New(db), firstProof).Record(ctx, chainreceipt.Request{Network: tx.Network, Signature: firstSignature, Instruction: ev.Instruction, AssetID: ev.AssetID, Recipient: ev.RecipientOwner, Atoms: ev.Atoms}); err != nil {
			t.Fatal(err)
		}
		return chainreceipt.EventKey{Network: tx.Network, Signature: firstSignature, Kind: ev.Kind, Index: ev.Instruction}
	})
}

func prepareWholeReceipt(t *testing.T, ctx context.Context, db *sql.DB, s *bo.Service, actor bo.Actor, receipt chainreceipt.Receipt,
	kind, quantity string, when int64, memo string, recordFirst func() chainreceipt.EventKey) (bo.ReceiptMatch, func()) {
	t.Helper()
	a, terms, key := collectionSetup(db, receipt)
	terms.Purpose = chainreceipt.ReceiveMerchantPayment
	route := chainreceipt.SingleUseAddress
	if memo != "" {
		route = chainreceipt.TONMemo
	}
	if err := a.Register(ctx, terms.Network, terms.Recipient, route); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Open(ctx, terms); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, "UPDATE chain_receive_request SET opens_at=1,payment_reference=? WHERE request_key=?", memo, terms.Key)
	var original string
	if kind == bo.IssueUnder {
		mustExec(t, db, "UPDATE chain_receive_request SET amount_atoms=? WHERE request_key=?", receipt.Event.Atoms+"0", terms.Key)
	} else if kind == bo.IssueLate {
		mustExec(t, db, "UPDATE chain_receive_request SET expires_at=?,amount_atoms='40000'", when)
	} else {
		rows, _, _, err := s.AdminExceptions(ctx, actor, bo.ExceptionReceipts, 1, false)
		if err != nil || len(rows) != 1 || rows[0].CanReviewReturn || !rows[0].CanMatch {
			t.Fatal("first receipt is not duplicate", rows, err)
		}
		first := recordFirst()
		original = first.Signature
		if _, err = a.Match(ctx, first); err != nil {
			t.Fatal(err)
		}
	}
	rows, _, snap, err := s.AdminExceptions(ctx, actor, bo.ExceptionReceipts, 1, false)
	if err != nil || len(rows) != 1 || !rows[0].CanReviewReturn || rows[0].ReturnKind != kind || rows[0].CanMatch || rows[0].CanAllocate || len(snap.Liabilities) != 1 || snap.Liabilities[0].Quantity != quantity || rows[0].ReceiptMint != receipt.Event.Mint {
		t.Fatal("unexpected refund eligibility", rows, snap, err)
	}
	r := rows[0]
	cmd := bo.ReceiptMatch{EventIdx: r.Idx, RequestIdx: r.RequestIdx, Signature: r.Signature, Reason: "original transfer verified", ReturnKind: r.ReturnKind}
	for _, other := range []string{"", bo.IssueDuplicate, bo.IssueLate, bo.IssueUnder} {
		if other != kind {
			wrong := cmd
			wrong.ReturnKind = other
			if s.ReviewSurplus(ctx, actor, wrong, "", bo.SurplusPayer) == nil {
				t.Fatal("wrong refund reason", other)
			}
		}
	}
	verify := func() {
		got, e := a.Find(ctx, terms.Key)
		if e != nil || (original == "" && got.Event != nil) || (original != "" && (got.Event == nil || got.Event.Signature != original)) {
			t.Error("original request changed", got, e)
		}
		if _, e = a.Match(ctx, key); e == nil {
			t.Error("refunded receipt attributed")
		}
	}
	return cmd, verify
}

func surplusReader(t *testing.T, s *bo.Service, key ed25519.PrivateKey) (user.Actor, bo.SurplusAccess) {
	t.Helper()
	a := user.Actor{UserID: 1, AuthVersion: 1}
	idx, err := s.Idx(bo.Product, a.UserID)
	if err != nil {
		t.Fatal(err)
	}
	access := bo.SurplusAccess{Wallet: base58.Encode(key.Public().(ed25519.PublicKey)), Until: time.Now().Add(5 * time.Minute).Unix()}
	access.Signature = base58.Encode(ed25519.Sign(key, []byte(access.Message(idx))))
	return a, access
}

func TestSolSurplusReturn(t *testing.T) {
	for i, tc := range []struct {
		kind, fault       string
		failure, lowerFee bool
	}{
		{"", bo.SurplusPayer, true, false}, {"", bo.SurplusPlatform, false, false}, {"", bo.SurplusPayer, false, true},
		{bo.IssueUnder, bo.SurplusPayer, true, false}, {bo.IssueUnder, bo.SurplusPlatform, false, false},
		{bo.IssueDuplicate, bo.SurplusPayer, true, false}, {bo.IssueLate, bo.SurplusPlatform, false, false}, {bo.IssueLate, bo.SurplusPayer, false, true},
	} {
		t.Run(fmt.Sprintf("%s-case-%d", tc.kind, i), func(t *testing.T) {
			name := fmt.Sprintf("sol_return_%d", i)
			ctx, db, _, s, preview := settlementFixture(t, name, false)
			mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer'),(2,'second')")
			actor := reviewAdmin(t, db, s, testRun.Name("redis", name))
			preview.UserIdx = s.UserIdx
			wallet, payer, _ := ed25519.GenerateKey(nil)
			treasury, platform, _ := ed25519.GenerateKey(nil)
			target, _, _ := ed25519.GenerateKey(nil)
			sender, dst, collector := base58.Encode(treasury), base58.Encode(wallet), base58.Encode(target)
			chain, node := refundRPC(t, chainassets.DepositPreview{AssetID: chainassets.SolanaDevnetSOL, WalletAddress: dst, FeePayer: sender, Recipient: collector})
			node.fee.Store(5000)
			incoming := base58.Encode(ed25519.Sign(payer, []byte("independent transfer")))
			when, amount := time.Now().Unix()-1, 100000
			if tc.kind != "" {
				amount = 60000
			}
			source := solReturnProof{chain, solTransferEvidence(t, dst, collector, incoming, "", when, 900, amount)}
			conn := sqlx.NewSqlConnFromDB(db)
			proof, err := chainreceipt.New(conn, transaction.New(db), source).Record(ctx, chainreceipt.Request{Network: chainassets.SolanaDevnet, Signature: incoming, AssetID: chainassets.SolanaDevnetSOL, Recipient: collector, Atoms: strconv.Itoa(amount)})
			if err != nil {
				t.Fatal(err)
			}
			var cmd bo.ReceiptMatch
			if tc.kind == "" {
				cmd = prepareSurplusReview(t, ctx, db, s, actor, proof.Receipt, "40000")
			} else {
				first := base58.Encode(ed25519.Sign(payer, []byte("first payment")))
				earlier := solReturnProof{chain, solTransferEvidence(t, dst, collector, first, "", when-1, 899, amount)}
				var verify func()
				cmd, verify = prepareWholeReturn(t, ctx, db, s, actor, proof.Receipt, tc.kind, "0.00006", when, first, earlier)
				defer verify()
			}
			returns := s.SolSurplusReturns()
			k := bo.SurplusKey{Signature: incoming}
			account, access := surplusReader(t, s, payer)
			list := func(state string) bo.AppSurplus {
				t.Helper()
				items, more, err := s.ListSolSurplus(ctx, account, access, 1)
				if err != nil || more || len(items) != 1 || items[0].State != state || items[0].EventIdx != cmd.EventIdx || items[0].Wallet != dst || items[0].ReturnKind != tc.kind {
					t.Fatal("wallet progress", state, items, err)
				}
				return items[0]
			}
			if tc.kind == "" {
				list(bo.SurplusReview)
			}
			_, other := surplusReader(t, s, platform)
			if items, _, err := s.ListSolSurplus(ctx, account, other, 1); err != nil || len(items) != 0 {
				t.Fatal("foreign wallet", items, err)
			}
			if _, _, err := s.ListSolSurplus(ctx, user.Actor{UserID: 2, AuthVersion: 1}, access, 1); err == nil {
				t.Fatal("cross-account read")
			}
			idx, err := s.Idx(bo.Product, account.UserID)
			if err != nil {
				t.Fatal(err)
			}
			for _, delta := range []time.Duration{-time.Second, 6 * time.Minute} {
				expired := access
				expired.Until = time.Now().Add(delta).Unix()
				expired.Signature = base58.Encode(ed25519.Sign(payer, []byte(expired.Message(idx))))
				if _, _, err := s.ListSolSurplus(ctx, account, expired, 1); err == nil {
					t.Fatal("invalid read window", delta)
				}
			}
			invalidRead := access
			invalidRead.Signature = other.Signature
			if _, _, err := s.ListSolSurplus(ctx, account, invalidRead, 1); err == nil {
				t.Fatal("foreign signature")
			}
			if _, err = returns.Quote(ctx, chain, k, sender); err == nil {
				t.Fatal("unreviewed return")
			}
			stale := cmd
			stale.Revision++
			if err = s.ReviewSurplus(ctx, actor, stale, "", tc.fault); err == nil {
				t.Fatal("stale decision")
			}
			for range 2 {
				if err = s.ReviewSurplus(ctx, actor, cmd, "", tc.fault); err != nil {
					t.Fatal(err)
				}
			}
			read := func(amount, state string) {
				t.Helper()
				rows, _, snapshot, err := s.AdminExceptions(ctx, actor, bo.ExceptionReceipts, 1, false)
				if err != nil {
					t.Fatal(err)
				}
				if amount == "" {
					if len(rows) != 0 || len(snapshot.Liabilities) != 0 {
						t.Fatal("returned surplus still open", rows, snapshot)
					}
					return
				}
				if len(rows) != 1 || rows[0].ReturnState != state || rows[0].LiabilityQuantity != amount || len(snapshot.Liabilities) != 1 || snapshot.Liabilities[0].Quantity != amount || rows[0].CanReviewReturn != (state == bo.SurplusFeeReview) {
					t.Fatal("pending liability", rows, snapshot)
				}
			}
			read("0.00006", bo.SurplusReady)
			if tc.kind != "" {
				if err = s.MatchReceipt(ctx, actor, cmd); err == nil {
					t.Fatal("reserved receipt reused")
				}
				est, e := preview.QuoteSolSurplus(ctx, chain, account, access, cmd.EventIdx)
				if e != nil || est.ExecutionEnabled || est.Quote == nil {
					t.Fatal("preview", est, e)
				}
				sig := base58.Encode(ed25519.Sign(payer, []byte(est.Quote.Message())))
				if _, e = preview.AuthorizeSolSurplus(ctx, account, cmd.EventIdx, est.QuoteIdx, sig, false); e == nil {
					t.Fatal("preview accepted")
				}
				if _, e = returns.Sign(ctx, chain, k, platform, est.Quote.ValidUntil, 10000, sig); e == nil {
					t.Fatal("preview signed")
				}
			}
			list(bo.SurplusReady)
			if _, err = s.QuoteSolSurplus(ctx, chain, account, other, cmd.EventIdx); err == nil {
				t.Fatal("foreign quote")
			}
			node.fee.Store(60000)
			if _, err = returns.Quote(ctx, chain, k, sender); tc.fault == bo.SurplusPayer && err == nil {
				t.Fatal("zero net quote")
			}
			node.fee.Store(5000)
			if tc.lowerFee {
				node.fee.Store(6000)
			}
			if tc.failure {
				expired, e := s.QuoteSolSurplus(ctx, chain, account, access, cmd.EventIdx)
				if e != nil {
					t.Fatal(e)
				}
				sig := base58.Encode(ed25519.Sign(payer, []byte(expired.Quote.Message())))
				if _, e = s.AuthorizeSolSurplus(ctx, account, cmd.EventIdx, expired.QuoteIdx, sig, false); e != nil {
					t.Fatal(e)
				}
				mustExec(t, db, "UPDATE chain_sol_surplus_consent SET valid_until=1 WHERE quote_idx=?", expired.QuoteIdx)
				list(bo.SurplusReady)
				if _, e = returns.SignAccepted(ctx, chain, k, platform, 10000, 0); e == nil {
					t.Fatal("expired operator approval")
				}
			}
			var previousConsent string
			var previousDeadline int64
			sign := func(want string, cap int64) bo.SurplusView {
				t.Helper()
				old, err := s.QuoteSolSurplus(ctx, chain, account, access, cmd.EventIdx)
				if err != nil {
					t.Fatal(err)
				}
				request, err := s.QuoteSolSurplus(ctx, chain, account, access, cmd.EventIdx)
				q := request.Quote
				if err != nil || q == nil || q.Sponsor != sender || q.Net != want || q.TotalCap != cap {
					t.Fatal("quote", q, err)
				}
				if tc.kind != "" {
					if !request.ExecutionEnabled || q.ReturnKind != tc.kind {
						t.Fatal("missing refund scope", q)
					}
					legacy := *q
					legacy.ReturnKind = ""
					if _, err = s.AuthorizeSolSurplus(ctx, account, cmd.EventIdx, request.QuoteIdx, base58.Encode(ed25519.Sign(payer, []byte(legacy.Message()))), false); err == nil {
						t.Fatal("overpayment consent reused")
					}
				}
				if previousConsent != "" {
					if _, err = returns.Sign(ctx, chain, k, platform, previousDeadline, 10000, previousConsent); err == nil {
						t.Fatal("reused failed authority")
					}
				}
				invalid := base58.Encode(ed25519.Sign(platform, []byte(q.Message())))
				if _, err = returns.Sign(ctx, chain, k, platform, q.ValidUntil, 10000, invalid); err == nil {
					t.Fatal("accepted non-payer")
				}
				auth := base58.Encode(ed25519.Sign(payer, []byte(q.Message())))
				if _, err = returns.SignAccepted(ctx, chain, k, platform, 10000, 0); err == nil {
					t.Fatal("unsigned quote")
				}
				for _, tc := range []struct{ idx, sig string }{{old.QuoteIdx, auth}, {request.QuoteIdx, invalid}, {request.QuoteIdx, access.Signature}} {
					if _, err = s.AuthorizeSolSurplus(ctx, account, cmd.EventIdx, tc.idx, tc.sig, false); err == nil {
						t.Fatal("invalid authorization")
					}
				}
				if _, err = s.AuthorizeSolSurplus(ctx, user.Actor{UserID: 2, AuthVersion: 1}, cmd.EventIdx, request.QuoteIdx, auth, false); err == nil {
					t.Fatal("cross-account authorization")
				}
				results := make(chan error, 2)
				for range 2 {
					go func() {
						_, e := s.AuthorizeSolSurplus(ctx, account, cmd.EventIdx, request.QuoteIdx, auth, false)
						results <- e
					}()
				}
				for range 2 {
					if e := <-results; e != nil {
						t.Fatal(e)
					}
				}
				if pending := list(bo.SurplusAuthorized); pending.Quote == nil || pending.Quote.Message() != q.Message() || pending.Sent != "" {
					t.Fatal(pending)
				}
				if previousConsent == "" {
					read("0.00006", bo.SurplusAuthorized)
				}
				if _, err = s.QuoteSolSurplus(ctx, chain, account, access, cmd.EventIdx); err == nil {
					t.Fatal("overwrote accepted quote")
				}
				if _, err = returns.SignAccepted(ctx, chain, k, platform, 1, 0); err == nil {
					t.Fatal("operator fee limit")
				}
				node.fee.Store(q.NetworkFee + 1)
				if _, err = returns.SignAccepted(ctx, chain, k, platform, 10000, 0); err == nil {
					t.Fatal("stale authorization")
				}
				node.fee.Store(q.NetworkFee)
				v, err := returns.SignAccepted(ctx, chain, k, platform, 10000, 0)
				if err != nil || v.State != bo.SurplusPaying || v.Outgoing == "" {
					t.Fatal("sign", v, err)
				}
				inflight := list(bo.SurplusPaying)
				if inflight.Outgoing != v.Outgoing || inflight.Sent != "" || inflight.Quote != nil {
					t.Fatal(inflight)
				}
				previousConsent, previousDeadline = auth, q.ValidUntil
				if _, err = returns.Sign(ctx, chain, k, platform, q.ValidUntil, 10000, invalid); err == nil {
					t.Fatal("unrelated replay reported as success")
				}
				net, _ := strconv.ParseInt(want, 10, 64)
				node.principal.Store(net)
				if again, err := returns.Sign(ctx, chain, k, platform, q.ValidUntil, 10000, auth); err != nil || again.Outgoing != v.Outgoing {
					t.Fatal("duplicate signature", again, err)
				}
				return v
			}
			want, cap := "55000", int64(5000)
			if tc.fault == bo.SurplusPlatform {
				want, cap = "60000", 0
			}
			if tc.lowerFee {
				want, cap = "54000", 6000
			}
			v := sign(want, cap)
			if tc.failure {
				node.failedSig.Store(v.Outgoing)
				failed, err := returns.Step(ctx, chain, k, v.Outgoing)
				if err != nil || failed.State != bo.SurplusFeeReview {
					t.Fatal("final failure", failed, err)
				}
				read("0.00006", bo.SurplusFeeReview)
				if failedView := list(bo.SurplusFeeReview); failedView.LastFee.Int64 != 5000 || failedView.ChargedAtoms != 0 {
					t.Fatal(failedView)
				}
				if err = s.ReviewSurplus(ctx, actor, cmd, "wrong", bo.SurplusPayer); err == nil {
					t.Fatal("wrong failure")
				}
				for range 2 {
					if err = s.ReviewSurplus(ctx, actor, cmd, v.Outgoing, bo.SurplusPayer); err != nil {
						t.Fatal(err)
					}
				}
				read("0.000055", bo.SurplusReady)
				node.block.Store(refundBlock{base58.Encode(target), 950, 700})
				cap = 10000
				v = sign("50000", cap)
				if v.Outgoing == failed.Outgoing {
					t.Fatal("reused failed signature")
				}
			}
			if _, err = returns.Step(ctx, chain, k, v.Outgoing); !errors.Is(err, chainsend.ErrOutcomeUnknown) {
				t.Fatal("lost acknowledgement", err)
			}
			if tc.failure {
				read("0.000055", bo.SurplusPaying)
			} else {
				read("0.00006", bo.SurplusPaying)
			}
			if _, err = returns.Quote(ctx, chain, k, sender); err == nil {
				t.Fatal("second payment while first unknown")
			}
			if tc.fault == bo.SurplusPlatform {
				// Crash after receipt archival, before final case marker.
				mustExec(t, db, "ALTER TABLE chain_sol_surplus_return ADD CONSTRAINT ck_test_pause CHECK (state<>'returned')")
				if _, err = returns.Step(ctx, chain, k, v.Outgoing); err == nil {
					t.Fatal("ignored write failure")
				}
				read("0.00006", bo.SurplusPaying)
				mustExec(t, db, "ALTER TABLE chain_sol_surplus_return DROP CHECK ck_test_pause")
				node.principal.Store(1) // Recovery must read the archived receipt.
			}
			for range 2 {
				final, err := returns.Step(ctx, chain, k, v.Outgoing)
				if err != nil {
					t.Fatal("final receipt", err)
				}
				item := list(final.State)
				line := reconciledReceipt(t, ctx, s, actor, cmd.EventIdx)
				if line.Amounts.Refunded.String() != item.Sent || line.Amounts.Pending.String() != final.Pending {
					t.Fatal("SOL refund", line)
				}
				if item.Pending != final.Pending || item.Sent != strconv.FormatInt(60000-cap, 10) || item.LastFee.Int64 != 5000 || item.ChargedAtoms != final.ChargedAtoms {
					t.Fatal("settled view", item)
				}
				if tc.lowerFee {
					if final.State != bo.SurplusResidual || final.ChargedAtoms != 5000 {
						t.Fatal(final)
					}
					read("0.000001", bo.SurplusResidual)
				} else {
					if final.State != bo.SurplusReturned || final.Pending != "0" || final.ChargedAtoms != cap {
						t.Fatal(final)
					}
					read("", "")
				}
			}
			var dollars int
			if err = db.QueryRow("SELECT COUNT(*) FROM ledger_voucher").Scan(&dollars); err != nil || dollars != 0 || node.submits.Load() != 1 {
				t.Fatal("duplicate payment or USD change", dollars, node.submits.Load(), err)
			}
		})
	}
}
