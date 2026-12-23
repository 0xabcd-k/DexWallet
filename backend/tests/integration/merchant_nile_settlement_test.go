//go:build integration

package integration

import (
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	"github.com/0xabcd-k/DexWallet/backend/internal/tronnative"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	pm "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/mr-tron/base58"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// Use the captured Nile tariffs with a disposable treasury and a wallet
// that can become active between confirmation and a subsequent attempt.
func nileSettlementRPC(t *testing.T, owner string, active *atomic.Bool) string {
	t.Helper()
	var f struct {
		Genesis, Tariffs, Resources, Head json.RawMessage
	}
	b, err := os.ReadFile("../../logic/chainassets/testdata/nile-trx-withdrawal-preview.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	token := nileTokenSimulation(t, active)
	var ref atomic.Int64
	ref.Store(time.Now().Add(-time.Second).UnixMilli())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Address string
			nileTrigger
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		var value any
		switch r.URL.Path {
		case "/wallet/getblockbynum":
			value = f.Genesis
		case "/wallet/getnowblock":
			head := f.Head
			editBaseJSON(t, &head, func(m map[string]any) {
				m["block_header"].(map[string]any)["raw_data"].(map[string]any)["timestamp"] = ref.Add(1)
			})
			value = head
		case "/wallet/getaccount":
			if req.Address == owner {
				value = map[string]any{"address": owner, "balance": 93868500, "owner_permission": map[string]any{"threshold": 1, "keys": []any{map[string]any{"address": owner, "weight": 1}}}}
			} else if active.Load() {
				value = map[string]string{"address": req.Address}
			} else {
				value = struct{}{}
			}
		case "/wallet/getaccountresource":
			value = f.Resources
		case "/wallet/getchainparameters":
			tariffs := f.Tariffs
			editBaseJSON(t, &tariffs, func(m map[string]any) {
				m["chainParameter"] = append(m["chainParameter"].([]any), map[string]any{"key": "getEnergyFee", "value": 100}, map[string]any{"key": "getMaxFeeLimit", "value": 15000000000})
			})
			value = tariffs
		case "/wallet/getcontractinfo", "/wallet/triggerconstantcontract":
			value = token(r.URL.Path, req.nileTrigger)
		default:
			t.Errorf("unexpected RPC %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		if err := json.NewEncoder(w).Encode(value); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(server.Close)
	return server.URL
}

type merchantTRONNode struct {
	*tronSendNode
	chainassets.NileTransferChecker
}

func nileSettlementEvidence(t *testing.T, p *pm.TronPayout, owner string, fee, bandwidth int64, failed bool) chainassets.TRONEvidence {
	t.Helper()
	token := p.AssetId == chainassets.NileWithdrawalUSDT
	fixture := "withdrawal-trx"
	if token {
		fixture = "withdrawal-usdt"
	}
	e := loadTRONPayout(t, fixture).Evidence
	editBaseJSON(t, &e.Transaction, func(m map[string]any) {
		m["txID"], m["raw_data_hex"], m["signature"] = p.TxId, p.RawHex, []string{p.Signature}
		raw := m["raw_data"].(map[string]any)
		raw["timestamp"], raw["expiration"] = p.TimestampMs, p.ExpirationMs
		raw["ref_block_bytes"], raw["ref_block_hash"] = p.RefBlockId[12:16], p.RefBlockId[16:32]
		args := raw["contract"].([]any)[0].(map[string]any)["parameter"].(map[string]any)["value"].(map[string]any)
		args["owner_address"] = owner
		status := "TRANSFER_FAILED"
		if token {
			data, err := tronnative.TransferData(p.Recipient, p.TokenAtoms)
			if err != nil {
				t.Fatal(err)
			}
			raw["fee_limit"], args["data"] = p.FeeLimitSun, hex.EncodeToString(data)
			status = "REVERT"
		} else {
			args["amount"] = p.Sun
		}
		if failed {
			m["ret"] = []any{map[string]any{"ret": "FAILED", "contractRet": status}}
		}
	})
	editBaseJSON(t, &e.Block, func(m map[string]any) { m["transactions"] = []json.RawMessage{e.Transaction} })
	editBaseJSON(t, &e.Info, func(m map[string]any) {
		m["id"], m["fee"] = p.TxId, fee
		if token {
			energyFee := fee - bandwidth
			receipt := map[string]any{"energy_fee": energyFee, "energy_usage_total": energyFee / 100, "net_fee": bandwidth, "result": "SUCCESS"}
			m["receipt"] = receipt
			if failed {
				receipt["result"] = "REVERT"
				delete(m, "log")
			} else {
				data, _ := tronnative.TransferData(p.Recipient, p.TokenAtoms)
				m["log"] = []any{nileTokenEvent(owner, hex.EncodeToString(data))}
			}
		} else if bandwidth > 0 {
			m["receipt"] = map[string]any{"net_fee": bandwidth}
		}
		if failed {
			m["result"] = "FAILED"
		}
	})
	return e
}

func nileSettlementTreasury(t *testing.T) (*ecdsa.PrivateKey, string, string) {
	t.Helper()
	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	payload := append([]byte{0x41}, crypto.PubkeyToAddress(key.PublicKey).Bytes()...)
	h := sha256.Sum256(payload)
	sum := sha256.Sum256(h[:])
	sender, owner := base58.Encode(append(payload, sum[:4]...)), hex.EncodeToString(payload)
	return key, sender, owner
}

func TestMerchantNileTRXSettlementExecution(t *testing.T) {
	for _, name := range []string{"activation", "over", "ordinary", "platform", "requote"} {
		t.Run(name, func(t *testing.T) {
			key, sender, owner := nileSettlementTreasury(t)
			var active atomic.Bool
			active.Store(name != "activation" && name != "ordinary")
			price := "10"
			if !active.Load() {
				price = "5"
			}
			ctx, db, ledger, s, preview := settlementTreasuryFixture(t, "m_trx_"+name, true, sender, chainassets.TRONNileTRX)
			seedSettlementPayable(t, ctx, db, ledger, s, chainassets.TRONNileTRX, nileWithdrawalRecipient)
			url := nileSettlementRPC(t, owner, &active)
			chain := nileSettlementNode(t, url, price)
			merchant := bo.Actor{Realm: bo.Merchant, ID: 1, Version: 1}
			consent := bo.SettlementConsent{FeePolicy: bo.NileTRXSettlementGasPolicy}
			if name == "activation" {
				if _, e := s.QuoteSolSettlement(ctx, merchant, nileSettlementNode(t, url, "10"), 1, "10"); e == nil {
					t.Fatal("accepted insufficient activation budget")
				}
				draft, e := preview.QuoteSolSettlement(ctx, merchant, chain, 1, "10")
				if e != nil {
					t.Fatal(e)
				}
				if draft.Id != 0 || draft.NetSun != 900000 {
					t.Fatal("read-only estimate should have no application", draft)
				}
				draft, e = s.QuoteSolSettlement(ctx, merchant, chain, 1, "10")
				if e != nil {
					t.Fatal(e)
				}
				i, e := s.Idx(bo.SolSettlementRealm, draft.Id)
				if e != nil {
					t.Fatal(e)
				}
				if _, e = preview.ApplySolSettlement(ctx, merchant, i, consent); e == nil {
					t.Fatal("preview locked funds")
				}
				if _, e = s.ApplySolSettlement(ctx, merchant, i, bo.SettlementConsent{FeePolicy: bo.SolSettlementGasPolicy}); e == nil {
					t.Fatal("wrong consent")
				}
				nileMerchantBalances(t, db, "12.50", "0", 0, 0)
			}
			id, q, r := submitSettlement(t, ctx, s, chain, consent)
			if active.Load() {
				if r.NetSun != 733000 || r.FeeCapSun != 267000 || r.EstimatedFeeSun != 0 || r.FirstReceiptFeeSun != 0 {
					t.Fatal("active", r)
				}
			} else if r.NetSun != 900000 || r.FeeCapSun != 1100000 || r.ActivationFeeSun != 1000000 || r.FirstReceiptFeeSun != 1100000 || r.EstimatedFeeSun != 1100000 {
				t.Fatal("inactive", r)
			}
			exec := s.NileSettlements()
			if _, e := exec.Sign(ctx, chain, id, q, "", key, r.FeeCapSun-1); !errors.Is(e, chainassets.ErrNileWithdrawalTermsChanged) {
				t.Fatal("operator limit", e)
			}
			r, err := exec.Sign(ctx, chain, id, q, "", key, r.FeeCapSun)
			if err != nil {
				t.Fatal("sign", err)
			}
			hash := r.PayoutSignature
			if _, e := s.RequoteSolSettlement(ctx, merchant, chain, id, q); e == nil {
				t.Fatal("requote after signature")
			}
			conn := sqlx.NewSqlConnFromDB(db)
			payout := func() *pm.TronPayout {
				t.Helper()
				p, e := pm.NewTronPayoutModel(conn).FindOne(ctx, r.TronPayoutId.Int64)
				if e != nil {
					t.Fatal(e)
				}
				return p
			}
			p := payout()
			src := &tronReceiptSource{proof: chainassets.TRONEvidence{Genesis: loadTRONPayout(t, "withdrawal-trx").Evidence.Genesis, Transaction: json.RawMessage("{}"), Info: json.RawMessage("{}")}}
			broadcasts := 0
			node := &merchantTRONNode{&tronSendNode{head: tronnative.Head{ID: p.RefBlockId, Height: p.RefHeight, Timestamp: p.TimestampMs}}, chain}
			node.submit = func(tronnative.Signed) error { broadcasts++; node.seen = true; return errors.New("lost reply") }
			send, err := chainsend.NewTRON(conn, sender, node, chainreceipt.NewTRON(conn, transaction.New(db), src))
			if err != nil {
				t.Fatal(err)
			}
			if _, err = send.Step(ctx, p.RequestKey); !errors.Is(err, chainsend.ErrConflict) {
				t.Fatal("no handler", err)
			}
			send.WithMerchantSettlement(exec.Settle)
			check := func() error { _, e := send.CheckMerchantSettlement(ctx, p.RequestKey); return e }
			if err = check(); !errors.Is(err, chainreceipt.ErrTRONSolidAbsent) || broadcasts != 0 {
				t.Fatal("read-only check", err)
			}
			if active.Load() {
				active.Store(false)
				if _, err = send.Step(ctx, p.RequestKey); !errors.Is(err, chainassets.ErrNileWithdrawalTermsChanged) || broadcasts != 0 {
					t.Fatal("unapproved activation", err)
				}
				active.Store(true)
			}
			if _, err = send.Step(ctx, p.RequestKey); !errors.Is(err, chainsend.ErrOutcomeUnknown) {
				t.Fatal("lost ack", err)
			}
			if _, err = send.Step(ctx, p.RequestKey); !errors.Is(err, chainreceipt.ErrUnconfirmed) || broadcasts != 1 {
				t.Fatal("duplicate broadcast", err)
			}
			nileMerchantBalances(t, db, "12.50", "10", 0, 0)
			src.proof = nileSettlementEvidence(t, p, owner, 300000, 100000, false)
			if err = check(); !errors.Is(err, chainreceipt.ErrInvalidEvidence) {
				t.Fatal("accepted unexplained cost", err)
			}
			switch name {
			case "activation", "over":
				src.proof = nileSettlementEvidence(t, p, owner, 300000, 300000, false)
				if name == "activation" {
					src.proof = nileSettlementEvidence(t, p, owner, 1100000, 100000, false)
				}
				mustExec(t, db, "ALTER TABLE merchant_nile_settlement_attempt ADD CONSTRAINT test_interrupted_nile CHECK(voucher_id IS NULL)")
				if err = check(); err == nil || !strings.Contains(err.Error(), "test_interrupted_nile") {
					t.Fatal("interrupted debit", err)
				}
				nileMerchantBalances(t, db, "12.50", "10", 0, 0)
				mustExec(t, db, "ALTER TABLE merchant_nile_settlement_attempt DROP CHECK test_interrupted_nile")
				src.proof = chainassets.TRONEvidence{}
				worker := tronScheduler(t, db, sender, node, src, 5).WithMerchantSettlement(exec.Settle)
				if worked, e := worker.RunOne(ctx); !worked || e != nil {
					t.Fatal("recover from persisted receipt", worked, e)
				}
				if worked, e := worker.RunOne(ctx); worked || e != nil {
					t.Fatal("settled order scheduled again", worked, e)
				}
				nileMerchantBalances(t, db, "2.50", "0", 1, 0)
			default:
				fee := int64(100000)
				if name == "requote" {
					fee = 300000
				}
				src.proof = nileSettlementEvidence(t, p, owner, fee, fee, true)
				if err = check(); err != nil {
					t.Fatal("failure", err)
				}
				nileMerchantBalances(t, db, "12.50", "10", 0, 0)
				decision := bo.NileSettlementDecision{Bearer: bo.NileFeeMerchant, Operator: "reviewer", Reason: "confirmed no delivery", Next: bo.SettlementRetryReady}
				if name == "platform" {
					decision.Bearer = bo.NileFeePlatform
					decision.Next = bo.SettlementFailed
				}
				for range 2 {
					r, err = exec.Assess(ctx, id, hash, decision)
					if err != nil || r.State != decision.Next {
						t.Fatal("assessment", r, err)
					}
				}
				if name == "platform" {
					if r.UsedFeeSun != 0 || r.NetworkFeeSun != fee {
						t.Fatal("platform fault", r)
					}
					nileMerchantBalances(t, db, "12.50", "0", 0, 0)
					return
				}
				previous := hash
				if name == "requote" {
					nileMerchantBalances(t, db, "9.83", "7.33", 0, 1)
					if _, err = exec.Sign(ctx, chain, id, q, hash, key, r.FeeCapSun); err == nil {
						t.Fatal("exhausted budget")
					}
					draft, e := s.RequoteSolSettlement(ctx, merchant, chain, id, q)
					if e != nil || draft.NetSun != 466000 || draft.Recipient != nileWithdrawalRecipient {
						t.Fatal("remaining hold", draft, e)
					}
					q, e = s.Idx(bo.SolSettlementQuoteRealm, draft.AcceptedQuoteId.Int64)
					if e != nil {
						t.Fatal(e)
					}
					if _, e = s.ConfirmSolSettlement(ctx, merchant, id, q, consent); e != nil {
						t.Fatal(e)
					}
					admin := bo.Actor{Realm: bo.Super}
					if _, e = s.ApproveSolSettlement(ctx, admin, chain, id, q, "review remaining hold"); e != nil {
						t.Fatal(e)
					}
					if _, e = s.RequestSolPayout(ctx, admin, chain, id, q); e != nil {
						t.Fatal(e)
					}
					previous = ""
				} else {
					nileMerchantBalances(t, db, "12", "9.50", 0, 1)
					if _, err = exec.Sign(ctx, chain, id, q, hash, key, r.FeeCapSun); err == nil {
						t.Fatal("retry exceeded remaining cap")
					}
					active.Store(true)
				}
				r, err = exec.Sign(ctx, chain, id, q, previous, key, r.FeeCapSun)
				if err != nil || r.PayoutSignature == hash {
					t.Fatal("retry", r, err)
				}
				p = payout()
				src.proof = nileSettlementEvidence(t, p, owner, 0, 0, false)
				if err = check(); err != nil {
					t.Fatal("retry settle", err)
				}
				if name == "requote" {
					nileMerchantBalances(t, db, "5.17", "0", 1, 1)
				} else {
					nileMerchantBalances(t, db, "7.50", "0", 1, 1)
				}
			}
			if err = check(); err != nil || broadcasts != 1 {
				t.Fatal("recovery", err)
			}
			r, err = exec.Find(ctx, id)
			if err != nil || r.State != bo.SettlementSettled || r.UsedFeeSun > r.FeeCapSun {
				t.Fatal("settled", r, err)
			}
			checkBalanced(t, ctx, s, reviewAdmin(t, db, s, testRun.Name("redis", "m_trx_"+name)))
		})
	}
}

func TestMerchantNileTRXSettlementMigration(t *testing.T) {
	name, dsn, db, err := testRun.NewDatabase(context.Background(), "nile_settle_upgrade")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err = m.Migrate(123); err != nil {
		t.Fatal(err)
	}
	seedBaseMerchant(t, db)
	mustExec(t, db, "INSERT INTO merchant_settlement_address(merchant_id,version,network,asset_id,address,state) VALUES(1,1,?,?,?,'approved')", chainassets.TRONNile, chainassets.TRONNileTRX, nileWithdrawalRecipient)
	mustExec(t, db, `INSERT INTO merchant_sol_settlement(merchant_id,address_version,network,asset_id,recipient,sender,amount_usd,usd_per_sol,rate_source,rate_version,net_lamports,fee_cap_lamports,expires_at,state,net_sun,fee_cap_sun,usd_per_trx)
 VALUES(1,1,?,?,?,?,10,'','fixture','trx',0,0,UTC_TIMESTAMP(3)+INTERVAL 1 MINUTE,'quoted',733000,267000,'10')`, chainassets.TRONNile, chainassets.TRONNileTRX, nileWithdrawalRecipient, nileWithdrawalSender)
	if _, err = db.Exec("UPDATE merchant_sol_settlement SET net_wei=1 WHERE merchant_id=1"); err == nil {
		t.Fatal("mixed native units")
	}
	if err = m.Migrate(122); err == nil || !strings.Contains(err.Error(), "ck_sol_settlement_terms") {
		t.Fatal("unsafe downgrade", err)
	}
	var net int64
	if err = db.QueryRow("SELECT net_sun FROM merchant_sol_settlement WHERE merchant_id=1").Scan(&net); err != nil || net != 733000 {
		t.Fatal("downgrade lost payout", net, err)
	}
}
