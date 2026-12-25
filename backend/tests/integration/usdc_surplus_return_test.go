//go:build integration

package integration

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	"github.com/0xabcd-k/DexWallet/backend/internal/solanaspl"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/mr-tron/base58"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func TestUSDCSurplusReturn(t *testing.T) {
	testTokenSurplusReturn(t, "usdc", chainassets.SolanaDevnetUSDC, "0.97", 15463, 309278)
}

func TestProjectUSDTSurplusReturn(t *testing.T) {
	testTokenSurplusReturn(t, "usdt", merchantTestUSDT, "0.98", 15306, 306122)
}

func testTokenSurplusReturn(t *testing.T, symbol, asset, rate string, gas, reserve int64) {
	t.Helper()
	mint, _ := chainassets.SolanaTokenMint(asset)
	atoms := func(n int64) string { return strconv.FormatInt(n, 10) }
	for i, tc := range []struct {
		name, fault, kind       string
		create, restored, retry bool
		net, charged, remaining string
	}{
		{"reuse", bo.SurplusPayer, "", false, false, false, atoms(600000 - gas), atoms(gas), "0"},
		{"rebuild and retry", bo.SurplusPayer, "", true, false, true, atoms(600000 - 2*gas - reserve), atoms(2*gas + reserve), "0"},
		{"opened after signing", bo.SurplusPayer, "", true, true, false, atoms(600000 - gas - reserve), atoms(gas), atoms(reserve)},
		{"platform error", bo.SurplusPlatform, "", true, false, false, "600000", "0", "0"},
		{"duplicate reuse", bo.SurplusPayer, bo.IssueDuplicate, false, false, false, atoms(600000 - gas), atoms(gas), "0"},
		{"late rebuild and retry", bo.SurplusPayer, bo.IssueLate, true, false, true, atoms(600000 - 2*gas - reserve), atoms(2*gas + reserve), "0"},
		{"underpaid rebuild and retry", bo.SurplusPayer, bo.IssueUnder, true, false, true, atoms(600000 - 2*gas - reserve), atoms(2*gas + reserve), "0"},
		{"underpaid platform error", bo.SurplusPlatform, bo.IssueUnder, true, false, false, "600000", "0", "0"},
		{"duplicate opened after signing", bo.SurplusPayer, bo.IssueDuplicate, true, true, false, atoms(600000 - gas - reserve), atoms(gas), atoms(reserve)},
		{"late platform error", bo.SurplusPlatform, bo.IssueLate, true, false, false, "600000", "0", "0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := fmt.Sprintf("%s_surplus_%d", symbol, i)
			ctx, db, _, s, retired := settlementTreasuryFixture(t, name, false, settlementTreasury, asset)
			mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer')")
			admin := reviewAdmin(t, db, s, testRun.Name("redis", name))
			retired.UserIdx = s.UserIdx
			pub, payer, _ := ed25519.GenerateKey(nil)
			treasury, platform, _ := ed25519.GenerateKey(nil)
			target, _, _ := ed25519.GenerateKey(nil)
			sender, wallet, collector := base58.Encode(treasury), base58.Encode(pub), base58.Encode(target)
			chain, node := refundRPC(t, chainassets.DepositPreview{AssetID: asset, WalletAddress: wallet, FeePayer: sender, Recipient: collector})
			node.fee.Store(5000)
			node.missingATA.Store(tc.create)
			incoming := base58.Encode(ed25519.Sign(payer, []byte("token overpayment")))
			amount, when := "700000", time.Now().Unix()-1
			if tc.kind != "" {
				amount = "600000"
			}
			var funding int64
			if tc.kind != "" && tc.retry {
				funding = 100000
			}
			transfer, e := solanaspl.New(wallet, collector, mint, amount, funding > 0)
			if e != nil {
				t.Fatal(e)
			}
			evidence := refundTokenEvidence(transfer, incoming, "", refundTestHash, when, funding, false)
			receipts := chainreceipt.New(sqlx.NewSqlConnFromDB(db), transaction.New(db), solReturnProof{chain, evidence})
			recorded, e := receipts.Record(ctx, chainreceipt.Request{Network: chainassets.SolanaDevnet, Signature: incoming,
				Instruction: transfer.TransferIndex(), AssetID: asset, Recipient: collector, Atoms: amount})
			if e != nil {
				t.Fatal(e)
			}
			var cmd bo.ReceiptMatch
			if tc.kind == "" {
				cmd = prepareSurplusReview(t, ctx, db, s, admin, recorded.Receipt, "100000")
			} else {
				first := base58.Encode(ed25519.Sign(payer, []byte("first payment")))
				earlier := solReturnProof{chain, tokenTransferEvidence(transfer, first, "", refundTestHash, when-1, 0, false, 899)}
				var verify func()
				cmd, verify = prepareWholeReturn(t, ctx, db, s, admin, recorded.Receipt, tc.kind, "0.6", when, first, earlier)
				defer verify()
			}
			if asset == merchantTestUSDT {
				if e = retired.ReviewSurplus(ctx, admin, cmd, "", tc.fault); e == nil {
					t.Fatal("retired mint review")
				}
			}
			if e = s.ReviewSurplus(ctx, admin, cmd, "", tc.fault); e != nil {
				t.Fatal(e)
			}
			account, access := surplusReader(t, s, payer)
			if rows, _, e := s.ListSolSurplus(ctx, account, access, 1); e != nil || len(rows) != 0 {
				t.Fatal("SOL filter", rows, e)
			}
			if _, e = s.QuoteSolSurplus(ctx, chain, account, access, cmd.EventIdx); e == nil {
				t.Fatal("native proof for token")
			}
			access.Asset = asset
			if _, _, e = s.ListSolSurplus(ctx, account, access, 1); e == nil {
				t.Fatal("swapped inquiry")
			}
			idx, _ := s.Idx(bo.Product, account.UserID)
			access.Signature = base58.Encode(ed25519.Sign(payer, []byte(access.Message(idx))))
			recovery := chain
			if asset == merchantTestUSDT {
				recovery, e = chainassets.New(chainassets.Config{Networks: []chainassets.Endpoint{{Network: chainassets.SolanaDevnet, URL: node.url}}, Timeout: 5 * time.Second}, nil)
				if e != nil {
					t.Fatal(e)
				}
				defer recovery.Close()
				other := access
				other.Asset = chainassets.SolanaDevnetTestUSDTPrefix + collector
				if _, _, e = s.ListSolSurplus(ctx, account, other, 1); e == nil {
					t.Fatal("inquiry reused for another mint")
				}
				if _, e = retired.QuoteSolSurplus(ctx, chain, account, access, cmd.EventIdx); e == nil {
					t.Fatal("retired mint quote")
				}
			}
			returns := s.SolSurplusReturns()
			k := bo.SurplusKey{Signature: incoming, Instruction: transfer.TransferIndex()}
			needsFunding := tc.create && tc.fault == bo.SurplusPayer
			if needsFunding {
				if _, e = s.QuoteSolSurplus(ctx, chain, account, access, cmd.EventIdx); e == nil {
					t.Fatal("insufficient excess for rebuild")
				}
			}
			node.funding.Store(100000)
			sign := func() bo.SurplusView {
				t.Helper()
				request, err := s.QuoteSolSurplus(ctx, chain, account, access, cmd.EventIdx)
				if err != nil {
					t.Fatal(err)
				}
				q := request.Quote
				if q.ReturnKind != tc.kind || request.ExecutionEnabled != (tc.kind != "") || q.Incoming != k {
					t.Fatal("wrong token refund scope", request)
				}
				if q.Asset != asset || q.TokenUSD != rate || q.SOLUSD != "3000" || q.NetworkFee != 5000 || (q.FundingCap == reserve) != needsFunding {
					t.Fatal(q)
				}
				auth := base58.Encode(ed25519.Sign(payer, []byte(q.Message())))
				if tc.kind != "" {
					other := *q
					other.ReturnKind = ""
					wrong := base58.Encode(ed25519.Sign(payer, []byte(other.Message())))
					if _, err = s.AuthorizeSolSurplus(ctx, account, cmd.EventIdx, request.QuoteIdx, wrong, needsFunding); err == nil {
						t.Fatal("surplus authorization reused for entire receipt")
					}
					if asset == chainassets.SolanaDevnetUSDC {
						preview, err := retired.QuoteSolSurplus(ctx, chain, account, access, cmd.EventIdx)
						if err != nil || preview.ExecutionEnabled || preview.Quote == nil {
							t.Fatal("USDT switch enabled USDC", preview, err)
						}
						if _, err = retired.AuthorizeSolSurplus(ctx, account, cmd.EventIdx, request.QuoteIdx, auth, needsFunding); err == nil {
							t.Fatal("USDC authorization in preview")
						}
					}
				}
				if asset == merchantTestUSDT {
					if _, err = retired.AuthorizeSolSurplus(ctx, account, cmd.EventIdx, request.QuoteIdx, auth, needsFunding); err == nil {
						t.Fatal("retired mint authorization")
					}
					other := *q
					other.Asset = chainassets.SolanaDevnetTestUSDTPrefix + collector
					wrong := base58.Encode(ed25519.Sign(payer, []byte(other.Message())))
					if _, err = s.AuthorizeSolSurplus(ctx, account, cmd.EventIdx, request.QuoteIdx, wrong, needsFunding); err == nil {
						t.Fatal("authorization reused for another mint")
					}
				}
				if _, err = s.AuthorizeSolSurplus(ctx, account, cmd.EventIdx, request.QuoteIdx, auth, !needsFunding); err == nil {
					t.Fatal("invalid ATA consent")
				}
				if _, err = s.AuthorizeSolSurplus(ctx, account, cmd.EventIdx, request.QuoteIdx, auth, needsFunding); err != nil {
					t.Fatal(err)
				}
				items, _, err := s.ListSolSurplus(ctx, account, access, 1)
				if err != nil || len(items) != 1 || items[0].Quote == nil || items[0].Quote.Message() != q.Message() {
					t.Fatal(items, err)
				}
				if tc.create {
					if _, err = returns.SignAccepted(ctx, chain, k, platform, 10000, 0); err == nil {
						t.Fatal("missing operator funding limit")
					}
				}
				if asset == merchantTestUSDT {
					if _, err = returns.SignAccepted(ctx, recovery, k, platform, 10000, 100000); err == nil {
						t.Fatal("retired mint signing")
					}
				}
				node.missingATA.Store(!tc.create)
				if _, err = returns.SignAccepted(ctx, chain, k, platform, 10000, 100000); err == nil {
					t.Fatal("changed ATA status")
				}
				node.missingATA.Store(tc.create)
				out, err := returns.SignAccepted(ctx, chain, k, platform, 10000, 100000)
				if err != nil || out.State != bo.SurplusPaying {
					t.Fatal(out, err)
				}
				net, _ := strconv.ParseInt(q.Net, 10, 64)
				node.principal.Store(net)
				return out
			}
			out := sign()
			if tc.retry {
				node.failedSig.Store(out.Outgoing)
				if failed, err := returns.Step(ctx, recovery, k, out.Outgoing); err != nil || failed.State != bo.SurplusFeeReview {
					t.Fatal(failed, err)
				}
				rows, _, _, err := s.AdminExceptions(ctx, admin, bo.ExceptionReceipts, 1, false)
				if err != nil || len(rows) != 1 || rows[0].ReturnFee != "0.000005" || rows[0].ReturnCharged != "0" || !rows[0].CanReviewReturn {
					t.Fatal(rows, err)
				}
				for range 2 {
					if err = s.ReviewSurplus(ctx, admin, cmd, out.Outgoing, bo.SurplusPayer); err != nil {
						t.Fatal(err)
					}
				}
				node.block.Store(refundBlock{base58.Encode(target), 950, 700})
				out = sign()
				if out.ChargedAtoms != gas || out.Pending != atoms(600000-gas) {
					t.Fatal(out)
				}
			}
			node.restoredATA.Store(tc.restored)
			if _, err := returns.Step(ctx, recovery, k, out.Outgoing); !errors.Is(err, chainsend.ErrOutcomeUnknown) {
				t.Fatal(err)
			}
			for range 2 {
				final, err := bo.NewDevnetSurplusReturns(db).Step(ctx, recovery, k, out.Outgoing)
				if err != nil || final.Pending != tc.remaining || strconv.FormatInt(final.ChargedAtoms, 10) != tc.charged || (final.State == bo.SurplusResidual) != tc.restored {
					t.Fatal(final, err)
				}
			}
			items, _, err := s.ListSolSurplus(ctx, account, access, 1)
			if err != nil || len(items) != 1 || items[0].Sent != tc.net || items[0].LastFee.Int64 != 5000 || (items[0].LastFunding == 100000) != (tc.create && !tc.restored) {
				t.Fatal(items, err)
			}
			line := reconciledReceipt(t, ctx, s, admin, cmd.EventIdx)
			if line.Amounts.Refunded.String() != tc.net || line.Amounts.Charged.String() != tc.charged || line.Amounts.Pending.String() != tc.remaining {
				t.Fatal("token refund", line)
			}
			var vouchers int
			if err = db.QueryRow("SELECT COUNT(*) FROM ledger_voucher").Scan(&vouchers); err != nil || vouchers != 0 || node.submits.Load() != 1 {
				t.Fatal("duplicate or USD debit", vouchers, node.submits.Load(), err)
			}
		})
	}
}

func TestUSDCSurplusMigration(t *testing.T) {
	testSurplusMigration(t, false)
}

func TestProjectUSDTSurplusMigration(t *testing.T) {
	testSurplusMigration(t, true)
}

func testSurplusMigration(t *testing.T, project bool) {
	t.Helper()
	ctx := context.Background()
	name, dsn, db, err := testRun.NewDatabase(ctx, fmt.Sprintf("token_surplus_%t", project))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err = m.Migrate(133); err != nil {
		t.Fatal(err)
	}
	receipt := recordCollectionFixture(t, db, "sol")
	a, q, _ := collectionSetup(db, receipt)
	q.Purpose, q.Atoms = chainreceipt.ReceiveMerchantPayment, "900"
	if err = a.Register(ctx, q.Network, q.Recipient, chainreceipt.SingleUseAddress); err != nil {
		t.Fatal(err)
	}
	if _, err = a.Open(ctx, q); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, "UPDATE chain_receive_request SET matched_event_id=(SELECT id FROM chain_transfer_event)")
	mustExec(t, db, "INSERT INTO chain_receipt_surplus(event_id,excess_atoms) SELECT id,'100' FROM chain_transfer_event")
	mustExec(t, db, "INSERT INTO chain_sol_surplus_return(event_id,state,responsibility,pending_atoms,charged_lamports) SELECT id,'ready','payer','95',5 FROM chain_transfer_event")
	for _, ver := range []uint{134, 133, 134} {
		if err = m.Migrate(ver); err != nil {
			t.Fatal(ver, err)
		}
	}
	var charged int64
	var asset string
	if err = db.QueryRow("SELECT charged_atoms,asset_id FROM chain_sol_surplus_return").Scan(&charged, &asset); err != nil || charged != 5 || asset != chainassets.SolanaDevnetSOL {
		t.Fatal(charged, asset, err)
	}
	mustExec(t, db, "UPDATE chain_sol_surplus_return SET asset_id=?", chainassets.SolanaDevnetUSDC)
	if project {
		mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer')")
		mustExec(t, db, "INSERT INTO chain_sol_surplus_consent(event_id,user_id,previous_id,quote_idx,sponsor,quoted_fee,valid_until,sol_usd,usdc_usd) SELECT event_id,1,0,REPEAT('a',32),'sender',5000,1000,'150','0.97' FROM chain_sol_surplus_return")
		for _, ver := range []uint{135, 134, 135} {
			if err = m.Migrate(ver); err != nil {
				t.Fatal(ver, err)
			}
		}
		var price string
		if err = db.QueryRow("SELECT token_usd FROM chain_sol_surplus_consent").Scan(&price); err != nil || price != "0.97" {
			t.Fatal("lost USDC pricing", price, err)
		}
		mustExec(t, db, "UPDATE chain_sol_surplus_return SET asset_id=?", merchantTestUSDT)
		if err = m.Migrate(134); err == nil || !strings.Contains(err.Error(), "ck_supported_surplus_134") {
			t.Fatal("missing downgrade protection", err)
		}
		return
	}
	if err = m.Migrate(133); err == nil || !strings.Contains(err.Error(), "ck_only_native_surplus") {
		t.Fatal("missing downgrade protection", err)
	}
}
