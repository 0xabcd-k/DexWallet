package backoffice

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/paymentreview"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	actionMatchReceipt    = "match_receipt"
	actionAllocateReceipt = "allocate_receipt"
)

type ReceiptMatch struct {
	EventIdx, RequestIdx, Signature, Reason string
	Revision                                int64
}

// MatchReceipt can only repeat the listener's exact attribution. The request
// ID is a precondition, never a way to select a different beneficiary.
func (s *Service) MatchReceipt(ctx context.Context, actor Actor, in ReceiptMatch) error {
	return s.applyReceipt(ctx, actor, in, actionMatchReceipt)
}

func (s *Service) AllocateReceipt(ctx context.Context, actor Actor, in ReceiptMatch) error {
	return s.applyReceipt(ctx, actor, in, actionAllocateReceipt)
}

func (s *Service) applyReceipt(ctx context.Context, actor Actor, in ReceiptMatch, action string) error {
	allocate := action == actionAllocateReceipt
	if actor.Realm != Admin {
		return apperror.New(apperror.PermissionDenied, nil)
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if !reasonOK(in.Reason) || in.Revision < 0 || in.Signature == "" || len(in.Signature) > 88 {
		return apperror.New(apperror.InvalidArgument, nil)
	}
	event, err := s.Decode(TransferEventRealm, in.EventIdx)
	if err != nil {
		return apperror.New(apperror.InvalidArgument, err)
	}
	request, err := s.Decode(ReceiveRequestRealm, in.RequestIdx)
	if err != nil {
		return apperror.New(apperror.InvalidArgument, err)
	}
	target := &Account{Id: event}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		if _, e := s.check(ctx, m, actor, true, true); e != nil {
			return e
		}
		// The listener updates the request before InnoDB checks the event
		// foreign key. Use the same lock order when both see an open pair.
		var original struct {
			Address int64         `db:"address_id"`
			Bound   sql.NullInt64 `db:"matched_event_id"`
		}
		e := tx.QueryRowCtx(ctx, &original, `SELECT address_id,matched_event_id FROM chain_receive_request WHERE id=? FOR UPDATE`, request)
		if errors.Is(e, sql.ErrNoRows) {
			return apperror.New(apperror.Conflict, chainreceipt.ErrReceiveConflict)
		}
		if e != nil {
			return e
		}
		if original.Bound.Valid && original.Bound.Int64 != event {
			return apperror.New(apperror.Conflict, chainreceipt.ErrReceiveConflict)
		}

		var row struct {
			Network   string        `db:"network"`
			Signature string        `db:"signature"`
			Kind      string        `db:"event_kind"`
			Position  int           `db:"instruction_index"`
			Address   int64         `db:"address_id"`
			Bound     sql.NullInt64 `db:"bound_id"`
			Split     bool          `db:"is_split"`
		}
		e = tx.QueryRowCtx(ctx, &row, `SELECT x.network,x.signature,e.event_kind,e.instruction_index,a.id address_id,c.id bound_id,z.event_id IS NOT NULL is_split`+
			chainreceipt.CollectionSources+` AND e.id=? AND src.id IS NULL FOR UPDATE`, event)
		if errors.Is(e, sql.ErrNoRows) {
			return apperror.New(apperror.Conflict, chainreceipt.ErrReceiveConflict)
		}
		if e != nil {
			return e
		}
		if row.Signature != in.Signature || row.Address != original.Address {
			return apperror.New(apperror.Conflict, chainreceipt.ErrReceiveConflict)
		}
		if row.Bound.Valid {
			if row.Bound.Int64 == request && row.Split == allocate {
				return nil
			}
			return apperror.New(apperror.Conflict, chainreceipt.ErrReceiveConflict)
		}
		var revision int64
		e = tx.QueryRowCtx(ctx, &revision, `SELECT revision FROM merchant_sol_evidence_review
            WHERE attempt_kind=? AND source_id=? AND signature=? ORDER BY revision DESC LIMIT 1 FOR UPDATE`, paymentreview.Receipt, event, in.Signature)
		if e != nil && !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		if revision != in.Revision {
			return apperror.New(apperror.Conflict, paymentreview.ErrRevision)
		}
		pos := chainreceipt.EventKey{Network: row.Network, Signature: row.Signature, Kind: row.Kind, Index: row.Position}
		var matched chainreceipt.ReceiveRequest
		if allocate {
			matched, e = chainreceipt.AllocateMerchantExcess(ctx, tx, pos, request)
		} else {
			matched, e = chainreceipt.NewAttribution(sqlx.NewSqlConnFromSession(tx), nil).MatchExpected(ctx, pos, request)
		}
		switch {
		case errors.Is(e, chainreceipt.ErrNoReceiveRequest), errors.Is(e, chainreceipt.ErrReceiveConflict),
			errors.Is(e, chainreceipt.ErrReceiveMismatch), errors.Is(e, chainreceipt.ErrReceiveWindow),
			errors.Is(e, chainreceipt.ErrInvalidRequest), errors.Is(e, chainreceipt.ErrInvalidEvidence):
			return apperror.New(apperror.Conflict, e)
		case e != nil:
			return e
		}
		before := fmt.Sprintf("pending %s %s %d v%d", row.Signature, row.Kind, row.Position, revision)
		after := fmt.Sprintf("attributed %s %s %s", in.RequestIdx, matched.AssetID, matched.Atoms)
		if allocate {
			after += " pending " + matched.ExcessAtoms
		}
		return s.audit(ctx, m, actor, action, TransferEventRealm, target, before, after, in.Reason, ResultSuccess)
	})
	if err != nil {
		return s.failure(ctx, actor, action, TransferEventRealm, target, in.Reason, err)
	}
	return nil
}
