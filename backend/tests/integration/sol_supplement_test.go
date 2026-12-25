//go:build integration

package integration

import (
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/solanaspl"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/mr-tron/base58"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// A later exact transfer may reach automatic matching while the original
// wallet is approving the two earlier receipts. Only one can own the request.
func TestSolSupplementVsSinglePayment(t *testing.T) {
	const name = "sol_supplement_race"
	ctx, db, _, s, _ := settlementFixture(t, name, false)
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer')")
	admin := reviewAdmin(t, db, s, testRun.Name("redis", name))
	account := user.Actor{UserID: 1, AuthVersion: 1}
	idx, err := s.Idx(bo.Product, account.UserID)
	if err != nil {
		t.Fatal(err)
	}
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	dest, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	wallet, collector := base58.Encode(pub), base58.Encode(dest)
	sign := func(message string) string { return base58.Encode(ed25519.Sign(key, []byte(message))) }
	chain, _ := refundRPC(t, chainassets.DepositPreview{AssetID: chainassets.SolanaDevnetSOL, WalletAddress: wallet, FeePayer: wallet, Recipient: collector})
	record := func(slot, n int) chainreceipt.Receipt {
		t.Helper()
		sig := sign(strconv.Itoa(slot))
		input := solReturnProof{chain, solTransferEvidence(t, wallet, collector, sig, "", time.Now().Unix()-1, slot, n)}
		result, e := chainreceipt.New(sqlx.NewSqlConnFromDB(db), transaction.New(db), input).Record(ctx, chainreceipt.Request{
			Network: chainassets.SolanaDevnet, AssetID: chainassets.SolanaDevnetSOL, Recipient: collector, Signature: sig, Atoms: strconv.Itoa(n),
		})
		if e != nil {
			t.Fatal(e)
		}
		return result.Receipt
	}
	first, second := record(900, 70000), record(901, 30000)
	a, terms, full := collectionSetup(db, record(902, 100000))
	terms.Purpose = chainreceipt.ReceiveMerchantPayment
	if err = a.Register(ctx, terms.Network, terms.Recipient, chainreceipt.SingleUseAddress); err != nil {
		t.Fatal(err)
	}
	if _, err = a.Open(ctx, terms); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, "UPDATE chain_receive_request SET opens_at=1 WHERE request_key=?", terms.Key)
	rows, _, _, err := s.AdminExceptions(ctx, admin, bo.ExceptionReceipts, 1, false)
	if err != nil || len(rows) != 3 {
		t.Fatal(rows, err)
	}
	var cmd bo.ReceiptMatch
	var partner string
	for _, row := range rows {
		switch row.Signature {
		case first.Transaction.Signature:
			cmd = bo.ReceiptMatch{EventIdx: row.Idx, RequestIdx: row.RequestIdx, Signature: row.Signature, Reason: "verified original transfers"}
		case second.Transaction.Signature:
			partner = row.Idx
		}
	}
	if err = s.PrepareSolSupplement(ctx, admin, cmd, partner); err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.Idx != cmd.EventIdx && row.Idx != partner {
			continue
		}
		refund := bo.ReceiptMatch{EventIdx: row.Idx, RequestIdx: row.RequestIdx, Signature: row.Signature, Reason: cmd.Reason, ReturnKind: bo.IssueUnder}
		if !row.CanReviewReturn || s.ReviewSurplus(ctx, admin, refund, "", bo.SurplusPayer) == nil {
			t.Fatal("paired receipt accepted for refund", row)
		}
	}
	until := time.Now().Add(5 * time.Minute).Unix()
	proof := sign(bo.SupplementInquiry(idx, wallet, chainassets.SolanaDevnetSOL, until))
	list, _, err := s.ListSolSupplements(ctx, account, wallet, "", proof, until, 1)
	if err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	pair := list[0]
	signature := sign(pair.Message(idx, until))
	start := make(chan struct{})
	matched := make(chan error, 1)
	confirmed := make(chan error, 1)
	go func() {
		<-start
		_, err := a.Match(ctx, full)
		matched <- err
	}()
	go func() {
		<-start
		_, err := s.ConfirmSolSupplement(ctx, account, pair.RequestIdx, pair.ProposalIdx, signature, until)
		confirmed <- err
	}()
	close(start)
	single, paired := <-matched, <-confirmed
	if (single == nil) == (paired == nil) {
		t.Fatal("expected one successful attribution", single, paired)
	}
	result, err := a.Find(ctx, terms.Key)
	if err != nil || result.Event == nil {
		t.Fatal(result, err)
	}
	pending := 2
	if paired == nil {
		pending = 1
		if result.Event.Signature != first.Transaction.Signature || result.Supplement == nil || result.Supplement.Signature != second.Transaction.Signature {
			t.Fatal(result)
		}
	} else if *result.Event != full || result.Supplement != nil {
		t.Fatal(result)
	}
	rows, _, snapshot, err := s.AdminExceptions(ctx, admin, bo.ExceptionReceipts, 1, false)
	if err != nil || len(rows) != pending || len(snapshot.Liabilities) != 1 || snapshot.Liabilities[0].Quantity != "0.0001" || snapshot.Liabilities[0].EventCount != int64(pending) {
		t.Fatal("wrong pending amount", rows, snapshot.Liabilities, err)
	}
}

func TestTokenReceiptSupplement(t *testing.T) {
	for _, tc := range []struct{ name, asset, other, label string }{
		{"usdc", chainassets.SolanaDevnetUSDC, merchantTestUSDT, "USDC"},
		{"usdt", merchantTestUSDT, chainassets.SolanaDevnetUSDC, "Test USDT"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := "sol_pair_" + tc.name
			ctx, db, _, s, retired := settlementTreasuryFixture(t, name, false, settlementTreasury, tc.asset)
			mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer')")
			admin := reviewAdmin(t, db, s, testRun.Name("redis", name))
			retired.UserIdx = s.UserIdx
			account := user.Actor{UserID: 1, AuthVersion: 1}
			idx, err := s.Idx(bo.Product, 1)
			if err != nil {
				t.Fatal(err)
			}
			pub, key, err := ed25519.GenerateKey(nil)
			if err != nil {
				t.Fatal(err)
			}
			dest, _, err := ed25519.GenerateKey(nil)
			if err != nil {
				t.Fatal(err)
			}
			wallet, collector := base58.Encode(pub), base58.Encode(dest)
			sign := func(msg string) string { return base58.Encode(ed25519.Sign(key, []byte(msg))) }
			mint, _ := chainassets.SolanaTokenMint(tc.asset)
			conn := sqlx.NewSqlConnFromDB(db)
			chain, _ := refundRPC(t, chainassets.DepositPreview{AssetID: merchantTestUSDT, WalletAddress: wallet, FeePayer: settlementTreasury, Recipient: collector})
			record := func(slot int, asset, amount string, create, badDelta bool) chainreceipt.Receipt {
				t.Helper()
				contract, _ := chainassets.SolanaTokenMint(asset)
				transfer, err := solanaspl.New(wallet, collector, contract, amount, create)
				if err != nil {
					t.Fatal(err)
				}
				sig := sign(strconv.Itoa(slot))
				var funding int64
				if create {
					funding = 890880
				}
				evidence := tokenTransferEvidence(transfer, sig, "", refundTestHash, time.Now().Unix()-1, funding, false, slot)
				if badDelta {
					// The transfer instruction matches but the recipient gained one unit less.
					var raw map[string]any
					if err := json.Unmarshal(evidence.Transaction, &raw); err != nil {
						t.Fatal(err)
					}
					balances := raw["meta"].(map[string]any)["postTokenBalances"].([]any)
					balances[1].(map[string]any)["uiTokenAmount"].(map[string]any)["amount"] = "299998"
					evidence.Transaction, err = json.Marshal(raw)
					if err != nil {
						t.Fatal(err)
					}
				}
				out, err := chainreceipt.New(conn, transaction.New(db), solReturnProof{chain, evidence}).Record(ctx, chainreceipt.Request{
					Network: chainassets.SolanaDevnet, Signature: sig, AssetID: asset, Recipient: collector, Atoms: amount, Instruction: transfer.TransferIndex(),
				})
				if err != nil {
					t.Fatal("store finalized token transfer", slot, err)
				}
				return out.Receipt
			}
			first := record(900, tc.asset, "700001", true, false)
			second := record(901, tc.asset, "299999", false, false)
			mixed := record(902, tc.other, "299999", false, false)
			over := record(903, tc.asset, "300000", false, false)
			bad := record(904, tc.asset, "299999", false, true)
			a, q, _ := collectionSetup(db, first)
			q.Purpose, q.Atoms = chainreceipt.ReceiveMerchantPayment, "1000000"
			if err = a.Register(ctx, q.Network, q.Recipient, chainreceipt.SingleUseAddress); err != nil {
				t.Fatal(err)
			}
			if _, err = a.Open(ctx, q); err != nil {
				t.Fatal(err)
			}
			mustExec(t, db, "UPDATE chain_receive_request SET opens_at=1 WHERE request_key=?", q.Key)
			read := func() map[string]bo.AdminException {
				t.Helper()
				rows, _, _, err := s.AdminExceptions(ctx, admin, bo.ExceptionReceipts, 1, false)
				if err != nil {
					t.Fatal(err)
				}
				out := map[string]bo.AdminException{}
				for _, r := range rows {
					out[r.Signature] = r
				}
				return out
			}
			rows := read()
			r, next := rows[first.Transaction.Signature], rows[second.Transaction.Signature]
			if r.ReceiptMint != mint || next.ReceiptMint != mint || !r.CanPrepareSupplement || r.ShortQuantity != "0.299999" || !next.CanPrepareSupplement || rows[bad.Transaction.Signature].CanPrepareSupplement || rows[mixed.Transaction.Signature].CanPrepareSupplement {
				t.Fatal("unexpected eligibility", r, next)
			}
			cmd := bo.ReceiptMatch{EventIdx: r.Idx, RequestIdx: r.RequestIdx, Signature: r.Signature, Reason: "verified two original token receipts"}
			for _, invalid := range []chainreceipt.Receipt{mixed, over, bad} {
				partner := rows[invalid.Transaction.Signature].Idx
				if partner == "" || s.PrepareSolSupplement(ctx, admin, cmd, partner) == nil {
					t.Fatal("incorrect pair", invalid.Event)
				}
			}
			if tc.asset == merchantTestUSDT && retired.PrepareSolSupplement(ctx, admin, cmd, next.Idx) == nil {
				t.Fatal("retired token accepted")
			}
			if err = s.PrepareSolSupplement(ctx, admin, cmd, next.Idx); err != nil {
				t.Fatal(err)
			}
			until := time.Now().Add(5 * time.Minute).Unix()
			inquiry := sign(fmt.Sprintf("DexWallet %s supplement inquiry v1\nNetwork: solana-devnet\nMint: %s\nDecimals: 6\nAccount: %s\nWallet: %s\nRead paired receipts only. No allocation, payment or fee authorization.\nValid until (Unix): %d", tc.label, mint, idx, wallet, until))
			list, _, err := s.ListSolSupplements(ctx, account, wallet, tc.asset, inquiry, until, 1)
			if err != nil || len(list) != 1 || list[0].Asset != tc.asset || list[0].TotalAtoms != "1000000" || list[0].Confirmed {
				t.Fatal(list, err)
			}
			if _, _, err = s.ListSolSupplements(ctx, account, wallet, tc.other, inquiry, until, 1); err == nil {
				t.Fatal("swapped inquiry")
			}
			v := list[0]
			statement := fmt.Sprintf("DexWallet %s supplement v1\nNetwork: solana-devnet\nMint: %s\nDecimals: 6\nAccount: %s\nWallet: %s\nCollector: %s\nMerchant: %s\nRequest: %s\nProposal: %s\nFirst: %s %s 1 700001\nSecond: %s %s 0 299999\nTotal atoms: 1000000\nApply these two receipts only. No new transfer or fee.\nValid until (Unix): %d",
				tc.label, mint, idx, wallet, collector, r.MerchantIdx, r.RequestIdx, v.ProposalIdx, r.Idx, r.Signature, next.Idx, next.Signature, until)
			otherMint, _ := chainassets.SolanaTokenMint(tc.other)
			if _, err = s.ConfirmSolSupplement(ctx, account, v.RequestIdx, v.ProposalIdx, sign(strings.Replace(statement, mint, otherMint, 1)), until); err == nil {
				t.Fatal("different mint confirmed")
			}
			sig := sign(statement)
			if tc.asset == merchantTestUSDT {
				if _, err = retired.ConfirmSolSupplement(ctx, account, v.RequestIdx, v.ProposalIdx, sig, until); err == nil {
					t.Fatal("retired mint confirmed")
				}
			}
			if rows = read(); len(rows) != 5 || rows[r.Signature].SupplementPartnerIdx != next.Idx {
				t.Fatal("premature allocation")
			}
			for range 2 {
				out, err := s.ConfirmSolSupplement(ctx, account, v.RequestIdx, v.ProposalIdx, sig, until)
				if err != nil || !out.Confirmed {
					t.Fatal(out, err)
				}
			}
			if rows = read(); len(rows) != 3 || rows[r.Signature].Idx != "" || rows[next.Signature].Idx != "" {
				t.Fatal("wrong pending receipts")
			}
			line := reconciledReceipt(t, ctx, s, admin, cmd.EventIdx)
			if line.PartnerIdx == "" || !line.Amounts.Allocated.Equal(line.Amounts.Received) || !line.Amounts.Pending.IsZero() {
				t.Fatal("first receipt", line)
			}
			partner := reconciledReceipt(t, ctx, s, admin, line.PartnerIdx)
			if partner.PartnerIdx != line.EventIdx || partner.RequestIdx != line.RequestIdx || line.Amounts.Allocated.Add(partner.Amounts.Allocated).String() != q.Atoms {
				t.Fatal("supplement allocation", line, partner)
			}
			result, err := a.Find(ctx, q.Key)
			if err != nil || result.AssetID != tc.asset || result.Event == nil || result.Event.Signature != r.Signature || result.Supplement == nil || result.Supplement.Signature != next.Signature {
				t.Fatal(result, err)
			}
			if tc.asset == merchantTestUSDT {
				history, _, err := retired.ListSolSupplements(ctx, account, wallet, tc.asset, inquiry, until, 1)
				if err != nil || len(history) != 1 || !history[0].Confirmed {
					t.Fatal("lost original mint", history, err)
				}
			}
		})
	}
}
