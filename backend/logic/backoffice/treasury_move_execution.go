package backoffice

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"errors"
	"math"
	"strconv"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	bm "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	pm "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	"github.com/mr-tron/base58"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type SolMoves struct{ s *Service }

func (s *Service) SolMoves() *SolMoves { return &SolMoves{s} }

func (m *SolMoves) Find(ctx context.Context, idx string) (TreasuryMove, error) {
	return m.s.findMove(ctx, idx, chainassets.SolanaDevnet)
}

func (s *Service) findMove(ctx context.Context, idx, network string) (TreasuryMove, error) {
	id, err := s.Decode(TreasuryMoveRealm, idx)
	if err != nil {
		return TreasuryMove{}, err
	}
	r, err := bm.NewTreasuryMoveModel(s.store.conn).FindOne(ctx, id)
	if err != nil {
		return TreasuryMove{}, err
	}
	if r.Network != network {
		return TreasuryMove{}, chainsend.ErrInvalidRequest
	}
	return *r, nil
}

func (m *SolMoves) sender(chain *chainassets.Service, sender string) (*chainsend.Solana, error) {
	conn := m.s.store.conn
	send, err := chainsend.NewSolana(conn, sender, chain, chainreceipt.New(conn, m.s.tx, chain))
	if err != nil {
		return nil, err
	}
	return send.WithTreasuryMove(m), nil
}

// Only the isolated Devnet tool obtains a signing key. No executable message
// leaves this transaction before the request, signature and payout are bound.
func (m *SolMoves) Sign(ctx context.Context, chain *chainassets.Service, wallets []TreasuryAddress, idx string, key ed25519.PrivateKey, maxGas, maxFunding int64) (TreasuryMove, error) {
	if !m.s.localPaymentsEnabled {
		return TreasuryMove{}, chainsend.ErrSolanaIntent
	}
	r, err := m.Find(ctx, idx)
	if err != nil {
		return r, err
	}
	if len(key) != ed25519.PrivateKeySize || !key.Equal(ed25519.NewKeyFromSeed(key.Seed())) || base58.Encode(key.Public().(ed25519.PublicKey)) != r.Sender {
		return r, errors.New("original Devnet source wallet required")
	}
	if r.PayoutId.Valid {
		return r, nil
	}
	if r.State != MoveApproved || r.ReviewerId == 0 || r.ApplicantId == r.ReviewerId || r.FeeLamports > maxGas || r.FundingLamports > maxFunding {
		return r, chainsend.ErrSolanaIntent
	}
	if err = m.s.store.checkMoveRoute(ctx, r, wallets); err != nil {
		return r, err
	}
	plan, err := chain.SolReturnTransfer(ctx, r.AssetId, r.Sender, r.Recipient, r.AmountAtoms)
	if err != nil {
		return r, err
	}
	if plan.Fee != r.FeeLamports || plan.Funding != r.FundingLamports {
		return r, errors.New("Devnet costs changed, withdraw and reapply")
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
		if locked.PayoutId.Valid {
			return nil
		}
		// Includes the reviewed amounts, source, target, applicant and reviewer.
		if locked != r {
			return chainsend.ErrSolanaIntent
		}
		if e := m.s.store.session(tx).checkMoveRoute(ctx, locked, wallets); e != nil {
			return e
		}
		sig := base58.Encode(ed25519.Sign(key, plan.Message))
		id, e := send.InsertTreasuryMove(ctx, tx, r.Id, r.AssetId, r.Recipient, r.AmountAtoms, plan, sig)
		if e != nil {
			return e
		}
		_, e = tx.ExecCtx(ctx, "UPDATE treasury_move SET state=?,payout_id=?,payout_signature=? WHERE id=?", MoveSending, id, sig, r.Id)
		return e
	})
	if err != nil {
		return r, err
	}
	return m.Find(ctx, idx)
}

// Advance follows only the signature selected by the caller. Step verifies
// the wire and looks up history before attempting a same-message broadcast.
func (m *SolMoves) Advance(ctx context.Context, chain *chainassets.Service, idx, sig string) (TreasuryMove, error) {
	r, err := m.Find(ctx, idx)
	if err != nil {
		return r, err
	}
	if !m.s.localPaymentsEnabled || sig == "" || sig != r.PayoutSignature || !r.PayoutId.Valid {
		return r, chainsend.ErrSolanaIntent
	}
	if r.State == MoveDelivered || r.State == MoveFailed {
		return r, nil
	}
	if r.State != MoveSending {
		return r, chainsend.ErrSolanaIntent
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

func moveMatches(r TreasuryMove, p *pm.SolanaPayout) bool {
	if r.Network != chainassets.SolanaDevnet || !r.PayoutId.Valid || r.PayoutId.Int64 != p.Id || r.PayoutSignature != p.Signature || p.Signature == "" ||
		chainsend.TreasuryMoveKey(r.Id) != p.RequestKey || r.Sender != p.Sender || r.Recipient != p.Recipient || r.AssetId != p.AssetId || r.AmountAtoms != payoutAtoms(p) {
		return false
	}
	if r.AssetId == chainassets.SolanaDevnetSOL {
		return p.Mint == "" && p.TokenAtoms == "" && p.CreateAta == 0
	}
	mint, ok := chainassets.SolanaTokenMint(r.AssetId)
	return ok && p.Mint == mint && p.Lamports == "0" && (p.CreateAta == 0 || p.CreateAta == 1)
}

func (m *SolMoves) ValidatePayout(ctx context.Context, p *pm.SolanaPayout) error {
	r, err := bm.NewTreasuryMoveModel(m.s.store.conn).FindOneByPayoutId(ctx, sql.NullInt64{Valid: true, Int64: p.Id})
	if err != nil {
		return err
	}
	if !m.s.localPaymentsEnabled || r.State != MoveSending || !moveMatches(*r, p) {
		return chainsend.ErrSolanaIntent
	}
	return nil
}

func (m *SolMoves) SettlePayout(ctx context.Context, p *pm.SolanaPayout, proof chainreceipt.Receipt) error {
	t, e := proof.Transaction, proof.Event
	fee, err := strconv.ParseInt(t.FeeAtoms, 10, 64)
	if err != nil || t.Network != chainassets.SolanaDevnet || t.Signature != p.Signature || t.FeePayer != p.Sender || e.Kind != chainreceipt.SolanaInstruction ||
		e.Instruction != int(p.CreateAta) || e.SourceOwner != p.Sender || e.RecipientOwner != p.Recipient || e.AssetID != p.AssetId || e.Mint != p.Mint || e.Atoms != payoutAtoms(p) {
		return chainsend.ErrSolanaIntent
	}
	return m.finish(ctx, p, fee, "")
}

func (m *SolMoves) FailPayout(ctx context.Context, p *pm.SolanaPayout, proof *chainreceipt.SolanaPayoutFailure) error {
	f := proof.Facts()
	if f.Fee > math.MaxInt64 || f.Signature != p.Signature || f.Sender != p.Sender || f.Recipient != p.Recipient || f.AssetID != p.AssetId ||
		f.Atoms != payoutAtoms(p) || f.Blockhash != p.Blockhash || proof.EvidenceJSON() == "" || p.AtaFundingLamports != 0 {
		return chainsend.ErrSolanaIntent
	}
	return m.finish(ctx, p, int64(f.Fee), proof.EvidenceJSON())
}

// Persist actual network costs independently of any future allocation. A
// provider acknowledgement or an expired blockhash alone never frees a source.
func (m *SolMoves) finish(ctx context.Context, p *pm.SolanaPayout, fee int64, failure string) error {
	if fee <= 0 || p.AtaFundingLamports < 0 || (p.AtaFundingLamports > 0 && p.CreateAta != 1) {
		return chainsend.ErrSolanaIntent
	}
	state, sendState, recovery := MoveDelivered, chainsend.SolanaConfirmed, chainsend.RecoveryConfirmed
	if failure != "" {
		state, sendState, recovery = MoveFailed, chainsend.SolanaFailed, chainsend.RecoveryFailed
	}
	return m.s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		var r TreasuryMove
		if err := tx.QueryRowCtx(ctx, &r, "SELECT * FROM treasury_move WHERE payout_id=? FOR UPDATE", p.Id); err != nil {
			return err
		}
		if !moveMatches(r, p) {
			return chainsend.ErrSolanaIntent
		}
		if r.State == state && r.ActualFeeLamports == fee && r.FundedLamports == p.AtaFundingLamports {
			return nil
		}
		if r.State != MoveSending {
			return chainsend.ErrSolanaIntent
		}
		if state == MoveDelivered {
			var eventID int64
			if err := tx.QueryRowCtx(ctx, &eventID, `SELECT e.id FROM chain_observed_transaction t JOIN chain_transfer_event e ON e.transaction_id=t.id
                WHERE t.network=? AND t.signature=? AND t.fee_payer=? AND t.fee_atoms=? AND e.event_kind=? AND e.instruction_index=? AND e.asset_id=? AND e.mint=?
                AND e.source_owner=? AND e.recipient_owner=? AND e.amount_atoms=?`, r.Network, p.Signature, r.Sender, strconv.FormatInt(fee, 10), chainreceipt.SolanaInstruction, p.CreateAta, r.AssetId, p.Mint, r.Sender, r.Recipient, r.AmountAtoms); err != nil {
				return err
			}
		}
		result, err := tx.ExecCtx(ctx, `UPDATE solana_payout SET state=?,ata_funding_lamports=?,recovery_state=?,recovery_lease_until=NULL,
            recovery_checked_at=UTC_TIMESTAMP(6),recovery_error='',updated_at=UTC_TIMESTAMP(6) WHERE id=? AND signature=? AND state IN (?,?)`,
			sendState, p.AtaFundingLamports, recovery, p.Id, p.Signature, chainsend.Signed, chainsend.Submitted)
		if err != nil {
			return err
		}
		if n, e := result.RowsAffected(); e != nil || n != 1 {
			return chainsend.ErrSolanaIntent
		}
		_, err = tx.ExecCtx(ctx, `UPDATE treasury_move SET state=?,active_sender=NULL,actual_fee_lamports=?,funded_lamports=?,
            failure_evidence=NULLIF(?,''),finished_at=UTC_TIMESTAMP(6) WHERE id=?`, state, fee, p.AtaFundingLamports, failure, r.Id)
		return err
	})
}
