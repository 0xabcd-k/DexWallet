package withdrawal

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/risk"
	accounts "github.com/0xabcd-k/DexWallet/backend/model/account"
	sendmodel "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	users "github.com/0xabcd-k/DexWallet/backend/model/user"
	model "github.com/0xabcd-k/DexWallet/backend/model/withdrawal"
	"github.com/mr-tron/base58"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	Executing = "executing"
	Completed = "completed"
	Requote   = "requote"
)

// AuthorizeSolana is the isolated operator/signer entry point. It never broadcasts.
// A competing cancel or dispatch wins by locking the order; only committed signed intents can be sent.
func (s *Service) AuthorizeSolana(ctx context.Context, id int64, expectedRecipient, expectedUSD string, key ed25519.PrivateKey, executor *chainsend.Solana) (*model.UsdWithdrawal, error) {
	store := model.NewUsdWithdrawalModel(s.conn)
	r, err := store.FindOne(ctx, id)
	if err != nil {
		return nil, err
	}
	if r.AssetId != chainassets.SolanaDevnetSOL || r.Recipient != expectedRecipient || r.TotalUsd.StringFixed(2) != expectedUSD {
		return nil, chainsend.ErrConflict
	}
	if r.Status == Executing || r.Status == Completed {
		return r, nil
	}
	if r.Status != Ready || !r.HoldId.Valid {
		return nil, apperror.New(apperror.Conflict, nil)
	}
	if err = s.allowed(r.TotalUsd); err != nil {
		return nil, err
	}
	if s.cfg.Treasury != r.Sender || len(key) != ed25519.PrivateKeySize || base58.Encode(key.Public().(ed25519.PublicKey)) != r.Sender {
		return nil, chainsend.ErrSolanaSignature
	}
	terms, err := s.channel.QuoteSolWithdrawal(ctx, r.UserId, r.Sender, r.Recipient, r.TotalUsd)
	if err != nil {
		return nil, err
	}
	decision, err := s.assessor.Assess(ctx, risk.Request{UserID: r.UserId, Amount: r.TotalUsd})
	if err != nil {
		return nil, err
	}
	if err = decision.Validate(); err != nil {
		return nil, err
	}

	err = s.db.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		u, err := users.NewUserModel(sqlx.NewSqlConnFromSession(tx)).FindForUpdate(ctx, r.UserId)
		if err != nil {
			return err
		}
		row, err := locked(ctx, tx, id)
		if err != nil {
			return err
		}
		if row.Status == Executing || row.Status == Completed {
			return nil
		}
		if row.Status != Ready || !row.HoldId.Valid {
			return apperror.New(apperror.Conflict, nil)
		}
		if u.Status != users.StatusActive || u.PaymentRestrictedUntil.Valid && time.Now().Before(u.PaymentRestrictedUntil.Time) {
			return apperror.New(apperror.PaymentRestricted, nil)
		}
		if !time.Now().Before(terms.ExpiresAt) {
			return apperror.New(apperror.Conflict, fmt.Errorf("execution quote expired"))
		}
		if !row.UsdPerCoin.Equal(terms.Rate) || !row.NetAtoms.Equal(terms.NetAtoms) || !row.FeeAtoms.Equal(terms.FeeAtoms) || row.RateSource != terms.RateSource {
			if _, err = s.ledger.Release(ctx, tx, row.HoldId.Int64, accounts.HoldNotExecuted); err != nil {
				return err
			}
			_, err = tx.ExecCtx(ctx, "UPDATE usd_withdrawal SET status=? WHERE id=?", Requote, id)
			return err
		}
		if decision.Action == risk.Review && !row.ReviewerId.Valid {
			_, err = tx.ExecCtx(ctx, "UPDATE usd_withdrawal SET status=?,risk_decision=?,risk_version=?,risk_reason=? WHERE id=?", PendingReview, decision.Action, decision.Version, decision.Reason, id)
			return err
		}
		msg, err := chainsend.SolanaPayoutMessage(row.Sender, row.Recipient, row.NetAtoms.String(), terms.Block.Blockhash)
		if err != nil {
			return err
		}
		sig := base58.Encode(ed25519.Sign(key, msg))
		payout, err := executor.InsertSignedWithdrawal(ctx, tx, id, row.Sender, row.Recipient, row.NetAtoms.String(), terms.Block, sig)
		if err != nil {
			return err
		}
		_, err = tx.ExecCtx(ctx, "UPDATE usd_withdrawal SET status=?,solana_payout_id=?,tx_signature=? WHERE id=?", Executing, payout, sig, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return store.FindOne(ctx, id)
}

// SettleSolana is invoked by the payout verifier after it has persisted finalized evidence.
// Replays after a crash between the ledger commit and the payout marker use the same hold.
func (s *Service) SettleSolana(ctx context.Context, p *sendmodel.SolanaPayout, proof chainreceipt.Receipt) error {
	return s.db.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		var r model.UsdWithdrawal
		if err := tx.QueryRowCtx(ctx, &r, "SELECT * FROM usd_withdrawal WHERE solana_payout_id=? FOR UPDATE", p.Id); err != nil {
			return err
		}
		t, e := proof.Transaction, proof.Event
		if !r.HoldId.Valid || p.RequestKey != chainsend.SolanaWithdrawalKey(r.Id) || p.Signature != r.TxSignature || p.Sender != r.Sender || p.Recipient != r.Recipient || p.AssetId != chainassets.SolanaDevnetSOL || p.AssetId != r.AssetId || p.Lamports != r.NetAtoms.String() ||
			t.Network != chainassets.SolanaDevnet || t.Signature != p.Signature || t.FeePayer != r.Sender || t.FeeAtoms != r.FeeAtoms.String() || t.Slot <= 0 ||
			e.AssetID != r.AssetId || e.Kind != chainreceipt.SolanaInstruction || e.Instruction != 0 || e.ProgramID != chainreceipt.SystemProgram || e.SourceOwner != r.Sender || e.RecipientOwner != r.Recipient || e.Atoms != p.Lamports {
			return fmt.Errorf("%w: finalized evidence differs from withdrawal %d", chainsend.ErrConflict, r.Id)
		}
		if r.Status == Completed {
			return nil
		}
		if r.Status != Executing {
			return chainsend.ErrConflict
		}
		_, err := s.ledger.Consume(ctx, tx, r.HoldId.Int64, []account.Entry{{System: account.SystemUSDClearing, Side: account.SideCredit, Amount: r.TotalUsd}})
		if err != nil {
			return err
		}
		_, err = tx.ExecCtx(ctx, "UPDATE usd_withdrawal SET status=? WHERE id=?", Completed, r.Id)
		return err
	})
}
