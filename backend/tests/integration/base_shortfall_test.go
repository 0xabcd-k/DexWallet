//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseeth"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type baseShortfallNode struct {
	historicalBaseDeposit
	sends     uint64
	tx        *types.Transaction
	signature string
}

func (n *baseShortfallNode) PriceBaseShortfall(_ context.Context, _ int64, asset, wallet, to, due string, deadline int64) (chainassets.BaseShortfallPrice, error) {
	now := time.Now().Unix()
	price := "3000"
	if asset == baseusdc.AssetID {
		price = "1.02"
	}
	return chainassets.BaseShortfallPrice{FeeCapWei: "100000000000000", ETHUSD: "3000", AssetUSD: price, QuotedAt: now, ValidUntil: now + 60, ValidBefore: now + 120}, nil
}
func (n *baseShortfallNode) AdmitBaseDeposit(ctx context.Context, id int64, q chainassets.DepositPreview, data []byte) error {
	_, err := n.BaseDepositEnvelope(ctx, q, data)
	return err
}
func (n *baseShortfallNode) BaseDepositEnvelope(ctx context.Context, q chainassets.DepositPreview, data []byte) (*types.Transaction, error) {
	target := common.HexToAddress(baseusdc.SepoliaContract)
	if q.AssetID == chainassets.BaseSepoliaETH {
		target = common.HexToAddress(baseeth.Manager)
	}
	return types.NewTx(&types.DynamicFeeTx{ChainID: big.NewInt(chainassets.BaseSepoliaChainID), Nonce: n.sends, To: &target, Gas: 80000, GasFeeCap: big.NewInt(1000000000), GasTipCap: big.NewInt(1), Data: data}), nil
}
func (n *baseShortfallNode) BroadcastCheckedBase(ctx context.Context, tx *types.Transaction, q chainassets.DepositPreview, sig string, admit func() error) error {
	if err := admit(); err != nil {
		return err
	}
	n.sends++
	n.tx, n.signature, n.hash, n.lookupQuote = tx, sig, tx.Hash().Hex(), q.QuoteIdx
	n.lookupBlock = common.HexToHash("0x124").Hex()
	n.e = chainassets.BaseEvidence{}
	return errors.New("lost broadcast response")
}
func (n *baseShortfallNode) observe(t *testing.T, v bo.Shortfall, when int64, success bool) {
	t.Helper()
	e := returnEvidence(t, n.tx, when, success)
	if success && v.AssetID == chainassets.BaseSepoliaETH {
		q, err := v.BasePreview()
		if err != nil {
			t.Fatal(err)
		}
		a, err := q.BaseAuthorization()
		if err != nil {
			t.Fatal(err)
		}
		g, err := a.BaseProof.(baseeth.Redemption).Signed(n.signature)
		if err != nil {
			t.Fatal(err)
		}
		payload, err := g.EventData()
		if err != nil {
			t.Fatal(err)
		}
		var trace, r map[string]any
		if json.Unmarshal(e.CallTrace, &trace) != nil || json.Unmarshal(e.Receipt, &r) != nil {
			t.Fatal("test evidence")
		}
		call := func(from, to, value string) map[string]any {
			return map[string]any{"type": "CALL", "from": from, "to": to, "gas": "0x2000", "gasUsed": "0x1000", "input": "0x", "value": value}
		}
		delegated := call(baseeth.Manager, v.Wallet, "0x0")
		delegated["calls"] = []any{call(v.Wallet, v.Collector, hexutil.EncodeBig(a.Amount))}
		trace["calls"] = []any{delegated}
		e.CallTrace, _ = json.Marshal(trace)
		r["logs"] = []any{map[string]any{"blockHash": r["blockHash"], "blockNumber": "0x64", "transactionHash": n.hash, "transactionIndex": "0x0", "logIndex": "0x3", "removed": false, "address": baseeth.Manager, "topics": []string{baseeth.RedeemedTopic.Hex(), common.BytesToHash(a.From.Bytes()).Hex(), common.BytesToHash(a.To.Bytes()).Hex()}, "data": hexutil.Encode(payload)}}
		e.Receipt, _ = json.Marshal(r)
	}
	for _, raw := range []*json.RawMessage{&e.Block, &e.Transaction, &e.Receipt} {
		*raw = bytes.ReplaceAll(*raw, []byte(common.HexToHash("0x123").Hex()), []byte(n.lookupBlock))
		*raw = bytes.ReplaceAll(*raw, []byte(`"0x64"`), []byte(`"0x65"`))
	}
	e.Finalized = e.Block
	n.e = e
}

func TestBaseShortfall(t *testing.T) {
	for _, test := range []struct{ name, asset, mode string }{
		{"eth", chainassets.BaseSepoliaETH, "retry"}, {"usdc", baseusdc.AssetID, "retry"},
		{"eth_fault", chainassets.BaseSepoliaETH, "fault"}, {"usdc_late", baseusdc.AssetID, "late"},
		{"usdc_small", baseusdc.AssetID, "small"}, {"eth_sum", chainassets.BaseSepoliaETH, "sum"}, {"usdc_cap", baseusdc.AssetID, "cap"},
	} {
		t.Run(test.name, func(t *testing.T) {
			asset := test.asset
			payer, _ := crypto.GenerateKey()
			sponsor, _ := crypto.GenerateKey()
			to := crypto.PubkeyToAddress(sponsor.PublicKey)
			wallet, collector := strings.ToLower(crypto.PubkeyToAddress(payer.PublicKey).Hex()), strings.ToLower(to.Hex())
			name := "short_base_" + test.name
			ctx, db, ledger, s, preview := settlementTreasuryFixture(t, name, false, collector, asset)
			mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer')")
			admin := reviewAdmin(t, db, s, testRun.Name("redis", name))
			actor := user.Actor{UserID: 1, AuthVersion: 1}
			preview.UserIdx = s.UserIdx
			idx, err := s.Idx(bo.Product, 1)
			if err != nil {
				t.Fatal(err)
			}
			first, due := big.NewInt(2000000000000000), big.NewInt(1000000000000000)
			id := big.NewInt(chainassets.BaseSepoliaChainID)
			wire := &types.DynamicFeeTx{ChainID: id, To: &to, Value: first, Gas: 100000, GasFeeCap: big.NewInt(1000000000), GasTipCap: big.NewInt(1)}
			req := chainreceipt.BaseRequest{Network: chainassets.BaseSepolia, AssetID: asset, Recipient: collector}
			if asset == baseusdc.AssetID {
				first, due = big.NewInt(101001), big.NewInt(1000000)
				target := common.HexToAddress(baseusdc.SepoliaContract)
				wire.To, wire.Value, wire.Data = &target, new(big.Int), baseusdc.TransferData(to, first)
				logIndex := 5
				req.LogIndex = &logIndex
			}
			tx, err := types.SignNewTx(payer, types.NewLondonSigner(id), wire)
			if err != nil {
				t.Fatal(err)
			}
			req.Atoms, req.Hash = first.String(), tx.Hash().Hex()
			conn := sqlx.NewSqlConnFromDB(db)
			stored, err := chainreceipt.NewBase(conn, transaction.New(db), &historicalBaseDeposit{hash: req.Hash, e: directBaseEvidenceInBlock(t, tx, time.Now().Unix()-1, []string{req.Hash}, 0)}).Record(ctx, req)
			if err != nil {
				t.Fatal(err)
			}
			a, q, _ := collectionSetup(db, stored.Receipt)
			q.Purpose, q.BeneficiaryID, q.Atoms = chainreceipt.ReceiveMerchantPayment, 1, new(big.Int).Add(first, due).String()
			if err = a.Register(ctx, q.Network, q.Recipient, chainreceipt.SingleUseAddress); err != nil {
				t.Fatal(err)
			}
			if _, err = a.Open(ctx, q); err != nil {
				t.Fatal(err)
			}
			mustExec(t, db, "UPDATE chain_receive_request SET opens_at=1")
			rows, _, _, err := s.AdminExceptions(ctx, admin, bo.ExceptionReceipts, 1, false)
			if err != nil || len(rows) != 1 || !rows[0].CanReviewShortfall {
				t.Fatal("eligibility", len(rows), err)
			}
			in := bo.ReceiptMatch{EventIdx: rows[0].Idx, RequestIdx: rows[0].RequestIdx, Signature: req.Hash, Reason: "verified original amount"}
			review := func(prev, hash, fault string) {
				t.Helper()
				if err := s.ReviewBaseShortfall(ctx, admin, in, prev, hash, fault); err != nil {
					t.Fatal("review", err)
				}
			}
			review("", "", bo.SurplusPayer)
			read := bo.ShortfallAccess{Wallet: wallet, AssetID: asset, Until: time.Now().Unix() + 240}
			read.Signature = signSurplusETH(t, payer, bo.ShortfallInquiry(idx, wallet, asset, read.Until))
			get := func() bo.Shortfall {
				t.Helper()
				list, more, err := s.ListBaseShortfalls(ctx, actor, read, 1)
				if err != nil || more || len(list) != 1 || list[0].DueAtoms != due.String() {
					t.Fatal("list", err, list)
				}
				return list[0]
			}
			node := new(baseShortfallNode)
			exec := bo.NewBaseSepoliaShortfalls(db)
			sign := func(digest string) string {
				sig, e := crypto.Sign(common.HexToHash(digest).Bytes(), payer)
				if e != nil {
					t.Fatal(e)
				}
				sig[64] += 27
				return hexutil.Encode(sig)
			}
			submit := func() bo.Shortfall {
				t.Helper()
				attempt := get().AttemptIdx
				p, e := preview.QuoteBaseShortfall(ctx, node, actor, read, attempt)
				if e != nil || p.ExecutionEnabled {
					t.Fatal("preview", e)
				}
				v, e := s.QuoteBaseShortfall(ctx, node, actor, read, attempt)
				if e != nil || !v.ExecutionEnabled || v.FeeUSD != "0.30" || v.FirstSignature != req.Hash {
					t.Fatal("quote", e, v)
				}
				if _, e = s.AuthorizeBaseShortfall(ctx, node, actor, attempt, read.Signature); e == nil {
					t.Fatal("inquiry authorized funds")
				}
				sig := sign(v.Digest)
				if node.sends == 0 {
					if _, e = s.AuthorizeBaseShortfall(ctx, node, actor, attempt, sig); e == nil {
						t.Fatal("missing funds accepted")
					}
					if _, e = ledger.post(funding(1, 1, "1.00")); e != nil {
						t.Fatal(e)
					}
				}
				for range 2 {
					x, e := s.AuthorizeBaseShortfall(ctx, node, actor, attempt, sig)
					if e != nil || x.State != bo.ShortfallAuthorized {
						t.Fatal("authorization", x.State, e)
					}
				}
				if _, e = exec.StepBase(ctx, node, attempt, sponsor, big.NewInt(1)); e == nil {
					t.Fatal("low operator cap")
				}
				count := node.sends
				state, e := exec.StepBase(ctx, node, attempt, sponsor, big.NewInt(100000000000000))
				if !errors.Is(e, chainsend.ErrOutcomeUnknown) || state != bo.ShortfallSubmitted {
					t.Fatal("send", state, e)
				}
				if state, e = exec.StepBase(ctx, node, attempt, nil, nil); e == nil || state != bo.ShortfallSubmitted || node.sends != count+1 {
					t.Fatal("duplicate send", state, e)
				}
				return v
			}
			v := submit()
			checkBalance := func(expected string) {
				t.Helper()
				var ok bool
				if e := db.QueryRow("SELECT balance=? AND held_balance=0 FROM user_account WHERE user_id=1 AND kind='usd_balance'", expected).Scan(&ok); e != nil || !ok {
					t.Fatal("expected available USD with no hold", expected, e)
				}
			}
			if test.mode == "retry" || test.mode == "fault" {
				node.observe(t, v, v.ValidBefore, false)
				step := func() (string, error) { return exec.StepBase(ctx, node, v.AttemptIdx, nil, nil) }
				if st, e := step(); st != bo.ShortfallSubmitted || !errors.Is(e, chainreceipt.ErrUnconfirmed) {
					t.Fatal("unexpired", st, e)
				}
				node.observe(t, v, v.ValidBefore+1, false)
				node.used = true
				if st, e := step(); st != bo.ShortfallSubmitted || e == nil {
					t.Fatal("used nonce", st, e)
				}
				node.used = false
				if st, e := step(); st != bo.ShortfallFeeReview || e != nil {
					t.Fatal("revert", st, e)
				}
				if test.mode == "fault" {
					review(v.AttemptIdx, node.hash, bo.SurplusPlatform)
					if get().ChargedUSD != "0.00" {
						t.Fatal("charged for platform fault")
					}
					checkBalance("1.00")
					return
				}
				review(v.AttemptIdx, node.hash, bo.SurplusPayer)
				if get().ChargedUSD != "0.01" {
					t.Fatal("revert overcharged")
				}
				review(v.AttemptIdx, "", bo.SurplusPayer)
				if get().PriorUSD != "0.01" {
					t.Fatal("missing prior charge")
				}
				v = submit()
			}
			when, want := time.Now().Unix(), chainreceipt.ShortfallApplied
			if test.mode == "late" {
				when, want = q.ExpiresAt, bo.ShortfallUnapplied
			}
			node.observe(t, v, when, true)
			fee, balance := "0.01", "0.99"
			switch test.mode {
			case "retry":
				balance = "0.98"
			case "small":
				// 21,000 gas at 0.1 gwei is $0.0063 at this quote.
				node.e.Receipt = bytes.Replace(node.e.Receipt, []byte(`"effectiveGasPrice":"0xbebc200"`), []byte(`"effectiveGasPrice":"0x5f5e100"`), 1)
				fee, balance = "0.00", "1.00"
			case "sum":
				// $0.0126 + $0.003 + $0.0045 totals $0.0201 before truncation.
				node.e.Receipt = bytes.Replace(node.e.Receipt, []byte(`"l1Fee":"0x0"`), []byte(`"l1Fee":"0xe8d4a51000"`), 1)
				node.e.OperatorFee, _ = json.Marshal(common.BigToHash(big.NewInt(1500000000000)).Hex())
				fee, balance = "0.02", "0.98"
			case "cap":
				node.e.Receipt = bytes.Replace(node.e.Receipt, []byte(`"l1Fee":"0x0"`), []byte(`"l1Fee":"0x5af3107a4000"`), 1)
				fee, balance = "0.30", "0.70"
			}
			for range 2 {
				state, e := exec.StepBase(ctx, node, v.AttemptIdx, nil, nil)
				if state != want || e != nil {
					t.Fatal("recover", state, e)
				}
			}
			found, e := a.Find(ctx, q.Key)
			if e != nil || (want == bo.ShortfallUnapplied && found.Event != nil) || (want != bo.ShortfallUnapplied && (found.Supplement == nil || found.Supplement.Signature != node.hash)) {
				t.Fatal("pair", found, e)
			}
			checkBalance(balance)
			var held int
			if err = db.QueryRow("SELECT COUNT(*) FROM account_hold WHERE status='held'").Scan(&held); err != nil || held != 0 || get().ChargedUSD != fee {
				t.Fatal("actual fee", held, err, get())
			}
		})
	}
}

func TestBaseShortfallMigration(t *testing.T) {
	name, dsn, db, err := testRun.NewDatabase(context.Background(), "shortfall_schema")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err = m.Migrate(144); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, `INSERT INTO chain_sol_shortfall(request_id,first_event_id,first_revision,attempt_idx,responsibility,state,wallet_signature,tx_signature,prior_usd)
 VALUES(1,1,0,REPEAT('a',32),'payer','submitted',REPEAT('w',88),REPEAT('t',88),0.07)`)
	for _, version := range []uint{145, 144, 145} {
		if err = m.Migrate(version); err != nil {
			t.Fatal(version, err)
		}
	}
	var count int
	if err = db.QueryRow(`SELECT COUNT(*) FROM chain_receipt_shortfall WHERE network='solana-devnet' AND state='submitted' AND wallet_signature=REPEAT('w',88) AND tx_signature=REPEAT('t',88) AND prior_usd=0.07`).Scan(&count); err != nil || count != 1 {
		t.Fatal("lost original attempt", err)
	}
	mustExec(t, db, `INSERT INTO chain_receipt_shortfall(request_id,first_event_id,first_revision,attempt_idx,responsibility,state,network)
 VALUES(2,2,0,REPEAT('b',32),'payer','ready','base-sepolia')`)
	if err = m.Migrate(144); err == nil || !strings.Contains(err.Error(), "ck_no_base_shortfall") {
		t.Fatal("unsafe rollback", err)
	}
	if err = db.QueryRow("SELECT COUNT(*) FROM chain_receipt_shortfall").Scan(&count); err != nil || count != 2 {
		t.Fatal("lost attempts on downgrade", err)
	}
}
