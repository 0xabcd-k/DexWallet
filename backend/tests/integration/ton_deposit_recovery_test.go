//go:build integration

package integration

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	accounts "github.com/0xabcd-k/DexWallet/backend/model/account"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type tonDepositHistory struct {
	audit    chainassets.TONAuthorizationAudit
	hash     string
	evidence chainassets.TONEvidence
}

func (n *tonDepositHistory) AuditTONDepositAuthorization(context.Context, chainassets.DepositPreview, string, string) (chainassets.TONAuthorizationAudit, error) {
	return n.audit, nil
}
func (n *tonDepositHistory) ReadTONDepositEvidence(_ context.Context, h string) (chainassets.TONEvidence, error) {
	if h != n.hash {
		return chainassets.TONEvidence{}, errors.New("wrong TON body hash")
	}
	return n.evidence, nil
}
func (n *tonDepositHistory) ReadTONJettonDepositEvidence(ctx context.Context, r chainassets.TONDepositRelay) (chainassets.TONEvidence, error) {
	return n.ReadTONDepositEvidence(ctx, r.DispatchHash)
}
func (n *tonDepositHistory) CheckTONDeposit(context.Context, chainassets.DepositPreview, []byte, []byte) error {
	return errors.New("unexpected preflight during recovery")
}
func (n *tonDepositHistory) SubmitTON(context.Context, string, []byte) error {
	return errors.New("unexpected recovery broadcast")
}
func (n *tonDepositHistory) Catalog() []chainassets.Network {
	return []chainassets.Network{{ID: chainassets.TONTestnet, Family: chainassets.TON, Assets: []chainassets.Asset{{ID: "ton-testnet:ton", Origin: chainassets.Native, Decimals: 9}, {ID: chainassets.TONDepositTestUSDT, Contract: chainassets.TONDepositTestMaster, Origin: chainassets.TestFixture, Decimals: 6}}}}
}
func (n *tonDepositHistory) ReadTONEvidence(context.Context, string, string, string, string) (chainassets.TONEvidence, error) {
	return n.evidence, nil
}

func TestTONNativeDepositRecovery(t *testing.T) {
	for _, caseName := range []string{"credit", "over-cap", "beneficiary", "split", "skipped"} {
		t.Run(caseName, func(t *testing.T) {
			ctx := context.Background()
			fixture := "ton-self-deposit-" + caseName
			if caseName == "split" || caseName == "skipped" {
				fixture = "ton-self-deposit-credit"
			}
			if caseName == "beneficiary" {
				fixture = "ton-beneficiary-deposit"
			}
			raw, err := os.ReadFile("../../logic/chainreceipt/testdata/" + fixture + ".json")
			if err != nil {
				t.Fatal(err)
			}
			var f tonDepositProof
			if err = json.Unmarshal(raw, &f); err != nil {
				t.Fatal(err)
			}
			q := f.Quote
			q.TON.SeparatePlatformStorage = caseName == "split"
			u, _ := hex.DecodeString(f.UserSignature)
			p, _ := hex.DecodeString(f.PlatformSignature)
			r, err := q.TONRelay(u, p)
			if err != nil {
				t.Fatal(err)
			}
			other := q
			other.QuoteIdx = strings.Repeat("a", 32)
			if _, err = other.BindTONDeposit(f.UserSignature, f.OrderSignature); err == nil {
				t.Fatal("cross-order signature accepted")
			}
			creditUser := int64(1)
			if caseName == "beneficiary" {
				if q.Beneficiary == nil || q.Beneficiary.UserID != 2 {
					t.Fatal("missing original beneficiary")
				}
				creditUser = 2
				for _, b := range []*chainassets.DepositBeneficiary{nil, {UserID: 3, Idx: "09876543210987654"}} {
					other = q
					other.Beneficiary = b
					if _, e := other.BindTONDeposit(f.UserSignature, f.OrderSignature); e == nil {
						t.Fatal("changed beneficiary accepted")
					}
				}
			}
			receipt, fee, err := chainreceipt.VerifyTONDeposit(f.Evidence, r)
			if err != nil {
				t.Fatal(err)
			}
			if caseName == "beneficiary" {
				review := r
				review.SeparatePlatformStorage = true
				split, total, err := chainreceipt.VerifyTONDeposit(f.Evidence, review)
				if err != nil || split.PlatformStorageNano != 4141 || total.Int64()-split.PlatformStorageNano != 1167413 {
					t.Fatal("beneficiary TON network fee after platform storage", err, split.PlatformStorageNano, total)
				}
			}
			label := "ton_" + caseName
			if caseName == "over-cap" {
				label = "ton_cap"
			}
			name, dsn, db, err := testRun.NewDatabase(ctx, label)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
			if err != nil {
				t.Fatal(err)
			}
			defer m.Close()
			if err = m.Up(); err != nil {
				t.Fatal(err)
			}
			conn := sqlx.NewSqlConnFromDB(db)
			runner := transaction.New(db)
			ledger := account.New(accounts.NewUserAccountModel(conn))
			quotes := deposit.NewConfirmations(conn, nil, "")
			orders := deposit.NewTonOrders(conn, quotes, nil, nil, nil, ledger)
			n := &tonDepositHistory{hash: r.DispatchHash, evidence: f.Evidence}
			worker := deposit.NewTonExecution(conn, runner, ledger, n)
			step := func() error { _, e := worker.Step(ctx, q.QuoteIdx, deposit.TonBudget{}, nil); return e }
			at := time.UnixMilli(q.QuotedAt).UTC()
			snapshot, _ := json.Marshal(q)
			mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'ton'),(2,'other')")
			mustExec(t, db, "INSERT INTO deposit_quote_confirmation(quote_idx,user_id,snapshot_json,quote_expires_at,confirmed_at) VALUES(?,1,?,?,?)", q.QuoteIdx, snapshot, time.UnixMilli(q.ExpiresAt).UTC(), at)
			if o, e := orders.Get(ctx, 1, q.QuoteIdx); e != nil || o.State != deposit.TonExpired {
				t.Fatal("unsigned expiry", e)
			}
			mustExec(t, db, "INSERT INTO ton_deposit_order(quote_idx,auth_hash,user_signature,order_signature,accepted_at,state,platform_signature,dispatch_hash) VALUES(?,?,?,?,?,'signed',?,?)", q.QuoteIdx, r.AuthHash, f.UserSignature, f.OrderSignature, at, f.PlatformSignature, r.DispatchHash)
			if _, err = orders.Authorize(ctx, user.Actor{UserID: 1, AuthVersion: 1}, q.QuoteIdx, f.UserSignature, f.OrderSignature, q.TONFailureFeeCapUSD); err != nil {
				t.Fatal("idempotent authorization", err)
			}
			if _, err = orders.Get(ctx, 2, q.QuoteIdx); err == nil {
				t.Fatal("other user read deposit")
			}
			if caseName == "skipped" {
				checkSkippedDeposit(t, db, f, r, worker, n, ledger, "1NL+S9efSVG6MAJvIXTw1i0Nt2nRo1nhJuWSjOchG58=")
				t.Run("live_read_only_audit", func(t *testing.T) {
					rpc := os.Getenv("DEXWALLET_TEST_TON_AUTHORIZATION_RPC")
					if rpc == "" {
						t.Skip("explicit read-only TON testnet archive required")
					}
					cmd := exec.Command("go", "run", "./tools/ton_deposit_testnet", "-quote", q.QuoteIdx, "-audit-authorization", "-rpc", rpc)
					cmd.Dir = "../.."
					cmd.Env = append(os.Environ(), "DEXWALLET_MYSQL_DSN="+dsn)
					out, err := cmd.CombinedOutput()
					if err != nil {
						t.Fatalf("audit command: %v %s", err, out)
					}
					var report chainreceipt.TONDepositAudit
					if err := json.Unmarshal(out, &report); err != nil || report.Status != chainassets.TONAuthorizationSeen || report.AuthHash != r.AuthHash || len(report.Matches) != 1 || !report.Matches[0].PaymentForwarded {
						t.Fatal("unexpected audit report", report, err)
					}
					funding := report.Matches[0].W5Funding
					if funding == nil || funding.SurplusNano != "2577587" || funding.ExecutionFeeNano != "422413" {
						t.Fatal("incorrect payer W5 funding", funding)
					}
					if len(report.Deliveries) != 1 {
						t.Fatal("expected one delivery", report.Deliveries)
					}
					d := report.Deliveries[0]
					if d.Status != chainreceipt.TONDeliveryReceived || d.PayerTx != report.Matches[0].PayerTx || d.ReceiveTx != receipt.Transaction.Signature || d.MasterSeqno != receipt.Transaction.Slot || d.Atoms != r.Atoms.String() || d.AssetID != q.AssetID {
						t.Fatal("incorrect principal receipt", d)
					}
					row, err := orders.Get(ctx, 1, q.QuoteIdx)
					if err != nil || row.State != deposit.TonReview || row.ExecutionFailed != 1 || row.ReceiveHash.Valid || row.CreditVoucherId.Valid || row.CreditedUsd.Valid {
						t.Fatal("read-only audit modified the order", row, err)
					}
				})
				return
			}
			// Reserve the signed user body before the receiving transaction hash exists.
			req := chainreceipt.TONRequest{Network: chainassets.TONTestnet, Hash: receipt.Transaction.Signature, AssetID: q.AssetID, Recipient: r.Recipient, Atoms: r.Atoms.String()}
			if _, err = chainreceipt.NewTON(conn, runner, n).Record(ctx, req); err != nil {
				t.Fatal(err)
			}
			mustExec(t, db, "INSERT INTO chain_receive_address(id,network,owner,route) VALUES(1,?,?,'single_use')", chainassets.TONTestnet, r.Recipient)
			mustExec(t, db, "INSERT INTO chain_receive_request(request_key,address_id,payment_reference,purpose,beneficiary_id,payer_owner,asset_id,amount_atoms,opens_at,expires_at) VALUES('merchant',1,'','merchant_payment',2,?,?,?,1,4102444800)", r.Sender, q.AssetID, r.Atoms.String())
			if _, err = chainreceipt.NewAttribution(conn, nil).Match(ctx, chainreceipt.EventKey{Network: chainassets.TONTestnet, Signature: req.Hash, Kind: chainreceipt.TONIncoming}); !errors.Is(err, chainreceipt.ErrReceiveConflict) {
				t.Fatal("merchant claimed relay", err)
			}
			mustExec(t, db, "UPDATE chain_receive_request SET matched_event_id=(SELECT id FROM chain_transfer_event LIMIT 1)")
			if caseName != "over-cap" {
				if err = step(); !errors.Is(err, chainreceipt.ErrReceiveConflict) {
					t.Fatal("credited allocated receipt", err)
				}
			}
			mustExec(t, db, "UPDATE chain_receive_request SET matched_event_id=NULL")
			n.evidence.Transaction = nil
			if o, e := worker.Step(ctx, q.QuoteIdx, deposit.TonBudget{}, nil); e != nil || (o.State != deposit.TonReview && o.State != deposit.TonSigned) || o.CreditVoucherId.Valid {
				t.Fatal("partial receipt", e)
			}
			n.evidence = f.Evidence
			// An aborted intermediate that still lists a payment is contradictory.
			var failed map[string]any
			if err = json.Unmarshal(f.Evidence.Parent, &failed); err != nil {
				t.Fatal(err)
			}
			tx := failed["transactions"].([]any)[0].(map[string]any)
			tx["description"].(map[string]any)["aborted"] = true
			n.evidence.Parent, _ = json.Marshal(failed)
			if row, e := worker.Step(ctx, q.QuoteIdx, deposit.TonBudget{}, nil); e != nil || row.State != deposit.TonReview || row.ExecutionFailed != 0 || row.ActualFeeNano.Valid || row.CreditVoucherId.Valid {
				t.Fatal("contradictory evidence stopped recovery", row, e)
			}
			n.evidence = f.Evidence
			done := make(chan error, 2)
			for range 2 {
				go func() { done <- step() }()
			}
			for range 2 {
				if e := <-done; e != nil {
					t.Fatal(e)
				}
			}
			o, err := orders.Get(ctx, 1, q.QuoteIdx)
			if err != nil || o.BeneficiaryIdx != q.Beneficiary.PublicIdx() || o.ReceiveHash.String != req.Hash || o.ActualFeeNano.Int64 != fee.Int64() {
				t.Fatal("actual cost or receiving identity", err)
			}
			if receipt.NativeRelaySurplusNano == nil || !o.RelaySurplusNano.Valid || o.RelaySurplusNano.Int64 != *receipt.NativeRelaySurplusNano ||
				(caseName == "credit" && o.RelaySurplusNano.Int64 != 2577587) {
				t.Fatal("native W5 remainder", o.RelaySurplusNano)
			}
			if o.PlatformStorageNano.Valid != (caseName == "split") || (caseName == "split" && o.PlatformStorageNano.Int64 != 12) {
				t.Fatal("platform storage", o.PlatformStorageNano)
			}
			if caseName == "beneficiary" {
				payerPage, e := ledger.Entries(ctx, 1, accounts.KindUSD, 0, 2)
				if e != nil || len(payerPage.Entries) != 0 {
					t.Fatal("payer received ledger entry", e)
				}
				history, _, e := orders.BeneficiaryPayments(ctx, 1, "", false)
				if e != nil || len(history) != 1 || history[0].QuoteIdx != q.QuoteIdx || history[0].BeneficiaryIdx != q.Beneficiary.Idx || history[0].AssetID != q.AssetID || history[0].PayQuantity != q.PayQuantity {
					t.Fatal("payer history", e)
				}
				next, _, e := orders.BeneficiaryPayments(ctx, 1, q.QuoteIdx, false)
				if e != nil || len(next) != 0 {
					t.Fatal("cursor repeated order", e)
				}
				foreign, _, e := orders.BeneficiaryPayments(ctx, creditUser, "", false)
				if e != nil || len(foreign) != 0 {
					t.Fatal("beneficiary accessed payer history", e)
				}
			}
			page, err := ledger.Entries(ctx, creditUser, accounts.KindUSD, 0, 2)
			if err != nil {
				t.Fatal(err)
			}
			if caseName == "over-cap" {
				if o.State != deposit.TonReview || o.CreditVoucherId.Valid || len(page.Entries) != 0 || fee.Int64() != 1287671 {
					t.Fatal("credited an over-cap order")
				}
			} else {
				if o.State != deposit.TonCredited || len(page.Entries) != 1 || page.Entries[0].Action != "credit_ton_native" || page.Entries[0].DepositOrderIdx != q.QuoteIdx || page.Entries[0].BalanceAfter.StringFixed(2) != "0.01" || (caseName == "credit" && fee.Int64() != 1163296) || (caseName == "beneficiary" && fee.Int64() != 1171554) {
					t.Fatal("incorrect TON statement")
				}
				if q.Beneficiary == nil {
					checkRecoveredUSD(t, db, ledger, q, "0.01")
				}
				if row := page.Entries[0]; row.DepositAssetID != q.AssetID || row.DepositSelfFunded != (q.Beneficiary == nil) {
					t.Fatalf("wrong deposit asset or funding source: %+v", row)
				}
				cli := exec.Command("go", "run", "./tools/ton_deposit_testnet", "-quote", q.QuoteIdx, "-rpc", "http://127.0.0.1:1")
				cli.Dir = "../.."
				cli.Env = append(os.Environ(), "DEXWALLET_MYSQL_DSN="+dsn)
				if out, e := cli.CombinedOutput(); e != nil || !strings.Contains(string(out), "credited_usd=0.01") {
					t.Fatalf("keyless CLI %v %s", e, out)
				}
			}
			if caseName == "credit" {
				if err = m.Migrate(76); err == nil || !strings.Contains(err.Error(), "Check constraint 'ck_ton_deposit_jetton_costs' is violated") {
					t.Fatal("downgrade discarded the native W5 remainder", err)
				}
				return
			}
			// Rows settled before business 77 have no native W5 remainder.
			mustExec(t, db, "UPDATE ton_deposit_order SET relay_surplus_nano=NULL WHERE quote_idx=?", q.QuoteIdx)
			guard := "ton_deposit_rollback_guard"
			if caseName == "split" {
				guard = "ton_storage_rollback_guard"
			}
			if err = m.Migrate(46); err == nil || !strings.Contains(err.Error(), guard) {
				t.Fatal("rollback discarded TON order", err)
			}
		})
	}
}
