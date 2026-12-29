package backoffice

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/hex"
	"errors"
	"strconv"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	bm "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	pm "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type TONMoves struct{ s *Service }

func (s *Service) TONMoves() *TONMoves { return &TONMoves{s} }
func (m *TONMoves) Find(ctx context.Context, idx string) (TreasuryMove, error) {
	return m.s.findMove(ctx, idx, chainassets.TONTestnet)
}

// Internal transfers use the configured testnet simulator and operation
// ceilings. They have no USD conversion and never create merchant obligations.
func (s *Service) tonMovePlan(ctx context.Context, r *TreasuryMove, node chainassets.TONMoveEstimator) (chainassets.TONMovePlan, error) {
	var empty chainassets.TONMovePlan
	atoms, err := strconv.ParseInt(r.AmountAtoms, 10, 64)
	if err != nil || atoms <= 0 || !chainassets.IsTONWithdrawalAsset(r.AssetId) {
		return empty, apperror.New(apperror.InvalidArgument, err)
	}
	cfg := s.tonSettlementPreview
	cfg.Treasury = r.Sender
	cap := &cfg.FeeBudgetNano
	token := r.AssetId == chainassets.TONDepositTestUSDT
	if token {
		cap = &cfg.JettonFeeBudgetNano
	}
	if *cap <= 0 {
		return empty, apperror.New(apperror.ServiceUnavailable, errors.New("TON treasury fee budget not configured"))
	}
	if r.FeeCapNano > 0 {
		if r.FeeCapNano > *cap {
			return empty, apperror.New(apperror.Conflict, chainassets.ErrTONWithdrawalFeeBudget)
		}
		*cap = r.FeeCapNano
	}
	plan, err := node.EstimateTONMove(ctx, cfg, r.AssetId, r.Recipient, atoms)
	if errors.Is(err, chainassets.ErrTONWithdrawalFeeBudget) && r.FeeCapNano > 0 {
		return empty, apperror.New(apperror.Conflict, err)
	}
	if err != nil {
		return empty, err
	}
	var fee, gain, funding int64
	if token {
		q := plan.Jetton
		fee, funding = q.NetworkFee.Shift(tonScale).IntPart(), q.AccountFunding.Shift(tonScale).IntPart()
	} else {
		q := plan.Native
		fee, gain = q.PlatformFee.Shift(tonScale).IntPart(), q.EstimatedGain.Shift(tonScale).IntPart()
	}
	if r.FeeCapNano != 0 {
		if funding > 0 && r.EstimatedFundingNano == 0 {
			return empty, apperror.New(apperror.Conflict, errors.New("new Jetton account funding required"))
		}
	} else {
		r.FeeCapNano, r.EstimatedFeeNano, r.EstimatedGainNano, r.EstimatedFundingNano = *cap, fee, gain, funding
	}
	return plan, nil
}

type TONMoveNode interface {
	chainsend.Broadcaster
	chainreceipt.TONSource
	chainassets.TONMoveEstimator
}

func (m *TONMoves) executor(node TONMoveNode, w chainsend.Wallet) (*chainsend.TON, error) {
	s, err := chainsend.NewTON(chainsend.NewStore(m.s.store.conn, m.s.tx), w, nil, node)
	if err != nil {
		return nil, err
	}
	s.WithTreasuryMove(m)
	return s, nil
}

func (m *TONMoves) Sign(ctx context.Context, node TONMoveNode, wallets []TreasuryAddress, idx string, key ed25519.PrivateKey, limit int64) (TreasuryMove, error) {
	if !m.s.localPaymentsEnabled || len(key) != ed25519.PrivateKeySize {
		return TreasuryMove{}, chainsend.ErrInvalidRequest
	}
	r, err := m.Find(ctx, idx)
	if err != nil || r.TonIntentId.Valid {
		return r, err
	}
	if r.State != MoveApproved || r.ReviewerId == 0 || r.ReviewerId == r.ApplicantId || r.FeeCapNano <= 0 || r.FeeCapNano > limit {
		return r, chainsend.ErrInvalidRequest
	}
	if err = m.s.store.checkMoveRoute(ctx, r, wallets); err != nil {
		return r, err
	}
	plan, err := m.s.tonMovePlan(ctx, &r, node)
	if err != nil {
		return r, err
	}
	w := chainsend.Wallet{PublicKey: key.Public().(ed25519.PublicKey), SubwalletID: plan.Native.Subwallet}
	if r.AssetId == chainassets.TONDepositTestUSDT {
		w.SubwalletID, w.JettonMaster = plan.Jetton.Subwallet, chainassets.TONDepositTestMaster
	}
	send, err := m.executor(node, w)
	if err != nil {
		return r, err
	}
	err = m.s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		var locked TreasuryMove
		if e := tx.QueryRowCtx(ctx, &locked, "SELECT * FROM treasury_move WHERE id=? FOR UPDATE", r.Id); e != nil {
			return e
		}
		if locked.TonIntentId.Valid {
			return nil
		}
		if locked != r {
			return chainsend.ErrConflict
		}
		if e := m.s.store.session(tx).checkMoveRoute(ctx, locked, wallets); e != nil {
			return e
		}
		id, hash, e := send.InsertTreasuryMove(ctx, tx, r.Id, plan, key)
		if e != nil {
			return e
		}
		_, e = tx.ExecCtx(ctx, "UPDATE treasury_move SET state=?,ton_intent_id=?,payout_signature=? WHERE id=?", MoveSending, id, hash, r.Id)
		return e
	})
	if err != nil {
		return r, err
	}
	return m.Find(ctx, idx)
}

func (m *TONMoves) Advance(ctx context.Context, node TONMoveNode, idx, hash string) (TreasuryMove, error) {
	r, err := m.Find(ctx, idx)
	if err != nil {
		return r, err
	}
	if !m.s.localPaymentsEnabled || hash == "" || r.PayoutSignature != hash || !r.TonIntentId.Valid {
		return r, chainsend.ErrConflict
	}
	if r.State == MoveDelivered || r.State == MoveFailed {
		return r, nil
	}
	p, err := pm.NewChainSendIntentModel(m.s.store.conn).FindOne(ctx, r.TonIntentId.Int64)
	if err != nil {
		return r, err
	}
	if r.State != MoveSending || !tonMoveMatches(r, p) {
		return r, chainsend.ErrConflict
	}
	pub, e := hex.DecodeString(p.PublicKey)
	if e != nil {
		return r, e
	}
	w := chainsend.Wallet{PublicKey: pub, SubwalletID: uint32(p.SubwalletId)}
	if p.AssetId == chainassets.TONDepositTestUSDT {
		w.JettonMaster = chainassets.TONDepositTestMaster
	}
	send, err := m.executor(node, w)
	if err != nil {
		return r, err
	}
	receipts := chainreceipt.NewTON(m.s.store.conn, m.s.tx, node)
	if _, err = send.Step(ctx, p.RequestKey, receipts); err != nil && !errors.Is(err, chainsend.ErrTONWithdrawalFailed) {
		return r, err
	}
	return m.Find(ctx, idx)
}

func tonMoveMatches(r TreasuryMove, p *pm.ChainSendIntent) bool {
	return r.Network == chainassets.TONTestnet && r.Network == p.Network && r.TonIntentId.Valid && r.TonIntentId.Int64 == p.Id &&
		p.RequestKey == chainsend.TreasuryMoveKey(r.Id) && p.BodyHash != "" && r.PayoutSignature == p.BodyHash &&
		r.Sender == p.Sender && r.Recipient == p.Recipient && r.AssetId == p.AssetId && r.AmountAtoms == p.AmountAtoms
}

func (m *TONMoves) ValidateTONMove(ctx context.Context, p *pm.ChainSendIntent, node chainassets.TONMoveEstimator) error {
	r, err := bm.NewTreasuryMoveModel(m.s.store.conn).FindOneByTonIntentId(ctx, sql.NullInt64{Int64: p.Id, Valid: true})
	if err != nil {
		return err
	}
	if !m.s.localPaymentsEnabled || !tonMoveMatches(*r, p) {
		return chainsend.ErrConflict
	}
	if r.State == MoveDelivered && p.RecoveryState == chainsend.RecoveryConfirmed {
		return nil
	}
	if r.State != MoveSending {
		return chainsend.ErrConflict
	}
	if node == nil {
		return nil
	}
	plan, err := m.s.tonMovePlan(ctx, r, node)
	if err != nil {
		return err
	}
	seq, sub := plan.Native.Seqno, plan.Native.Subwallet
	if r.AssetId == chainassets.TONDepositTestUSDT {
		seq, sub = plan.Jetton.Seqno, plan.Jetton.Subwallet
	}
	if int64(seq) != p.Seqno || int64(sub) != p.SubwalletId {
		return chainsend.ErrConflict
	}
	return nil
}

func (m *TONMoves) SettleTONMove(ctx context.Context, p *pm.ChainSendIntent, c chainreceipt.TONNativeWithdrawalCost) error {
	cost, err := nativeTONCost(p, c)
	if err != nil {
		return err
	}
	return m.record(ctx, p, cost)
}

func (m *TONMoves) SettleTONUSDTMove(ctx context.Context, p *pm.ChainSendIntent, c chainreceipt.TONJettonWithdrawalCost) error {
	cost, err := jettonTONCost(p, c)
	if err != nil {
		return err
	}
	return m.record(ctx, p, cost)
}

func (m *TONMoves) FailTONMove(ctx context.Context, p *pm.ChainSendIntent, f *chainreceipt.TONWithdrawalFailure) error {
	cost, err := failedTONCost(p, f)
	if err != nil {
		return err
	}
	return m.record(ctx, p, cost)
}

func (m *TONMoves) record(ctx context.Context, p *pm.ChainSendIntent, c tonSettlementCost) error {
	if c.receipt == "" || c.fee < 0 || c.storage < 0 {
		return chainsend.ErrConflict
	}
	state, recovery := MoveDelivered, chainsend.RecoveryConfirmed
	var evidence any
	if c.failure != nil {
		state, recovery = MoveFailed, chainsend.RecoveryFailed
		evidence = c.failure.EvidenceJSON()
	}
	return m.s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		var r TreasuryMove
		if err := tx.QueryRowCtx(ctx, &r, "SELECT * FROM treasury_move WHERE ton_intent_id=? FOR UPDATE", p.Id); err != nil {
			return err
		}
		if !tonMoveMatches(r, p) {
			return chainsend.ErrConflict
		}
		if r.State == state && r.ActualFeeNano.Valid && r.ActualFeeNano.Int64 == c.fee && r.StorageNano == c.storage && r.ActualGainNano == c.gain && r.FundedNano == c.funding {
			return nil
		}
		if r.State != MoveSending {
			return chainsend.ErrConflict
		}
		if c.failure == nil {
			var delivered bool
			if err := tx.QueryRowCtx(ctx, &delivered, `SELECT EXISTS(SELECT 1 FROM chain_observed_transaction x JOIN chain_transfer_event e ON e.transaction_id=x.id
 WHERE x.network=? AND x.signature=? AND e.asset_id=? AND e.source_owner=? AND e.recipient_owner=? AND e.amount_atoms=?)`, p.Network, c.receipt, p.AssetId, p.Sender, p.Recipient, p.AmountAtoms); err != nil {
				return err
			}
			if !delivered {
				return chainsend.ErrConflict
			}
		}
		if err := finishTONIntent(ctx, tx, p, recovery, c.receipt); err != nil {
			return err
		}
		_, err := tx.ExecCtx(ctx, `UPDATE treasury_move SET state=?,active_sender=NULL,actual_fee_nano=?,actual_gain_nano=?,storage_nano=?,funded_nano=?,jetton_evidence=NULLIF(?,''),failure_evidence=?,finished_at=UTC_TIMESTAMP(6) WHERE id=?`, state, c.fee, c.gain, c.storage, c.funding, c.jettonEvidence, evidence, r.Id)
		return err
	})
}
