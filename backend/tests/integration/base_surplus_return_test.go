//go:build integration

package integration

import (
	"context"
	"crypto/ecdsa"
	"database/sql"
	"encoding/json"
	"errors"
	"math/big"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/ethereum/go-ethereum/accounts"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func signSurplusETH(t *testing.T, key *ecdsa.PrivateKey, msg string) string {
	t.Helper()
	sig, e := crypto.Sign(accounts.TextHash([]byte(msg)), key)
	if e != nil {
		t.Fatal(e)
	}
	sig[64] += 27
	return hexutil.Encode(sig)
}

func baseSurplusReader(t *testing.T, s *bo.Service, payer *ecdsa.PrivateKey) (user.Actor, bo.BaseSurplusAccess) {
	t.Helper()
	actor := user.Actor{UserID: 1, AuthVersion: 1}
	idx, err := s.Idx(bo.Product, 1)
	if err != nil {
		t.Fatal(err)
	}
	a := bo.BaseSurplusAccess{Wallet: strings.ToLower(crypto.PubkeyToAddress(payer.PublicKey).Hex()), Until: time.Now().Add(5 * time.Minute).Unix()}
	a.Signature = signSurplusETH(t, payer, a.Message(idx))
	return actor, a
}

type uncertainSurplus struct{ *uncertainBaseSettlement }

func (n uncertainSurplus) CheckBaseSurplusBudget(ctx context.Context, tx *types.Transaction, s string, cap *big.Int) error {
	return n.CheckBaseChangeBudget(ctx, tx, s, cap)
}

func observeSurplusETH(t *testing.T, ctx context.Context, db *sql.DB, v, q bo.BaseSurplus, success bool) {
	t.Helper()
	var wire, request string
	if err := db.QueryRow("SELECT signed_tx,request_key FROM base_payout WHERE tx_hash=?", v.Outgoing).Scan(&wire, &request); err != nil {
		t.Fatal(err)
	}
	var tx types.Transaction
	if err := tx.UnmarshalBinary(hexutil.MustDecode(wire)); err != nil {
		t.Fatal(err)
	}
	if tx.Hash().Hex() != v.Outgoing || tx.Value().String() != q.NetWei || strings.ToLower(tx.To().Hex()) != q.Wallet {
		t.Fatal("changed authorized ETH refund")
	}
	obs := uncertainSurplus{&uncertainBaseSettlement{historicalBaseDeposit: &historicalBaseDeposit{hash: v.Outgoing, e: chainassets.BaseEvidence{Transaction: json.RawMessage("null"), Receipt: json.RawMessage("null")}}, pending: tx.Nonce()}}
	conn := sqlx.NewSqlConnFromDB(db)
	send, e := chainsend.NewBase(conn, q.Sponsor, obs, chainreceipt.NewBase(conn, transaction.New(db), obs))
	if e != nil {
		t.Fatal(e)
	}
	if _, e = send.Step(ctx, request); e == nil || obs.attempts != 0 {
		t.Fatal("unbound refund")
	}
	send.WithSurplus(bo.NewSepoliaSurplusReturns(db))
	if _, e = send.Step(ctx, request); !errors.Is(e, chainsend.ErrOutcomeUnknown) || obs.attempts != 1 || obs.checked == nil || obs.checked.String() != q.BudgetWei {
		t.Fatal("lost submission", e, obs.checked)
	}
	obs.pending = tx.Nonce()
	if _, e = send.Step(ctx, request); !errors.Is(e, chainsend.ErrOutcomeUnknown) || obs.attempts != 1 {
		t.Fatal("duplicate submission", e)
	}
	obs.e = returnEvidence(t, &tx, time.Now().Unix(), success)
	finalized := obs.e.Finalized
	obs.e.Finalized = json.RawMessage(`{"number":"0x63","hash":"0x0000000000000000000000000000000000000000000000000000000000000001"}`)
	if _, e = send.Step(ctx, request); !errors.Is(e, chainreceipt.ErrUnconfirmed) {
		t.Fatal("premature finality", e)
	}
	obs.e.Finalized = finalized
	for range 2 {
		if _, e = send.Step(ctx, request); e != nil {
			t.Fatal(e)
		}
	}
}

func TestBaseETHSurplusReturn(t *testing.T) {
	for _, fault := range []string{bo.SurplusPayer, bo.SurplusPlatform} {
		t.Run(fault, func(t *testing.T) {
			name := "eth_surplus_" + fault
			ctx, db, _, s, _ := settlementFixture(t, name, false)
			mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer')")
			admin := reviewAdmin(t, db, s, testRun.Name("redis", name))
			payer, _ := crypto.GenerateKey()
			sponsor, _ := crypto.GenerateKey()
			collector := crypto.PubkeyToAddress(sponsor.PublicKey)
			sender := strings.ToLower(collector.Hex())
			id := big.NewInt(chainassets.BaseSepoliaChainID)
			// A valid ETH receipt can exceed a uint64 even for a modest excess.
			principal := new(big.Int).Lsh(big.NewInt(1), 70)
			gross := new(big.Int).Add(principal, big.NewInt(900000000000000))
			incoming, e := types.SignNewTx(payer, types.NewLondonSigner(id), &types.DynamicFeeTx{ChainID: id, To: &collector, Gas: 21000, GasFeeCap: big.NewInt(1000000000), GasTipCap: big.NewInt(1), Value: gross})
			if e != nil {
				t.Fatal(e)
			}
			h := incoming.Hash().Hex()
			source := &historicalBaseDeposit{hash: h, e: returnEvidence(t, incoming, time.Now().Unix()-2, true)}
			conn := sqlx.NewSqlConnFromDB(db)
			entry, e := chainreceipt.NewBase(conn, transaction.New(db), source).Record(ctx, chainreceipt.BaseRequest{Network: chainassets.BaseSepolia, Hash: h, AssetID: chainassets.BaseSepoliaETH, Recipient: sender, Atoms: gross.String()})
			if e != nil {
				t.Fatal(e)
			}
			cmd := prepareSurplusReview(t, ctx, db, s, admin, entry.Receipt, principal.String())
			var nonce atomic.Uint64
			chain := baseReturnFeeRPC(t, sender, &nonce, nil)
			actor, access := baseSurplusReader(t, s, payer)
			bad := access
			bad.Until--
			if _, _, e = s.ListBaseSurplus(ctx, actor, bad, 1); e == nil {
				t.Fatal("altered proof accepted")
			}
			if _, e = s.QuoteBaseSurplus(ctx, chain, actor, access, cmd.EventIdx); e == nil {
				t.Fatal("quote without review")
			}
			for range 2 {
				if e = s.ReviewSurplus(ctx, admin, cmd, "", fault); e != nil {
					t.Fatal(e)
				}
			}
			exec := s.BaseSurplusReturns()
			sign := func() (bo.BaseSurplus, bo.BaseSurplus) {
				t.Helper()
				q, e := s.QuoteBaseSurplus(ctx, chain, actor, access, cmd.EventIdx)
				if e != nil {
					t.Fatal("quote", e)
				}
				if q.ExcessWei != "900000000000000" || q.Sponsor != sender || q.Incoming != h {
					t.Fatal(q)
				}
				auth := signSurplusETH(t, payer, q.Message())
				for _, wrong := range []string{access.Signature, signSurplusETH(t, sponsor, q.Message()), signSurplusETH(t, payer, strings.Replace(q.Message(), "84532", "8453", 1))} {
					if _, e = s.AuthorizeBaseSurplus(ctx, actor, q.EventIdx, q.QuoteIdx, wrong); e == nil {
						t.Fatal("wrong proof accepted")
					}
				}
				for range 2 {
					approved, e := s.AuthorizeBaseSurplus(ctx, actor, q.EventIdx, q.QuoteIdx, auth)
					if e != nil || approved.Message() != q.Message() {
						t.Fatal("consent", e)
					}
				}
				if _, e = s.QuoteBaseSurplus(ctx, chain, actor, access, q.EventIdx); e == nil {
					t.Fatal("active consent overwritten")
				}
				rows, _, e := s.ListBaseSurplus(ctx, actor, access, 1)
				if e != nil || len(rows) != 1 || rows[0].State != bo.SurplusAuthorized || rows[0].Message() != q.Message() {
					t.Fatal("confirmed view", rows, e)
				}
				inspected, e := exec.Inspect(ctx, h)
				if e != nil || inspected.State != bo.SurplusAuthorized || inspected.Message() != q.Message() {
					t.Fatal("operator quote", inspected, e)
				}
				if _, e = exec.Sign(ctx, chain, q.QuoteIdx, sponsor, big.NewInt(1)); e == nil {
					t.Fatal("operator limit ignored")
				}
				v, e := exec.Sign(ctx, chain, q.QuoteIdx, sponsor, big.NewInt(100000000000000))
				if e != nil || v.State != bo.SurplusPaying {
					t.Fatal("sign", e, v)
				}
				if _, e = exec.Step(ctx, chain, q.QuoteIdx, h); e == nil {
					t.Fatal("incoming used as outgoing")
				}
				return q, v
			}
			q, v := sign()
			observeSurplusETH(t, ctx, db, v, q, false)
			rows, _, _, e := s.AdminExceptions(ctx, admin, bo.ExceptionReceipts, 1, false)
			if e != nil || len(rows) != 1 || !rows[0].CanReviewReturn || rows[0].ReturnState != bo.SurplusFeeReview || rows[0].ReturnFee != "0.0000042" {
				t.Fatal("fee review", rows, e)
			}
			if _, e = s.QuoteBaseSurplus(ctx, chain, actor, access, cmd.EventIdx); e == nil {
				t.Fatal("unassessed failure retried")
			}
			for range 2 {
				if e = s.ReviewSurplus(ctx, admin, cmd, v.Outgoing, fault); e != nil {
					t.Fatal("review", e)
				}
			}
			nonce.Add(1)
			old := q
			q, v = sign()
			if v.Outgoing == q.Outgoing || q.Outgoing == "" || q.QuoteIdx == old.QuoteIdx {
				t.Fatal("retry reused authorization")
			}
			observeSurplusETH(t, ctx, db, v, q, true)
			final, _, e := s.ListBaseSurplus(ctx, actor, access, 1)
			if e != nil || len(final) != 1 || final[0].SentWei != q.NetWei || final[0].LastFeeWei != "4200000000000" {
				t.Fatal("final receipt", final, e)
			}
			got := final[0]
			balances, e := chainreceipt.PendingLiabilities(ctx, conn)
			if e != nil {
				t.Fatal(e)
			}
			if fault == bo.SurplusPayer {
				cap, _ := new(big.Int).SetString(q.BudgetWei, 10)
				if q.ChargedWei != "4200000000000" || q.TotalCapWei != new(big.Int).Add(cap, big.NewInt(4200000000000)).String() || got.State != bo.SurplusResidual || got.ChargedWei != "8400000000000" || got.PendingWei != new(big.Int).Sub(cap, big.NewInt(4200000000000)).String() || len(balances) != 1 {
					t.Fatal(q, got, balances)
				}
			} else if got.SentWei != got.ExcessWei || got.State != bo.SurplusReturned || got.ChargedWei != "0" || got.PendingWei != "0" || len(balances) != 0 {
				t.Fatal(got, balances)
			}
			var payouts, usd int
			if err := db.QueryRow("SELECT (SELECT COUNT(*) FROM base_payout),(SELECT COUNT(*) FROM ledger_voucher)").Scan(&payouts, &usd); err != nil || payouts != 2 || usd != 0 {
				t.Fatal(payouts, usd, err)
			}
		})
	}
}

func TestBaseSurplusMigration(t *testing.T) {
	name, dsn, db, e := testRun.NewDatabase(context.Background(), "surplus_base_migration")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	m, e := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if e != nil {
		t.Fatal(e)
	}
	defer m.Close()
	for _, version := range []uint{135, 136, 135, 136} {
		if e = m.Migrate(version); e != nil {
			t.Fatal(version, e)
		}
	}
	ctx := context.Background()
	receipt := recordCollectionFixture(t, db, "base-eth")
	store, terms, _ := collectionSetup(db, receipt)
	terms.Purpose = chainreceipt.ReceiveMerchantPayment
	if e = store.Register(ctx, terms.Network, terms.Recipient, chainreceipt.SingleUseAddress); e != nil {
		t.Fatal(e)
	}
	if _, e = store.Open(ctx, terms); e != nil {
		t.Fatal(e)
	}
	mustExec(t, db, "UPDATE chain_receive_request SET matched_event_id=(SELECT id FROM chain_transfer_event)")
	mustExec(t, db, "INSERT INTO chain_receipt_surplus(event_id,excess_atoms) SELECT id,'1' FROM chain_transfer_event")
	mustExec(t, db, "INSERT INTO chain_base_surplus_return(event_id,responsibility,state,pending_wei) SELECT id,'payer','ready','1' FROM chain_transfer_event")
	if e = m.Migrate(135); e == nil || !strings.Contains(e.Error(), "ck_no_base_surplus_135") {
		t.Fatal("missing downgrade guard", e)
	}
}
