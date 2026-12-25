//go:build integration

package integration

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/hex"
	"errors"
	"math/big"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	"github.com/0xabcd-k/DexWallet/backend/internal/tonnative"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	pm "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/shopspring/decimal"
	"github.com/xssnick/tonutils-go/address"
	"github.com/xssnick/tonutils-go/ton/wallet"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type tonSurplusNode struct {
	*recoverySource
	lastLookup chainassets.TONSurplusLookup
	submits    int
	funding    int64
	seq        uint32
}

func (n *tonSurplusNode) ReadTONSurplusEvidence(ctx context.Context, q chainassets.TONSurplusLookup) (chainassets.TONEvidence, error) {
	n.lastLookup = q
	return n.ReadTONSendEvidence(ctx, chainassets.TONTestnet, q.BodyHash)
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
func (n *tonSurplusNode) TONSurplusRates(context.Context, int64) (string, string, int64, error) {
	return "2.5", "1.01", time.Now().Unix() + 70, nil
}
func (n *tonSurplusNode) ResolveTONJettonWallet(context.Context, string, string) (string, error) {
	return "0:" + strings.Repeat("d", 64), nil
}
func (n *tonSurplusNode) CheckTONUSDTSettlement(ctx context.Context, c chainassets.TONWithdrawalConfig, recipient, key string, sent int64) (chainassets.TONUSDTWithdrawalPreview, error) {
	q, err := (tonMerchantJettonQuote{funding: n.funding}).CheckTONUSDTSettlement(ctx, c, recipient, key, sent)
	if err != nil {
		return q, err
	}
	q.Subwallet, q.Seqno, q.ValidUntil = wallet.DefaultSubwallet, n.seq, uint32(time.Now().Unix()+120)
	q.JettonWallet, _ = n.ResolveTONJettonWallet(ctx, chainassets.TONDepositTestMaster, c.Treasury)
	msg, err := tonnative.JettonTransfer(address.MustParseRawAddr(q.JettonWallet), address.MustParseRawAddr(recipient), address.MustParseRawAddr(c.Treasury), big.NewInt(sent), big.NewInt(chainassets.TONJettonTransferNano), big.NewInt(1), uint64(q.ValidUntil))
	if err != nil {
		return q, err
	}
	body, err := tonnative.Payload(q.Subwallet, q.ValidUntil, n.seq, msg)
	if err == nil {
		q.PayloadHash = hex.EncodeToString(body.Hash())
	}
	return q, err
}
func (n *tonSurplusNode) SubmitTON(context.Context, string, []byte) error {
	n.submits++
	return errors.New("lost broadcast acknowledgement")
}

// Restart the actual scheduler after a lost acknowledgement. The node has no
// indexed delivery yet. It must receive only the original signature window.
func checkPendingTONSurplus(t *testing.T, db *sql.DB, node *tonSurplusNode, public ed25519.PublicKey, v bo.TONSurplus) {
	t.Helper()
	w := chainsend.Wallet{PublicKey: public, SubwalletID: wallet.DefaultSubwallet}
	if v.Asset == chainassets.TONDepositTestUSDT {
		w.JettonMaster = chainassets.TONDepositTestMaster
	}
	tx := transaction.New(db)
	sender := tonSender(t, db, tx, w, nil, node)
	sender.WithTONSurplus(bo.NewTestnetTONSurplusReturns(db))
	worker, err := chainsend.NewRecovery(db, sender, chainreceipt.NewTON(sqlx.NewSqlConnFromDB(db), tx, node), recoveryConfig(w))
	if err != nil {
		t.Fatal(err)
	}
	key := chainsend.TONSurplusPrefix + v.QuoteIdx
	dueRecovery(t, db, key)
	node.lastLookup = chainassets.TONSurplusLookup{}
	worked, err := worker.RunOne(context.Background())
	if !worked || !errors.Is(err, chainsend.ErrOutcomeUnknown) || node.submits != 1 {
		t.Fatal("lost acknowledgement recovery", worked, err, node.submits)
	}
	row := recoveryRow(t, worker, key)
	want := chainassets.TONSurplusLookup{Sender: row.Sender, Recipient: v.Wallet, AssetID: v.Asset, BodyHash: v.Outgoing, ValidUntil: uint32(row.ValidUntil)}
	if node.lastLookup != want || row.State != chainsend.RecoveryReady || row.ReceiptHash != "" || row.SendState != chainsend.BroadcastUnknown {
		t.Fatal("unresolved return was changed", row, node.lastLookup)
	}
}

func prepareTONRefund(t *testing.T, ctx context.Context, db *sql.DB, s *bo.Service, admin bo.Actor, proof bo.TONSurplusAccess, kind string) (bo.ReceiptMatch, func()) {
	t.Helper()
	token := proof.Asset == chainassets.TONDepositTestUSDT
	amount, principal, quantity := uint64(800000), uint64(200000), "0.0008"
	if token {
		amount, principal, quantity = 50000, 10000, "0.05"
	}
	if kind == "" {
		amount += principal
	}
	memo := ""
	if kind == bo.IssueDuplicate || kind == bo.IssueUnder {
		memo = "dw:" + strings.Repeat("a", 32)
	}
	payer, err := address.ParseRawAddr(proof.Wallet)
	if err != nil {
		t.Fatal(err)
	}
	record := func(pos uint64) chainreceipt.Receipt {
		t.Helper()
		req, src := tonPairProof(t, token, payer, amount, pos, memo, false)
		entry, e := chainreceipt.NewTON(sqlx.NewSqlConnFromDB(db), transaction.New(db), src).Record(ctx, req)
		if e != nil {
			t.Fatal(e)
		}
		return entry.Receipt
	}
	receipt := record(7)
	if kind == "" {
		return prepareSurplusReview(t, ctx, db, s, admin, receipt, strconv.FormatUint(principal, 10)), func() {}
	}
	// The recipient transaction in the Testnet fixture was executed at this second.
	const receivedAt = 1795257327
	cmd, verify := prepareWholeReceipt(t, ctx, db, s, admin, receipt, kind, quantity, receivedAt, memo, func() chainreceipt.EventKey {
		_, _, key := collectionSetup(db, record(6))
		return key
	})
	if memo != "" {
		mustExec(t, db, "UPDATE chain_receive_request SET payment_reference=?", "dw:"+strings.Repeat("b", 32))
		if s.ReviewSurplus(ctx, admin, cmd, "", bo.SurplusPayer) == nil {
			t.Fatal("wrong memo accepted")
		}
		mustExec(t, db, "UPDATE chain_receive_request SET payment_reference=?", memo)
	}
	return cmd, func() {
		verify()
		var n int
		if e := db.QueryRow("SELECT COUNT(*) FROM ledger_voucher").Scan(&n); e != nil || n != 0 {
			t.Error("unexpected ledger write", e, n)
		}
	}
}

var tonRefundCases = []struct{ kind, fault string }{
	{"", bo.SurplusPayer}, {"", bo.SurplusPlatform},
	{bo.IssueDuplicate, bo.SurplusPayer}, {bo.IssueDuplicate, bo.SurplusPlatform},
	{bo.IssueLate, bo.SurplusPayer}, {bo.IssueLate, bo.SurplusPlatform},
	{bo.IssueUnder, bo.SurplusPayer}, {bo.IssueUnder, bo.SurplusPlatform},
}

func TestTONSurplusReturn(t *testing.T) {
	for _, tc := range tonRefundCases {
		kind, fault := tc.kind, tc.fault
		t.Run(kind+"_"+fault, func(t *testing.T) {
			name := "ton_sr_" + kind + "_" + fault
			ctx, db, _, s, preview := settlementTreasuryFixture(t, name, false, "0:"+strings.Repeat("a", 64), chainassets.TONTestnetNative)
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
			preview.UserIdx = s.UserIdx
			cmd, verify := prepareTONRefund(t, ctx, db, s, admin, proof, kind)
			defer verify()
			incoming := cmd.Signature
			node := &tonSurplusNode{recoverySource: &recoverySource{tonReceiptSource: &tonReceiptSource{proof: emptyRecoveryProof()}}, seq: 10}
			cfg := chainassets.TONWithdrawalConfig{Treasury: walletAddr(sponsor), TonAPIURL: "https://testnet.tonapi.io", FeeBudgetNano: 500000}
			quote := func() (bo.TONSurplus, error) { return s.QuoteTONSurplus(ctx, node, cfg, actor, proof, cmd.EventIdx) }
			list := func(state string) bo.TONSurplus {
				t.Helper()
				rows, more, e := s.ListTONSurplus(ctx, actor, proof, 1)
				if e != nil || more || len(rows) != 1 || rows[0].State != state || rows[0].Wallet != proof.Wallet || rows[0].ReturnKind != kind {
					t.Fatal("unexpected refund list", e, rows)
				}
				return rows[0]
			}
			if kind == "" {
				list(bo.SurplusReview)
			}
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
			if kind != "" {
				estimate, e := preview.QuoteTONSurplus(ctx, node, cfg, actor, proof, cmd.EventIdx)
				if e != nil || estimate.ReturnKind != kind || estimate.ExecutionEnabled {
					t.Fatal("preview", e, estimate)
				}
			}
			conn := sqlx.NewSqlConnFromDB(db)
			exec := s.TONSurplusReturns()
			authorize := func() bo.TONSurplus {
				t.Helper()
				q, e := quote()
				if e != nil || q.ReturnKind != kind || !q.ExecutionEnabled {
					t.Fatal("quote", e)
				}
				if kind != "" {
					if _, e = preview.AuthorizeTONSurplus(ctx, actor, cmd.EventIdx, q.QuoteIdx, sign(q.Message()), false); e == nil {
						t.Fatal("disabled approval")
					}
					excess := q
					excess.ReturnKind = ""
					if _, e = s.AuthorizeTONSurplus(ctx, actor, cmd.EventIdx, q.QuoteIdx, sign(excess.Message()), false); e == nil {
						t.Fatal("wrong refund kind")
					}
				}
				changed := q
				changed.Send++
				for _, sig := range []string{proof.Signature, sign(changed.Message())} {
					if _, e = s.AuthorizeTONSurplus(ctx, actor, cmd.EventIdx, q.QuoteIdx, sig, false); e == nil {
						t.Fatal("invalid approval")
					}
				}
				for range 2 {
					if _, e = s.AuthorizeTONSurplus(ctx, actor, cmd.EventIdx, q.QuoteIdx, sign(q.Message()), false); e != nil {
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
			mustExec(t, db, "UPDATE chain_ton_surplus_attempt SET estimated_gain_atoms=estimated_gain_atoms+1")
			if _, err = exec.Step(ctx, node, incoming, v.QuoteIdx, v.Outgoing, false); err == nil || node.submits != 0 {
				t.Fatal("broadcast under changed terms", err)
			}
			mustExec(t, db, "UPDATE chain_ton_surplus_attempt SET estimated_gain_atoms=estimated_gain_atoms-1")
			if _, err = exec.Step(ctx, node, incoming, v.QuoteIdx, v.Outgoing, false); !errors.Is(err, chainsend.ErrOutcomeUnknown) || node.submits != 1 {
				t.Fatal("unknown submission", err, node.submits)
			}
			if _, err = exec.Step(ctx, node, incoming, v.QuoteIdx, v.Outgoing, true); !errors.Is(err, chainreceipt.ErrUnconfirmed) || node.submits != 1 {
				t.Fatal("observation changed submission", err)
			}
			if _, err = exec.Step(ctx, node, incoming, v.QuoteIdx, v.Outgoing, false); !errors.Is(err, chainsend.ErrOutcomeUnknown) || node.submits != 1 {
				t.Fatal("resubmitted after lost acknowledgement", err, node.submits)
			}
			checkPendingTONSurplus(t, db, node, sponsor.Public().(ed25519.PublicKey), v)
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
			line := reconciledReceipt(t, ctx, s, admin, cmd.EventIdx)
			if line.Amounts.Refunded.String() != final.Sent || line.Amounts.Pending.String() != final.Pending {
				t.Fatal("TON refund", line)
			}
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

func TestTONUSDTSurplusReturn(t *testing.T) {
	for _, tc := range tonRefundCases {
		t.Run(tc.kind+"_"+tc.fault, func(t *testing.T) {
			checkTONUSDTSurplusReturn(t, tc.kind, tc.fault)
		})
	}
}

func checkTONUSDTSurplusReturn(t *testing.T, kind, fault string) {
	name := "jet_sr_" + kind + "_" + fault
	ctx, db, _, svc, preview := settlementTreasuryFixture(t, name, false, "0:"+strings.Repeat("a", 64), chainassets.TONDepositTestUSDT)
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer')")
	admin := reviewAdmin(t, db, svc, testRun.Name("redis", name))
	preview.UserIdx = svc.UserIdx
	actor := user.Actor{UserID: 1, AuthVersion: 1}
	idx, err := svc.Idx(bo.Product, 1)
	if err != nil {
		t.Fatal(err)
	}
	pub, payer, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := wallet.AddressFromPubKey(pub, wallet.ConfigV5R1Final{NetworkGlobalID: -3}, 0)
	if err != nil {
		t.Fatal(err)
	}
	sign := func(v string) string { return hex.EncodeToString(ed25519.Sign(payer, []byte(v))) }
	proof := bo.TONSurplusAccess{Asset: chainassets.TONDepositTestUSDT, Wallet: owner.StringRaw(), PublicKey: hex.EncodeToString(pub), Until: time.Now().Unix() + 240}
	proof.Signature = sign(proof.Message(idx))
	cmd, verify := prepareTONRefund(t, ctx, db, svc, admin, proof, kind)
	defer verify()
	if err = svc.ReviewSurplus(ctx, admin, cmd, "", fault); err != nil {
		t.Fatal(err)
	}
	other := proof
	other.Asset = chainassets.TONTestnetNative
	if _, _, err = svc.ListTONSurplus(ctx, actor, other, 1); err == nil {
		t.Fatal("token proof authorized native wallet access")
	}
	other.Signature = sign(other.Message(idx))
	rows, _, e := svc.ListTONSurplus(ctx, actor, other, 1)
	if e != nil || len(rows) != 0 {
		t.Fatal("token visible under native asset", e)
	}
	rows, _, e = svc.ListTONSurplus(ctx, actor, proof, 1)
	if e != nil || len(rows) != 1 || rows[0].Pending != "50000" || rows[0].ReturnKind != kind {
		t.Fatal("token missing", e)
	}
	sponsorPub, sponsor, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	from, err := wallet.AddressFromPubKey(sponsorPub, wallet.V4R2, wallet.DefaultSubwallet)
	if err != nil {
		t.Fatal(err)
	}
	node := &tonSurplusNode{recoverySource: &recoverySource{tonReceiptSource: &tonReceiptSource{proof: emptyRecoveryProof()}}, seq: 10}
	cfg := chainassets.TONWithdrawalConfig{Treasury: from.StringRaw(), TonAPIURL: "https://testnet.tonapi.io", FeeBudgetNano: 1000000, JettonFeeBudgetNano: 10000000}
	quote := func() (bo.TONSurplus, error) { return svc.QuoteTONSurplus(ctx, node, cfg, actor, proof, cmd.EventIdx) }
	mustExec(t, db, "UPDATE chain_transfer_event SET mint='wrong'")
	if _, err = quote(); err == nil {
		t.Fatal("wrong master")
	}
	mustExec(t, db, "UPDATE chain_transfer_event SET mint=?", chainassets.TONDepositTestMaster)
	send, cap := int64(25248), int64(24752)
	if fault == bo.SurplusPlatform {
		node.funding = 14129
		send, cap = 50000, 0
	}
	est, err := preview.QuoteTONSurplus(ctx, node, cfg, actor, proof, cmd.EventIdx)
	if err != nil || est.Send != send || est.ExecutionEnabled || est.ReturnKind != kind {
		t.Fatal("disabled estimate", err)
	}
	if _, e := preview.AuthorizeTONSurplus(ctx, actor, cmd.EventIdx, est.QuoteIdx, sign(est.Message()), false); e == nil {
		t.Fatal("disabled estimate authorized")
	}
	q, err := quote()
	if err != nil || !q.ExecutionEnabled || q.Send != send || q.TotalCap != cap || q.ReturnKind != kind || q.NeedsFundingConsent() {
		t.Fatal("net USDT", err, q)
	}
	authorize := func(q bo.TONSurplus, consent bool) error {
		_, e := svc.AuthorizeTONSurplus(ctx, actor, cmd.EventIdx, q.QuoteIdx, sign(q.Message()), consent)
		return e
	}
	if _, err = preview.AuthorizeTONSurplus(ctx, actor, cmd.EventIdx, q.QuoteIdx, sign(q.Message()), false); err == nil {
		t.Fatal("disabled approval")
	}
	if kind != "" {
		excess := q
		excess.ReturnKind = ""
		if authorize(excess, false) == nil {
			t.Fatal("wrong refund kind")
		}
	}
	if err = authorize(q, false); err != nil {
		t.Fatal(err)
	}
	exec := svc.TONSurplusReturns()
	submit := func(q bo.TONSurplus) (bo.TONSurplus, error) {
		return exec.Sign(ctx, node, cmd.Signature, q.QuoteIdx, sponsor, cfg.JettonFeeBudgetNano, cfg.TonAPIURL)
	}
	if fault == bo.SurplusPlatform {
		v, e := submit(q)
		if e != nil {
			t.Fatal(e)
		}
		intent, e := pm.NewChainSendIntentModel(sqlx.NewSqlConnFromDB(db)).FindOne(ctx, v.Previous)
		if e != nil || intent.AmountAtoms != "50000" || intent.Recipient != proof.Wallet {
			t.Fatal("full refund", e)
		}
		return
	}
	node.funding = 14129
	if _, err = submit(q); err == nil {
		t.Fatal("added reserve after consent")
	}
	mustExec(t, db, "UPDATE chain_ton_surplus_attempt SET valid_until=1")
	q, err = quote()
	if err != nil || !q.NeedsFundingConsent() {
		t.Fatal("reserve", err)
	}
	if authorize(q, false) == nil {
		t.Fatal("missing separate reserve consent")
	}
	changed := q
	changed.USDTUSD = "1"
	if authorize(changed, true) == nil {
		t.Fatal("changed rate")
	}
	if err = authorize(q, true); err != nil {
		t.Fatal(err)
	}
	v, err := submit(q)
	if err != nil || v.Outgoing == "" {
		t.Fatal("sign", err)
	}
	mustExec(t, db, "UPDATE chain_ton_surplus_attempt SET ton_usd='2.6'")
	if _, err = exec.Step(ctx, node, cmd.Signature, q.QuoteIdx, v.Outgoing, false); err == nil || node.submits != 0 {
		t.Fatal("tampered rate", err)
	}
	mustExec(t, db, "UPDATE chain_ton_surplus_attempt SET ton_usd='2.5'")
	for range 2 {
		if _, err = exec.Step(ctx, node, cmd.Signature, q.QuoteIdx, v.Outgoing, false); !errors.Is(err, chainsend.ErrOutcomeUnknown) || node.submits != 1 {
			t.Fatal("lost submission", err, node.submits)
		}
	}
	checkPendingTONSurplus(t, db, node, sponsorPub, v)
	// Reproduce the verified failure boundary. The token principal never arrived.
	mustExec(t, db, "UPDATE chain_send_intent SET state=?,recovery_state=?,recovery_receipt_hash=REPEAT('f',64),recovery_checked_at=UTC_TIMESTAMP(6)", chainsend.Submitted, chainsend.RecoveryFailed)
	mustExec(t, db, "UPDATE chain_ton_surplus_attempt SET actual_nano=1000000,storage_nano=1000,failure_json='{}'")
	mustExec(t, db, "UPDATE chain_ton_surplus_return SET state=?", bo.SurplusFeeReview)
	for range 2 {
		if err = svc.ReviewSurplus(ctx, admin, cmd, v.Outgoing, bo.SurplusPayer); err != nil {
			t.Fatal("failed fee", err)
		}
	}
	cfg.JettonFeeBudgetNano = 9000000
	retry, err := quote()
	if err != nil || retry.Charged != 2475 || retry.Pending != "47525" || retry.TotalCap != 24752 || retry.Send != 25248 || retry.Outgoing != v.Outgoing {
		t.Fatal("cumulative limit", err, retry)
	}
	if authorize(q, true) == nil {
		t.Fatal("old authorization accepted")
	}
	if err = authorize(retry, true); err != nil {
		t.Fatal(err)
	}
	node.seq++
	v2, err := submit(retry)
	if err != nil || v2.Outgoing == v.Outgoing {
		t.Fatal("retry", err)
	}
	line := reconciledReceipt(t, ctx, svc, admin, cmd.EventIdx)
	if !line.Amounts.Refunded.IsZero() || line.Amounts.Pending.String() != "47525" || !line.Amounts.Pending.Equal(line.Amounts.Reserved) {
		t.Fatal("Jetton retry", line)
	}
	bal, err := chainreceipt.PendingLiabilities(ctx, sqlx.NewSqlConnFromDB(db))
	if err != nil || len(bal) != 1 || bal[0].Quantity != "0.047525" {
		t.Fatal("USDT pending", err, bal)
	}
}

func TestTONUSDTSurplusMigration(t *testing.T) {
	name, dsn, db, err := testRun.NewDatabase(context.Background(), "jetton_surplus_migration")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err = m.Migrate(139); err != nil {
		t.Fatal(err)
	}
	seedTONSurplusBinding(t, db, "ton-collection-jetton")
	mustExec(t, db, "INSERT INTO chain_ton_surplus_return(event_id,asset_id,responsibility,state,pending_atoms) SELECT event_id,?,'payer','ready',1 FROM chain_receipt_surplus", chainassets.TONDepositTestUSDT)
	if err = m.Migrate(138); err == nil || !strings.Contains(err.Error(), "ck_no_jetton_surplus_138") {
		t.Fatal("lost test USDT refund", err)
	}
}

func TestTONSurplusMigration(t *testing.T) {
	fixture := "ton-collection-native"
	versions := []uint{137, 138, 137, 138, 139, 138, 139}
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
	seedTONSurplusBinding(t, db, fixture)
	mustExec(t, db, "INSERT INTO chain_ton_surplus_return(event_id,responsibility,state,pending_atoms) SELECT event_id,'payer','ready',1 FROM chain_receipt_surplus")
	if e = m.Migrate(138); e != nil {
		t.Fatal("native downgrade", e)
	}
	if e = m.Migrate(137); e == nil || !strings.Contains(e.Error(), "ck_no_ton_surplus_137") {
		t.Fatal("unsettled refund lost", e)
	}
}

func seedTONSurplusBinding(t *testing.T, db *sql.DB, fixture string) {
	t.Helper()
	ctx := context.Background()
	receipt := recordCollectionFixture(t, db, fixture)
	store, terms, _ := collectionSetup(db, receipt)
	terms.Purpose = chainreceipt.ReceiveMerchantPayment
	if e := store.Register(ctx, terms.Network, terms.Recipient, chainreceipt.SingleUseAddress); e != nil {
		t.Fatal(e)
	}
	if _, e := store.Open(ctx, terms); e != nil {
		t.Fatal(e)
	}
	mustExec(t, db, "UPDATE chain_receive_request SET matched_event_id=(SELECT id FROM chain_transfer_event)")
	mustExec(t, db, "INSERT INTO chain_receipt_surplus(event_id,excess_atoms) SELECT id,'1' FROM chain_transfer_event")
}
