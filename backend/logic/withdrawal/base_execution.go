package withdrawal

import (
	"context"
	"crypto/ecdsa"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/risk"
	accounts "github.com/0xabcd-k/DexWallet/backend/model/account"
	sendmodel "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	users "github.com/0xabcd-k/DexWallet/backend/model/user"
	model "github.com/0xabcd-k/DexWallet/backend/model/withdrawal"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type baseETHExecutionQuoter interface {
	CheckBaseETHWithdrawal(context.Context, int64, chainassets.BaseETHWithdrawalQuote) (chainassets.BaseETHWithdrawalQuote, error)
}

type baseUSDCExecutionQuoter interface {
	CheckBaseUSDCWithdrawal(context.Context, int64, chainassets.BaseUSDCWithdrawalQuote) (chainassets.BaseUSDCWithdrawalQuote, error)
}

func baseOrderTerms(r *model.UsdWithdrawal) chainassets.BaseETHWithdrawalQuote {
	return chainassets.BaseETHWithdrawalQuote{Sender: r.Sender, Recipient: r.Recipient, TotalUSD: r.TotalUsd, NetWei: r.NetAtoms, FeeBudgetWei: r.FeeAtoms, USDPerETH: r.UsdPerCoin, RateSource: r.RateSource}
}
func baseUSDCOrderTerms(r *model.UsdWithdrawal) chainassets.BaseUSDCWithdrawalQuote {
	return chainassets.BaseUSDCWithdrawalQuote{FirstReceiptFeeWei: r.FirstReceiptFeeAtoms, Sender: r.Sender, Recipient: r.Recipient, TotalUSD: r.TotalUsd, NetAtoms: r.NetAtoms, FeeBudgetWei: r.FeeAtoms, USDPerUSDC: r.UsdPerCoin, USDPerETH: GasRate(r), RateSource: r.RateSource}
}

func (s *Service) checkBaseSigning(ctx context.Context, r *model.UsdWithdrawal) (chainsend.BaseWithdrawalSigning, error) {
	var result chainsend.BaseWithdrawalSigning
	if r.AssetId == baseusdc.AssetID {
		quoter, ok := s.channel.(baseUSDCExecutionQuoter)
		if !ok {
			return result, apperror.New(apperror.ServiceUnavailable, nil)
		}
		q, err := quoter.CheckBaseUSDCWithdrawal(ctx, r.UserId, baseUSDCOrderTerms(r))
		if err != nil {
			return result, err
		}
		if q.Sender != r.Sender || q.Recipient != r.Recipient || !q.NetAtoms.Equal(r.NetAtoms) ||
			q.FeeBudgetWei.GreaterThan(r.FeeAtoms) || !q.USDPerUSDC.Equal(r.UsdPerCoin) ||
			!q.USDPerETH.Equal(GasRate(r)) || q.RateSource != r.RateSource {
			return result, chainsend.ErrConflict
		}
		return chainsend.BaseWithdrawalSigning{
			BaseTransfer: chainsend.BaseTransfer{AssetID: r.AssetId, Recipient: r.Recipient, WeiAmount: "0", TokenAtoms: r.NetAtoms.String()},
			Sender:       r.Sender, Nonce: q.Nonce, GasLimit: q.GasLimit,
			MaxFeePerGas: q.MaxFeePerGas, PriorityFeePerGas: q.PriorityFeePerGas, ExpiresAt: q.ExpiresAt,
		}, nil
	}
	quoter, ok := s.channel.(baseETHExecutionQuoter)
	if !ok {
		return result, apperror.New(apperror.ServiceUnavailable, nil)
	}
	q, err := quoter.CheckBaseETHWithdrawal(ctx, r.UserId, baseOrderTerms(r))
	if err != nil {
		return result, err
	}
	if q.Sender != r.Sender || q.Recipient != r.Recipient || !q.NetWei.Equal(r.NetAtoms) ||
		q.FeeBudgetWei.GreaterThan(r.FeeAtoms) || !q.USDPerETH.Equal(r.UsdPerCoin) || q.RateSource != r.RateSource {
		return result, chainsend.ErrConflict
	}
	return chainsend.BaseWithdrawalSigning{
		BaseTransfer: chainsend.BaseTransfer{AssetID: r.AssetId, Recipient: r.Recipient, WeiAmount: r.NetAtoms.String()},
		Sender:       r.Sender, Nonce: q.Nonce, GasLimit: q.GasLimit,
		MaxFeePerGas: q.MaxFeePerGas, PriorityFeePerGas: q.PriorityFeePerGas, ExpiresAt: q.ExpiresAt,
	}, nil
}

func (s *Service) AuthorizeBase(ctx context.Context, id int64, assetID, expectedRecipient, expectedUSD string, key *ecdsa.PrivateKey, executor *chainsend.Base) (*model.UsdWithdrawal, error) {
	store := model.NewUsdWithdrawalModel(s.conn)
	r, err := store.FindOne(ctx, id)
	if err != nil {
		return nil, err
	}
	recipient, err := chainassets.NormalizeBaseAddress(expectedRecipient)
	if err != nil || !chainassets.IsBaseWithdrawalAsset(assetID) || r.AssetId != assetID || r.Recipient != recipient || r.TotalUsd.StringFixed(2) != expectedUSD || r.FailureFeeRule != failureRule(assetID) {
		return nil, chainsend.ErrConflict
	}
	if r.BasePayoutId.Valid {
		return r, nil
	}
	if r.Status != Ready || !r.HoldId.Valid {
		return nil, chainsend.ErrConflict
	}
	if err = s.allowed(r.AssetId, r.TotalUsd); err != nil {
		return nil, err
	}
	if r.Sender != s.cfg.sender(r.AssetId) || key == nil || !strings.EqualFold(crypto.PubkeyToAddress(key.PublicKey).Hex(), r.Sender) {
		return nil, chainsend.ErrInvalidSignature
	}
	q, err := s.checkBaseSigning(ctx, r)
	requote := errors.Is(err, chainassets.ErrBaseWithdrawalTermsChanged)
	if err != nil && !requote {
		return nil, err
	}
	return s.authorizePayout(ctx, r, requote, func(ctx context.Context, tx sqlx.Session) error {
		payout, hash, err := executor.InsertSignedWithdrawal(ctx, tx, id, q, key)
		if err != nil {
			return err
		}
		_, err = tx.ExecCtx(ctx, "UPDATE usd_withdrawal SET status=?,base_payout_id=?,tx_signature=? WHERE id=?", Executing, payout, hash, id)
		return err
	})
}

// Recheck the user and lock the original order before linking a signed payout.
func (s *Service) authorizePayout(ctx context.Context, r *model.UsdWithdrawal, requote bool, sign func(context.Context, sqlx.Session) error) (*model.UsdWithdrawal, error) {
	id := r.Id
	var err error
	var decision risk.Decision
	if !requote {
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
		if row.BasePayoutId.Valid || row.TronPayoutId.Valid || row.TonIntentId.Valid {
			return nil
		}
		if row.Status != Ready || !row.HoldId.Valid {
			return chainsend.ErrConflict
		}
		if requote {
			if _, err = s.ledger.Release(ctx, tx, row.HoldId.Int64, accounts.HoldNotExecuted); err != nil {
				return err
			}
			_, err = tx.ExecCtx(ctx, "UPDATE usd_withdrawal SET status=? WHERE id=?", Requote, id)
			return err
		}
		if u.Status != users.StatusActive || u.PaymentRestrictedUntil.Valid && time.Now().Before(u.PaymentRestrictedUntil.Time) {
			return apperror.New(apperror.PaymentRestricted, nil)
		}
		if decision.Action == risk.Review && !row.ReviewerId.Valid {
			_, err = tx.ExecCtx(ctx, "UPDATE usd_withdrawal SET status=?,risk_decision=?,risk_version=?,risk_reason=? WHERE id=?", PendingReview, decision.Action, decision.Version, decision.Reason, id)
			return err
		}
		return sign(ctx, tx)
	})
	if err != nil {
		return nil, err
	}
	return model.NewUsdWithdrawalModel(s.conn).FindOne(ctx, id)
}

// SettleBase posts the original frozen dollars and marks the payout final in
// one database transaction. A missing receipt never enters this path.
func (s *Service) SettleBase(ctx context.Context, p *sendmodel.BasePayout, stored chainreceipt.Stored, failed *chainreceipt.BasePayoutFailure) error {
	net := p.WeiAmount
	token := p.AssetId == baseusdc.AssetID
	var logIndex sql.NullInt64
	if token {
		net = p.TokenAtoms
	} else if p.AssetId != chainassets.BaseSepoliaETH {
		return chainsend.ErrConflict
	}
	proof := stored.Receipt.Transaction
	if failed != nil {
		proof = failed.Transaction()
	} else {
		ev := stored.Receipt.Event
		if token {
			if ev.Kind != chainreceipt.EVMLog || !strings.EqualFold(ev.ProgramID, baseusdc.SepoliaContract) || ev.Instruction < 0 {
				return chainsend.ErrConflict
			}
			logIndex = sql.NullInt64{Valid: true, Int64: int64(ev.Instruction)}
		} else if ev.Kind != chainreceipt.EVMValue {
			return chainsend.ErrConflict
		}
		if ev.AssetID != p.AssetId || ev.SourceOwner != p.Sender || ev.RecipientOwner != p.Recipient || ev.Atoms != net {
			return chainsend.ErrConflict
		}
	}
	actual, err := decimal.NewFromString(proof.FeeAtoms)
	if err != nil || !actual.IsInteger() || actual.IsNegative() || proof.Network != chainassets.BaseSepolia || proof.Slot <= 0 || proof.Signature != p.TxHash || proof.FeePayer != p.Sender {
		return chainsend.ErrConflict
	}
	return s.db.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		var r model.UsdWithdrawal
		if err := tx.QueryRowCtx(ctx, &r, "SELECT * FROM usd_withdrawal WHERE base_payout_id=? FOR UPDATE", p.Id); err != nil {
			return err
		}
		if !r.HoldId.Valid || r.AssetId != p.AssetId || r.Sender != p.Sender || r.Recipient != p.Recipient || r.NetAtoms.String() != net || r.TxSignature != p.TxHash || p.RequestKey != chainsend.BaseWithdrawalKey(r.Id) {
			return chainsend.ErrConflict
		}
		if failed == nil && r.Status == Completed && r.ActualFeeAtoms.Valid && r.ActualFeeAtoms.Decimal.Equal(actual) {
			return nil
		}
		if failed != nil && (r.Status == Failed || r.Status == FailureReview) && r.FailureSlot.Int64 == proof.Slot && r.FailureFeeAtoms.Valid && r.FailureFeeAtoms.Decimal.Equal(actual) {
			return nil
		}
		if r.Status != Executing {
			return chainsend.ErrConflict
		}
		state, recovery := chainsend.BaseConfirmed, chainsend.RecoveryConfirmed
		if failed != nil {
			if err := s.recordFailedCost(ctx, tx, &r, actual, proof.Slot, failed.EvidenceJSON(), false); err != nil {
				return err
			}
			state, recovery = chainsend.BaseFailed, chainsend.RecoveryFailed
		} else {
			debit, err := OrderDebit(&r, actual)
			if err != nil {
				return err
			}
			var credits []account.Entry
			if debit.IsPositive() {
				credits = []account.Entry{{System: account.SystemUSDClearing, Side: account.SideCredit, Amount: debit}}
			}
			if _, err = s.ledger.ConsumeWithReturn(ctx, tx, r.HoldId.Int64, credits, r.TotalUsd.Sub(debit)); err != nil {
				return err
			}
			if _, err = tx.ExecCtx(ctx, "UPDATE usd_withdrawal SET status=?,actual_fee_atoms=? WHERE id=?", Completed, actual, r.Id); err != nil {
				return err
			}
		}
		res, err := tx.ExecCtx(ctx, "UPDATE base_payout SET state=?,transfer_log_index=?,recovery_state=?,recovery_lease_until=NULL,recovery_checked_at=UTC_TIMESTAMP(6),recovery_error='',updated_at=UTC_TIMESTAMP(6) WHERE id=? AND tx_hash=? AND state IN (?,?)", state, logIndex, recovery, p.Id, p.TxHash, chainsend.Signed, chainsend.Submitted)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err == nil && n != 1 {
			return fmt.Errorf("%w: Base payout changed during settlement", chainsend.ErrConflict)
		}
		return err
	})
}
