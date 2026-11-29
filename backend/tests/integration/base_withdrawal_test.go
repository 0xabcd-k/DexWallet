//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/risk"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	wd "github.com/0xabcd-k/DexWallet/backend/logic/withdrawal"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type baseWithdrawalQuoter struct {
	executionQuote
	live chainassets.BaseETHWithdrawalQuote
	err  error
}

func (q *baseWithdrawalQuoter) CheckBaseETHWithdrawal(context.Context, int64, chainassets.BaseETHWithdrawalQuote) (chainassets.BaseETHWithdrawalQuote, error) {
	return q.live, q.err
}

func TestBaseWithdrawalSettlement(t *testing.T) {
	for _, tc := range []struct{ name, decision, returned string }{
		{"success", "", "0.03"}, {"ordinary", wd.OrdinaryFailure, "4.98"}, {"platform", wd.PlatformFault, "5.00"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			db, _ := userDatabase(t, "wd_base_"+tc.name)
			key, err := crypto.GenerateKey()
			if err != nil {
				t.Fatal(err)
			}
			sender := strings.ToLower(crypto.PubkeyToAddress(key.PublicKey).Hex())
			req, src := baseReceiptFixture(t, "base-payout-eth")
			original := src.proof
			q := &baseWithdrawalQuoter{}
			q.terms = chainassets.WithdrawalTerms{Rate: decimal.NewFromInt(10000), NetAtoms: decimal.NewFromInt(495000000000000), FeeAtoms: decimal.NewFromInt(5000000000000), EstimatedFeeAtoms: decimal.NewFromInt(2500000000000), RateSource: "test_sheet", RateVersion: "test", ExpiresAt: time.Now().Add(time.Minute)}
			q.live = chainassets.BaseETHWithdrawalQuote{Sender: sender, Recipient: req.Recipient, USDPerETH: q.terms.Rate, NetWei: q.terms.NetAtoms, FeeBudgetWei: q.terms.FeeAtoms, MaxFeePerGas: decimal.NewFromInt(200000000), PriorityFeePerGas: decimal.NewFromInt(1), RateSource: q.terms.RateSource, ExpiresAt: q.terms.ExpiresAt, GasLimit: 21000}
			cfg := &wd.Config{EnableBaseETH: true, BaseETHPreviewTreasury: sender, MinUSD: "5", MaxUSD: "5", Risk: risk.Config{Mode: risk.ModeMock, DefaultDecision: risk.Allow}}
			svc, tx := fundedWithdrawalService(t, db, q, cfg)
			actor := user.Actor{UserID: 1, AuthVersion: 1}
			conn := sqlx.NewSqlConnFromDB(db)
			rc := chainreceipt.NewBase(conn, tx, src)
			node := &basePayoutNode{submit: func(*types.Transaction) error { t.Fatal("existing hash was rebroadcast"); return nil }}
			payout, e := chainsend.NewBase(conn, sender, node, rc)
			if e != nil {
				t.Fatal(e)
			}
			balances := func(wantAvailable, wantHeld string) {
				t.Helper()
				var a, h decimal.Decimal
				if e := db.QueryRow("SELECT balance,held_balance FROM user_account WHERE user_id=1 AND kind='usd_balance'").Scan(&a, &h); e != nil || a.StringFixed(2) != wantAvailable || h.StringFixed(2) != wantHeld {
					t.Fatal(a, h, e)
				}
			}
			newOrder := func() int64 {
				t.Helper()
				r, e := svc.QuoteAsset(ctx, actor, chainassets.BaseSepoliaETH, req.Recipient, "5")
				if e != nil {
					t.Fatal(e)
				}
				if _, e = svc.Confirm(ctx, actor, r.Id, wd.FailedFeeRule); e == nil {
					t.Fatal("accepted wrong consent")
				}
				balances("5.00", "0.00")
				for range 2 {
					if _, e = svc.Confirm(ctx, actor, r.Id, wd.BaseETHFeeRule); e != nil {
						t.Fatal(e)
					}
				}
				balances("0.00", "5.00")
				return r.Id
			}
			if tc.name == "success" {
				id := newOrder()
				q.err = chainassets.ErrBaseWithdrawalTermsChanged
				r, e := svc.AuthorizeBaseETH(ctx, id, req.Recipient, "5.00", key, payout)
				if e != nil || r.Status != wd.Requote || r.BasePayoutId.Valid {
					t.Fatal(r, e)
				}
				balances("5.00", "0.00")
				q.err = nil
			}
			id := newOrder()
			r, e := svc.AuthorizeBaseETH(ctx, id, req.Recipient, "5.00", key, payout)
			if e != nil {
				t.Fatal(e)
			}
			again, e := svc.AuthorizeBaseETH(ctx, id, req.Recipient, "5.00", key, payout)
			if e != nil || again.TxSignature != r.TxSignature {
				t.Fatal("duplicate authorization", e)
			}
			if _, e = svc.Cancel(ctx, actor, id); e == nil {
				t.Fatal("cancelled signed payment")
			}
			k := chainsend.BaseWithdrawalKey(id)
			p, e := payout.Find(ctx, k)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = payout.Step(ctx, k); !errors.Is(e, chainsend.ErrConflict) {
				t.Fatal("dispatched without settlement handler", e)
			}
			payout.WithWithdrawalSettlement(svc.SettleBaseETH)
			var signed types.Transaction
			if e = signed.UnmarshalBinary(hexutil.MustDecode(p.SignedTx)); e != nil {
				t.Fatal(e)
			}
			raw, e := signed.MarshalJSON()
			if e != nil {
				t.Fatal(e)
			}
			oldHash := req.Hash
			editBaseJSON(t, &original.Transaction, func(m map[string]any) {
				var fields map[string]any
				if e := json.Unmarshal(raw, &fields); e != nil {
					t.Fatal(e)
				}
				for k, v := range fields {
					m[k] = v
				}
				m["from"] = sender
			})
			editBaseJSON(t, &original.Receipt, func(m map[string]any) {
				m["from"] = sender
				m["transactionHash"] = p.TxHash
				m["gasUsed"] = "0x5208"
				m["effectiveGasPrice"] = "0x5f5e100"
				m["l1Fee"] = "0x0"
				m["logs"] = []any{}
				if tc.decision != "" {
					m["status"] = "0x0"
				}
			})
			original.Block = json.RawMessage(strings.ReplaceAll(string(original.Block), oldHash, p.TxHash))
			src.proof = original
			src.proof.OperatorFee = nil
			if _, e = payout.Step(ctx, k); !errors.Is(e, chainreceipt.ErrInvalidEvidence) {
				t.Fatal("missing historical fee", e)
			}
			balances("0.00", "5.00")
			src.proof = original
			if tc.decision != "" {
				editBaseJSON(t, &src.proof.Finalized, func(m map[string]any) { m["number"] = "0x1" })
				if _, e = payout.Step(ctx, k); !errors.Is(e, chainreceipt.ErrUnconfirmed) {
					t.Fatal("nonfinal failure", e)
				}
				balances("0.00", "5.00")
				src.proof = original
			}
			results := make(chan error, 2)
			for range 2 {
				go func() { _, e := payout.Step(ctx, k); results <- e }()
			}
			for range 2 {
				if e := <-results; e != nil {
					t.Fatal(e)
				}
			}
			r, e = svc.Detail(ctx, 1, id)
			if e != nil {
				t.Fatal(e)
			}
			if tc.decision != "" {
				balances("4.98", "0.02")
				if r.Status != wd.FailureReview {
					t.Fatal(r.Status)
				}
				mustExec(t, db, "INSERT INTO admin_user(id,email,password_hash) VALUES(1,'base@example.test','unused')")
				for i := 0; i < 2; i++ {
					if e = tx.TransactCtx(ctx, func(ctx context.Context, session sqlx.Session) error {
						_, changed, e := svc.ReviewInSession(ctx, session, id, 1, tc.decision, "checked Base failure")
						if changed != (i == 0) {
							t.Fatal("duplicate decision")
						}
						return e
					}); e != nil {
						t.Fatal(e)
					}
				}
			} else if r.Status != wd.Completed || r.ActualFeeAtoms.Decimal.String() != "2100000000000" {
				t.Fatal(r.Status, r.ActualFeeAtoms)
			}
			balances(tc.returned, "0.00")
			if _, e = payout.Step(ctx, k); e != nil {
				t.Fatal(e)
			}
			balances(tc.returned, "0.00")
		})
	}
}

func TestBaseWithdrawalMigrationPreservesOrders(t *testing.T) {
	name, dsn, db, err := testRun.NewDatabase(context.Background(), "wd_base_upgrade")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err = m.Migrate(53); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'legacy')")
	const insert = "INSERT INTO usd_withdrawal(user_id,asset_id,sender,recipient,total_usd,usd_per_coin,net_atoms,fee_atoms,rate_source,rate_version,expires_at,status,failure_fee_rule,estimated_fee_atoms) VALUES (1,?,'sender','recipient',5,10000,499730000000000,270000000000,'test_sheet','old',UTC_TIMESTAMP(3),'quoted',?,?)"
	mustExec(t, db, "INSERT INTO usd_withdrawal(user_id,asset_id,sender,recipient,total_usd,usd_per_coin,net_atoms,fee_atoms,rate_source,rate_version,expires_at,status) VALUES(1,'solana-devnet:sol','sender','recipient',5,100,49995000,5000,'test_sheet','old',UTC_TIMESTAMP(3),'quoted')")
	for _, version := range []uint{54, 53, 54} {
		if err = m.Migrate(version); err != nil {
			t.Fatal(err)
		}
	}
	mustExec(t, db, insert, chainassets.BaseSepoliaETH, wd.BaseETHFeeRule, 160000000000)
	if err = m.Migrate(53); err == nil {
		t.Fatal("downgrade discarded Base quote")
	}
	var count int
	if err = db.QueryRow("SELECT COUNT(*) FROM usd_withdrawal WHERE (asset_id='solana-devnet:sol' AND net_atoms=49995000 AND estimated_fee_atoms IS NULL) OR (asset_id='base-sepolia:eth' AND estimated_fee_atoms=160000000000)").Scan(&count); err != nil || count != 2 {
		t.Fatal(count, err)
	}
}
