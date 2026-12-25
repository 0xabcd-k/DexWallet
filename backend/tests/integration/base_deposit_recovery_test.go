//go:build integration

package integration

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	accounts "github.com/0xabcd-k/DexWallet/backend/model/account"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// Only historical lookups and the asset catalog are available to a restored worker.
type historicalBaseDeposit struct {
	deposit.BaseDepositNetwork
	e                        chainassets.BaseEvidence
	hash                     string
	lookupBlock, lookupQuote string
	used                     bool
	lookupError              error
}

func (n *historicalBaseDeposit) BaseAuthorizationUsed(_ context.Context, q chainassets.DepositPreview, block string) (bool, error) {
	if block == "" || block != n.lookupBlock || q.QuoteIdx != n.lookupQuote {
		return false, errors.New("unexpected authorization lookup")
	}
	return n.used, n.lookupError
}

func (n *historicalBaseDeposit) ReadBaseEvidence(_ context.Context, network, hash string) (chainassets.BaseEvidence, error) {
	if network != chainassets.BaseSepolia || hash != n.hash {
		return chainassets.BaseEvidence{}, errors.New("unexpected history lookup")
	}
	return n.e, nil
}
func (n *historicalBaseDeposit) ReadBaseCallEvidence(ctx context.Context, network, hash string) (chainassets.BaseEvidence, error) {
	return n.ReadBaseEvidence(ctx, network, hash)
}
func (n *historicalBaseDeposit) ReadBaseDepositETHEvidence(ctx context.Context, network, hash string) (chainassets.BaseEvidence, error) {
	return n.ReadBaseEvidence(ctx, network, hash)
}
func (n *historicalBaseDeposit) Catalog() []chainassets.Network {
	return []chainassets.Network{{ID: chainassets.BaseSepolia, Family: chainassets.Base, Assets: []chainassets.Asset{{ID: baseusdc.AssetID, Origin: chainassets.Issuer, Decimals: 6, Contract: baseusdc.SepoliaContract}, {ID: chainassets.BaseSepoliaETH, Origin: chainassets.Native, Decimals: 18}}}}
}
func TestBaseUSDCDepositRecovery(t *testing.T) {
	checkBaseDepositRecovery(t, "usdc-self", "credit_base_usdc", 42, "base_deposit_rollback_guard")
}
func TestBaseETHDepositRecovery(t *testing.T) {
	checkBaseDepositRecovery(t, "eth-self", "credit_base_eth", 43, "base_eth_deposit_rollback_guard")
}
func TestBaseETHBeneficiaryDepositRecovery(t *testing.T) {
	checkBaseDepositRecovery(t, "eth-beneficiary", "credit_base_eth", 43, "base_eth_deposit_rollback_guard")
}
func TestBaseUSDCBeneficiaryDepositRecovery(t *testing.T) {
	checkBaseDepositRecovery(t, "usdc-beneficiary", "credit_base_usdc", 42, "base_deposit_rollback_guard")
}
func checkBaseDepositRecovery(t *testing.T, fixture, action string, downgrade uint, guard string) {
	var f struct {
		Quote               chainassets.DepositPreview
		Wire, UserSignature string
		Evidence            chainassets.BaseEvidence
	}
	raw, err := os.ReadFile("../../logic/chainreceipt/testdata/base-" + fixture + "-deposit.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	var signed types.Transaction
	wire, err := hexutil.Decode(f.Wire)
	if err != nil {
		t.Fatal(err)
	}
	if err = signed.UnmarshalBinary(wire); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	name, dsn, db, err := testRun.NewDatabase(ctx, "base_"+strings.ReplaceAll(fixture, "-", "_"))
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
	q := f.Quote
	snap, _ := json.Marshal(q)
	at := time.UnixMilli(q.QuotedAt).UTC()
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'base-dev'),(2,'recipient')")
	mustExec(t, db, "INSERT INTO deposit_quote_confirmation(quote_idx,user_id,snapshot_json,quote_expires_at,confirmed_at) VALUES(?,1,?,?,?)", q.QuoteIdx, snap, time.UnixMilli(q.ExpiresAt).UTC(), at)
	conn := sqlx.NewSqlConnFromDB(db)
	runner := transaction.New(db)
	ledger := account.New(accounts.NewUserAccountModel(conn))
	orders := deposit.NewBaseOrders(conn, deposit.NewConfirmations(conn, nil, ""), nil, nil, nil, ledger)
	pending, err := orders.Get(ctx, 1, q.QuoteIdx)
	if err != nil || pending.State != deposit.BaseQuoteExpired || pending.BeneficiaryIdx != q.Beneficiary.PublicIdx() {
		t.Fatal("unadmitted historical quote", err)
	}
	if _, err = orders.Get(ctx, 2, q.QuoteIdx); err == nil {
		t.Fatal("another user read original quote")
	}
	n := &historicalBaseDeposit{e: f.Evidence, hash: signed.Hash().Hex()}
	verified, err := chainreceipt.VerifyBaseDeposit(n.e, &signed, q, f.UserSignature)
	if err != nil {
		t.Fatal(err)
	}
	pos := verified.Event.Instruction
	request := chainreceipt.BaseRequest{Network: chainassets.BaseSepolia, AssetID: q.AssetID, Hash: n.hash, Recipient: q.Recipient, Atoms: verified.Event.Atoms}
	if q.AssetID == chainassets.BaseSepoliaETH {
		request.CallIndex = &pos
	} else {
		request.LogIndex = &pos
	}
	_, err = chainreceipt.NewBase(conn, runner, n).Record(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, "INSERT INTO chain_receive_address(id,network,owner,route) VALUES(1,?,?,'single_use')", chainassets.BaseSepolia, q.Recipient)
	mustExec(t, db, `INSERT INTO chain_receive_request(request_key,address_id,payment_reference,purpose,beneficiary_id,payer_owner,asset_id,amount_atoms,opens_at,expires_at) VALUES('merchant',1,'','merchant_payment',2,?,?,?,1,4102444800)`, strings.ToLower(q.WalletAddress), q.AssetID, verified.Event.Atoms)
	key := chainreceipt.EventKey{Network: chainassets.BaseSepolia, Signature: n.hash, Kind: verified.Event.Kind, Index: pos}
	assertReserved := func() {
		t.Helper()
		if _, err := chainreceipt.NewAttribution(conn, nil).Match(ctx, key); !errors.Is(err, chainreceipt.ErrReceiveConflict) {
			t.Fatal("merchant claimed a deposit", err)
		}
	}
	if q.AssetID == baseusdc.AssetID {
		assertReserved() // also before any sponsor transaction hash is stored
	}
	if fixture == "usdc-self" {
		if err = m.Migrate(43); err != nil {
			t.Fatal(err)
		}
		mustExec(t, db, `INSERT INTO base_deposit_order(quote_idx,user_signature,accepted_at,state,sponsor,sponsor_nonce,signed_wire,tx_hash) VALUES(?,?,?,'signed',?,?,?,?)`, q.QuoteIdx, f.UserSignature, at, q.FeePayer, signed.Nonce(), f.Wire, n.hash)
		if err = m.Up(); err != nil {
			t.Fatal("upgrade signed USDC order", err)
		}
	} else {
		mustExec(t, db, `INSERT INTO base_deposit_order(asset_id,quote_idx,user_signature,accepted_at,state,sponsor,sponsor_nonce,signed_wire,tx_hash) VALUES(?,?,?,?,'signed',?,?,?,?)`, q.AssetID, q.QuoteIdx, f.UserSignature, at, q.FeePayer, signed.Nonce(), f.Wire, n.hash)
	}
	assertReserved()
	actor := user.Actor{UserID: 1, AuthVersion: 1}
	replayed, err := orders.Authorize(ctx, actor, q.QuoteIdx, f.UserSignature, "")
	if err != nil || replayed.TxHash.String != n.hash || replayed.BeneficiaryIdx != q.Beneficiary.PublicIdx() {
		t.Fatal("replay after quote expired", err)
	}
	if _, err = orders.Authorize(ctx, user.Actor{UserID: 2, AuthVersion: 1}, q.QuoteIdx, f.UserSignature, ""); err == nil {
		t.Fatal("replayed authorization as another owner")
	}
	if _, err = orders.Authorize(ctx, actor, q.QuoteIdx, "0x"+strings.Repeat("00", 65), ""); err == nil {
		t.Fatal("accepted forged signature")
	}
	w := deposit.NewBaseExecution(conn, runner, ledger, n)
	step := func() error { _, e := w.Step(ctx, q.QuoteIdx, deposit.BaseBudget{}, nil); return e }
	n.e.Finalized = json.RawMessage(`{"hash":"0x` + strings.Repeat("1", 64) + `","number":"0x1"}`)
	if err = step(); err != nil {
		t.Fatal(err)
	}
	creditUser := int64(1)
	if q.Beneficiary != nil {
		creditUser = q.Beneficiary.UserID
		history, _, err := orders.BeneficiaryPayments(ctx, 1, "", true)
		if err != nil || len(history) != 1 || history[0].AssetID != q.AssetID || history[0].BeneficiaryIdx != q.Beneficiary.Idx || history[0].QuoteIdx != q.QuoteIdx || history[0].PayQuantity != q.PayQuantity {
			t.Fatal("payer history", history, err)
		}
		legacy, _, err := orders.BeneficiaryPayments(ctx, 1, "", false)
		if err != nil || (q.AssetID == baseusdc.AssetID && len(legacy) != 1) || (q.AssetID == chainassets.BaseSepoliaETH && len(legacy) != 0) {
			t.Fatal("unexpected payment for USDC-only client", legacy, err)
		}
		other, _, err := orders.BeneficiaryPayments(ctx, creditUser, "", true)
		if err != nil || len(other) != 0 {
			t.Fatal("beneficiary saw payer history", err)
		}
		next, _, err := orders.BeneficiaryPayments(ctx, 1, history[0].QuoteIdx, true)
		if err != nil || len(next) != 0 {
			t.Fatal("payer history cursor repeated order", err)
		}
	}
	page, err := ledger.Entries(ctx, creditUser, accounts.KindUSD, 0, 2)
	if err != nil || len(page.Entries) != 0 {
		t.Fatal("credit before finality", err)
	}
	n.e = f.Evidence
	checkBaseDepositRevert(t, db, q, n, w, verified.Transaction)
	n.e = f.Evidence
	mustExec(t, db, "UPDATE base_deposit_order SET state='signed',actual_fee_wei='',finalized_height=0")

	mustExec(t, db, "UPDATE chain_receive_request SET matched_event_id=(SELECT id FROM chain_transfer_event LIMIT 1)")
	if err = step(); !errors.Is(err, chainreceipt.ErrReceiveConflict) {
		t.Fatal("legacy merchant match credited", err)
	}
	mustExec(t, db, "UPDATE chain_receive_request SET matched_event_id=NULL")
	n.e.OperatorFee = json.RawMessage(`"0x` + strings.Repeat("0", 48) + `ffffffffffffffff"`)
	o, err := w.Step(ctx, q.QuoteIdx, deposit.BaseBudget{}, nil)
	if err != nil || o.State != deposit.BaseReview || o.ActualFeeWei == "" || o.CreditVoucherId.Valid {
		t.Fatal("over-cap review", err)
	}
	// Restore the isolated DB snapshot to exercise the original fee and competing workers.
	mustExec(t, db, "UPDATE base_deposit_order SET state='signed',actual_fee_wei='',finalized_height=0")
	n.e = f.Evidence
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- step() }()
	}
	for range 2 {
		if err = <-results; err != nil {
			t.Fatal(err)
		}
	}
	if q.Beneficiary != nil {
		payer, err := ledger.Entries(ctx, 1, accounts.KindUSD, 0, 2)
		if err != nil || len(payer.Entries) != 0 {
			t.Fatal("payer USD changed on settlement", err)
		}
	}
	page, err = ledger.Entries(ctx, creditUser, accounts.KindUSD, 0, 2)
	if err != nil || len(page.Entries) != 1 || page.Entries[0].DepositOrderIdx != q.QuoteIdx || page.Entries[0].Action != action || page.Entries[0].BalanceAfter.StringFixed(2) != "0.01" {
		t.Fatal("owner statement", err, page)
	}
	if q.Beneficiary == nil {
		checkRecoveredUSD(t, db, ledger, q, "0.01")
	}
	if row := page.Entries[0]; row.DepositAssetID != q.AssetID || row.DepositSelfFunded != (q.Beneficiary == nil) {
		t.Fatalf("wrong deposit asset or funding source: %+v", row)
	}
	cmd := exec.Command("go", "run", "./tools/base_deposit_sepolia", "-quote", q.QuoteIdx, "-rpc", "http://127.0.0.1:1")
	cmd.Dir = "../.."
	cmd.Env = append(os.Environ(), "DEXWALLET_MYSQL_DSN="+dsn)
	if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "credited_usd=0.01") {
		t.Fatalf("keyless CLI %v: %s", err, out)
	}
	if err = m.Migrate(downgrade); err == nil || !strings.Contains(err.Error(), guard) {
		t.Fatal("downgrade dropped the order", err)
	}
}

// A finalized revert proves the sponsor cost but a separate relay can still
// use the authorization. Exercise both facts before finalizing the old order.
func checkBaseDepositRevert(t *testing.T, db *sql.DB, q chainassets.DepositPreview, n *historicalBaseDeposit, w *deposit.BaseExecution, facts chainreceipt.Transaction) {
	t.Helper()
	ctx := context.Background()
	var receipt map[string]any
	if err := json.Unmarshal(n.e.Receipt, &receipt); err != nil {
		t.Fatal(err)
	}
	receipt["status"], receipt["logs"] = "0x0", []any{}
	n.e.Receipt, _ = json.Marshal(receipt)
	n.e.CallTrace = nil
	n.lookupQuote = q.QuoteIdx
	n.lookupBlock = "0x" + strings.Repeat("a", 64)
	head := func(at int64) json.RawMessage {
		return json.RawMessage(fmt.Sprintf(`{"hash":"%s","number":"0x%x","timestamp":"0x%x"}`, n.lookupBlock, facts.Slot+1000, at))
	}
	n.e.Finalized = head(q.BaseValidBefore)
	n.lookupError = errors.New("archive state unavailable")
	step := func(state, fee string) {
		t.Helper()
		o, err := w.Step(ctx, q.QuoteIdx, deposit.BaseBudget{}, nil)
		if err != nil || o.State != state || o.ActualFeeWei != fee || o.CreditedUsd.Valid || o.CreditVoucherId.Valid {
			t.Fatal("deposit failure evidence", o, err)
		}
	}
	step(deposit.BaseReview, "")
	n.e.Finalized = head(q.BaseValidBefore + 1)
	if _, err := w.Step(ctx, q.QuoteIdx, deposit.BaseBudget{}, nil); !errors.Is(err, n.lookupError) {
		t.Fatal("missing canonical authorization must block settlement", err)
	}
	n.lookupError = nil
	n.used = true
	step(deposit.BaseReview, "")
	n.used = false
	step(deposit.BaseFailed, facts.FeeAtoms)
	n.lookupError = errors.New("terminal outcome must not re-read the chain")
	step(deposit.BaseFailed, facts.FeeAtoms)
	var vouchers int
	if err := db.QueryRow("SELECT COUNT(*) FROM ledger_voucher").Scan(&vouchers); err != nil || vouchers != 0 {
		t.Fatal("unauthorized ledger entry", vouchers, err)
	}
}
