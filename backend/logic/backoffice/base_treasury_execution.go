package backoffice

import (
	"context"
	"crypto/ecdsa"
	"database/sql"
	"math/big"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	bm "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	pm "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type BaseMoves struct{ s *Service }

func (s *Service) BaseMoves() *BaseMoves { return &BaseMoves{s} }

func (m *BaseMoves) Find(ctx context.Context, idx string) (TreasuryMove, error) {
	return m.s.findMove(ctx, idx, chainassets.BaseSepolia)
}

func (m *BaseMoves) sender(chain *chainassets.Service, from string) (*chainsend.Base, error) {
	conn := m.s.store.conn
	send, err := chainsend.NewBase(conn, from, chain, chainreceipt.NewBase(conn, m.s.tx, chain))
	if err != nil {
		return nil, err
	}
	return send.WithTreasuryMove(m), nil
}

// Signing requires both the reviewed budget and the operator ceiling. Persist
// the signed bytes and reserved nonce before any broadcast.
func (m *BaseMoves) Sign(ctx context.Context, chain *chainassets.Service, wallets []TreasuryAddress, idx string, key *ecdsa.PrivateKey, limit *big.Int) (TreasuryMove, error) {
	if !m.s.localPaymentsEnabled {
		return TreasuryMove{}, chainsend.ErrInvalidRequest
	}
	r, err := m.Find(ctx, idx)
	if err != nil || r.BasePayoutId.Valid {
		return r, err
	}
	cap, err := baseSurplusAmount(r.FeeWei)
	if err != nil || cap.Sign() <= 0 || limit == nil || cap.Cmp(limit) > 0 || r.State != MoveApproved || r.ReviewerId == 0 || r.ReviewerId == r.ApplicantId || !chainassets.IsBaseWithdrawalAsset(r.AssetId) {
		return r, chainsend.ErrInvalidRequest
	}
	if err = m.s.store.checkMoveRoute(ctx, r, wallets); err != nil {
		return r, err
	}
	n, err := baseSurplusAmount(r.AmountAtoms)
	if err != nil {
		return r, err
	}
	env, until, err := chain.BaseSurplusEnvelope(ctx, r.AssetId, r.Sender, r.Recipient, n, cap)
	if err != nil {
		return r, err
	}
	send, err := m.sender(chain, r.Sender)
	if err != nil {
		return r, err
	}
	transfer := chainsend.BaseTransfer{AssetID: r.AssetId, Recipient: r.Recipient, WeiAmount: r.AmountAtoms}
	if r.AssetId == baseusdc.AssetID {
		transfer.WeiAmount, transfer.TokenAtoms = "0", r.AmountAtoms
	}
	intent := chainsend.BaseWithdrawalSigning{BaseTransfer: transfer, Sender: r.Sender, Nonce: env.Nonce, GasLimit: env.Gas, MaxFeePerGas: decimal.NewFromBigInt(env.GasFeeCap, 0), PriorityFeePerGas: decimal.NewFromBigInt(env.GasTipCap, 0), ExpiresAt: until}
	err = m.s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		var locked TreasuryMove
		if e := tx.QueryRowCtx(ctx, &locked, "SELECT * FROM treasury_move WHERE id=? FOR UPDATE", r.Id); e != nil {
			return e
		}
		if locked.BasePayoutId.Valid {
			return nil
		}
		if locked != r {
			return chainsend.ErrConflict
		}
		if e := m.s.store.session(tx).checkMoveRoute(ctx, locked, wallets); e != nil {
			return e
		}
		id, hash, e := send.InsertTreasuryMove(ctx, tx, r.Id, intent, key)
		if e != nil {
			return e
		}
		_, e = tx.ExecCtx(ctx, "UPDATE treasury_move SET state=?,base_payout_id=?,payout_signature=? WHERE id=?", MoveSending, id, hash, r.Id)
		return e
	})
	if err != nil {
		return r, err
	}
	return m.Find(ctx, idx)
}

func (m *BaseMoves) Advance(ctx context.Context, chain *chainassets.Service, idx, hash string) (TreasuryMove, error) {
	r, err := m.Find(ctx, idx)
	if err != nil {
		return r, err
	}
	if !m.s.localPaymentsEnabled || hash == "" || r.PayoutSignature != hash || !r.BasePayoutId.Valid {
		return r, chainsend.ErrConflict
	}
	if r.State == MoveFailed || r.State == MoveDelivered {
		return r, nil
	}
	if r.State != MoveSending {
		return r, chainsend.ErrConflict
	}
	send, err := m.sender(chain, r.Sender)
	if err != nil {
		return r, err
	}
	if _, err = send.Step(ctx, chainsend.TreasuryMoveKey(r.Id)); err != nil {
		return r, err
	}
	return m.Find(ctx, idx)
}

func baseMoveMatches(r TreasuryMove, p *pm.BasePayout) bool {
	return r.Network == chainassets.BaseSepolia && r.BasePayoutId.Valid && r.BasePayoutId.Int64 == p.Id && r.PayoutSignature == p.TxHash && p.TxHash != "" &&
		p.RequestKey == chainsend.TreasuryMoveKey(r.Id) && r.Sender == p.Sender && r.Recipient == p.Recipient && r.AssetId == p.AssetId && r.AmountAtoms == basePayoutAtoms(p)
}

func (m *BaseMoves) ValidateBasePayout(ctx context.Context, p *pm.BasePayout) (string, error) {
	r, err := bm.NewTreasuryMoveModel(m.s.store.conn).FindOneByBasePayoutId(ctx, sql.NullInt64{Int64: p.Id, Valid: true})
	if err != nil {
		return "", err
	}
	if !m.s.localPaymentsEnabled || r.State != MoveSending || !baseMoveMatches(*r, p) {
		return "", chainsend.ErrConflict
	}
	return r.FeeWei, nil
}

func (m *BaseMoves) SettleBasePayout(ctx context.Context, p *pm.BasePayout, stored chainreceipt.Stored, failure *chainreceipt.BasePayoutFailure) error {
	facts := stored.Receipt.Transaction
	state, status, recovery := MoveDelivered, chainsend.BaseConfirmed, chainsend.RecoveryConfirmed
	var evidence any
	if failure != nil {
		facts = failure.Transaction()
		if failure.EvidenceJSON() == "" {
			return chainsend.ErrConflict
		}
		evidence = failure.EvidenceJSON()
		state, status, recovery = MoveFailed, chainsend.BaseFailed, chainsend.RecoveryFailed
	}
	fee, err := baseSurplusAmount(facts.FeeAtoms)
	if err != nil || fee.Sign() <= 0 || facts.Network != chainassets.BaseSepolia || facts.Signature != p.TxHash || facts.FeePayer != p.Sender {
		return chainsend.ErrConflict
	}
	return m.s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		var r TreasuryMove
		if e := tx.QueryRowCtx(ctx, &r, "SELECT * FROM treasury_move WHERE base_payout_id=? FOR UPDATE", p.Id); e != nil {
			return e
		}
		if !baseMoveMatches(r, p) {
			return chainsend.ErrConflict
		}
		if r.State == state && r.ActualFeeWei == facts.FeeAtoms {
			return nil
		}
		if r.State != MoveSending {
			return chainsend.ErrConflict
		}
		var ix any
		if failure == nil {
			var e error
			ix, e = verifiedBaseDelivery(ctx, tx, p, facts, stored.Receipt.Event.Instruction)
			if e != nil {
				return e
			}
		}
		if e := finishBasePayout(ctx, tx, p, status, recovery, ix); e != nil {
			return e
		}
		// Record the complete network cost, even if the L1 rate moved at inclusion.
		// No customer allocation exists on an internal transfer.
		_, e := tx.ExecCtx(ctx, `UPDATE treasury_move SET state=?,active_sender=NULL,actual_fee_wei=?,failure_evidence=?,finished_at=UTC_TIMESTAMP(6) WHERE id=?`, state, facts.FeeAtoms, evidence, r.Id)
		return e
	})
}
