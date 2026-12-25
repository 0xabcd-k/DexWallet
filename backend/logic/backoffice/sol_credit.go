package backoffice

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	"github.com/0xabcd-k/DexWallet/backend/logic/paymentreview"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	SolCreditRealm         Realm = "sol_deposit"
	actionCreditSolDeposit       = "credit_sol_deposit"
	IssuePendingCredit           = "pending_credit"
	IssueAssignedCredit          = "assigned_credit"
	IssueCreditEvidence          = "credit_evidence"
)

type SolCreditRequest struct {
	Idx, OrderIdx, UserIdx, AmountUSD, Signature, Reason string
	Revision                                             int64
}

type SolCreditResult struct {
	OrderIdx, UserIdx, AmountUSD, VoucherIdx string
	CreditedAt                               int64
}

func (s *Service) creditBeneficiary(c deposit.SolCredit) (string, error) {
	idx, err := s.Idx(Product, c.Beneficiary())
	if err != nil {
		return "", err
	}
	// The signed memo binds the public idx. The ledger uses the internal ID.
	if b := c.Quote().Beneficiary; b != nil && b.Idx != idx {
		return "", chainreceipt.ErrReceiveMismatch
	}
	return idx, nil
}

func (s *Service) pendingCredits(ctx context.Context, query string, args []any) ([]AdminException, error) {
	var rows []struct {
		AdminException
		deposit.SolCreditSource
		Assigned bool `db:"assigned"`
	}
	// This tab has no receipt split, refund or shortfall columns.
	err := s.store.conn.QueryRowsPartialCtx(ctx, &rows, query+"SELECT v.*,"+deposit.SolCreditColumns+", "+deposit.SolReceiptAssigned+
		" assigned"+deposit.SolCreditFrom+" JOIN visible v ON v.source_id=o.id ORDER BY v.priority_at,v.source_id", args...)
	if err != nil {
		return nil, err
	}
	out := make([]AdminException, 0, len(rows))
	for _, row := range rows {
		r := row.AdminException
		r.Network, r.Asset, r.DepositOrderIdx, r.Slot = chainassets.SolanaDevnet, row.AssetId, row.OrderIdx, row.FinalizedSlot
		r.FeeSol = decimal.New(row.ActualLamportsFee, -9).String()
		r.PayerIdx, err = s.Idx(Product, row.PayerID)
		if err != nil {
			return nil, err
		}
		c, e := row.Verify()
		if e == nil {
			r.UserIdx, e = s.creditBeneficiary(c)
			if e != nil && !errors.Is(e, chainreceipt.ErrReceiveMismatch) {
				return nil, e
			}
		}
		if e != nil {
			logx.WithContext(ctx).Errorw("finalized deposit credit evidence rejected", logx.Field("orderIdx", row.OrderIdx), logx.Field("signature", row.Signature), logx.Field("cause", e))
			r.Issues = []string{IssueCreditEvidence}
		} else {
			q := c.Quote()
			r.AmountUSD, r.Quantity, r.Sender, r.Recipient = c.AmountUSD(), q.PayQuantity, q.WalletAddress, q.Recipient
			r.USDPerCoin, r.GasUSDPerCoin, r.GasUSD = q.USDPerCoin, q.GasUSDPerCoin, q.GasUSD
			r.ReceiptMint, _ = chainassets.SolanaTokenMint(q.AssetID)
			if row.Assigned {
				r.Issues = []string{IssueAssignedCredit}
			} else {
				r.Issues = []string{IssuePendingCredit}
				r.CanCredit = s.localPaymentsEnabled
			}
		}
		out = append(out, r)
	}
	return out, nil
}

// CreditSolDeposit accepts only preconditions. The exact amount, recipient and
// source of the journal entry come from the locked order and original quote.
func (s *Service) CreditSolDeposit(ctx context.Context, actor Actor, in SolCreditRequest) (SolCreditResult, error) {
	var out SolCreditResult
	if actor.Realm != Admin || !s.localPaymentsEnabled {
		return out, apperror.New(apperror.PermissionDenied, nil)
	}
	in.Reason = strings.TrimSpace(in.Reason)
	id, err := s.Decode(SolCreditRealm, in.Idx)
	if err != nil || !reasonOK(in.Reason) || in.Revision < 0 || in.Signature == "" || len(in.Signature) > 88 || in.UserIdx == "" || in.AmountUSD == "" || in.OrderIdx == "" {
		return out, apperror.New(apperror.InvalidArgument, err)
	}
	target := &Account{Id: id}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		if _, e := s.check(ctx, m, actor, true, true); e != nil {
			return e
		}
		var src deposit.SolCreditSource
		e := tx.QueryRowCtx(ctx, &src, "SELECT "+deposit.SolCreditColumns+deposit.SolCreditFrom+
			" WHERE o.id=? AND NOT EXISTS (SELECT 1 FROM merchant_order m WHERE m.sol_quote_idx=o.quote_idx) FOR UPDATE", id)
		if errors.Is(e, sql.ErrNoRows) {
			return apperror.New(apperror.Conflict, e)
		}
		if e != nil {
			return e
		}
		if src.OrderIdx != in.OrderIdx || src.TxSignature.String != in.Signature {
			return apperror.New(apperror.Conflict, chainreceipt.ErrReceiveMismatch)
		}
		c, e := src.Verify()
		if e != nil {
			return apperror.New(apperror.Conflict, e)
		}
		userIdx, e := s.creditBeneficiary(c)
		if e != nil || userIdx != in.UserIdx || c.AmountUSD() != in.AmountUSD {
			return apperror.New(apperror.Conflict, chainreceipt.ErrReceiveMismatch)
		}
		revision, e := evidenceRevision(ctx, tx, paymentreview.SolCredit, id, in.Signature)
		if e != nil {
			return e
		}
		if revision != in.Revision {
			return apperror.New(apperror.Conflict, paymentreview.ErrRevision)
		}
		result, e := c.Post(ctx, tx, s.accounts)
		if errors.Is(e, chainreceipt.ErrReceiveConflict) {
			return apperror.New(apperror.Conflict, e)
		}
		if e != nil {
			return e
		}
		voucher, e := s.Idx(VoucherRealm, result.CreditVoucherId.Int64)
		if e != nil {
			return e
		}
		out = SolCreditResult{OrderIdx: result.OrderIdx, UserIdx: userIdx, AmountUSD: c.AmountUSD(), VoucherIdx: voucher, CreditedAt: result.CreditedAt.Time.UnixMilli()}
		if src.CreditVoucherId.Valid {
			return nil
		}
		before := fmt.Sprintf("%s %s slot %d %s %s v%d", src.OrderIdx, in.Signature, src.FinalizedSlot, src.AssetId, c.Quote().PayQuantity, revision)
		after := fmt.Sprintf("USD %s beneficiary %s voucher %s", out.AmountUSD, userIdx, voucher)
		return s.audit(ctx, m, actor, actionCreditSolDeposit, SolCreditRealm, target, before, after, in.Reason, ResultSuccess)
	})
	if err != nil {
		return SolCreditResult{}, s.failure(ctx, actor, actionCreditSolDeposit, SolCreditRealm, target, in.Reason, err)
	}
	return out, nil
}
