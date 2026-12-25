package backoffice

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"strconv"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainreceipt"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func (s *Service) checkTONSurplusAccess(actor user.Actor, a TONSurplusAccess) error {
	if !s.localPaymentsEnabled {
		return apperror.New(apperror.ServiceUnavailable, nil)
	}
	idx, e := s.Idx(Product, actor.UserID)
	if e != nil {
		return e
	}
	now := time.Now()
	if !chainassets.IsTONWithdrawalAsset(a.assetID()) || actor.UserID <= 0 || a.Until <= now.Unix() || a.Until > now.Add(surplusReadWindow+30*time.Second).Unix() || !verifyTONSurplus(a.Wallet, a.PublicKey, a.Message(idx), a.Signature) {
		return apperror.New(apperror.PermissionDenied, nil)
	}
	return nil
}

func (s *Service) tonRefundEnabled(v TONSurplus) bool {
	if v.ReturnKind != "" {
		return s.unappliedRefundEnabled(v.Asset, v.ReturnKind)
	}
	return v.Asset == chainassets.TONTestnetNative || (v.Asset == chainassets.TONDepositTestUSDT && s.tonUSDTSurplus)
}

const tonSurplusSQL = `SELECT z.return_kind, e.asset_id, COALESCE(c.ton_usd,'') ton_usd,COALESCE(c.usdt_usd,'') usdt_usd,
 COALESCE(c.estimated_fee_nano,0) estimated_fee_nano,COALESCE(c.estimated_funding_nano,0) estimated_funding_nano,COALESCE(a.funding_nano,0) last_funding,
 z.event_id,x.signature,e.source_owner,e.recipient_owner,z.excess_atoms,
 COALESCE(CAST(r.pending_atoms AS CHAR),z.excess_atoms) pending,COALESCE(r.charged_atoms,0) charged,COALESCE(r.state,?) return_state,
 COALESCE(r.responsibility,'') fault,COALESCE(r.intent_id,0) previous_id,COALESCE(p.body_hash,'') outgoing,
 IF(p.recovery_state=?,p.amount_atoms,'') sent,COALESCE(a.gain_atoms,0) gain,a.actual_nano last_fee,COALESCE(c.quote_idx,'') quote_idx,
 COALESCE(c.public_key,'') public_key,COALESCE(c.sponsor,'') sponsor,COALESCE(c.budget_nano,0) budget,
 COALESCE(c.estimated_gain_atoms,0) estimated_gain,COALESCE(c.valid_until,0) valid_until
 FROM chain_receipt_surplus z JOIN chain_transfer_event e ON e.id=z.event_id
 JOIN chain_observed_transaction x ON x.id=e.transaction_id
 LEFT JOIN chain_ton_surplus_return r ON r.event_id=z.event_id
 LEFT JOIN chain_send_intent p ON p.id=r.intent_id
 LEFT JOIN chain_ton_surplus_attempt a ON a.intent_id=p.id
 LEFT JOIN chain_ton_surplus_attempt c ON c.event_id=z.event_id AND c.previous_id=COALESCE(r.intent_id,0) AND c.intent_id IS NULL AND c.wallet_signature<>''
 WHERE x.network=? AND e.asset_id=? AND e.event_kind=? AND e.instruction_index=0 AND (r.event_id IS NULL OR r.asset_id=e.asset_id)`

func tonSurplusArgs(asset string) []any {
	kind := chainreceipt.TONIncoming
	if asset == chainassets.TONDepositTestUSDT {
		kind = chainreceipt.TONJetton
	}
	return []any{SurplusReview, chainsend.RecoveryConfirmed, chainassets.TONTestnet, asset, kind}
}

func (s *Service) ListTONSurplus(ctx context.Context, actor user.Actor, access TONSurplusAccess, page int64) ([]TONSurplus, bool, error) {
	if err := s.checkTONSurplusAccess(actor, access); err != nil {
		return nil, false, err
	}
	if page < 1 || page > 1000000 {
		return nil, false, apperror.New(apperror.InvalidArgument, nil)
	}
	var rows []TONSurplus
	err := s.store.conn.QueryRowsCtx(ctx, &rows, tonSurplusSQL+" AND e.source_owner=? ORDER BY z.event_id DESC LIMIT ? OFFSET ?", append(tonSurplusArgs(access.assetID()), access.Wallet, PageSize+1, (page-1)*PageSize)...)
	if err != nil {
		return nil, false, err
	}
	more := len(rows) > PageSize
	if more {
		rows = rows[:PageSize]
	}
	for i := range rows {
		rows[i].ExecutionEnabled = s.tonRefundEnabled(rows[i])
		rows[i].EventIdx, err = s.Idx(TransferEventRealm, rows[i].Event)
		if err != nil {
			return nil, false, err
		}
		if err = rows[i].showConsent(); err != nil {
			return nil, false, err
		}
	}
	return rows, more, nil
}

func readTONSurplus(ctx context.Context, tx sqlx.Session, event int64, lock bool) (v TONSurplus, err error) {
	origin, err := readSurplusSource(ctx, tx, event, lock)
	if err != nil {
		return v, err
	}
	if origin.Network != chainassets.TONTestnet {
		return v, sql.ErrNoRows
	}
	q := tonSurplusSQL + " AND z.event_id=?"
	if lock {
		q += " FOR UPDATE"
	}
	err = tx.QueryRowCtx(ctx, &v, q, append(tonSurplusArgs(origin.Asset), event)...)
	return
}

func tonSurplusAttempt(ctx context.Context, tx sqlx.Session, v TONSurplus, lock bool) (a model.ChainTonSurplusAttempt, err error) {
	q := "SELECT * FROM chain_ton_surplus_attempt WHERE event_id=? AND previous_id=?"
	if lock {
		q += " FOR UPDATE"
	}
	err = tx.QueryRowCtx(ctx, &a, q, v.Event, v.Previous)
	return
}

type tonSurplusUSDTNode interface {
	CheckTONUSDTSettlement(context.Context, chainassets.TONWithdrawalConfig, string, string, int64) (chainassets.TONUSDTWithdrawalPreview, error)
}
type TONSurplusSimulator interface {
	tonSurplusUSDTNode
	TONSurplusRates(context.Context, int64) (string, string, int64, error)
	PreviewTONSurplus(context.Context, int64, chainassets.TONWithdrawalConfig, string, string, int64) (chainassets.TONWithdrawalPreview, error)
}

func (s *Service) QuoteTONSurplus(ctx context.Context, chain TONSurplusSimulator, cfg chainassets.TONWithdrawalConfig, actor user.Actor, access TONSurplusAccess, eventIdx string) (TONSurplus, error) {
	var empty TONSurplus
	if err := s.checkTONSurplusAccess(actor, access); err != nil {
		return empty, err
	}
	event, err := s.Decode(TransferEventRealm, eventIdx)
	if err != nil {
		return empty, apperror.New(apperror.InvalidArgument, err)
	}
	v, err := readTONSurplus(ctx, s.store.conn, event, false)
	if err != nil {
		return empty, appSurplusError(err)
	}
	if access.assetID() != v.Asset || access.Wallet != v.Wallet {
		return empty, apperror.New(apperror.NotFound, nil)
	}
	if v.State != SurplusReady || v.ValidUntil > time.Now().Unix() {
		return empty, apperror.New(apperror.Conflict, nil)
	}
	gross, err := strconv.ParseInt(v.Pending, 10, 64)
	if err != nil {
		return empty, chainsend.ErrConflict
	}
	q := v
	q.PublicKey, q.Budget = access.PublicKey, cfg.FeeBudgetNano
	q.Sponsor, err = cfg.TreasuryAddress()
	if v.Asset == chainassets.TONDepositTestUSDT {
		q.Budget = cfg.JettonFeeBudgetNano
	}
	if err != nil || q.Budget <= 0 {
		return empty, apperror.New(apperror.ServiceUnavailable, err)
	}
	if v.Asset == chainassets.TONDepositTestUSDT {
		q.TONUSD, q.USDTUSD, q.ValidUntil, err = chain.TONSurplusRates(ctx, actor.UserID)
		if err != nil {
			return empty, err
		}
	}
	if err = q.terms(); err != nil {
		return empty, err
	}
	if q.Asset == chainassets.TONDepositTestUSDT {
		plan, e := chain.CheckTONUSDTSettlement(ctx, cfg, q.Wallet, q.PublicKey, q.Send)
		if e != nil {
			return empty, e
		}
		q.EstimatedFee = plan.NetworkFee.Shift(9).IntPart()
		q.EstimatedFunding = plan.AccountFunding.Shift(9).IntPart()
		q.EstimatedGain = q.Send
		q.ValidUntil = min(q.ValidUntil, plan.ExpiresAt.Unix())
		if !q.matchesUSDT(plan) {
			return empty, chainsend.ErrConflict
		}
	} else {
		plan, err := chain.PreviewTONSurplus(ctx, actor.UserID, cfg, q.Wallet, q.PublicKey, q.Send)
		if err != nil {
			var app *apperror.Error
			if errors.As(err, &app) && app.Code == apperror.WithdrawalBudgetTooLow {
				return empty, apperror.New(apperror.InsufficientBalance, err)
			}
			return empty, err
		}
		q.EstimatedGain = plan.EstimatedGain.Shift(9).IntPart()
		q.ValidUntil = plan.ExpiresAt.Unix()
		if !q.matches(plan) {
			return empty, chainsend.ErrConflict
		}
	}
	var nonce [16]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return empty, err
	}
	q.QuoteIdx, q.EventIdx = hex.EncodeToString(nonce[:]), eventIdx
	q.ExecutionEnabled = s.tonRefundEnabled(q)
	if !q.ExecutionEnabled {
		return q, nil
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		if _, e := s.users.CheckActorInSession(ctx, tx, actor); e != nil {
			return e
		}
		current, e := readTONSurplus(ctx, tx, event, true)
		if e != nil {
			return e
		}
		now := time.Now().Unix()
		if current != v || q.ValidUntil <= now || access.Until <= now {
			return chainsend.ErrConflict
		}
		old, e := tonSurplusAttempt(ctx, tx, current, true)
		if errors.Is(e, sql.ErrNoRows) {
			_, e = tx.ExecCtx(ctx, `INSERT INTO chain_ton_surplus_attempt(event_id,previous_id,user_id,quote_idx,sponsor,public_key,gross_atoms,prior_atoms,budget_nano,estimated_gain_atoms,valid_until,ton_usd,usdt_usd,estimated_fee_nano,estimated_funding_nano)
    VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, event, v.Previous, actor.UserID, q.QuoteIdx, q.Sponsor, q.PublicKey, gross, v.Charged, q.Budget, q.EstimatedGain, q.ValidUntil, q.TONUSD, q.USDTUSD, q.EstimatedFee, q.EstimatedFunding)
			return e
		}
		if e != nil {
			return e
		}
		if old.IntentId.Valid || (old.WalletSignature != "" && old.ValidUntil > now) {
			return chainsend.ErrConflict
		}
		_, e = tx.ExecCtx(ctx, `UPDATE chain_ton_surplus_attempt SET user_id=?,quote_idx=?,sponsor=?,public_key=?,gross_atoms=?,prior_atoms=?,budget_nano=?,estimated_gain_atoms=?,valid_until=?,ton_usd=?,usdt_usd=?,estimated_fee_nano=?,estimated_funding_nano=?,wallet_signature='' WHERE id=?`, actor.UserID, q.QuoteIdx, q.Sponsor, q.PublicKey, gross, v.Charged, q.Budget, q.EstimatedGain, q.ValidUntil, q.TONUSD, q.USDTUSD, q.EstimatedFee, q.EstimatedFunding, old.Id)
		return e
	})
	if err != nil {
		return empty, appSurplusError(err)
	}
	return q, nil
}

func (v TONSurplus) matchesUSDT(p chainassets.TONUSDTWithdrawalPreview) bool {
	return p.Sender == v.Sponsor && p.Recipient == v.Wallet && p.PublicKey == v.PublicKey &&
		p.NetUSDT.Shift(6).String() == strconv.FormatInt(v.Send, 10) && p.Budget.Shift(9).String() == strconv.FormatInt(v.Budget, 10) &&
		!p.NetworkFee.IsNegative() && !p.AccountFunding.IsNegative() && p.NetworkFee.Add(p.AccountFunding).LessThanOrEqual(p.Budget) &&
		(v.Responsibility == SurplusPlatform || !p.AccountFunding.IsPositive() || v.NeedsFundingConsent()) && time.Now().Before(p.ExpiresAt)
}

func (v TONSurplus) matches(p chainassets.TONWithdrawalPreview) bool {
	return p.Sender == v.Sponsor && p.Recipient == v.Wallet && p.PublicKey == v.PublicKey && p.Sent.Shift(9).String() == strconv.FormatInt(v.Send, 10) &&
		p.FeeBudget.Shift(9).String() == strconv.FormatInt(v.Budget, 10) && !p.PlatformFee.IsNegative() && p.PlatformFee.LessThanOrEqual(p.FeeBudget) && p.EstimatedGain.IsPositive() && p.EstimatedGain.LessThanOrEqual(p.Sent) && time.Now().Before(p.ExpiresAt)
}

func (s *Service) AuthorizeTONSurplus(ctx context.Context, actor user.Actor, eventIdx, quoteIdx, signature string, acceptFunding bool) (TONSurplus, error) {
	var v TONSurplus
	if !s.localPaymentsEnabled {
		return v, apperror.New(apperror.ServiceUnavailable, nil)
	}
	event, err := s.Decode(TransferEventRealm, eventIdx)
	if err != nil || len(quoteIdx) != 32 || len(signature) != 128 {
		return v, apperror.New(apperror.InvalidArgument, err)
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		if _, e := s.users.CheckActorInSession(ctx, tx, actor); e != nil {
			return e
		}
		current, e := readTONSurplus(ctx, tx, event, true)
		if e != nil {
			return e
		}
		current.ExecutionEnabled = s.tonRefundEnabled(current)
		if !current.ExecutionEnabled {
			return apperror.New(apperror.ServiceUnavailable, nil)
		}
		if current.State != SurplusReady {
			return chainsend.ErrConflict
		}
		a, e := tonSurplusAttempt(ctx, tx, current, true)
		if e != nil {
			return e
		}
		if a.UserId != actor.UserID || a.QuoteIdx != quoteIdx {
			return sql.ErrNoRows
		}
		if a.IntentId.Valid || a.ValidUntil <= time.Now().Unix() || a.WalletSignature != "" && a.WalletSignature != signature {
			return chainsend.ErrConflict
		}
		if e = current.apply(a); e != nil {
			return e
		}
		if current.NeedsFundingConsent() != acceptFunding || !verifyTONSurplus(current.Wallet, current.PublicKey, current.Message(), signature) {
			return apperror.New(apperror.PermissionDenied, nil)
		}
		current.EventIdx, current.State = eventIdx, SurplusAuthorized
		v = current
		if a.WalletSignature != "" {
			return nil
		}
		_, e = tx.ExecCtx(ctx, "UPDATE chain_ton_surplus_attempt SET wallet_signature=? WHERE id=?", signature, a.Id)
		return e
	})
	return v, appSurplusError(err)
}
