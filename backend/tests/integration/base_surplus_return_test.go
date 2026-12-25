//go:build integration

package integration

import (
	"context"
	"crypto/ecdsa"
	"database/sql"
	"encoding/json"
	"errors"
	"math/big"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/ethereum/go-ethereum/accounts"
	"github.com/ethereum/go-ethereum/common"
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

func baseSurplusReader(t *testing.T, s *bo.Service, payer *ecdsa.PrivateKey, asset string) (user.Actor, bo.BaseSurplusAccess) {
	t.Helper()
	actor := user.Actor{UserID: 1, AuthVersion: 1}
	idx, err := s.Idx(bo.Product, 1)
	if err != nil {
		t.Fatal(err)
	}
	a := bo.BaseSurplusAccess{Asset: asset, Wallet: strings.ToLower(crypto.PubkeyToAddress(payer.PublicKey).Hex()), Until: time.Now().Add(5 * time.Minute).Unix()}
	a.Signature = signSurplusETH(t, payer, a.Message(idx))
	return actor, a
}

type uncertainSurplus struct{ *uncertainBaseSettlement }

func (n uncertainSurplus) CheckBaseSurplusBudget(ctx context.Context, tx *types.Transaction, s string, cap *big.Int) error {
	return n.CheckBaseChangeBudget(ctx, tx, s, cap)
}

func observeBaseSurplus(t *testing.T, ctx context.Context, db *sql.DB, v, q bo.BaseSurplus, success bool) {
	t.Helper()
	var wire, request string
	if err := db.QueryRow("SELECT signed_tx,request_key FROM base_payout WHERE tx_hash=?", v.Outgoing).Scan(&wire, &request); err != nil {
		t.Fatal(err)
	}
	var tx types.Transaction
	if err := tx.UnmarshalBinary(hexutil.MustDecode(wire)); err != nil {
		t.Fatal(err)
	}
	to, amount := *tx.To(), tx.Value()
	if q.Asset == baseusdc.AssetID {
		var ok bool
		to, amount, ok = baseusdc.ParseTransfer(&tx)
		if !ok {
			t.Fatal("invalid USDC transfer")
		}
	}
	if tx.Hash().Hex() != v.Outgoing || amount.String() != q.NetAtoms || strings.ToLower(to.Hex()) != q.Wallet {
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

func TestBaseETHSurplusReturn(t *testing.T)  { checkBaseSurplusReturn(t, chainassets.BaseSepoliaETH) }
func TestBaseUSDCSurplusReturn(t *testing.T) { checkBaseSurplusReturn(t, baseusdc.AssetID) }

func checkBaseSurplusReturn(t *testing.T, asset string) {
	token := asset == baseusdc.AssetID
	for _, tc := range []struct{ kind, fault string }{
		{"", bo.SurplusPayer}, {"", bo.SurplusPlatform},
		{bo.IssueDuplicate, bo.SurplusPayer}, {bo.IssueDuplicate, bo.SurplusPlatform},
		{bo.IssueLate, bo.SurplusPayer}, {bo.IssueLate, bo.SurplusPlatform},
		{bo.IssueUnder, bo.SurplusPayer}, {bo.IssueUnder, bo.SurplusPlatform},
	} {
		kind, fault := tc.kind, tc.fault
		t.Run(strings.TrimPrefix(kind+"_"+fault, "_"), func(t *testing.T) {
			name := "eth_" + kind + "_" + fault
			if token {
				name = "usdc_" + kind + "_" + fault
			}
			ctx, db, _, s, preview := settlementTreasuryFixture(t, name, false, settlementBaseTreasury, asset)
			mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer')")
			admin := reviewAdmin(t, db, s, testRun.Name("redis", name))
			preview.UserIdx = s.UserIdx
			payer, _ := crypto.GenerateKey()
			sponsor, _ := crypto.GenerateKey()
			collector := crypto.PubkeyToAddress(sponsor.PublicKey)
			sender := strings.ToLower(collector.Hex())
			id := big.NewInt(chainassets.BaseSepoliaChainID)
			// A valid ETH receipt can exceed a uint64 even for a modest excess.
			principal := new(big.Int).Lsh(big.NewInt(1), 70)
			gross := new(big.Int).Add(principal, big.NewInt(900000000000000))
			wire := &types.DynamicFeeTx{ChainID: id, To: &collector, Gas: 21000, GasFeeCap: big.NewInt(1000000000), GasTipCap: big.NewInt(1), Value: gross}
			index := -1
			if token {
				principal, gross = big.NewInt(100000), big.NewInt(1000000)
				contract := common.HexToAddress(baseusdc.SepoliaContract)
				wire.To, wire.Value, wire.Data = &contract, new(big.Int), baseusdc.TransferData(collector, gross)
			}
			expected := new(big.Int).Sub(gross, principal)
			if kind != "" {
				gross = expected
				if token {
					wire.Data = baseusdc.TransferData(collector, gross)
				} else {
					wire.Value = gross
				}
			}
			conn := sqlx.NewSqlConnFromDB(db)
			when := time.Now().Unix() - 2
			var txs []*types.Transaction
			var hashes []string
			last := 0
			if kind == bo.IssueDuplicate {
				last = 1
			}
			for i := 0; i <= last; i++ {
				wire.Nonce = uint64(i)
				tx, err := types.SignNewTx(payer, types.NewLondonSigner(id), wire)
				if err != nil {
					t.Fatal(err)
				}
				txs, hashes = append(txs, tx), append(hashes, tx.Hash().Hex())
			}
			record := func(i int) chainreceipt.Receipt {
				t.Helper()
				source := &historicalBaseDeposit{hash: hashes[i], e: directBaseEvidenceInBlock(t, txs[i], when, hashes, i)}
				var logIndex *int
				if token {
					pos := 5 + i
					logIndex = &pos
				}
				entry, err := chainreceipt.NewBase(conn, transaction.New(db), source).Record(ctx, chainreceipt.BaseRequest{Network: chainassets.BaseSepolia, Hash: hashes[i], AssetID: asset, LogIndex: logIndex, Recipient: sender, Atoms: gross.String()})
				if err != nil {
					t.Fatal(err)
				}
				return entry.Receipt
			}
			h := hashes[last]
			receipt := record(last)
			if token {
				index = 5 + last
			}
			var cmd bo.ReceiptMatch
			if kind == "" {
				cmd = prepareSurplusReview(t, ctx, db, s, admin, receipt, principal.String())
			} else {
				quantity := "0.0009"
				if token {
					quantity = "0.9"
				}
				var verify func()
				cmd, verify = prepareWholeReceipt(t, ctx, db, s, admin, receipt, kind, quantity, when, "", func() chainreceipt.EventKey {
					_, _, key := collectionSetup(db, record(0))
					return key
				})
				defer verify()
			}
			var e error
			var nonce atomic.Uint64
			chain := baseReturnFeeRPC(t, sender, &nonce, nil)
			actor, access := baseSurplusReader(t, s, payer, asset)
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
				if q.ReturnKind != kind || q.ExecutionEnabled != (kind != "") || q.ExcessAtoms != expected.String() || q.Asset != asset || q.Sponsor != sender || q.Incoming != h {
					t.Fatal(q)
				}
				if token {
					if q.ETHUSD != "2000" || q.USDCUSD != "0.98" || q.LogIndex != int64(index) || q.Contract != strings.ToLower(baseusdc.SepoliaContract) || q.BudgetAtoms != "47142" {
						t.Fatal("USDC conversion", q)
					}
					_, ethProof := baseSurplusReader(t, s, payer, chainassets.BaseSepoliaETH)
					if _, e = s.QuoteBaseSurplus(ctx, chain, actor, ethProof, cmd.EventIdx); e == nil {
						t.Fatal("ETH consent accessed USDC")
					}
					if items, _, e := s.ListBaseSurplus(ctx, actor, ethProof, 1); e != nil || len(items) != 0 {
						t.Fatal("wrong asset list", items, e)
					}
					if _, e = exec.Inspect(ctx, h, 0); e == nil {
						t.Fatal("wrong log index")
					}
					tampered := q
					tampered.LogIndex++
					if _, e = s.AuthorizeBaseSurplus(ctx, actor, q.EventIdx, q.QuoteIdx, signSurplusETH(t, payer, tampered.Message())); e == nil {
						t.Fatal("altered log accepted")
					}
				}
				auth := signSurplusETH(t, payer, q.Message())
				if kind != "" {
					trial, err := preview.QuoteBaseSurplus(ctx, chain, actor, access, cmd.EventIdx)
					if err != nil || trial.ExecutionEnabled || trial.NetAtoms != q.NetAtoms || trial.ReturnKind != kind {
						t.Fatal("other asset switch allowed full refund", trial, err)
					}
					if _, err = preview.AuthorizeBaseSurplus(ctx, actor, q.EventIdx, q.QuoteIdx, auth); err == nil {
						t.Fatal("accepted authorization with execution disabled")
					}
					if _, err = exec.Find(ctx, trial.QuoteIdx); err == nil {
						t.Fatal("preview persisted as a signing request")
					}
					for _, reason := range []string{"", bo.IssueDuplicate, bo.IssueLate, bo.IssueUnder} {
						if reason == kind {
							continue
						}
						altered := q
						altered.ReturnKind = reason
						if _, err = s.AuthorizeBaseSurplus(ctx, actor, q.EventIdx, q.QuoteIdx, signSurplusETH(t, payer, altered.Message())); err == nil {
							t.Fatal("authorization reused across refund reasons")
						}
					}
				}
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
				if e != nil || len(rows) != 1 || rows[0].State != bo.SurplusAuthorized || rows[0].ExecutionEnabled != q.ExecutionEnabled || rows[0].Message() != q.Message() {
					t.Fatal("confirmed view", rows, e)
				}
				inspected, e := exec.Inspect(ctx, h, index)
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
			locked := reconciledReceipt(t, ctx, s, admin, cmd.EventIdx)
			if !locked.Amounts.Pending.IsPositive() || !locked.Amounts.Pending.Equal(locked.Amounts.Reserved) || !locked.Amounts.Refunded.IsZero() {
				t.Fatal("unsettled refund", locked)
			}
			observeBaseSurplus(t, ctx, db, v, q, false)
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
			observeBaseSurplus(t, ctx, db, v, q, true)
			final, _, e := s.ListBaseSurplus(ctx, actor, access, 1)
			if e != nil || len(final) != 1 || final[0].SentAtoms != q.NetAtoms || final[0].LastFeeWei != "4200000000000" {
				t.Fatal("final receipt", final, e)
			}
			got := final[0]
			line := reconciledReceipt(t, ctx, s, admin, cmd.EventIdx)
			if line.Amounts.Refunded.String() != got.SentAtoms || line.Amounts.Pending.String() != got.PendingAtoms || line.Amounts.Charged.String() != got.ChargedAtoms || !line.Amounts.Reserved.IsZero() {
				t.Fatal("refund reconciliation", line, got)
			}
			balances, e := chainreceipt.PendingLiabilities(ctx, conn)
			if e != nil {
				t.Fatal(e)
			}
			if token && fault == bo.SurplusPayer {
				// 4.2e12 wei at 2000/0.98 = 8571.428... USDC atoms per attempt.
				if q.ChargedAtoms != "8571" || q.TotalCapAtoms != "55713" || got.State != bo.SurplusResidual || got.ChargedAtoms != "17142" || got.PendingAtoms != "38571" || got.SentAtoms != "844287" || len(balances) != 1 || balances[0].Quantity != "0.038571" {
					t.Fatal(q, got, balances)
				}
			} else if fault == bo.SurplusPayer {
				cap, _ := new(big.Int).SetString(q.BudgetWei, 10)
				if q.ChargedAtoms != "4200000000000" || q.TotalCapAtoms != new(big.Int).Add(cap, big.NewInt(4200000000000)).String() || got.State != bo.SurplusResidual || got.ChargedAtoms != "8400000000000" || got.PendingAtoms != new(big.Int).Sub(cap, big.NewInt(4200000000000)).String() || len(balances) != 1 {
					t.Fatal(q, got, balances)
				}
			} else if got.SentAtoms != got.ExcessAtoms || got.State != bo.SurplusReturned || got.ChargedAtoms != "0" || got.PendingAtoms != "0" || len(balances) != 0 {
				t.Fatal(got, balances)
			}
			if token && kind == bo.IssueUnder && fault == bo.SurplusPayer {
				// The original wallet is registered later. The refund transfer must
				// not create a second external receipt or erase its old remainder.
				mustExec(t, db, `INSERT INTO chain_receive_address(network,owner,route)
				  SELECT 'base-sepolia',recipient,'single_use' FROM base_payout WHERE tx_hash=?`, v.Outgoing)
				managed, err := s.AdminReceiptReconciliation(ctx, admin, bo.ReceiptManaged, 1)
				if err != nil || managed.Count != 1 || managed.IssueCount != 0 || len(managed.Totals) != 1 || managed.Totals[0].Managed.String() != got.SentAtoms || managed.Totals[0].External.Pending.String() != got.PendingAtoms {
					t.Fatal("payout counted as a new deposit", managed, err)
				}
				mustExec(t, db, "UPDATE chain_base_surplus_return SET pending_atoms='38572'")
				report, err := s.AdminReceiptReconciliation(ctx, admin, bo.ReceiptIssues, 1)
				if err != nil || len(report.Items) != 1 || !slices.Contains(report.Items[0].Issues, bo.ReceiptRefundMismatch) || report.Items[0].Amounts.Difference.String() != "-1" || report.Items[0].Amounts.Refunded.String() != got.SentAtoms {
					t.Fatal("refund cannot be inferred from pending", report, err)
				}
			}
			var payouts, usd int
			if err := db.QueryRow("SELECT (SELECT COUNT(*) FROM base_payout),(SELECT COUNT(*) FROM ledger_voucher)").Scan(&payouts, &usd); err != nil || payouts != 2 || usd != 0 {
				t.Fatal(payouts, usd, err)
			}
		})
	}
}

func TestBaseSurplusMigration(t *testing.T)     { checkBaseSurplusMigration(t, false) }
func TestBaseUSDCSurplusMigration(t *testing.T) { checkBaseSurplusMigration(t, true) }

func checkBaseSurplusMigration(t *testing.T, token bool) {
	fixture := "base-eth"
	versions := []uint{135, 136, 135, 136}
	if token {
		fixture, versions = "base-usdc", []uint{136, 137}
	}
	name, dsn, db, e := testRun.NewDatabase(context.Background(), "surplus_base_migration_"+strings.TrimPrefix(fixture, "base-"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	m, e := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if e != nil {
		t.Fatal(e)
	}
	defer m.Close()
	for _, version := range versions {
		if e = m.Migrate(version); e != nil {
			t.Fatal(version, e)
		}
	}
	ctx := context.Background()
	receipt := recordCollectionFixture(t, db, fixture)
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
	if token {
		mustExec(t, db, "INSERT INTO chain_base_surplus_return(event_id,asset_id,responsibility,state,pending_atoms) SELECT id,asset_id,'payer','ready','1' FROM chain_transfer_event")
		if e = m.Migrate(136); e == nil || !strings.Contains(e.Error(), "ck_no_usdc_surplus_136") {
			t.Fatal("USDC downgrade guard", e)
		}
		return
	}
	mustExec(t, db, "INSERT INTO chain_base_surplus_return(event_id,responsibility,state,pending_wei) SELECT id,'payer','ready','1' FROM chain_transfer_event")
	if e = m.Migrate(137); e != nil {
		t.Fatal(e)
	}
	var asset, pending string
	if e = db.QueryRow("SELECT asset_id,pending_atoms FROM chain_base_surplus_return").Scan(&asset, &pending); e != nil || asset != chainassets.BaseSepoliaETH || pending != "1" {
		t.Fatal(asset, pending, e)
	}
	if e = m.Migrate(136); e != nil {
		t.Fatal(e)
	}
	if e = db.QueryRow("SELECT pending_wei FROM chain_base_surplus_return").Scan(&pending); e != nil || pending != "1" {
		t.Fatal(pending, e)
	}
	if e = m.Migrate(135); e == nil || !strings.Contains(e.Error(), "ck_no_base_surplus_135") {
		t.Fatal("missing downgrade guard", e)
	}
}
