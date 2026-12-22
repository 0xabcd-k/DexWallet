//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	"github.com/0xabcd-k/DexWallet/backend/internal/tronnative"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	pm "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type nileTrigger struct {
	Owner    string `json:"owner_address"`
	Contract string `json:"contract_address"`
	Data     string `json:"data"`
}

func nileTokenEvent(owner, data string) map[string]any {
	return map[string]any{"address": "f4a3c077a1ccb67b13d58e4756f70a2098d5f2f5",
		"topics": []string{"ddf252ad1be2c89b69c2b068fc378daa952ba7f163c4a11628f55a4df523b3ef", strings.Repeat("0", 24) + owner[2:], data[8:72]}, "data": data[72:]}
}

// Reuse the recorded contract runtime. The test wallet can lose its entire
// token balance after authorization, changing the simulated Energy cost.
func nileTokenSimulation(t *testing.T, funded *atomic.Bool) func(string, nileTrigger) any {
	t.Helper()
	var capture struct {
		Calls []struct {
			Path   string
			Result json.RawMessage
		}
	}
	data, err := os.ReadFile("../../logic/chainassets/testdata/tron-usdt-deposit-resources.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(data, &capture); err != nil {
		t.Fatal(err)
	}
	var info json.RawMessage
	for _, v := range capture.Calls {
		if v.Path == "/wallet/getcontractinfo" {
			info = v.Result
		}
	}
	if info == nil {
		t.Fatal("missing project token runtime")
	}
	dest, err := tronnative.AddressBytes(nileWithdrawalRecipient)
	if err != nil {
		t.Fatal(err)
	}
	recipient := fmt.Sprintf("%064x", dest[1:])
	return func(path string, call nileTrigger) any {
		if path == "/wallet/getcontractinfo" {
			return info
		}
		contract := map[string]any{"type": "TriggerSmartContract", "parameter": map[string]any{"value": call}}
		out := map[string]any{"result": map[string]any{"result": true}, "transaction": map[string]any{"raw_data": map[string]any{"contract": []any{contract}}}}
		var balance int64
		empty := !funded.Load() && len(call.Data) >= 72 && call.Data[8:72] == recipient
		switch {
		case strings.HasPrefix(call.Data, "70a08231"):
			if !empty {
				balance = 50000000
			}
		case strings.HasPrefix(call.Data, "a9059cbb") && len(call.Data) == 136:
			out["energy_used"] = 14650
			if empty {
				out["energy_used"] = 29650
			}
			out["logs"] = []any{nileTokenEvent(call.Owner, call.Data)}
		default:
			t.Error("unexpected Nile simulation")
		}
		out["constant_result"] = []string{fmt.Sprintf("%064x", balance)}
		return out
	}
}

type merchantNileTokenNode struct {
	*tronUSDTNode
	chainassets.NileTransferChecker
}

func TestMerchantNileUSDTSettlementExecution(t *testing.T) {
	for _, name := range []string{"first", "retry", "platform", "requote", "over"} {
		t.Run(name, func(t *testing.T) {
			key, sender, owner := nileSettlementTreasury(t)
			var funded atomic.Bool
			funded.Store(name != "first")
			ctx, db, ledger, s, preview := settlementTreasuryFixture(t, "m_usdt_"+name, true, sender, chainassets.NileWithdrawalUSDT)
			seedSettlementPayable(t, ctx, db, ledger, s, chainassets.NileWithdrawalUSDT, nileWithdrawalRecipient)
			url := nileSettlementRPC(t, owner, &funded)
			chain := nileSettlementPrices(t, url, "0.30", "0.98")
			merchant := bo.Actor{Realm: bo.Merchant, ID: 1, Version: 1}
			consent := bo.SettlementConsent{FeePolicy: bo.NileUSDTSettlementGasPolicy}
			if name == "first" {
				draft, e := preview.QuoteSolSettlement(ctx, merchant, chain, 1, "10")
				if e != nil || draft.Id != 0 || draft.FirstReceiptFeeSun != 1500000 {
					t.Fatal("read-only", draft, e)
				}
				if _, e = s.QuoteSolSettlement(ctx, merchant, nileSettlementPrices(t, url, "3", "0.98"), 1, "10"); e == nil {
					t.Fatal("insufficient USD accepted")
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
					t.Fatal("TRX switch enabled token settlement")
				}
				for _, wrong := range []string{bo.NileTRXSettlementGasPolicy, bo.TestUSDTSettlementGasPolicy, ""} {
					if _, e = s.ApplySolSettlement(ctx, merchant, i, bo.SettlementConsent{FeePolicy: wrong}); e == nil {
						t.Fatal("wrong authorization", wrong)
					}
				}
				nileMerchantBalances(t, db, "12.50", "0", 0, 0)
			}
			id, q, r := submitSettlement(t, ctx, s, chain, consent)
			if r.NetSun != 0 || r.NetTokenAtoms != 9180102 || r.FeeCapSun != 3345000 || r.EnergyLimitSun != 3000000 || r.UsdPerToken != "0.98" || r.UsdPerTrx != "0.3" {
				t.Fatal("two-rate terms", r)
			}
			if name == "first" {
				if r.FirstReceiptFeeSun != 1500000 || r.EstimatedEnergySun != 2965000 || r.EstimatedFeeSun != 2965000 {
					t.Fatal("first receipt", r)
				}
			} else if r.FirstReceiptFeeSun != 0 || r.EstimatedFeeSun != 1465000 {
				t.Fatal("existing holder", r)
			}
			exec := s.NileSettlements()
			if name == "retry" {
				funded.Store(false)
				if _, e := exec.Sign(ctx, chain, id, q, "", key, r.FeeCapSun); !errors.Is(e, chainassets.ErrNileWithdrawalTermsChanged) {
					t.Fatal("new premium approved", e)
				}
				funded.Store(true)
			}
			// Changing the price feed cannot alter an accepted net amount or its rates.
			changed := nileSettlementPrices(t, url, "0.40", "1.02")
			r, err := exec.Sign(ctx, changed, id, q, "", key, r.FeeCapSun)
			if err != nil {
				t.Fatal("sign", err)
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
			if p.Sun != 0 || p.TokenContract != chainassets.NileDepositUSDTContract || p.TokenAtoms != "9180102" || p.FeeLimitSun != 3000000 {
				t.Fatal("wrong token transfer")
			}
			hash := p.TxId
			src := &tronReceiptSource{proof: chainassets.TRONEvidence{Genesis: loadTRONPayout(t, "withdrawal-usdt").Evidence.Genesis, Transaction: json.RawMessage("{}"), Info: json.RawMessage("{}")}}
			node := &merchantNileTokenNode{&tronUSDTNode{tronSendNode: &tronSendNode{head: tronnative.Head{ID: p.RefBlockId, Height: p.RefHeight, Timestamp: p.TimestampMs}}, contract: p.TokenContract}, chain}
			broadcasts := 0
			node.submitToken = func(tronnative.Signed) error { broadcasts++; node.seen = true; return errors.New("lost reply") }
			send, err := chainsend.NewTRON(conn, sender, node, chainreceipt.NewTRON(conn, transaction.New(db), src))
			if err != nil {
				t.Fatal(err)
			}
			send.WithMerchantSettlement(exec.Settle)
			check := func() error { _, e := send.CheckMerchantSettlement(ctx, p.RequestKey); return e }
			if err = check(); !errors.Is(err, chainreceipt.ErrTRONSolidAbsent) || broadcasts != 0 {
				t.Fatal("check broadcast", err)
			}
			if name == "retry" {
				funded.Store(false)
				if _, err = send.Step(ctx, p.RequestKey); !errors.Is(err, chainassets.ErrNileWithdrawalTermsChanged) || broadcasts != 0 {
					t.Fatal("new premium at broadcast", err)
				}
				funded.Store(true)
			}
			if _, err = send.Step(ctx, p.RequestKey); !errors.Is(err, chainsend.ErrOutcomeUnknown) {
				t.Fatal("lost reply", err)
			}
			if _, err = send.Step(ctx, p.RequestKey); !errors.Is(err, chainreceipt.ErrUnconfirmed) || broadcasts != 1 {
				t.Fatal("duplicate broadcast", err)
			}
			if _, err = s.RequoteSolSettlement(ctx, merchant, chain, id, q); err == nil {
				t.Fatal("repriced unresolved transfer")
			}
			nileMerchantBalances(t, db, "12.50", "10", 0, 0)
			fee, bandwidth, payable, fees := int64(1465000), int64(0), "2.77", 1
			switch name {
			case "first":
				fee, payable, fees = 2965000, "2.62", 0
				src.proof = nileSettlementEvidence(t, p, owner, fee, 0, false)
				editBaseJSON(t, &src.proof.Info, func(m map[string]any) { delete(m, "log") })
				if err = check(); err == nil {
					t.Fatal("missing transfer event")
				}
				src.proof = nileSettlementEvidence(t, p, owner, fee, 0, false)
				editBaseJSON(t, &src.proof.Info, func(m map[string]any) { m["fee"] = fee + 1 })
				if err = check(); !errors.Is(err, chainreceipt.ErrInvalidEvidence) {
					t.Fatal("unexplained fee", err)
				}
				nileMerchantBalances(t, db, "12.50", "10", 0, 0)
			case "over":
				fee, bandwidth, payable, fees = 3400000, 435000, "2.51", 0
			default:
				failedFee := int64(1000000)
				if name == "requote" {
					failedFee = 2000000
				}
				src.proof = nileSettlementEvidence(t, p, owner, failedFee, 0, true)
				if err = check(); err != nil {
					t.Fatal("failed transfer", err)
				}
				nileMerchantBalances(t, db, "12.50", "10", 0, 0)
				decision := bo.NileSettlementDecision{Bearer: bo.NileFeeMerchant, Operator: "reviewer", Reason: "no token delivery", Next: bo.SettlementRetryReady}
				if name == "platform" {
					decision.Bearer = bo.NileFeePlatform
					decision.Next = bo.SettlementFailed
				}
				for range 2 {
					r, err = exec.Assess(ctx, id, hash, decision)
					if err != nil || r.State != decision.Next {
						t.Fatal("assessment", err)
					}
				}
				if name == "platform" {
					if r.UsedFeeSun != 0 || r.NetworkFeeSun != failedFee {
						t.Fatal("platform fees", r)
					}
					nileMerchantBalances(t, db, "12.50", "0", 0, 0)
					return
				}
				previous := hash
				if name == "requote" {
					nileMerchantBalances(t, db, "11.90", "9.40", 0, 1)
					if _, e := exec.Sign(ctx, chain, id, q, hash, key, r.FeeCapSun); !errors.Is(e, chainassets.ErrNileWithdrawalTermsChanged) {
						t.Fatal("allowed retry above budget", e)
					}
					draft, e := s.RequoteSolSettlement(ctx, merchant, chain, id, q)
					if e != nil || draft.NetTokenAtoms != 8567857 || draft.Recipient != nileWithdrawalRecipient {
						t.Fatal("remaining principal", draft, e)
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
					previous, payable = "", "3.07"
				} else {
					nileMerchantBalances(t, db, "12.20", "9.70", 0, 1)
				}
				r, err = exec.Sign(ctx, chain, id, q, previous, key, r.FeeCapSun)
				if err != nil || r.PayoutSignature == hash {
					t.Fatal("retry", err)
				}
				p = payout()
				if name == "retry" && (p.FeeLimitSun != 2000000 || p.TokenAtoms != "9180102") {
					t.Fatal("retry reset fee limit or principal")
				}
			}
			src.proof = nileSettlementEvidence(t, p, owner, fee, bandwidth, false)
			for range 2 {
				if err = check(); err != nil {
					t.Fatal("settle", err)
				}
			}
			p = payout()
			if !p.TransferLogIndex.Valid || p.TransferLogIndex.Int64 != 0 || broadcasts != 1 {
				t.Fatal("transfer proof or duplicate send")
			}
			nileMerchantBalances(t, db, payable, "0", 1, fees)
		})
	}
}

func TestMerchantNileUSDTSettlementMigration(t *testing.T) {
	name, dsn, db, err := testRun.NewDatabase(context.Background(), "nile_token_upgrade")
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
	mustExec(t, db, "INSERT INTO merchant_settlement_address(merchant_id,version,network,asset_id,address,state) VALUES(1,1,?,?,?,'approved'),(1,2,?,?,?,'approved')", chainassets.TRONNile, chainassets.TRONNileTRX, nileWithdrawalRecipient, chainassets.TRONNile, chainassets.NileWithdrawalUSDT, nileWithdrawalRecipient)
	mustExec(t, db, `INSERT INTO merchant_sol_settlement(merchant_id,address_version,network,asset_id,recipient,sender,amount_usd,usd_per_sol,rate_source,rate_version,net_lamports,fee_cap_lamports,expires_at,state,net_sun,fee_cap_sun,usd_per_trx)
 VALUES(1,1,?,?,?,?,10,'','fixture','trx',0,0,UTC_TIMESTAMP(3)+INTERVAL 1 MINUTE,'quoted',733000,267000,'10')`, chainassets.TRONNile, chainassets.TRONNileTRX, nileWithdrawalRecipient, nileWithdrawalSender)
	for _, version := range []uint{124, 123, 124} {
		if err = m.Migrate(version); err != nil {
			t.Fatal(err)
		}
		var ok bool
		if err = db.QueryRow("SELECT net_sun=733000 AND fee_cap_sun=267000 FROM merchant_sol_settlement WHERE address_version=1").Scan(&ok); err != nil || !ok {
			t.Fatal("lost TRX terms", err)
		}
	}
	mustExec(t, db, `INSERT INTO merchant_sol_settlement(merchant_id,address_version,network,asset_id,recipient,sender,amount_usd,usd_per_sol,rate_source,rate_version,net_lamports,fee_cap_lamports,expires_at,state,net_token_atoms,fee_cap_sun,usd_per_trx,usd_per_token,energy_limit_sun,estimated_energy_sun,estimated_fee_sun)
 VALUES(1,2,?,?,?,?,10,'','fixture','usdt',0,0,UTC_TIMESTAMP(3)+INTERVAL 1 MINUTE,'quoted',9180102,3345000,'0.3','0.98',3000000,1465000,1465000)`, chainassets.TRONNile, chainassets.NileWithdrawalUSDT, nileWithdrawalRecipient, nileWithdrawalSender)
	for _, bad := range []string{"net_sun=1", "usd_per_token=''", "energy_limit_sun=0", "estimated_fee_sun=1810001", "first_receipt_fee_sun=1465001", "activation_fee_sun=1"} {
		if _, err = db.Exec("UPDATE merchant_sol_settlement SET " + bad + " WHERE address_version=2"); err == nil || !strings.Contains(err.Error(), "ck_sol_settlement_terms") {
			t.Fatal("invalid terms", bad, err)
		}
	}
	if err = m.Migrate(123); err == nil || !strings.Contains(err.Error(), "ck_sol_settlement_terms") {
		t.Fatal("unsafe downgrade", err)
	}
	var kept bool
	if err = db.QueryRow("SELECT net_token_atoms=9180102 AND energy_limit_sun=3000000 FROM merchant_sol_settlement WHERE address_version=2").Scan(&kept); err != nil || !kept {
		t.Fatal("lost USDT terms", err)
	}
}
