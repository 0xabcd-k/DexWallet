//go:build integration

package integration

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	pm "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	"github.com/shopspring/decimal"
	"github.com/xssnick/tonutils-go/ton/wallet"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type tonSurplusNode struct {
	*recoverySource
	submits int
	seq     uint32
}

func (n *tonSurplusNode) PreviewTONSurplus(ctx context.Context, _ int64, c chainassets.TONWithdrawalConfig, recipient, key string, sent int64) (chainassets.TONWithdrawalPreview, error) {
	return n.CheckTONSettlement(ctx, c, recipient, key, sent)
}
func (n *tonSurplusNode) CheckTONSettlement(ctx context.Context, c chainassets.TONWithdrawalConfig, recipient, key string, sent int64) (chainassets.TONWithdrawalPreview, error) {
	q, e := (tonMerchantQuote{}).CheckTONSettlement(ctx, c, recipient, key, sent)
	q.Subwallet, q.Seqno, q.ValidUntil = wallet.DefaultSubwallet, n.seq, uint32(time.Now().Unix()+120)
	q.EstimatedGain = q.Sent.Sub(decimal.New(12000, -9))
	return q, e
}
func (n *tonSurplusNode) SubmitTON(context.Context, string, []byte) error {
	n.submits++
	return errors.New("lost broadcast acknowledgement")
}

func TestTONSurplusReturn(t *testing.T) {
	for _, fault := range []string{bo.SurplusPayer, bo.SurplusPlatform} {
		t.Run(fault, func(t *testing.T) {
			name := "ton_surplus_" + fault
			ctx, db, _, s, _ := settlementFixture(t, name, false)
			mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer')")
			admin := reviewAdmin(t, db, s, testRun.Name("redis", name))
			actor := user.Actor{UserID: 1, AuthVersion: 1}
			userIdx, err := s.Idx(bo.Product, 1)
			if err != nil {
				t.Fatal(err)
			}
			payer := ed25519.NewKeyFromSeed([]byte(strings.Repeat("p", 32)))
			sponsor := ed25519.NewKeyFromSeed([]byte(strings.Repeat("s", 32)))
			walletAddr := func(k ed25519.PrivateKey) string {
				addr, e := wallet.AddressFromPubKey(k.Public().(ed25519.PublicKey), wallet.V4R2, wallet.DefaultSubwallet)
				if e != nil {
					t.Fatal(e)
				}
				return addr.StringRaw()
			}
			sign := func(message string) string { return hex.EncodeToString(ed25519.Sign(payer, []byte(message))) }
			proof := bo.TONSurplusAccess{Wallet: walletAddr(payer), PublicKey: hex.EncodeToString(payer.Public().(ed25519.PublicKey)), Until: time.Now().Unix() + 120}
			proof.Signature = sign(proof.Message(userIdx))
			receipt := recordCollectionFixture(t, db, "ton-collection-native")
			// Model the isolated test payer at the verified receipt boundary.
			receipt.Event.SourceOwner, receipt.Event.SourceAccount = proof.Wallet, proof.Wallet
			mustExec(t, db, "UPDATE chain_transfer_event SET source_owner=?,source_account=?", proof.Wallet, proof.Wallet)
			cmd := prepareSurplusReview(t, ctx, db, s, admin, receipt, "200000")
			incoming := cmd.Signature
			node := &tonSurplusNode{recoverySource: &recoverySource{tonReceiptSource: &tonReceiptSource{proof: emptyRecoveryProof()}}, seq: 10}
			cfg := chainassets.TONWithdrawalConfig{Treasury: walletAddr(sponsor), TonAPIURL: "https://testnet.tonapi.io", FeeBudgetNano: 500000}
			quote := func() (bo.TONSurplus, error) { return s.QuoteTONSurplus(ctx, node, cfg, actor, proof, cmd.EventIdx) }
			list := func(state string) bo.TONSurplus {
				t.Helper()
				rows, more, e := s.ListTONSurplus(ctx, actor, proof, 1)
				if e != nil || more || len(rows) != 1 || rows[0].State != state || rows[0].Wallet != proof.Wallet {
					t.Fatal("unexpected refund list", e, rows)
				}
				return rows[0]
			}
			list(bo.SurplusReview)
			if _, err = quote(); err == nil {
				t.Fatal("unreviewed quote")
			}
			for _, bad := range []bo.TONSurplusAccess{{Wallet: walletAddr(sponsor), PublicKey: proof.PublicKey, Signature: proof.Signature, Until: proof.Until}, {Wallet: proof.Wallet, PublicKey: proof.PublicKey, Signature: sign(proof.Message("different account")), Until: proof.Until}} {
				if _, _, err = s.ListTONSurplus(ctx, actor, bad, 1); err == nil {
					t.Fatal("invalid read proof")
				}
			}
			if err = s.ReviewSurplus(ctx, admin, cmd, "", fault); err != nil {
				t.Fatal(err)
			}
			list(bo.SurplusReady)
			conn := sqlx.NewSqlConnFromDB(db)
			exec := s.TONSurplusReturns()
			authorize := func() bo.TONSurplus {
				t.Helper()
				q, e := quote()
				if e != nil {
					t.Fatal("quote", e)
				}
				changed := q
				changed.Send++
				for _, sig := range []string{proof.Signature, sign(changed.Message())} {
					if _, e = s.AuthorizeTONSurplus(ctx, actor, cmd.EventIdx, q.QuoteIdx, sig); e == nil {
						t.Fatal("invalid approval")
					}
				}
				for range 2 {
					if _, e = s.AuthorizeTONSurplus(ctx, actor, cmd.EventIdx, q.QuoteIdx, sign(q.Message())); e != nil {
						t.Fatal("authorize", e)
					}
				}
				if _, e = quote(); e == nil {
					t.Fatal("replaced authorization")
				}
				if list(bo.SurplusAuthorized).Send != q.Send {
					t.Fatal("lost consent")
				}
				if _, e = exec.Sign(ctx, node, incoming, q.QuoteIdx, sponsor, q.Budget-1, cfg.TonAPIURL); e == nil {
					t.Fatal("operator ceiling ignored")
				}
				v, e := exec.Sign(ctx, node, incoming, q.QuoteIdx, sponsor, q.Budget, cfg.TonAPIURL)
				if e != nil || v.Outgoing == "" || v.State != bo.SurplusPaying {
					t.Fatal("sign", e)
				}
				return v
			}
			v := authorize()
			if _, err = exec.Step(ctx, node, incoming, v.QuoteIdx, "wrong", false); err == nil {
				t.Fatal("wrong hash")
			}
			mustExec(t, db, "UPDATE chain_ton_surplus_attempt SET estimated_gain_nano=estimated_gain_nano+1")
			if _, err = exec.Step(ctx, node, incoming, v.QuoteIdx, v.Outgoing, false); err == nil || node.submits != 0 {
				t.Fatal("broadcast under changed terms", err)
			}
			mustExec(t, db, "UPDATE chain_ton_surplus_attempt SET estimated_gain_nano=estimated_gain_nano-1")
			if _, err = exec.Step(ctx, node, incoming, v.QuoteIdx, v.Outgoing, false); !errors.Is(err, chainsend.ErrOutcomeUnknown) || node.submits != 1 {
				t.Fatal("unknown submission", err, node.submits)
			}
			if _, err = exec.Step(ctx, node, incoming, v.QuoteIdx, v.Outgoing, true); !errors.Is(err, chainreceipt.ErrUnconfirmed) || node.submits != 1 {
				t.Fatal("observation changed submission", err)
			}
			if _, err = exec.Step(ctx, node, incoming, v.QuoteIdx, v.Outgoing, false); !errors.Is(err, chainsend.ErrOutcomeUnknown) || node.submits != 1 {
				t.Fatal("resubmitted after lost acknowledgement", err, node.submits)
			}
			list(bo.SurplusPaying)
			if _, err = quote(); err == nil {
				t.Fatal("replaced unresolved payment")
			}
			if fault == bo.SurplusPayer {
				// Reproduce the persisted outcome of a verified skipped transfer. The
				// underlying TON receipt parser has separate signed failure fixtures.
				mustExec(t, db, "UPDATE chain_send_intent SET state=?,recovery_state=?,recovery_receipt_hash=REPEAT('f',64),recovery_checked_at=UTC_TIMESTAMP(6) WHERE id=?", chainsend.Submitted, chainsend.RecoveryFailed, v.Previous)
				mustExec(t, db, "UPDATE chain_ton_surplus_attempt SET actual_nano=100000,storage_nano=3000,failure_json='{}',platform_shortfall=1 WHERE intent_id=?", v.Previous)
				mustExec(t, db, "UPDATE chain_ton_surplus_return SET state=?", bo.SurplusFeeReview)
				if err = s.ReviewSurplus(ctx, admin, cmd, v.Outgoing, bo.SurplusPayer); err == nil {
					t.Fatal("platform shortfall charged to payer")
				}
				mustExec(t, db, "UPDATE chain_ton_surplus_attempt SET platform_shortfall=0 WHERE intent_id=?", v.Previous)
				for range 2 {
					if err = s.ReviewSurplus(ctx, admin, cmd, v.Outgoing, bo.SurplusPayer); err != nil {
						t.Fatal(err)
					}
				}
				if r := list(bo.SurplusReady); r.Charged != 100000 || r.Pending != "700000" {
					t.Fatal("failure cost", r)
				}
				node.seq++
				cfg.FeeBudgetNano = 400000
				retry := authorize()
				if v.Outgoing == retry.Outgoing || retry.Charged != 100000 {
					t.Fatal("retry did not use prior charge")
				}
				v = retry
			}
			p, err := pm.NewChainSendIntentModel(conn).FindOne(ctx, v.Previous)
			if err != nil {
				t.Fatal(err)
			}
			sent, _ := strconv.ParseInt(p.AmountAtoms, 10, 64)
			if fault == bo.SurplusPayer && sent != 300000 || fault == bo.SurplusPlatform && sent != 800000 {
				t.Fatal("changed fixed send", sent)
			}
			cost := chainreceipt.TONNativeWithdrawalCost{SentNano: p.AmountAtoms, ChargeableNano: "200000", StorageNano: "2000", RecipientGainNano: strconv.FormatInt(sent-15000, 10), RecipientFeeNano: "15000", RecipientTx: strings.Repeat("e", 64)}
			for range 2 {
				if err = exec.SettleTONSurplus(ctx, p, cost); err != nil {
					t.Fatal(err)
				}
			}
			state := bo.SurplusReturned
			if fault == bo.SurplusPayer {
				state = bo.SurplusResidual
			}
			final := list(state)
			if final.Gain != sent-15000 || final.Sent != p.AmountAtoms {
				t.Fatal("recipient cost", final)
			}
			balances, e := chainreceipt.PendingLiabilities(ctx, conn)
			if e != nil {
				t.Fatal(e)
			}
			if fault == bo.SurplusPayer {
				if final.Charged != 300000 || final.Pending != "200000" || len(balances) != 1 || balances[0].Quantity != "0.0002" {
					t.Fatal("residual", final, balances)
				}
			} else if final.Charged != 0 || final.Pending != "0" || len(balances) != 0 {
				t.Fatal("platform charge", final)
			}
			if _, err = quote(); err == nil {
				t.Fatal("second automatic payment")
			}
			if _, err = exec.Step(ctx, node, incoming, v.QuoteIdx, v.Outgoing, false); err != nil || node.submits != 1 {
				t.Fatal("duplicate", err)
			}
		})
	}
}

func TestTONSurplusMigration(t *testing.T) {
	fixture := "ton-collection-native"
	versions := []uint{137, 138, 137, 138}
	name, dsn, db, e := testRun.NewDatabase(context.Background(), "ton_surplus_migration")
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
	mustExec(t, db, "INSERT INTO chain_ton_surplus_return(event_id,responsibility,state,pending_nano) SELECT event_id,'payer','ready',1 FROM chain_receipt_surplus")
	if e = m.Migrate(137); e == nil || !strings.Contains(e.Error(), "ck_no_ton_surplus_137") {
		t.Fatal("unsettled refund lost", e)
	}
}
