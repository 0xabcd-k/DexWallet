package withdrawal

import (
	"context"
	"crypto/ed25519"
	"errors"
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
	"github.com/shopspring/decimal"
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
	return s.AuthorizeAsset(ctx, id, chainassets.SolanaDevnetSOL, expectedRecipient, expectedUSD, key, executor)
}
func (s *Service) AuthorizeAsset(ctx context.Context, id int64, assetID, expectedRecipient, expectedUSD string, key ed25519.PrivateKey, executor *chainsend.Solana) (*model.UsdWithdrawal, error) {
	store := model.NewUsdWithdrawalModel(s.conn)
	r, err := store.FindOne(ctx, id)
	if err != nil {
		return nil, err
	}
	if chainassets.IsNileWithdrawalAsset(assetID) || chainassets.IsBaseWithdrawalAsset(assetID) || failureRule(assetID) == "" || r.AssetId != assetID || r.Recipient != expectedRecipient || r.TotalUsd.StringFixed(2) != expectedUSD {
		return nil, chainsend.ErrConflict
	}
	if r.Status == Executing || r.Status == Completed {
		return r, nil
	}
	if r.Status != Ready || !r.HoldId.Valid {
		return nil, apperror.New(apperror.Conflict, nil)
	}
	if err = s.allowed(assetID, r.TotalUsd); err != nil {
		return nil, err
	}
	if s.cfg.Treasury != r.Sender || len(key) != ed25519.PrivateKeySize || base58.Encode(key.Public().(ed25519.PublicKey)) != r.Sender {
		return nil, chainsend.ErrSolanaSignature
	}
	terms, err := s.channel.QuoteWithdrawal(ctx, r.UserId, r.AssetId, r.Sender, r.Recipient, r.TotalUsd)
	var appErr *apperror.Error
	requiresRequote := errors.As(err, &appErr) && (appErr.Code == apperror.InvalidArgument || appErr.Code == apperror.WithdrawalBudgetTooLow)
	if err != nil && !requiresRequote {
		return nil, err
	}
	var decision risk.Decision
	if !requiresRequote {
		decision, err = s.assessor.Assess(ctx, risk.Request{UserID: r.UserId, Amount: r.TotalUsd})
		if err != nil {
			return nil, err
		}
		if err = decision.Validate(); err != nil {
			return nil, err
		}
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
		if !requiresRequote && (u.Status != users.StatusActive || u.PaymentRestrictedUntil.Valid && time.Now().Before(u.PaymentRestrictedUntil.Time)) {
			return apperror.New(apperror.PaymentRestricted, nil)
		}
		if !requiresRequote && !time.Now().Before(terms.ExpiresAt) {
			return apperror.New(apperror.Conflict, fmt.Errorf("execution quote expired"))
		}
		// A recipient may have opened their ATA since confirmation. Keep the fixed
		// token amount; the idempotent creation then costs zero at settlement.
		createATA := row.CreateAta == 1
		fundingFits := (!terms.CreateATA || createATA) && terms.FirstReceiptFeeAtoms.LessThanOrEqual(row.FirstReceiptFeeAtoms)
		amountFits := row.NetAtoms.Equal(terms.NetAtoms) || createATA && fundingFits && terms.NetAtoms.GreaterThan(row.NetAtoms)
		if requiresRequote || !fundingFits || !row.UsdPerCoin.Equal(terms.Rate) || !amountFits || !row.FeeAtoms.Equal(terms.FeeAtoms) || (row.AssetId != chainassets.SolanaDevnetSOL && !row.GasUsdPerCoin.Decimal.Equal(terms.GasRate)) || row.RateSource != terms.RateSource {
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
		msg, err := chainsend.WithdrawalMessage(row.AssetId, row.Sender, row.Recipient, row.NetAtoms.String(), terms.Block.Blockhash, createATA)
		if err != nil {
			return err
		}
		sig := base58.Encode(ed25519.Sign(key, msg))
		payout, err := executor.InsertSignedWithdrawal(ctx, tx, id, row.AssetId, row.Sender, row.Recipient, row.NetAtoms.String(), terms.Block, sig, createATA)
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

func matchesWithdrawalAsset(r *model.UsdWithdrawal, p *sendmodel.SolanaPayout) bool {
	if r.AssetId != p.AssetId || p.CreateAta != r.CreateAta || (p.CreateAta != 0 && p.CreateAta != 1) {
		return false
	}
	if r.AssetId == chainassets.SolanaDevnetSOL {
		return p.Lamports == r.NetAtoms.String() && p.Mint == ""
	}
	mint, ok := chainassets.SolanaTokenMint(r.AssetId)
	return ok && p.Mint == mint && p.Lamports == "0" && p.TokenAtoms == r.NetAtoms.String()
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
		program := chainreceipt.SystemProgram
		if r.AssetId != chainassets.SolanaDevnetSOL {
			program = chainreceipt.TokenProgram
		}
		if !r.HoldId.Valid || p.RequestKey != chainsend.SolanaWithdrawalKey(r.Id) || p.Signature != r.TxSignature || p.Sender != r.Sender || p.Recipient != r.Recipient || !matchesWithdrawalAsset(&r, p) ||
			t.Network != chainassets.SolanaDevnet || t.Signature != p.Signature || t.FeePayer != r.Sender || t.FeeAtoms != r.FeeAtoms.String() || t.Slot <= 0 ||
			e.AssetID != r.AssetId || e.Mint != p.Mint || e.Kind != chainreceipt.SolanaInstruction || e.Instruction != int(p.CreateAta) || e.ProgramID != program || e.SourceOwner != r.Sender || e.RecipientOwner != r.Recipient || e.Atoms != r.NetAtoms.String() {
			return fmt.Errorf("%w: finalized evidence differs from withdrawal %d", chainsend.ErrConflict, r.Id)
		}
		if p.AtaFundingLamports < 0 || (p.CreateAta == 0 && p.AtaFundingLamports != 0) {
			return chainsend.ErrConflict
		}
		if r.Status == Completed {
			if p.CreateAta == 1 && (!r.ActualAtaFunding.Valid || r.ActualAtaFunding.Int64 != p.AtaFundingLamports) {
				return chainsend.ErrConflict
			}
			return nil
		}
		if r.Status != Executing {
			return chainsend.ErrConflict
		}
		if p.CreateAta == 1 {
			debit := SolTokenFundedDebit(&r, p.AtaFundingLamports)
			var credits []account.Entry
			if debit.IsPositive() {
				credits = []account.Entry{{System: account.SystemUSDClearing, Side: account.SideCredit, Amount: debit}}
			}
			if _, err := s.ledger.ConsumeWithReturn(ctx, tx, r.HoldId.Int64, credits, r.TotalUsd.Sub(debit)); err != nil {
				return err
			}
			_, err := tx.ExecCtx(ctx, "UPDATE usd_withdrawal SET status=?,actual_ata_funding=? WHERE id=?", Completed, p.AtaFundingLamports, r.Id)
			return err
		}
		_, err := s.ledger.Consume(ctx, tx, r.HoldId.Int64, []account.Entry{{System: account.SystemUSDClearing, Side: account.SideCredit, Amount: r.TotalUsd}})
		if err != nil {
			return err
		}
		_, err = tx.ExecCtx(ctx, "UPDATE usd_withdrawal SET status=? WHERE id=?", Completed, r.Id)
		return err
	})
}

func SolTokenFundedDebit(r *model.UsdWithdrawal, actual int64) decimal.Decimal {
	billable := decimal.Min(decimal.NewFromInt(actual), r.FirstReceiptFeeAtoms)
	principal := r.NetAtoms.Shift(-6).Mul(r.UsdPerCoin)
	return decimal.Min(r.TotalUsd, principal.Add(r.FeeAtoms.Add(billable).Shift(-9).Mul(GasRate(r)))).Truncate(2)
}
