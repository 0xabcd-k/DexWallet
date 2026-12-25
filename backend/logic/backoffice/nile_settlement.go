package backoffice

import (
	"context"
	"crypto/ecdsa"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	bm "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	pm "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// A Nile payout is identified by its signed raw data and reference block.
const (
	NileFeeMerchant = "merchant"
	NileFeePlatform = "platform"
)

type NileSettlements struct{ svc *Service }

func (s *Service) NileSettlements() *NileSettlements { return &NileSettlements{s} }

func NewNileSettlements(db *sql.DB, secret string) (*NileSettlements, error) {
	s, err := settlementExecutionService(db, secret)
	if err != nil {
		return nil, err
	}
	return s.NileSettlements(), nil
}

func (s *NileSettlements) Find(ctx context.Context, idx string) (SolSettlement, error) {
	r, e := s.svc.readSolSettlement(ctx, idx)
	if e == nil && (r.Network != chainassets.TRONNile || !chainassets.IsNileWithdrawalAsset(r.AssetId)) {
		return SolSettlement{}, chainsend.ErrConflict
	}
	return r, e
}

func (s *NileSettlements) sender(chain *chainassets.Service, address string) (*chainsend.TRON, error) {
	conn := s.svc.store.conn
	send, err := chainsend.NewTRON(conn, address, chain, chainreceipt.NewTRON(conn, s.svc.tx, chain))
	if err != nil {
		return nil, err
	}
	return send.WithMerchantSettlement(s.Settle), nil
}

func checkNileSettlement(ctx context.Context, chain chainassets.NileTransferChecker, r SolSettlement, cap int64) (chainassets.NileTransferPlan, error) {
	if cap <= 0 {
		return chainassets.NileTransferPlan{}, chainassets.ErrNileWithdrawalTermsChanged
	}
	if r.AssetId == chainassets.NileWithdrawalUSDT {
		// Reserve the quoted full bandwidth cost even on retry. Lower the signed
		// Energy limit to fit the remaining budget, then re-simulate that exact call.
		limit := min(r.EnergyLimitSun, cap-(r.FeeCapSun-r.EnergyLimitSun))
		if limit <= 0 {
			return chainassets.NileTransferPlan{}, chainassets.ErrNileWithdrawalTermsChanged
		}
		atoms := strconv.FormatInt(r.NetTokenAtoms, 10)
		plan, err := chain.CheckNileUSDTTransfer(ctx, r.Sender, r.Recipient, atoms, decimal.NewFromInt(cap), limit, r.FirstReceiptFeeSun > 0)
		if err != nil {
			return plan, err
		}
		p := plan.Transfer
		if p.Sender != r.Sender || p.Recipient != r.Recipient || p.Sun != 0 || p.TokenContract != chainassets.NileDepositUSDTContract || p.TokenAtoms != atoms || p.FeeLimitSun != limit || plan.BudgetSun <= limit || plan.BudgetSun > cap {
			return plan, chainsend.ErrConflict
		}
		return plan, nil
	}
	plan, err := chain.CheckNileTRXTransfer(ctx, r.Sender, r.Recipient, r.NetSun, decimal.NewFromInt(cap), r.ActivationFeeSun, r.FirstReceiptFeeSun > 0)
	if err != nil {
		return plan, err
	}
	p := plan.Transfer
	if p.Sender != r.Sender || p.Recipient != r.Recipient || p.Sun != r.NetSun || p.TokenContract != "" || plan.BudgetSun <= 0 || plan.BudgetSun > cap {
		return plan, chainsend.ErrConflict
	}
	return plan, nil
}

func nileSettlementSignable(r SolSettlement, previous string) bool {
	if !r.AcceptedQuoteId.Valid || !r.RequestedAt.Valid || !time.Now().Before(r.ExpiresAt) {
		return false
	}
	if previous == "" {
		return r.State == SettlementRequested && !r.TronPayoutId.Valid
	}
	return r.State == SettlementRetryReady && r.TronPayoutId.Valid && r.PayoutSignature == previous
}

// Simulate outside SQL locks. Only release a signature after committing the
// reviewed order, its reference block, and the attempt's budget together.
func (s *NileSettlements) Sign(ctx context.Context, chain *chainassets.Service, idx, quote, previous string, key *ecdsa.PrivateKey, limit int64) (SolSettlement, error) {
	r, err := s.Find(ctx, idx)
	if err != nil {
		return r, err
	}
	if quote == "" || !s.svc.matchesSettlementQuote(r, quote) || limit <= 0 {
		return r, chainsend.ErrInvalidRequest
	}
	if previous == "" && r.TronPayoutId.Valid {
		return r, nil
	}
	if !nileSettlementSignable(r, previous) {
		return r, chainsend.ErrConflict
	}
	budget := min(r.FeeCapSun-r.UsedFeeSun, limit)
	plan, err := checkNileSettlement(ctx, chain, r, budget)
	if err != nil {
		return r, err
	}
	send, err := s.sender(chain, r.Sender)
	if err != nil {
		return r, err
	}
	req := fmt.Sprintf("%s%d:%d", chainsend.MerchantSettlementPrefix, r.AcceptedQuoteId.Int64, r.TronPayoutId.Int64)
	if r.ExpiresAt.Before(plan.ExpiresAt) {
		plan.ExpiresAt = r.ExpiresAt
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
		if current.TronPayoutId != r.TronPayoutId && current.TronPayoutId.Valid {
			return nil
		}
		if !nileSettlementSignable(current, previous) || budget > current.FeeCapSun-current.UsedFeeSun {
			return chainsend.ErrConflict
		}
		if e = m.verifySettlementHold(ctx, current); e != nil {
			return e
		}
		if _, e = verifySettlementConsent(ctx, tx, current); e != nil {
			return e
		}
		id, hash, e := send.InsertMerchantSettlement(ctx, tx, req, plan.Transfer, plan.ExpiresAt, key)
		if e != nil {
			return e
		}
		if _, e = tx.ExecCtx(ctx, "INSERT INTO merchant_nile_settlement_attempt(payout_id,settlement_id,quote_id,budget_sun) VALUES(?,?,?,?)", id, r.Id, r.AcceptedQuoteId.Int64, budget); e != nil {
			return e
		}
		_, e = tx.ExecCtx(ctx, "UPDATE merchant_sol_settlement SET state=?,tron_payout_id=?,payout_signature=? WHERE id=?", SettlementPaying, id, hash, r.Id)
		return e
	})
	if err != nil {
		return r, err
	}
	return s.Find(ctx, idx)
}

func (s *NileSettlements) Advance(ctx context.Context, chain *chainassets.Service, idx, hash string, checkOnly bool) (SolSettlement, error) {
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
	p, err := pm.NewTronPayoutModel(s.svc.store.conn).FindOne(ctx, r.TronPayoutId.Int64)
	if err != nil {
		return r, err
	}
	if p.TxId != hash || !strings.HasPrefix(p.RequestKey, chainsend.MerchantSettlementPrefix) {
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

func verifyNilePayout(p *pm.TronPayout, stored chainreceipt.Stored, failure *chainreceipt.TRONPayoutFailure) (int64, sql.NullInt64, error) {
	token := p.AssetId == chainassets.NileWithdrawalUSDT
	atoms := strconv.FormatInt(p.Sun, 10)
	if token {
		if p.TokenContract != chainassets.NileDepositUSDTContract || p.Sun != 0 || p.FeeLimitSun <= 0 {
			return 0, sql.NullInt64{}, chainsend.ErrConflict
		}
		atoms = p.TokenAtoms
	} else if p.AssetId != chainassets.TRONNileTRX || p.TokenContract != "" {
		return 0, sql.NullInt64{}, chainsend.ErrConflict
	}
	var logIndex sql.NullInt64
	facts := stored.Receipt.Transaction
	if failure != nil {
		facts = failure.Transaction()
	} else {
		e := stored.Receipt.Event
		if token {
			if e.Kind != chainreceipt.TRONLog || e.Mint != p.TokenContract || e.ProgramID != p.TokenContract || e.Instruction < 0 {
				return 0, sql.NullInt64{}, chainsend.ErrConflict
			}
			logIndex = sql.NullInt64{Int64: int64(e.Instruction), Valid: true}
		} else if e.Kind != chainreceipt.TRONTransfer || e.Instruction != 0 {
			return 0, sql.NullInt64{}, chainsend.ErrConflict
		}
		if e.AssetID != p.AssetId || e.SourceOwner != p.Sender || e.RecipientOwner != p.Recipient || e.Atoms != atoms {
			return 0, sql.NullInt64{}, chainsend.ErrConflict
		}
	}
	fee, err := strconv.ParseInt(facts.FeeAtoms, 10, 64)
	if err != nil || fee < 0 || facts.Network != chainassets.TRONNile || facts.FeePayer != p.Sender || facts.Signature != p.TxId || facts.Slot <= 0 {
		return 0, sql.NullInt64{}, chainsend.ErrConflict
	}
	return fee, logIndex, nil
}

func finishNilePayout(ctx context.Context, tx sqlx.Session, p *pm.TronPayout, state, recovery string, logIndex sql.NullInt64) error {
	res, err := tx.ExecCtx(ctx, `UPDATE tron_payout SET state=?,transfer_log_index=?,recovery_state=?,recovery_lease_until=NULL,recovery_checked_at=UTC_TIMESTAMP(6),recovery_error=''
 WHERE id=? AND tx_id=? AND state IN (?,?)`, state, logIndex, recovery, p.Id, p.TxId, chainsend.Signed, chainsend.Submitted)
	if err != nil {
		return err
	}
	if n, e := res.RowsAffected(); e != nil {
		return e
	} else if n != 1 {
		return chainsend.ErrConflict
	}
	return nil
}

// Settle accepts only the outcome of the exact signed, solidified Nile transfer.
func (s *NileSettlements) Settle(ctx context.Context, p *pm.TronPayout, stored chainreceipt.Stored, failure *chainreceipt.TRONPayoutFailure) error {
	fee, logIndex, err := verifyNilePayout(p, stored, failure)
	if err != nil {
		return err
	}
	token := p.AssetId == chainassets.NileWithdrawalUSDT
	var id int64
	if err := s.svc.store.conn.QueryRowCtx(ctx, &id, "SELECT settlement_id FROM merchant_nile_settlement_attempt WHERE payout_id=?", p.Id); err != nil {
		return err
	}
	return s.svc.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		r, err := s.svc.store.session(tx).lockSolSettlement(ctx, id)
		if err != nil {
			return err
		}
		if r.TronPayoutId.Int64 != p.Id || r.PayoutSignature != p.TxId || r.Sender != p.Sender || r.Recipient != p.Recipient || r.AssetId != p.AssetId || r.NetSun != p.Sun ||
			token && (strconv.FormatInt(r.NetTokenAtoms, 10) != p.TokenAtoms || p.FeeLimitSun > r.EnergyLimitSun) {
			return chainsend.ErrConflict
		}
		if r.State != SettlementPaying {
			return nil
		}
		a, err := lockNileSettlementAttempt(ctx, tx, r)
		if err != nil {
			return err
		}
		if a.ActualSun.Valid || token && p.FeeLimitSun >= a.BudgetSun {
			return chainsend.ErrConflict
		}
		state, recovery, bearer := chainsend.TRONConfirmed, chainsend.RecoveryConfirmed, NileFeeMerchant
		var proof any
		if failure != nil {
			state, recovery, bearer = chainsend.TRONFailed, chainsend.RecoveryFailed, ""
			proof = failure.EvidenceJSON()
		}
		if err := finishNilePayout(ctx, tx, p, state, recovery, logIndex); err != nil {
			return err
		}
		if _, err = tx.ExecCtx(ctx, "UPDATE merchant_nile_settlement_attempt SET actual_sun=?,failure_json=?,fee_bearer=? WHERE payout_id=?", fee, proof, bearer, p.Id); err != nil {
			return err
		}
		if fee > math.MaxInt64-r.NetworkFeeSun {
			return errors.New("Nile fee overflow")
		}
		r.NetworkFeeSun += fee
		if failure != nil {
			_, err = tx.ExecCtx(ctx, "UPDATE merchant_sol_settlement SET state=?,network_fee_sun=? WHERE id=?", SettlementFeeReview, r.NetworkFeeSun, r.Id)
			return err
		}
		return s.post(ctx, tx, r, SettlementSettled, min(fee, a.BudgetSun))
	})
}

func lockNileSettlementAttempt(ctx context.Context, tx sqlx.Session, r SolSettlement) (a bm.MerchantNileSettlementAttempt, err error) {
	err = tx.QueryRowCtx(ctx, &a, "SELECT * FROM merchant_nile_settlement_attempt WHERE payout_id=? AND settlement_id=? AND quote_id=? FOR UPDATE", r.TronPayoutId.Int64, r.Id, r.AcceptedQuoteId.Int64)
	return
}

type NileSettlementDecision struct{ Bearer, Operator, Reason, Next string }

func (s *NileSettlements) Assess(ctx context.Context, idx, hash string, d NileSettlementDecision) (SolSettlement, error) {
	r, err := s.Find(ctx, idx)
	if err != nil {
		return r, err
	}
	d.Operator, d.Reason = strings.TrimSpace(d.Operator), strings.TrimSpace(d.Reason)
	if hash == "" || d.Operator == "" || utf8.RuneCountInString(d.Operator) > 96 || !reasonOK(d.Reason) || (d.Bearer != NileFeeMerchant && d.Bearer != NileFeePlatform) || (d.Next != SettlementFailed && d.Next != SettlementRetryReady) {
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
		a, e := lockNileSettlementAttempt(ctx, tx, current)
		if e != nil {
			return e
		}
		if !a.ActualSun.Valid || !a.FailureJson.Valid {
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
		var billable int64
		if d.Bearer == NileFeeMerchant {
			billable = min(a.ActualSun.Int64, a.BudgetSun)
		}
		if _, e = tx.ExecCtx(ctx, `UPDATE merchant_nile_settlement_attempt SET fee_bearer=?,operator_name=?,decision_reason=?,decided_at=UTC_TIMESTAMP(6) WHERE payout_id=?`, d.Bearer, d.Operator, d.Reason, a.PayoutId); e != nil {
			return e
		}
		return s.post(ctx, tx, current, d.Next, billable)
	})
	if err != nil {
		return r, err
	}
	return s.Find(ctx, idx)
}

func (s *NileSettlements) post(ctx context.Context, tx sqlx.Session, r SolSettlement, state string, fee int64) error {
	prices, err := verifySettlementConsent(ctx, tx, r)
	if err != nil {
		return err
	}
	billable := min(fee, r.FeeCapSun-r.UsedFeeSun)
	used := r.UsedFeeSun + billable
	total := decimal.New(used, -6).Mul(prices.trx)
	source := account.Source{Type: account.BusinessMerchantNileFee, ID: r.TronPayoutId.Int64, Action: account.ActionPost}
	if state == SettlementSettled {
		if r.AssetId == chainassets.NileWithdrawalUSDT {
			total = total.Add(decimal.New(r.NetTokenAtoms, -6).Mul(prices.token))
		} else {
			total = total.Add(decimal.New(r.NetSun, -6).Mul(prices.trx))
		}
		source = account.Source{Type: account.BusinessMerchantNileSettlement, ID: r.Id, Action: account.ActionPost}
	}
	previous := decimal.New(r.UsedFeeSun, -6).Mul(prices.trx).Truncate(2)
	debit := total.Truncate(2).Sub(previous)
	if billable < 0 || debit.IsNegative() || debit.GreaterThan(settlementRemaining(r)) {
		return errors.New("Nile settlement outside confirmed USD hold")
	}
	voucher, err := s.svc.debitSettlement(ctx, tx, r, state, debit, source)
	if err != nil {
		return err
	}
	if _, err = tx.ExecCtx(ctx, "UPDATE merchant_nile_settlement_attempt SET merchant_sun=?,voucher_id=? WHERE payout_id=?", billable, voucher, r.TronPayoutId.Int64); err != nil {
		return err
	}
	_, err = tx.ExecCtx(ctx, `UPDATE merchant_sol_settlement SET state=?,network_fee_sun=?,used_fee_sun=?,charged_usd=charged_usd+?,
 closed_at=IF(?,UTC_TIMESTAMP(3),NULL) WHERE id=?`, state, r.NetworkFeeSun, used, debit, state == SettlementSettled || state == SettlementFailed, r.Id)
	return err
}
