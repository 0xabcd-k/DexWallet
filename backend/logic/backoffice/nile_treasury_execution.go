package backoffice

import (
	"context"
	"crypto/ecdsa"
	"database/sql"
	"strconv"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	bm "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	pm "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type NileMoves struct{ s *Service }

func (s *Service) NileMoves() *NileMoves { return &NileMoves{s} }

func (m *NileMoves) Find(ctx context.Context, idx string) (TreasuryMove, error) {
	return m.s.findMove(ctx, idx, chainassets.TRONNile)
}

func (m *NileMoves) sender(chain *chainassets.Service, from string) (*chainsend.TRON, error) {
	conn := m.s.store.conn
	send, err := chainsend.NewTRON(conn, from, chain, chainreceipt.NewTRON(conn, m.s.tx, chain))
	if err != nil {
		return nil, err
	}
	return send.WithTreasuryMove(m), nil
}

// Signing requires both the reviewed budget and the operator ceiling. Persist
// the signed bytes and transaction ID before any broadcast.
func (m *NileMoves) Sign(ctx context.Context, chain *chainassets.Service, wallets []TreasuryAddress, idx string, key *ecdsa.PrivateKey, limit int64) (TreasuryMove, error) {
	if !m.s.localPaymentsEnabled {
		return TreasuryMove{}, chainsend.ErrInvalidRequest
	}
	r, err := m.Find(ctx, idx)
	if err != nil || r.TronPayoutId.Valid {
		return r, err
	}
	if r.FeeCapSun <= 0 || r.FeeCapSun > limit || r.State != MoveApproved || r.ReviewerId == 0 || r.ReviewerId == r.ApplicantId || !chainassets.IsNileWithdrawalAsset(r.AssetId) {
		return r, chainsend.ErrInvalidRequest
	}
	if err = m.s.store.checkMoveRoute(ctx, r, wallets); err != nil {
		return r, err
	}
	var plan chainassets.NileTransferPlan
	budget := decimal.NewFromInt(r.FeeCapSun)
	if r.AssetId == chainassets.NileWithdrawalUSDT {
		if r.EnergyLimitSun <= 0 || r.EnergyLimitSun > m.s.nileTreasuryUSDTEnergyLimitSun {
			return r, chainsend.ErrInvalidRequest
		}
		plan, err = chain.CheckNileUSDTTransfer(ctx, r.Sender, r.Recipient, r.AmountAtoms, budget, r.EnergyLimitSun, r.FirstReceiptFeeSun > 0)
	} else {
		sun, e := strconv.ParseInt(r.AmountAtoms, 10, 64)
		if e != nil {
			return r, e
		}
		plan, err = chain.CheckNileTRXTransfer(ctx, r.Sender, r.Recipient, sun, budget, r.ActivationFeeSun, r.FirstReceiptFeeSun > 0)
	}
	if err != nil {
		return r, err
	}
	send, err := m.sender(chain, r.Sender)
	if err != nil {
		return r, err
	}
	err = m.s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		var locked TreasuryMove
		if e := tx.QueryRowCtx(ctx, &locked, "SELECT * FROM treasury_move WHERE id=? FOR UPDATE", r.Id); e != nil {
			return e
		}
		if locked.TronPayoutId.Valid {
			return nil
		}
		if locked != r {
			return chainsend.ErrConflict
		}
		if e := m.s.store.session(tx).checkMoveRoute(ctx, locked, wallets); e != nil {
			return e
		}
		id, hash, e := send.InsertTreasuryMove(ctx, tx, r.Id, plan.Transfer, plan.ExpiresAt, key)
		if e != nil {
			return e
		}
		_, e = tx.ExecCtx(ctx, "UPDATE treasury_move SET state=?,tron_payout_id=?,payout_signature=? WHERE id=?", MoveSending, id, hash, r.Id)
		return e
	})
	if err != nil {
		return r, err
	}
	return m.Find(ctx, idx)
}

func (m *NileMoves) Advance(ctx context.Context, chain *chainassets.Service, idx, hash string) (TreasuryMove, error) {
	r, err := m.Find(ctx, idx)
	if err != nil {
		return r, err
	}
	if !m.s.localPaymentsEnabled || hash == "" || r.PayoutSignature != hash || !r.TronPayoutId.Valid {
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

func nileMoveMatches(r TreasuryMove, p *pm.TronPayout) bool {
	if r.Network != chainassets.TRONNile || p.Network != r.Network || !r.TronPayoutId.Valid || r.TronPayoutId.Int64 != p.Id || r.PayoutSignature != p.TxId || p.TxId == "" ||
		p.RequestKey != chainsend.TreasuryMoveKey(r.Id) || r.Sender != p.Sender || r.Recipient != p.Recipient || r.AssetId != p.AssetId || r.EnergyLimitSun != p.FeeLimitSun {
		return false
	}
	if p.AssetId == chainassets.NileWithdrawalUSDT {
		return p.Sun == 0 && p.TokenContract == chainassets.NileDepositUSDTContract && p.TokenAtoms == r.AmountAtoms && p.FeeLimitSun > 0 && p.FeeLimitSun < r.FeeCapSun
	}
	return p.AssetId == chainassets.TRONNileTRX && p.TokenContract == "" && p.TokenAtoms == "" && p.Sun > 0 && strconv.FormatInt(p.Sun, 10) == r.AmountAtoms
}

func (m *NileMoves) ValidateTRONPayout(ctx context.Context, p *pm.TronPayout) (chainassets.NileTreasuryCost, error) {
	r, err := bm.NewTreasuryMoveModel(m.s.store.conn).FindOneByTronPayoutId(ctx, sql.NullInt64{Int64: p.Id, Valid: true})
	if err != nil {
		return chainassets.NileTreasuryCost{}, err
	}
	if !m.s.localPaymentsEnabled || r.State != MoveSending || !nileMoveMatches(*r, p) {
		return chainassets.NileTreasuryCost{}, chainsend.ErrConflict
	}
	return chainassets.NileTreasuryCost{BudgetSun: r.FeeCapSun, ExtraSun: r.FirstReceiptFeeSun, ActivationSun: r.ActivationFeeSun}, nil
}

func (m *NileMoves) SettleTRONPayout(ctx context.Context, p *pm.TronPayout, stored chainreceipt.Stored, failure *chainreceipt.TRONPayoutFailure) error {
	fee, ix, err := verifyNilePayout(p, stored, failure)
	if err != nil {
		return err
	}
	state, status, recovery := MoveDelivered, chainsend.TRONConfirmed, chainsend.RecoveryConfirmed
	var evidence any
	if failure != nil {
		if failure.EvidenceJSON() == "" {
			return chainsend.ErrConflict
		}
		evidence = failure.EvidenceJSON()
		state, status, recovery = MoveFailed, chainsend.TRONFailed, chainsend.RecoveryFailed
	}
	return m.s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		var r TreasuryMove
		if e := tx.QueryRowCtx(ctx, &r, "SELECT * FROM treasury_move WHERE tron_payout_id=? FOR UPDATE", p.Id); e != nil {
			return e
		}
		if !nileMoveMatches(r, p) {
			return chainsend.ErrConflict
		}
		if r.State == state && r.ActualFeeSun.Valid && r.ActualFeeSun.Int64 == fee {
			return nil
		}
		if r.State != MoveSending {
			return chainsend.ErrConflict
		}
		if failure == nil {
			var delivered bool
			event := stored.Receipt.Event
			if e := tx.QueryRowCtx(ctx, &delivered, `SELECT EXISTS(SELECT 1 FROM chain_observed_transaction x JOIN chain_transfer_event e ON e.transaction_id=x.id
 WHERE x.network=? AND x.signature=? AND x.fee_payer=? AND x.fee_atoms=? AND e.event_kind=? AND e.instruction_index=? AND e.asset_id=? AND e.source_owner=? AND e.recipient_owner=? AND e.amount_atoms=?)`, p.Network, p.TxId, p.Sender, stored.Receipt.Transaction.FeeAtoms, event.Kind, event.Instruction, p.AssetId, p.Sender, p.Recipient, r.AmountAtoms); e != nil {
				return e
			}
			if !delivered {
				return chainsend.ErrConflict
			}
		}
		if e := finishNilePayout(ctx, tx, p, status, recovery, ix); e != nil {
			return e
		}
		_, e := tx.ExecCtx(ctx, `UPDATE treasury_move SET state=?,active_sender=NULL,actual_fee_sun=?,failure_evidence=?,finished_at=UTC_TIMESTAMP(6) WHERE id=?`, state, fee, evidence, r.Id)
		return e
	})
}
