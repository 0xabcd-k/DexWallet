//go:build integration

package integration

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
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
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/xssnick/tonutils-go/address"
	"github.com/xssnick/tonutils-go/tlb"
	"github.com/xssnick/tonutils-go/tvm/cell"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type shortTONNode struct {
	tonDepositHistory
	price chainassets.TONShortfallPrice
	wire  []byte
	sends int
}

func (n *shortTONNode) PriceTONShortfall(context.Context, int64, string, string, string, string, string, int64) (chainassets.TONShortfallPrice, error) {
	return n.price, nil
}

func (n *shortTONNode) AdmitTONDeposit(ctx context.Context, _ int64, q chainassets.DepositPreview, sig string) error {
	b, _ := hex.DecodeString(sig)
	return n.CheckTONDeposit(ctx, q, b, nil)
}

func (n *shortTONNode) CheckTONDeposit(_ context.Context, q chainassets.DepositPreview, user, platform []byte) error {
	_, e := q.TONRelay(user, platform)
	return e
}

func (n *shortTONNode) SubmitTON(_ context.Context, network string, wire []byte) error {
	n.sends++
	n.wire = wire
	return errors.New("lost dispatch response")
}

func (n *shortTONNode) AuditTONPayerHistory(context.Context, chainassets.TONDepositRelay, int64) (chainassets.TONAuthorizationAudit, error) {
	return n.audit, nil
}

func tonShortfallWallet(raw string) json.RawMessage {
	data := cell.BeginCell().MustStoreAddr(address.MustParseRawAddr(raw)).EndCell()
	return json.RawMessage(fmt.Sprintf(`{"exit_code":0,"stack":[{"type":"cell","value":"%s"}]}`, base64.StdEncoding.EncodeToString(data.ToBOC())))
}

// Share the App's public W5 vectors. The two test-only deterministic keys
// sign the new request and USD authorization created in each isolated DB.
func TestTONActiveShortfall(t *testing.T) {
	raw, e := os.ReadFile("../../api/internal/logic/checkout/testdata/ton-shortfalls.json")
	if e != nil {
		t.Fatal(e)
	}
	var samples []struct {
		UserIdx string
		Quote   struct {
			bo.Shortfall
			UserKey, PlatformKey, JettonWalletCode, AuthorizationHash, EmulatedHash, TonUSD, RelayNano, SurplusNano, WalletPaidNano, FeeCapNano string
			UserSeqno, PlatformSeqno                                                                                                            uint32
		}
	}
	if err := json.Unmarshal(raw, &samples); err != nil || len(samples) != 2 {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		index int
		mode  string
	}{{0, "apply"}, {1, "apply"}, {0, "failed"}, {1, "platform"}, {0, "conflict"}, {1, "blocked"}, {1, "competing"}} {
		sample := samples[tc.index]
		x := sample.Quote
		token := x.AssetID == chainassets.TONDepositTestUSDT
		name := "short_ton"
		if token {
			name += "_usdt"
		}
		name += "_" + tc.mode
		t.Run(name, func(t *testing.T) {
			ctx, db, ledger, s, preview := settlementTreasuryFixture(t, name, false, x.Collector, x.AssetID)
			mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer')")
			admin := reviewAdmin(t, db, s, testRun.Name("redis", name))
			actor := user.Actor{UserID: 1, AuthVersion: 1}
			preview.UserIdx = s.UserIdx
			idx, _ := s.Idx(bo.Product, 1)
			number := func(str string) int64 {
				v, e := strconv.ParseInt(str, 10, 64)
				if e != nil {
					t.Fatal(e)
				}
				return v
			}
			node := &shortTONNode{price: chainassets.TONShortfallPrice{
				Terms:        chainassets.TONDepositTerms{UserKey: x.UserKey, PlatformKey: x.PlatformKey, UserSeqno: x.UserSeqno, PlatformSeqno: x.PlatformSeqno, JettonWalletCode: x.JettonWalletCode, ValidUntil: uint32(x.ValidBefore), SeparatePlatformStorage: true, AuthorizationHash: x.AuthorizationHash},
				EmulatedHash: x.EmulatedHash, TONUSD: x.TonUSD, AssetUSD: x.AssetUSD, GasNano: number(x.FeeCapNano), WalletPaidNano: number(x.WalletPaidNano), RelayNano: number(x.RelayNano), SurplusNano: number(x.SurplusNano), QuotedAt: x.QuotedAt, ValidUntil: x.ValidUntil,
			}}
			x.AccountIdx, x.TON = sample.UserIdx, &node.price
			q, d, err := x.TONConsent()
			if err != nil || hex.EncodeToString(d[:]) != x.Digest {
				t.Fatal("App consent", err)
			}
			relay, err := q.TONRelay(nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			receiver := x.Collector
			if token {
				receiver = relay.Jetton.ReceiverWallet
			}
			payer := address.MustParseRawAddr(x.Wallet)
			conn := sqlx.NewSqlConnFromDB(db)
			record := func(pos, atoms uint64, memo string) chainreceipt.Receipt {
				t.Helper()
				req, src := tonPairTo(t, token, payer, atoms, pos, memo, false, x.Collector, receiver)
				entry, e := chainreceipt.NewTON(conn, transaction.New(db), src).Record(ctx, req)
				if e != nil {
					t.Fatal("first", e)
				}
				return entry.Receipt
			}
			first := record(6, 700001, x.Memo)
			a, terms, _ := collectionSetup(db, first)
			terms.Purpose, terms.Atoms, terms.BeneficiaryID = chainreceipt.ReceiveMerchantPayment, x.TotalAtoms, 1
			if err = a.Register(ctx, terms.Network, terms.Recipient, chainreceipt.TONMemo); err != nil {
				t.Fatal(err)
			}
			if _, err = a.Open(ctx, terms); err != nil {
				t.Fatal(err)
			}
			mustExec(t, db, "UPDATE chain_receive_request SET opens_at=1, expires_at=?,payment_reference=?", x.ExpiresAt, x.Memo)
			rows, _, _, err := s.AdminExceptions(ctx, admin, bo.ExceptionReceipts, 1, false)
			if err != nil || len(rows) != 1 || !rows[0].CanReviewShortfall {
				t.Fatal("eligibility", len(rows), err)
			}
			in := bo.ReceiptMatch{EventIdx: rows[0].Idx, RequestIdx: rows[0].RequestIdx, Signature: first.Transaction.Signature, Reason: "verified direct transfer"}
			// Same payer and exact gap but a different original shared-wallet memo.
			record(7, relay.Atoms.Uint64(), "dw:"+strings.Repeat("b", 32))
			responsibility := bo.SurplusPayer
			if tc.mode == "blocked" {
				responsibility = bo.SurplusPlatform
			}
			if err = s.ReviewTONShortfall(ctx, admin, in, "", "", responsibility); err != nil {
				t.Fatal("review", err)
			}
			userKey := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{31}, 32))
			platform := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{32}, 32))
			read := bo.ShortfallAccess{Wallet: x.Wallet, AssetID: x.AssetID, PublicKey: x.UserKey, Until: time.Now().Unix() + 240}
			read.Signature = hex.EncodeToString(ed25519.Sign(userKey, []byte(bo.ShortfallInquiry(idx, x.Wallet, x.AssetID, read.Until))))
			get := func() bo.Shortfall {
				t.Helper()
				rows, more, e := s.ListTONShortfalls(ctx, actor, read, 1)
				if e != nil || more || len(rows) != 1 || rows[0].DueAtoms != x.DueAtoms || rows[0].Memo != x.Memo {
					t.Fatal("list", e, len(rows))
				}
				return rows[0]
			}
			attempt := get().AttemptIdx
			p, err := preview.QuoteTONShortfall(ctx, node, actor, read, attempt)
			if err != nil || p.ExecutionEnabled {
				t.Fatal("preview", err)
			}
			v, err := s.QuoteTONShortfall(ctx, node, actor, read, attempt)
			if tc.mode == "blocked" {
				if err != nil || v.ExecutionEnabled || v.FeeUSD != "0.00" {
					t.Fatal("wallet would pay for platform fault", err)
				}
				return
			}
			if err != nil || !v.ExecutionEnabled || v.FeeUSD != x.FeeUSD {
				t.Fatal("quote", err, v.FeeUSD)
			}
			q, d, err = v.TONConsent()
			if err != nil {
				t.Fatal(err)
			}
			u := ed25519.Sign(userKey, relay.UserDigest)
			sig, order := hex.EncodeToString(u), hex.EncodeToString(ed25519.Sign(userKey, d[:]))
			accept := func(s1, s2 string) error {
				_, e := s.AuthorizeTONShortfall(ctx, node, actor, attempt, s1, s2)
				return e
			}
			if accept(sig, order) == nil {
				t.Fatal("no USD")
			}
			if _, err = ledger.post(funding(1, 1, "1.00")); err != nil {
				t.Fatal(err)
			}
			if accept(sig, read.Signature) == nil || accept(read.Signature, order) == nil {
				t.Fatal("read proof authorized funds")
			}
			if err = accept(sig, order); err != nil {
				t.Fatal("accept", err)
			}
			if err = accept(sig, order); err != nil {
				t.Fatal("repeat", err)
			}
			exec := bo.NewTONTestnetShortfalls(db)
			if tc.mode == "conflict" {
				record(8, relay.Atoms.Uint64(), x.Memo)
				if st, e := exec.StepTON(ctx, node, attempt, platform, node.price.GasNano); !errors.Is(e, chainreceipt.ErrReceiveConflict) || st != bo.ShortfallAuthorized || node.sends != 0 {
					t.Fatal("concurrent exact receipt", st, e)
				}
				return
			}
			if _, err = exec.StepTON(ctx, node, attempt, platform, node.price.GasNano-1); err == nil || node.sends != 0 {
				t.Fatal("operator ceiling")
			}
			if st, e := exec.StepTON(ctx, node, attempt, platform, node.price.GasNano); st != bo.ShortfallSubmitted || !errors.Is(e, chainsend.ErrOutcomeUnknown) || node.sends != 1 {
				t.Fatal("send", st, e)
			}
			step := func() (string, error) { return exec.StepTON(ctx, node, attempt, nil, 0) }
			if st, e := step(); st != bo.ShortfallSubmitted || e == nil || node.sends != 1 {
				t.Fatal("unresolved", st, e)
			}
			relay, _ = q.TONRelay(u, nil)
			relay, err = q.TONRelay(u, ed25519.Sign(platform, relay.PlatformDigest))
			if err != nil || !bytes.Equal(node.wire, relay.Wire) || get().TxSignature != relay.DispatchHash {
				t.Fatal("wrong dispatch", err)
			}
			node.hash = relay.DispatchHash
			node.evidence = adaptTONShortfallProof(t, q, relay)
			if tc.mode == "failed" || tc.mode == "platform" {
				var page struct {
					Transactions []map[string]any `json:"transactions"`
				}
				if err = json.Unmarshal(node.evidence.Dispatch, &page); err != nil {
					t.Fatal(err)
				}
				tx := page.Transactions[0]
				code, before, after, e := relay.PlatformDispatchStates(int64(tx["now"].(float64)))
				if e != nil {
					t.Fatal(e)
				}
				st := tx["account_state_before"].(map[string]any)
				st["code_hash"], st["data_hash"] = code, before
				closing := relay.RelayAttachedNano
				if tc.mode == "platform" {
					closing--
				}
				modelSkippedRelay(tx, closing, 650000, after)
				node.evidence.Dispatch, _ = json.Marshal(page)
				node.evidence.Transaction, node.evidence.Parent, node.evidence.Trace = nil, nil, nil
				if st, e := step(); st != bo.ShortfallSubmitted || !errors.Is(e, chainreceipt.ErrUnconfirmed) {
					t.Fatal("missing history", st, e)
				}
				node.audit = chainassets.TONAuthorizationAudit{Status: chainassets.TONAuthorizationUnused, Complete: true, MasterSeqno: 1, AuthHash: relay.AuthHash, ShardRoot: base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)), ShardTime: q.TON.ValidUntil - 1}
				if st, e := step(); st != bo.ShortfallSubmitted || !errors.Is(e, chainreceipt.ErrUnconfirmed) {
					t.Fatal("grant still live", st, e)
				}
				node.audit.ShardTime++
				node.audit.Matches = []chainassets.TONAuthorizationMatch{{}}
				if st, e := step(); st != bo.ShortfallSubmitted || !errors.Is(e, chainreceipt.ErrReceiveConflict) {
					t.Fatal("grant used", st, e)
				}
				node.audit.Matches = nil
				if tc.mode == "platform" {
					if st, e := step(); st != bo.ShortfallFailed || e != nil || get().ChargedUSD != "0.00" {
						t.Fatal("platform underfunded", st, e)
					}
				} else {
					if st, e := step(); st != bo.ShortfallFeeReview || e != nil {
						t.Fatal("review skipped W5", st, e)
					}
					if e = s.ReviewTONShortfall(ctx, admin, in, attempt, node.hash, bo.SurplusPayer); e != nil || get().ChargedUSD != "0.01" {
						t.Fatal("actual failure cost", e)
					}
					if e = s.ReviewTONShortfall(ctx, admin, in, attempt, "", bo.SurplusPayer); e != nil || get().PriorUSD != "0.01" {
						t.Fatal("prior fee on retry", e)
					}
				}
				var held int
				if err = db.QueryRow("SELECT COUNT(*) FROM account_hold WHERE status='held'").Scan(&held); err != nil || held != 0 || node.sends != 1 {
					t.Fatal("failure hold", held, err)
				}
				return
			}
			want := chainreceipt.ShortfallApplied
			if tc.mode == "competing" {
				record(8, relay.Atoms.Uint64(), x.Memo)
				want = bo.ShortfallUnapplied
			}
			for i := 0; i < 2; i++ {
				if st, e := step(); st != want || e != nil || node.sends != 1 {
					t.Fatal("recovery", st, e)
				}
			}
			result := get()
			if result.ReceiveHash == "" || result.ReceiveHash == node.hash || result.ChargedUSD == "0.00" || result.ChargedUSD >= x.FeeUSD {
				t.Fatal("charge/receipt", result.ChargedUSD)
			}
			var ok bool
			if err = db.QueryRow("SELECT balance+?=1 AND held_balance=0 FROM user_account WHERE user_id=1 AND kind='usd_balance'", result.ChargedUSD).Scan(&ok); err != nil || !ok {
				t.Fatal("USD", err)
			}
			found, e := a.Find(ctx, terms.Key)
			if tc.mode == "competing" {
				if e != nil || found.Supplement != nil || found.Event != nil {
					t.Fatal("competing receipt matched", e)
				}
				return
			}
			if e != nil || found.Supplement == nil || found.Supplement.Signature != result.ReceiveHash {
				t.Fatal("attribution", e)
			}
		})
	}
}

// Replay historical execution costs, blocks and message links, substituting
// the signed test dispatch, wallets and forwarded reference at every hop.
func adaptTONShortfallProof(t *testing.T, q chainassets.DepositPreview, r chainassets.TONDepositRelay) chainassets.TONEvidence {
	t.Helper()
	name := "ton-self-deposit-credit"
	if r.Jetton != nil {
		name = "ton-self-deposit-jetton"
	}
	raw, err := os.ReadFile("../../logic/chainreceipt/testdata/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var proof tonDepositProof
	if err = json.Unmarshal(raw, &proof); err != nil {
		t.Fatal(err)
	}
	old, err := proof.Quote.TONRelay(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	e := proof.Evidence
	accounts := map[string]string{old.Sender: r.Sender, old.Recipient: r.Recipient}
	root, err := cell.FromBOC(r.Wire)
	if err != nil {
		t.Fatal(err)
	}
	var ext tlb.ExternalMessage
	if err = tlb.LoadFromCell(&ext, root.BeginParse()); err != nil {
		t.Fatal(err)
	}
	var find func(*cell.Cell, string) *cell.Cell
	find = func(c *cell.Cell, h string) *cell.Cell {
		if hex.EncodeToString(c.Hash()) == h {
			return c
		}
		b := c.BeginParse()
		for b.RefsNum() > 0 {
			if found := find(b.MustLoadRef().MustToCell(), h); found != nil {
				return found
			}
		}
		return nil
	}
	memo := cell.BeginCell().MustStoreUInt(0, 32).MustStoreStringSnake("dw:" + strings.Repeat("a", 32)).EndCell()
	bodies := map[string]*cell.Cell{"0x7369676e": ext.Body, "0x73696e74": find(ext.Body, r.AuthHash), "": memo}
	var init *cell.Cell
	if j := r.Jetton; j != nil {
		accounts[old.Jetton.SenderWallet], accounts[old.Jetton.ReceiverWallet] = j.SenderWallet, j.ReceiverWallet
		sent := find(ext.Body, j.PaymentHash)
		if sent == nil {
			t.Fatal("missing signed Jetton transfer")
		}
		bodies["0x0f8a7ea5"] = sent
		payload := sent.BeginParse()
		payload.MustLoadUInt(32)
		query := payload.MustLoadUInt(64)
		src, dst := address.MustParseRawAddr(r.Sender), address.MustParseRawAddr(r.Recipient)
		bodies["0x178d4519"] = cell.BeginCell().MustStoreUInt(0x178d4519, 32).MustStoreUInt(query, 64).MustStoreBigCoins(r.Atoms).MustStoreAddr(src).MustStoreAddr(dst).MustStoreCoins(1).MustStoreBoolBit(true).MustStoreRef(memo).EndCell()
		bodies["0x7362d09c"] = cell.BeginCell().MustStoreUInt(0x7362d09c, 32).MustStoreUInt(query, 64).MustStoreBigCoins(r.Atoms).MustStoreAddr(src).MustStoreBoolBit(true).MustStoreRef(memo).EndCell()
		bodies["0xd53276db"] = cell.BeginCell().MustStoreUInt(0xd53276db, 32).MustStoreUInt(query, 64).EndCell()
		codeRaw, _ := hex.DecodeString(q.TON.JettonWalletCode)
		code, _ := cell.FromBOC(codeRaw)
		data := cell.BeginCell().MustStoreUInt(0, 4).MustStoreCoins(0).MustStoreAddr(dst).MustStoreAddr(address.MustParseRawAddr(chainassets.TONDepositTestMaster)).EndCell()
		init, err = tlb.ToCell(tlb.StateInit{Code: code, Data: data})
		if err != nil {
			t.Fatal(err)
		}
		e.Wallet = tonShortfallWallet(j.ReceiverWallet)
	}
	content := func(c *cell.Cell) map[string]string {
		if c == nil {
			t.Fatal("missing W5 action")
		}
		return map[string]string{"hash": hex.EncodeToString(c.Hash()), "body": base64.StdEncoding.EncodeToString(c.ToBOC())}
	}
	var patch func(any)
	patch = func(v any) {
		switch m := v.(type) {
		case map[string]any:
			if _, ok := m["message_content"]; ok {
				op, _ := m["opcode"].(string)
				m["message_content"] = content(bodies[op])
				if m["init_state"] != nil {
					m["init_state"] = content(init)
				}
			}
			for k, x := range m {
				if str, ok := x.(string); ok && accounts[strings.ToLower(str)] != "" {
					m[k] = accounts[strings.ToLower(str)]
				} else {
					patch(x)
				}
			}
		case []any:
			for _, x := range m {
				patch(x)
			}
		}
	}
	for _, part := range []*json.RawMessage{&e.Dispatch, &e.Trace, &e.Parent, &e.Transaction} {
		if len(*part) == 0 {
			continue
		}
		var doc any
		if err = json.Unmarshal(*part, &doc); err != nil {
			t.Fatal(err)
		}
		patch(doc)
		*part, _ = json.Marshal(doc)
	}
	return e
}

func TestTONActiveShortfallMigration(t *testing.T) {
	name, dsn, db, err := testRun.NewDatabase(context.Background(), "ton_short_schema")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err = m.Migrate(145); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, `INSERT INTO chain_receipt_shortfall(request_id,first_event_id,first_revision,attempt_idx,responsibility,state,network,base_wire)
 VALUES(1,1,0,REPEAT('b',32),'payer','submitted','base-sepolia','signed')`)
	for _, version := range []uint{146, 145, 146} {
		if err = m.Migrate(version); err != nil {
			t.Fatal(version, err)
		}
	}
	mustExec(t, db, `INSERT INTO chain_receipt_shortfall(request_id,first_event_id,first_revision,attempt_idx,responsibility,state,network,ton_auth_hash)
 VALUES(2,2,0,REPEAT('c',32),'payer','authorized','ton-testnet',REPEAT('a',64))`)
	if err = m.Migrate(145); err == nil || !strings.Contains(err.Error(), "ck_no_ton_shortfall") {
		t.Fatal("unsafe rollback", err)
	}
	var count int
	if err = db.QueryRow("SELECT COUNT(*) FROM chain_receipt_shortfall WHERE base_wire='signed' OR ton_auth_hash=REPEAT('a',64)").Scan(&count); err != nil || count != 2 {
		t.Fatal("lost authorized attempts", err)
	}
}
