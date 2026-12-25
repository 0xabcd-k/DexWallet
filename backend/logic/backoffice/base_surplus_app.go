package backoffice

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainreceipt"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func (s *Service) checkBaseSurplusAccess(actor user.Actor, a BaseSurplusAccess) error {
	if !s.localPaymentsEnabled {
		return apperror.New(apperror.ServiceUnavailable, nil)
	}
	idx, e := s.Idx(Product, actor.UserID)
	if e != nil {
		return e
	}
	now := time.Now()
	if !chainassets.IsBaseWithdrawalAsset(a.assetID()) || actor.UserID <= 0 || a.Until <= now.Unix() || a.Until > now.Add(surplusReadWindow+30*time.Second).Unix() || !verifyBaseSurplus(a.Wallet, a.Message(idx), a.Signature) {
		return apperror.New(apperror.PermissionDenied, nil)
	}
	return nil
}

const baseSurplusSQL = `SELECT z.return_kind,z.event_id,x.signature,e.asset_id,LOWER(e.mint) mint,e.instruction_index,e.source_owner,e.recipient_owner,z.excess_atoms,
 COALESCE(r.pending_atoms,z.excess_atoms) pending,COALESCE(r.charged_atoms,'0') charged,COALESCE(r.state,?) return_state,
 COALESCE(r.responsibility,'') fault,COALESCE(r.payout_id,0) previous_id,COALESCE(p.tx_hash,'') outgoing,
 IF(p.state=?,COALESCE(NULLIF(p.token_atoms,''),p.wei_amount),'') sent,COALESCE(a.actual_wei,'') last_fee,COALESCE(c.quote_idx,'') quote_idx,
 COALESCE(c.eth_usd,'') eth_usd,COALESCE(c.usdc_usd,'') usdc_usd,COALESCE(c.sponsor,'') sponsor,COALESCE(c.budget_wei,'') budget_wei,COALESCE(c.valid_until,0) valid_until
 FROM chain_receipt_surplus z JOIN chain_transfer_event e ON e.id=z.event_id
 JOIN chain_observed_transaction x ON x.id=e.transaction_id
 LEFT JOIN chain_base_surplus_return r ON r.event_id=z.event_id
 LEFT JOIN base_payout p ON p.id=r.payout_id
 LEFT JOIN chain_base_surplus_attempt a ON a.payout_id=p.id
 LEFT JOIN chain_base_surplus_attempt c ON c.event_id=z.event_id AND c.previous_id=COALESCE(r.payout_id,0) AND c.payout_id IS NULL AND c.wallet_signature<>''
 WHERE x.network=? AND (r.event_id IS NULL OR r.asset_id=e.asset_id)
 AND ((e.asset_id=? AND e.event_kind=? AND e.instruction_index=0) OR (e.asset_id=? AND e.event_kind=? AND LOWER(e.mint)=? AND e.program_id=e.mint AND e.decimals=6))`

func baseSurplusArgs() []any {
	return []any{SurplusReview, chainsend.BaseConfirmed, chainassets.BaseSepolia, chainassets.BaseSepoliaETH, chainreceipt.EVMValue, baseusdc.AssetID, chainreceipt.EVMLog, strings.ToLower(baseusdc.SepoliaContract)}
}

func (s *Service) ListBaseSurplus(ctx context.Context, actor user.Actor, access BaseSurplusAccess, page int64) ([]BaseSurplus, bool, error) {
	if err := s.checkBaseSurplusAccess(actor, access); err != nil {
		return nil, false, err
	}
	if page < 1 || page > 1000000 {
		return nil, false, apperror.New(apperror.InvalidArgument, nil)
	}
	var rows []BaseSurplus
	err := s.store.conn.QueryRowsCtx(ctx, &rows, baseSurplusSQL+" AND e.asset_id=? AND e.source_owner=? ORDER BY z.event_id DESC LIMIT ? OFFSET ?", append(baseSurplusArgs(), access.assetID(), access.Wallet, PageSize+1, (page-1)*PageSize)...)
	if err != nil {
		return nil, false, err
	}
	more := len(rows) > PageSize
	if more {
		rows = rows[:PageSize]
	}
	for i := range rows {
		rows[i].ExecutionEnabled = rows[i].ReturnKind != "" && s.unappliedRefundEnabled(rows[i].Asset, rows[i].ReturnKind)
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

func readBaseSurplus(ctx context.Context, tx sqlx.Session, event int64, lock bool) (v BaseSurplus, err error) {
	origin, err := readSurplusSource(ctx, tx, event, lock)
	if err != nil {
		return v, err
	}
	if origin.Network != chainassets.BaseSepolia {
		return v, sql.ErrNoRows
	}
	q := baseSurplusSQL + " AND z.event_id=?"
	if lock {
		q += " FOR UPDATE"
	}
	err = tx.QueryRowCtx(ctx, &v, q, append(baseSurplusArgs(), event)...)
	return
}

func baseSurplusAttempt(ctx context.Context, tx sqlx.Session, v BaseSurplus, lock bool) (a model.ChainBaseSurplusAttempt, err error) {
	q := "SELECT * FROM chain_base_surplus_attempt WHERE event_id=? AND previous_id=?"
	if lock {
		q += " FOR UPDATE"
	}
	err = tx.QueryRowCtx(ctx, &a, q, v.Event, v.Previous)
	return
}

func (s *Service) QuoteBaseSurplus(ctx context.Context, chain *chainassets.Service, actor user.Actor, access BaseSurplusAccess, eventIdx string) (BaseSurplus, error) {
	var empty BaseSurplus
	if err := s.checkBaseSurplusAccess(actor, access); err != nil {
		return empty, err
	}
	event, err := s.Decode(TransferEventRealm, eventIdx)
	if err != nil {
		return empty, apperror.New(apperror.InvalidArgument, err)
	}
	v, err := readBaseSurplus(ctx, s.store.conn, event, false)
	if err != nil {
		return empty, appSurplusError(err)
	}
	if access.assetID() != v.Asset || access.Wallet != v.Wallet {
		return empty, apperror.New(apperror.NotFound, nil)
	}
	if v.State != SurplusReady || v.ValidUntil > time.Now().Unix() {
		return empty, apperror.New(apperror.Conflict, nil)
	}
	gross, err := baseSurplusAmount(v.PendingAtoms)
	if err != nil {
		return empty, err
	}
	q := v
	cost, err := chain.QuoteBaseSurplus(ctx, actor.UserID, v.Asset, v.Wallet, gross)
	if err != nil {
		return empty, apperror.New(apperror.ServiceUnavailable, err)
	}
	q.Sponsor, q.BudgetWei, q.ValidUntil = cost.Sponsor, cost.BudgetWei, cost.ValidUntil
	q.ETHUSD, q.USDCUSD = cost.ETHUSD, cost.USDCUSD
	if err = q.terms(); err != nil {
		return empty, err
	}
	var nonce [16]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return empty, err
	}
	q.QuoteIdx, q.EventIdx = hex.EncodeToString(nonce[:]), eventIdx
	if q.ReturnKind != "" {
		q.ExecutionEnabled = s.unappliedRefundEnabled(q.Asset, q.ReturnKind)
		if !q.ExecutionEnabled {
			return q, nil
		}
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		if _, e := s.users.CheckActorInSession(ctx, tx, actor); e != nil {
			return e
		}
		current, e := readBaseSurplus(ctx, tx, event, true)
		if e != nil {
			return e
		}
		now := time.Now().Unix()
		if current != v || q.ValidUntil <= now || access.Until <= now {
			return chainsend.ErrConflict
		}
		old, e := baseSurplusAttempt(ctx, tx, current, true)
		if errors.Is(e, sql.ErrNoRows) {
			_, e = tx.ExecCtx(ctx, `INSERT INTO chain_base_surplus_attempt(event_id,previous_id,user_id,quote_idx,sponsor,gross_atoms,prior_atoms,eth_usd,usdc_usd,budget_wei,valid_until)
    VALUES(?,?,?,?,?,?,?,?,?,?,?)`, event, v.Previous, actor.UserID, q.QuoteIdx, q.Sponsor, v.PendingAtoms, v.ChargedAtoms, q.ETHUSD, q.USDCUSD, q.BudgetWei, q.ValidUntil)
			return e
		}
		if e != nil {
			return e
		}
		if old.PayoutId.Valid || (old.WalletSignature != "" && old.ValidUntil > now) {
			return chainsend.ErrConflict
		}
		_, e = tx.ExecCtx(ctx, `UPDATE chain_base_surplus_attempt SET user_id=?,quote_idx=?,sponsor=?,gross_atoms=?,prior_atoms=?,eth_usd=?,usdc_usd=?,budget_wei=?,valid_until=?,wallet_signature='' WHERE id=?`, actor.UserID, q.QuoteIdx, q.Sponsor, v.PendingAtoms, v.ChargedAtoms, q.ETHUSD, q.USDCUSD, q.BudgetWei, q.ValidUntil, old.Id)
		return e
	})
	if err != nil {
		return empty, appSurplusError(err)
	}
	return q, nil
}

func (v *BaseSurplus) applyAttempt(a model.ChainBaseSurplusAttempt) error {
	if v.Event != a.EventId || v.Previous != a.PreviousId || v.PendingAtoms != a.GrossAtoms || v.ChargedAtoms != a.PriorAtoms {
		return chainsend.ErrConflict
	}
	v.ETHUSD, v.USDCUSD = a.EthUsd, a.UsdcUsd
	v.QuoteIdx, v.Sponsor, v.BudgetWei, v.ValidUntil = a.QuoteIdx, a.Sponsor, a.BudgetWei, a.ValidUntil
	return v.terms()
}

func (s *Service) AuthorizeBaseSurplus(ctx context.Context, actor user.Actor, eventIdx, quoteIdx, signature string) (BaseSurplus, error) {
	var v BaseSurplus
	if !s.localPaymentsEnabled {
		return v, apperror.New(apperror.ServiceUnavailable, nil)
	}
	event, err := s.Decode(TransferEventRealm, eventIdx)
	if err != nil || len(quoteIdx) != 32 || len(signature) != 132 {
		return v, apperror.New(apperror.InvalidArgument, err)
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		if _, e := s.users.CheckActorInSession(ctx, tx, actor); e != nil {
			return e
		}
		current, e := readBaseSurplus(ctx, tx, event, true)
		if e != nil {
			return e
		}
		if current.ReturnKind != "" {
			if !s.unappliedRefundEnabled(current.Asset, current.ReturnKind) {
				return apperror.New(apperror.ServiceUnavailable, nil)
			}
			current.ExecutionEnabled = true
		}
		if current.State != SurplusReady {
			return chainsend.ErrConflict
		}
		a, e := baseSurplusAttempt(ctx, tx, current, true)
		if e != nil {
			return e
		}
		if a.UserId != actor.UserID || a.QuoteIdx != quoteIdx {
			return sql.ErrNoRows
		}
		if a.PayoutId.Valid || a.ValidUntil <= time.Now().Unix() || a.WalletSignature != "" && a.WalletSignature != signature {
			return chainsend.ErrConflict
		}
		if e = current.applyAttempt(a); e != nil {
			return e
		}
		if !verifyBaseSurplus(current.Wallet, current.Message(), signature) {
			return apperror.New(apperror.PermissionDenied, nil)
		}
		current.EventIdx, current.State = eventIdx, SurplusAuthorized
		v = current
		if a.WalletSignature != "" {
			return nil
		}
		_, e = tx.ExecCtx(ctx, "UPDATE chain_base_surplus_attempt SET wallet_signature=? WHERE id=?", signature, a.Id)
		return e
	})
	return v, appSurplusError(err)
}
