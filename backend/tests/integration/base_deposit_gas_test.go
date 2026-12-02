//go:build integration

package integration

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	accounts "github.com/0xabcd-k/DexWallet/backend/model/account"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func TestBaseDepositFailureReserve(t *testing.T) {
	for _, fixture := range []string{"eth-self", "eth-beneficiary", "usdc-self", "usdc-beneficiary"} {
		for _, mode := range []string{"credit", "ordinary", "platform_fault"} {
			t.Run(fixture+"/"+mode, func(t *testing.T) { checkBaseDepositGrant(t, fixture, mode) })
		}
	}
	for _, mode := range []string{"unsubmitted", "lost_ack", "below_cent", "over_cap"} {
		t.Run(mode, func(t *testing.T) { checkBaseDepositGrant(t, "usdc-beneficiary", mode) })
	}
}

func checkBaseDepositGrant(t *testing.T, fixture, mode string) {
	t.Helper()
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
	q := f.Quote
	// Scale the sheet prices together to exercise positive USD holds while
	// preserving the exact historic token amount and signed authorization.
	if mode != "below_cent" {
		q.GasUSDPerCoin = decimal.RequireFromString(q.GasUSDPerCoin).Shift(1).String()
		q.USDPerCoin = decimal.RequireFromString(q.USDPerCoin).Shift(1).String()
	}
	rate := decimal.RequireFromString(q.GasUSDPerCoin)
	q.GasUSD = decimal.RequireFromString(q.MaxGas).Mul(rate).String()
	grossUSD := decimal.RequireFromString(q.PayQuantity).Mul(decimal.RequireFromString(q.USDPerCoin))
	q.NetUSD = grossUSD.Sub(decimal.RequireFromString(q.GasUSD)).Truncate(2).StringFixed(2)
	q.TargetUSD = q.NetUSD
	db, _ := userDatabase(t, strings.NewReplacer("beneficiary", "b", "-", "_").Replace(fixture)+"_"+mode)
	ctx := context.Background()
	conn := sqlx.NewSqlConnFromDB(db)
	runner := transaction.New(db)
	ledger := account.New(accounts.NewUserAccountModel(conn))
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer'),(2,'beneficiary')")
	if err = deposit.OfferBaseGasReserve(ctx, ledger, 1, &q); err != nil {
		t.Fatal(err)
	}
	cap := decimal.RequireFromString(q.BaseFailureFeeCapUSD)
	if q.FeeFundingPending != cap.IsPositive() {
		t.Fatal("unfunded indicative quote", q.FeeFundingPending, cap)
	}
	mustExec(t, db, "INSERT INTO user_account(user_id,kind,balance) VALUES(1,'usd_balance',1)")
	q.FeeFundingPending = false
	if err = deposit.OfferBaseGasReserve(ctx, ledger, 1, &q); err != nil || q.FeeFundingPending || q.HasUnfundedSponsoredFees() {
		t.Fatal("funded offer", err)
	}
	var wire types.Transaction
	if err = wire.UnmarshalBinary(hexutil.MustDecode(f.Wire)); err != nil {
		t.Fatal(err)
	}
	hash := wire.Hash().Hex()
	snapshot, _ := json.Marshal(q)
	at := time.UnixMilli(q.QuotedAt).UTC()
	mustExec(t, db, "INSERT INTO deposit_quote_confirmation(quote_idx,user_id,snapshot_json,quote_expires_at,confirmed_at) VALUES(?,1,?,?,?)", q.QuoteIdx, snapshot, time.UnixMilli(q.ExpiresAt).UTC(), at)
	reserve := func() error {
		return runner.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
			r, err := tx.ExecCtx(ctx, `INSERT INTO base_deposit_order(asset_id,quote_idx,user_signature,accepted_at,state,sponsor,sponsor_nonce,signed_wire,tx_hash)
			VALUES(?,?,?,?,'signed',?,?,?,?)`, q.AssetID, q.QuoteIdx, f.UserSignature, at, q.FeePayer, wire.Nonce(), f.Wire, hash)
			if err != nil {
				return err
			}
			id, err := r.LastInsertId()
			if err != nil {
				return err
			}
			return deposit.ReserveBaseDepositGas(ctx, tx, ledger, 1, id, q)
		})
	}
	if cap.IsPositive() {
		mustExec(t, db, "UPDATE user_account SET balance=0 WHERE user_id=1")
		if err = reserve(); !errors.Is(err, account.ErrInsufficientBalance) {
			t.Fatal("lost funds before acceptance", err)
		}
		var count int
		if err = db.QueryRow("SELECT (SELECT COUNT(*) FROM base_deposit_order)+(SELECT COUNT(*) FROM account_hold)").Scan(&count); err != nil || count != 0 {
			t.Fatal("partial acceptance", count, err)
		}
		mustExec(t, db, "UPDATE user_account SET balance=1 WHERE user_id=1")
	}
	if err = reserve(); err != nil {
		t.Fatal(err)
	}
	balance := func(id int64, available, held decimal.Decimal) {
		t.Helper()
		var a, h string
		err := db.QueryRow("SELECT CAST(balance AS DECIMAL(20,2)),CAST(held_balance AS DECIMAL(20,2)) FROM user_account WHERE user_id=? AND kind='usd_balance'", id).Scan(&a, &h)
		if errors.Is(err, sql.ErrNoRows) && available.IsZero() && held.IsZero() {
			return
		}
		if err != nil || a != available.StringFixed(2) || h != held.StringFixed(2) {
			t.Fatal(id, a, h, available, held, err)
		}
	}
	one := decimal.NewFromInt(1)
	balance(1, one.Sub(cap), cap)
	node := &historicalBaseDeposit{e: f.Evidence, hash: hash, lookupQuote: q.QuoteIdx, lookupBlock: "0x" + strings.Repeat("f", 64)}
	if mode != "unsubmitted" {
		mustExec(t, db, "UPDATE base_deposit_order SET fee_broadcast_at=UTC_TIMESTAMP(3)")
	}
	switch mode {
	case "unsubmitted", "lost_ack":
		node.e.Transaction, node.e.Receipt = json.RawMessage("null"), json.RawMessage("null")
	case "credit":
	default:
		var rec map[string]any
		if err = json.Unmarshal(node.e.Receipt, &rec); err != nil {
			t.Fatal(err)
		}
		rec["status"], rec["logs"] = "0x0", []any{}
		node.e.Receipt, _ = json.Marshal(rec)
		node.e.CallTrace = nil
		node.e.Finalized = json.RawMessage(fmt.Sprintf(`{"number":"0xffffffff","hash":"%s","timestamp":"0x%x"}`, node.lookupBlock, q.BaseValidBefore+1))
		if mode == "over_cap" {
			node.e.OperatorFee = json.RawMessage(`"0x` + strings.Repeat("00", 24) + `0001000000000000"`)
		}
	}
	w := deposit.NewBaseExecution(conn, runner, ledger, node)
	step := func() (state, outcome, wei string, charged decimal.NullDecimal) {
		t.Helper()
		o, err := w.Step(ctx, q.QuoteIdx, deposit.BaseBudget{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return o.State, o.FailureFeeOutcome, o.ActualFeeWei, o.FailureFeeChargedUsd
	}
	state, outcome, wei, charged := step()
	fee := decimal.Zero
	switch mode {
	case "lost_ack":
		if state != deposit.BaseReview || outcome != "" || charged.Valid {
			t.Fatal("lost acknowledgment", state, outcome)
		}
		balance(1, one.Sub(cap), cap)
		return
	case "unsubmitted":
		if state != deposit.BaseFailed || outcome != "not_executed" || wei != "0" {
			t.Fatal("unused grant", state, outcome, wei)
		}
	case "credit":
		if state != deposit.BaseCredited || outcome != "covered_on_chain" {
			t.Fatal("successful deposit", state, outcome)
		}
		credit := grossUSD.Sub(decimal.RequireFromString(wei).Shift(-18).Mul(rate)).Truncate(2)
		if q.Beneficiary != nil {
			balance(2, credit, decimal.Zero)
		} else {
			one = one.Add(credit)
		}
	case "below_cent":
		if state != deposit.BaseFailed || outcome != "below_cent" || wei == "0" {
			t.Fatal("sub-cent failure", state, outcome, wei)
		}
	default:
		if state != deposit.BaseFailed || outcome != "" || charged.Valid {
			t.Fatal("pending review", state, outcome)
		}
		balance(1, one.Sub(cap), cap)
		balance(2, decimal.Zero, decimal.Zero)
		decision := mode
		if mode == "over_cap" {
			decision = deposit.BaseGasOrdinary
		}
		if err = w.ResolveDepositGas(ctx, q.QuoteIdx, "0x"+strings.Repeat("0", 64), decision, "evidence"); err == nil {
			t.Fatal("unrelated hash")
		}
		for range 2 {
			if err = w.ResolveDepositGas(ctx, q.QuoteIdx, hash, decision, "evidence"); err != nil {
				t.Fatal(err)
			}
		}
		if err = w.ResolveDepositGas(ctx, q.QuoteIdx, hash, decision, "changed evidence"); err == nil {
			t.Fatal("conflicting replay")
		}
		if decision == deposit.BaseGasOrdinary {
			fee = decimal.Min(cap, decimal.RequireFromString(wei).Shift(-18).Mul(rate).Truncate(2))
		}
		if mode == "over_cap" && !fee.Equal(cap) {
			t.Fatal("fee ceiling", wei, fee, cap)
		}
	}
	_, _, _, charged = step()
	if !charged.Valid || !charged.Decimal.Equal(fee) {
		t.Fatal("settled fee", charged, fee)
	}
	balance(1, one.Sub(fee), decimal.Zero)
}

func TestBaseDepositGasMigration(t *testing.T) {
	name, dsn, db, err := testRun.NewDatabase(context.Background(), "bd_gas_migration")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err = m.Migrate(75); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer')")
	const insert = "INSERT INTO deposit_quote_confirmation(quote_idx,user_id,snapshot_json,quote_expires_at) VALUES(?,1,?,TIMESTAMPADD(SECOND,30,UTC_TIMESTAMP(3)))"
	mustExec(t, db, insert, strings.Repeat("a", 32), `{"BasePaymentCapUSD":"0.00","BaseChangeCapUSD":"0.00"}`)
	for _, version := range []uint{76, 75, 76} {
		if err = m.Migrate(version); err != nil {
			t.Fatal(err)
		}
	}
	mustExec(t, db, insert, strings.Repeat("b", 32), `{"BaseFailureFeeCapUSD":"0.00"}`)
	if err = m.Migrate(75); err == nil || !strings.Contains(err.Error(), "base_deposit_gas_rollback_guard") {
		t.Fatal("lost deposit authorization on downgrade", err)
	}
}
