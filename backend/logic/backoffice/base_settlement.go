package backoffice

import (
	"context"
	"crypto/ecdsa"
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	bm "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	pm "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// The settlement and payable are shared with Solana. The signed transaction,
// nonce, fee units and identity of each attempt belong only to Base.
type BaseSettlements struct{ svc *Service }

func (s *Service) BaseSettlements() *BaseSettlements { return &BaseSettlements{s} }

func NewSepoliaBaseSettlements(db *sql.DB, secret string) (*BaseSettlements, error) {
	s, err := settlementExecutionService(db, secret)
	if err != nil {
		return nil, err
	}
	return s.BaseSettlements(), nil
}

func (s *BaseSettlements) Find(ctx context.Context, idx string) (SolSettlement, error) {
	r, e := s.svc.readSolSettlement(ctx, idx)
	if e == nil && (r.Network != chainassets.BaseSepolia || !chainassets.IsBaseWithdrawalAsset(r.AssetId)) {
		return SolSettlement{}, chainsend.ErrConflict
	}
	return r, e
}

func (s *BaseSettlements) sender(chain *chainassets.Service, address string) (*chainsend.Base, error) {
	conn := s.svc.store.conn
	send, err := chainsend.NewBase(conn, address, chain, chainreceipt.NewBase(conn, s.svc.tx, chain))
	if err != nil {
		return nil, err
	}
	return send.WithMerchantSettlement(s.Settle), nil
}

func baseSettlementTerms(r SolSettlement, limit decimal.Decimal) chainassets.BaseSettlementTerms {
	net := r.NetWei
	if r.AssetId == baseusdc.AssetID {
		net = decimal.NewFromInt(r.NetTokenAtoms)
	}
	return chainassets.BaseSettlementTerms{AssetID: r.AssetId, Sender: r.Sender, Recipient: r.Recipient,
		NetAtoms: net, FeeCapWei: limit, FirstReceiptFeeWei: r.FirstReceiptFeeWei}
}

func baseSettlementTransfer(r SolSettlement) chainsend.BaseTransfer {
	t := chainsend.BaseTransfer{AssetID: r.AssetId, Recipient: r.Recipient, WeiAmount: r.NetWei.String()}
	if r.AssetId == baseusdc.AssetID {
		t.TokenAtoms = settlementAtoms(r)
	}
	return t
}

func baseSettlementSignable(r SolSettlement, previous string) bool {
	if !r.AcceptedQuoteId.Valid || !r.RequestedAt.Valid || !time.Now().Before(r.ExpiresAt) {
		return false
	}
	if previous == "" {
		return r.State == SettlementRequested && !r.BasePayoutId.Valid
	}
	return r.State == SettlementRetryReady && r.BasePayoutId.Valid && r.PayoutSignature == previous
}

// Simulate outside SQL locks. Only release a signature after committing the
// reviewed order, a unique sender nonce, and the attempt's budget together.
func (s *BaseSettlements) Sign(ctx context.Context, chain *chainassets.Service, idx, quote, previous string, key *ecdsa.PrivateKey, limit *big.Int) (SolSettlement, error) {
	r, err := s.Find(ctx, idx)
	if err != nil {
		return r, err
	}
	if quote == "" || !s.svc.matchesSettlementQuote(r, quote) || limit == nil || limit.Sign() <= 0 {
		return r, chainsend.ErrInvalidRequest
	}
	if previous == "" && r.BasePayoutId.Valid {
		return r, nil
	}
	if !baseSettlementSignable(r, previous) {
		return r, chainsend.ErrConflict
	}
	budget := decimal.Min(r.FeeCapWei.Sub(r.UsedFeeWei), decimal.NewFromBigInt(limit, 0))
	plan, err := chain.CheckBaseSettlement(ctx, baseSettlementTerms(r, budget))
	if err != nil {
		return r, err
	}
	send, err := s.sender(chain, r.Sender)
	if err != nil {
		return r, err
	}
	req := fmt.Sprintf("%s%d:%d", chainsend.MerchantSettlementPrefix, r.AcceptedQuoteId.Int64, r.BasePayoutId.Int64)
	intent := chainsend.BaseWithdrawalSigning{
		BaseTransfer: baseSettlementTransfer(r),
		Sender:       r.Sender, Nonce: plan.Nonce, GasLimit: plan.GasLimit, MaxFeePerGas: plan.MaxFeePerGas, PriorityFeePerGas: plan.PriorityFeePerGas, ExpiresAt: plan.ExpiresAt}
	if r.ExpiresAt.Before(intent.ExpiresAt) {
		intent.ExpiresAt = r.ExpiresAt
	}
	err = s.svc.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.svc.store.session(tx)
		if e := m.lockSettlementOwner(ctx, r.MerchantId); e != nil {
			return e
		}
		current, e := m.lockSolSettlement(ctx, r.Id)
		if e != nil {
			return e
		}
		if !sameSettlementTerms(r, current) {
			return chainsend.ErrConflict
		}
		if current.BasePayoutId != r.BasePayoutId && current.BasePayoutId.Valid {
			return nil
		}
		if !baseSettlementSignable(current, previous) || budget.GreaterThan(current.FeeCapWei.Sub(current.UsedFeeWei)) {
			return chainsend.ErrConflict
		}
		if e = m.verifySettlementHold(ctx, current); e != nil {
			return e
		}
		if _, e = verifySettlementConsent(ctx, tx, current); e != nil {
			return e
		}
		id, hash, e := send.InsertMerchantSettlement(ctx, tx, req, intent, key)
		if e != nil {
			return e
		}
		if _, e = tx.ExecCtx(ctx, "INSERT INTO merchant_base_settlement_attempt(payout_id,settlement_id,quote_id,budget_wei) VALUES(?,?,?,?)", id, r.Id, r.AcceptedQuoteId.Int64, budget); e != nil {
			return e
		}
		_, e = tx.ExecCtx(ctx, "UPDATE merchant_sol_settlement SET state=?,base_payout_id=?,payout_signature=? WHERE id=?", SettlementPaying, id, hash, r.Id)
		return e
	})
	if err != nil {
		return r, err
	}
	return s.Find(ctx, idx)
}

func (s *BaseSettlements) Advance(ctx context.Context, chain *chainassets.Service, idx, hash string, checkOnly bool) (SolSettlement, error) {
	r, err := s.Find(ctx, idx)
	if err != nil {
		return r, err
	}
	if hash == "" || r.PayoutSignature != hash {
		return r, chainsend.ErrConflict
	}
	if r.State != SettlementPaying {
		return r, nil
	}
	send, err := s.sender(chain, r.Sender)
	if err != nil {
		return r, err
	}
	p, err := pm.NewBasePayoutModel(s.svc.store.conn).FindOne(ctx, r.BasePayoutId.Int64)
	if err != nil {
		return r, err
	}
	if p.TxHash != hash || !strings.HasPrefix(p.RequestKey, chainsend.MerchantSettlementPrefix) {
		return r, chainsend.ErrConflict
	}
	if checkOnly {
		_, err = send.CheckMerchantSettlement(ctx, p.RequestKey)
	} else {
		_, err = send.Step(ctx, p.RequestKey)
	}
	if err != nil {
		return r, err
	}
	return s.Find(ctx, idx)
}

// Settle is invoked only after the Base verifier has checked the signed hash,
// finality and historical cost. A finalized revert still needs attribution.
func (s *BaseSettlements) Settle(ctx context.Context, p *pm.BasePayout, stored chainreceipt.Stored, failure *chainreceipt.BasePayoutFailure) error {
	var logIndex any
	facts := stored.Receipt.Transaction
	if failure != nil {
		facts = failure.Transaction()
	} else {
		event := stored.Receipt.Event
		atoms := p.WeiAmount
		if p.AssetId == baseusdc.AssetID {
			atoms, logIndex = p.TokenAtoms, event.Instruction
		}
		if event.AssetID != p.AssetId || event.SourceOwner != p.Sender || event.RecipientOwner != p.Recipient || event.Atoms != atoms {
			return chainsend.ErrConflict
		}
	}
	cost, ok := new(big.Int).SetString(facts.FeeAtoms, 10)
	if !ok || cost.Sign() < 0 || facts.Network != chainassets.BaseSepolia || facts.FeePayer != p.Sender || facts.Signature != p.TxHash || !chainassets.IsBaseWithdrawalAsset(p.AssetId) {
		return chainsend.ErrConflict
	}
	fee := decimal.NewFromBigInt(cost, 0)
	var id int64
	if err := s.svc.store.conn.QueryRowCtx(ctx, &id, "SELECT settlement_id FROM merchant_base_settlement_attempt WHERE payout_id=?", p.Id); err != nil {
		return err
	}
	return s.svc.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		r, err := s.svc.store.session(tx).lockSolSettlement(ctx, id)
		if err != nil {
			return err
		}
		expected := baseSettlementTransfer(r)
		if r.BasePayoutId.Int64 != p.Id || r.PayoutSignature != p.TxHash || r.Sender != p.Sender || expected.Recipient != p.Recipient ||
			expected.AssetID != p.AssetId || expected.WeiAmount != p.WeiAmount || expected.TokenAtoms != p.TokenAtoms {
			return chainsend.ErrConflict
		}
		if r.State != SettlementPaying {
			return nil
		}
		a, err := lockBaseSettlementAttempt(ctx, tx, r)
		if err != nil {
			return err
		}
		if a.ActualWei.Valid {
			return chainsend.ErrConflict
		}
		state, recovery, bearer := chainsend.BaseConfirmed, chainsend.RecoveryConfirmed, BaseFeeMerchant
		var proof any
		if failure != nil {
			state, recovery, bearer = chainsend.BaseFailed, chainsend.RecoveryFailed, ""
			proof = failure.EvidenceJSON()
		}
		res, err := tx.ExecCtx(ctx, `UPDATE base_payout SET state=?,transfer_log_index=?,recovery_state=?,recovery_lease_until=NULL,recovery_checked_at=UTC_TIMESTAMP(6),recovery_error=''
 WHERE id=? AND tx_hash=? AND state IN (?,?)`, state, logIndex, recovery, p.Id, p.TxHash, chainsend.Signed, chainsend.Submitted)
		if err != nil {
			return err
		}
		if n, e := res.RowsAffected(); e != nil {
			return e
		} else if n != 1 {
			return chainsend.ErrConflict
		}
		if _, err = tx.ExecCtx(ctx, "UPDATE merchant_base_settlement_attempt SET actual_wei=?,failure_json=?,fee_bearer=? WHERE payout_id=?", fee, proof, bearer, p.Id); err != nil {
			return err
		}
		r.NetworkFeeWei = r.NetworkFeeWei.Add(fee)
		if failure != nil {
			_, err = tx.ExecCtx(ctx, "UPDATE merchant_sol_settlement SET state=?,network_fee_wei=? WHERE id=?", SettlementFeeReview, r.NetworkFeeWei, r.Id)
			return err
		}
		return s.post(ctx, tx, r, SettlementSettled, decimal.Min(fee, a.BudgetWei))
	})
}

func lockBaseSettlementAttempt(ctx context.Context, tx sqlx.Session, r SolSettlement) (a bm.MerchantBaseSettlementAttempt, err error) {
	err = tx.QueryRowCtx(ctx, &a, "SELECT * FROM merchant_base_settlement_attempt WHERE payout_id=? AND settlement_id=? AND quote_id=? FOR UPDATE", r.BasePayoutId.Int64, r.Id, r.AcceptedQuoteId.Int64)
	return
}

type BaseSettlementDecision struct{ Bearer, Operator, Reason, Next string }

func (s *BaseSettlements) Assess(ctx context.Context, idx, hash string, d BaseSettlementDecision) (SolSettlement, error) {
	r, err := s.Find(ctx, idx)
	if err != nil {
		return r, err
	}
	d.Operator, d.Reason = strings.TrimSpace(d.Operator), strings.TrimSpace(d.Reason)
	if hash == "" || d.Operator == "" || utf8.RuneCountInString(d.Operator) > 96 || !reasonOK(d.Reason) || (d.Bearer != BaseFeeMerchant && d.Bearer != BaseFeePlatform) || (d.Next != SettlementFailed && d.Next != SettlementRetryReady) {
		return r, chainsend.ErrInvalidRequest
	}
	err = s.svc.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		current, e := s.svc.store.session(tx).lockSolSettlement(ctx, r.Id)
		if e != nil {
			return e
		}
		if current.PayoutSignature != hash {
			return chainsend.ErrConflict
		}
		a, e := lockBaseSettlementAttempt(ctx, tx, current)
		if e != nil {
			return e
		}
		if !a.ActualWei.Valid || !a.FailureJson.Valid {
			return errors.New("finalized nonpayment proof required")
		}
		if a.DecidedAt.Valid {
			if d.Bearer == a.FeeBearer && d.Operator == a.OperatorName && d.Reason == a.DecisionReason && current.State == d.Next {
				return nil
			}
			return chainsend.ErrConflict
		}
		if current.State != SettlementFeeReview {
			return chainsend.ErrConflict
		}
		billable := decimal.Zero
		if d.Bearer == BaseFeeMerchant {
			billable = decimal.Min(a.ActualWei.Decimal, a.BudgetWei)
		}
		if _, e = tx.ExecCtx(ctx, `UPDATE merchant_base_settlement_attempt SET fee_bearer=?,operator_name=?,decision_reason=?,decided_at=UTC_TIMESTAMP(6) WHERE payout_id=?`, d.Bearer, d.Operator, d.Reason, a.PayoutId); e != nil {
			return e
		}
		return s.post(ctx, tx, current, d.Next, billable)
	})
	if err != nil {
		return r, err
	}
	return s.Find(ctx, idx)
}

func (s *BaseSettlements) post(ctx context.Context, tx sqlx.Session, r SolSettlement, state string, fee decimal.Decimal) error {
	prices, err := verifySettlementConsent(ctx, tx, r)
	if err != nil {
		return err
	}
	billable := decimal.Min(fee, r.FeeCapWei.Sub(r.UsedFeeWei))
	used := r.UsedFeeWei.Add(billable)
	total := used.Shift(-18).Mul(prices.eth)
	source := account.Source{Type: account.BusinessMerchantBaseFee, ID: r.BasePayoutId.Int64, Action: account.ActionPost}
	if state == SettlementSettled {
		if r.AssetId == baseusdc.AssetID {
			total = total.Add(decimal.New(r.NetTokenAtoms, -6).Mul(prices.token))
		} else {
			total = total.Add(r.NetWei.Shift(-18).Mul(prices.eth))
		}
		source = account.Source{Type: account.BusinessMerchantBaseSettlement, ID: r.Id, Action: account.ActionPost}
	}
	// Round the cumulative cost of this authorization once, then subtract
	// ordinary failures already posted under the same ETH/USD quote.
	previous := r.UsedFeeWei.Shift(-18).Mul(prices.eth).Truncate(2)
	debit := total.Truncate(2).Sub(previous)
	if billable.IsNegative() || debit.IsNegative() || debit.GreaterThan(settlementRemaining(r)) {
		return errors.New("Base settlement outside confirmed USD hold")
	}
	voucher, err := s.svc.debitSettlement(ctx, tx, r, state, debit, source)
	if err != nil {
		return err
	}
	if _, err = tx.ExecCtx(ctx, "UPDATE merchant_base_settlement_attempt SET merchant_wei=?,voucher_id=? WHERE payout_id=?", billable, voucher, r.BasePayoutId.Int64); err != nil {
		return err
	}
	_, err = tx.ExecCtx(ctx, `UPDATE merchant_sol_settlement SET state=?,network_fee_wei=?,used_fee_wei=?,charged_usd=charged_usd+?,
 closed_at=IF(?,UTC_TIMESTAMP(3),NULL) WHERE id=?`, state, r.NetworkFeeWei, used, debit, state == SettlementSettled || state == SettlementFailed, r.Id)
	return err
}
