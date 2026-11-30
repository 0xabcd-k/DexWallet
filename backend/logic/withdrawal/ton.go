package withdrawal

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"errors"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	sendmodel "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	model "github.com/0xabcd-k/DexWallet/backend/model/withdrawal"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	TONUSDTStorageRule    = "a05_ton_usdt_storage_v1"
	TONUSDTSuccessRule    = "a05_ton_usdt_success_v1"
	jettonFirstReceipt    = "first"
	jettonExistingReceipt = "existing"
)

func (s *Service) quoteTONUSDT(ctx context.Context, userID int64, request QuoteRequest, total decimal.Decimal) (*model.UsdWithdrawal, error) {
	if err := s.ledger.CheckAvailableUSD(ctx, userID, total); err != nil {
		return nil, err
	}
	q, err := s.previewTONUSDT(ctx, userID, request.Recipient, request.PublicKey, total)
	if err != nil {
		return nil, err
	}
	receipt := jettonExistingReceipt
	if q.FirstReceipt {
		receipt = jettonFirstReceipt
	}
	return s.insertQuote(ctx, &model.UsdWithdrawal{
		UserId: userID, AssetId: chainassets.TONDepositTestUSDT, Status: Quoted,
		Sender: q.Sender, Recipient: q.Recipient, TonRecipientState: q.RecipientState, TonPublicKey: q.PublicKey,
		TotalUsd: total, UsdPerCoin: q.USDPerUSDT, GasUsdPerCoin: decimal.NewNullDecimal(q.USDPerTON),
		RateVersion: q.RateVersion, RateSource: q.RateSource, ExpiresAt: q.ExpiresAt,
		NetAtoms: q.NetUSDT.Shift(6), FeeAtoms: q.Budget.Shift(9), EstimatedFeeAtoms: decimal.NewNullDecimal(q.NetworkFee.Shift(9)),
		TonJettonReceipt: receipt, TonJettonFundingNano: sql.NullInt64{Int64: q.AccountFunding.Shift(9).IntPart(), Valid: true}, TonStorageRule: TONUSDTSuccessRule, FailureFeeRule: TONUSDTFailureRule,
	})
}

func (s *Service) previewTONUSDT(ctx context.Context, userID int64, recipient, key string, total decimal.Decimal) (chainassets.TONUSDTWithdrawalPreview, error) {
	channel, ok := s.channel.(interface {
		PreviewTONUSDTWithdrawal(context.Context, int64, chainassets.TONWithdrawalConfig, string, string, decimal.Decimal) (chainassets.TONUSDTWithdrawalPreview, error)
	})
	if !ok {
		return chainassets.TONUSDTWithdrawalPreview{}, apperror.New(apperror.ServiceUnavailable, nil)
	}
	return channel.PreviewTONUSDTWithdrawal(ctx, userID, *s.cfg.TONPreview, recipient, key, total)
}

func (s *Service) quoteTON(ctx context.Context, userID int64, request QuoteRequest, total decimal.Decimal) (*model.UsdWithdrawal, error) {
	q, err := s.previewTON(ctx, userID, request.Recipient, request.PublicKey, total)
	if err != nil {
		return nil, err
	}
	return s.insertQuote(ctx, &model.UsdWithdrawal{
		UserId: userID, AssetId: chainassets.TONTestnetNative, Status: Quoted,
		Sender: q.Sender, Recipient: q.Recipient, TonRecipientState: q.RecipientState, TonPublicKey: q.PublicKey,
		TotalUsd: total, UsdPerCoin: q.USDPerTON, RateVersion: q.RateVersion, RateSource: q.RateSource, ExpiresAt: q.ExpiresAt,
		NetAtoms: q.Sent.Shift(9), FeeAtoms: q.FeeBudget.Shift(9),
		EstimatedFeeAtoms:   decimal.NewNullDecimal(q.PlatformFee.Shift(9)),
		TonRecipientFeeNano: sql.NullInt64{Int64: q.RecipientFee.Shift(9).IntPart(), Valid: true},
		FailureFeeRule:      TONNativeFeeRule,
	})
}

func (s *Service) previewTON(ctx context.Context, user int64, recipient, key string, total decimal.Decimal) (chainassets.TONWithdrawalPreview, error) {
	channel, ok := s.channel.(interface {
		PreviewTONWithdrawal(context.Context, int64, chainassets.TONWithdrawalConfig, string, string, decimal.Decimal) (chainassets.TONWithdrawalPreview, error)
	})
	if !ok {
		return chainassets.TONWithdrawalPreview{}, apperror.New(apperror.ServiceUnavailable, nil)
	}
	return channel.PreviewTONWithdrawal(ctx, user, *s.cfg.TONPreview, recipient, key, total)
}

func (s *Service) AuthorizeTON(ctx context.Context, id int64, recipient, total string, key ed25519.PrivateKey, executor *chainsend.TON) (*model.UsdWithdrawal, error) {
	r, err := model.NewUsdWithdrawalModel(s.conn).FindOne(ctx, id)
	if err != nil {
		return nil, err
	}
	if r.AssetId != chainassets.TONTestnetNative || r.Recipient != recipient || r.TotalUsd.StringFixed(2) != total || r.FailureFeeRule != TONNativeFeeRule {
		return nil, chainsend.ErrConflict
	}
	if r.TonIntentId.Valid {
		return r, nil
	}
	if r.Status != Ready || !r.HoldId.Valid {
		return nil, chainsend.ErrConflict
	}
	if err = s.allowed(r.AssetId, r.TotalUsd); err != nil {
		return nil, err
	}
	if r.Sender != s.cfg.sender(r.AssetId) {
		return nil, chainsend.ErrConflict
	}
	q, err := s.previewTON(ctx, r.UserId, r.Recipient, r.TonPublicKey, r.TotalUsd)
	var appErr *apperror.Error
	requote := errors.Is(err, chainassets.ErrTONWithdrawalFeeBudget) || errors.As(err, &appErr) && (appErr.Code == apperror.WithdrawalBudgetTooLow || appErr.Code == apperror.InvalidArgument)
	if err != nil && !requote {
		return nil, err
	}
	if err == nil {
		if q.Sender != r.Sender || q.Recipient != r.Recipient || q.PublicKey != r.TonPublicKey {
			return nil, chainsend.ErrConflict
		}
		requote = !q.Sent.Shift(9).Equal(r.NetAtoms) || !q.USDPerTON.Equal(r.UsdPerCoin) || q.RateSource != r.RateSource || q.FeeBudget.Shift(9).GreaterThan(r.FeeAtoms)
	}
	return s.authorizePayout(ctx, r, requote, func(ctx context.Context, tx sqlx.Session) error {
		intent, hash, err := executor.InsertSignedWithdrawal(ctx, tx, id, q, key)
		if err != nil {
			return err
		}
		_, err = tx.ExecCtx(ctx, "UPDATE usd_withdrawal SET status=?,ton_intent_id=?,tx_signature=? WHERE id=?", Executing, intent, hash, id)
		return err
	})
}

// SettleTON consumes the original hold using verified sender costs and records the
// recipient's separate on-chain fee for display. A second observation is idempotent.
func (s *Service) SettleTON(ctx context.Context, p *sendmodel.ChainSendIntent, c chainreceipt.TONNativeWithdrawalCost) error {
	actual, err := decimal.NewFromString(c.ChargeableNano)
	if err != nil || !actual.IsInteger() || actual.IsNegative() {
		return chainsend.ErrConflict
	}
	fee, err := decimal.NewFromString(c.RecipientFeeNano)
	if err != nil || !fee.IsInteger() || fee.IsNegative() || p.Network != chainassets.TONTestnet || p.AssetId != chainassets.TONTestnetNative || c.SentNano != p.AmountAtoms {
		return chainsend.ErrConflict
	}
	return s.db.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		var r model.UsdWithdrawal
		if err := tx.QueryRowCtx(ctx, &r, "SELECT * FROM usd_withdrawal WHERE ton_intent_id=? FOR UPDATE", p.Id); err != nil {
			return err
		}
		if !r.HoldId.Valid || r.AssetId != p.AssetId || r.Sender != p.Sender || r.Recipient != p.Recipient || r.NetAtoms.String() != c.SentNano || r.TxSignature != p.BodyHash || p.RequestKey != chainsend.TONWithdrawalKey(r.Id) {
			return chainsend.ErrConflict
		}
		if r.Status == Completed && r.ActualFeeAtoms.Valid && r.ActualFeeAtoms.Decimal.Equal(actual) && r.TonReceiptHash == c.RecipientTx && r.TonActualRecipientFeeNano.Valid && r.TonActualRecipientFeeNano.Decimal.Equal(fee) {
			return nil
		}
		if r.Status != Executing {
			return chainsend.ErrConflict
		}
		if err := s.consumeTONWithdrawal(ctx, tx, &r, actual); err != nil {
			return err
		}
		_, err = tx.ExecCtx(ctx, "UPDATE usd_withdrawal SET status=?,actual_fee_atoms=?,ton_receipt_hash=?,ton_actual_recipient_fee_nano=? WHERE id=?", Completed, actual, c.RecipientTx, fee, r.Id)
		return err
	})
}

// FailTON atomically closes the original send and releases the undisputed dollars.
func (s *Service) FailTON(ctx context.Context, p *sendmodel.ChainSendIntent, f *chainreceipt.TONWithdrawalFailure) error {
	req := f.Facts()
	actual, err := decimal.NewFromString(req.FeeNano)
	if err != nil || req.Sender != p.Sender || req.Recipient != p.Recipient || req.Atoms != p.AmountAtoms || req.BodyHash != p.BodyHash || p.Network != chainassets.TONTestnet || p.AssetId != req.AssetID {
		return chainsend.ErrConflict
	}
	storage, err := decimal.NewFromString(req.StorageNano)
	if err != nil {
		return chainsend.ErrConflict
	}
	return s.db.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		var r model.UsdWithdrawal
		if err := tx.QueryRowCtx(ctx, &r, "SELECT * FROM usd_withdrawal WHERE ton_intent_id=? FOR UPDATE", p.Id); err != nil {
			return err
		}
		if !r.HoldId.Valid || r.AssetId != p.AssetId || r.Sender != req.Sender || r.Recipient != req.Recipient || r.NetAtoms.String() != req.Atoms || r.TxSignature != req.BodyHash || p.RequestKey != chainsend.TONWithdrawalKey(r.Id) {
			return chainsend.ErrConflict
		}
		if (r.Status == FailureReview || r.Status == Failed) && r.TonReceiptHash == req.SenderTx && r.FailureSlot.Int64 == req.MasterchainSeqno && r.FailureFeeAtoms.Valid && r.FailureFeeAtoms.Decimal.Equal(actual) && r.TonFailureStorageNano.Valid && r.TonFailureStorageNano.Decimal.Equal(storage) {
			return nil
		}
		if r.Status != Executing {
			return chainsend.ErrConflict
		}
		r.TonReceiptHash = req.SenderTx
		r.TonFailureStorageNano = decimal.NewNullDecimal(storage)
		if err := s.recordFailedCost(ctx, tx, &r, actual, req.MasterchainSeqno, f.EvidenceJSON(), req.PlatformShortfall); err != nil {
			return err
		}
		res, err := tx.ExecCtx(ctx, "UPDATE chain_send_intent SET state=?,recovery_state=?,recovery_receipt_hash=?,recovery_checked_at=UTC_TIMESTAMP(6),recovery_lease_until=NULL,recovery_error='',last_error='',updated_at=UTC_TIMESTAMP(6) WHERE id=? AND body_hash=? AND state IN (?,?,?) AND recovery_state<>?", chainsend.Submitted, chainsend.RecoveryFailed, req.SenderTx, p.Id, p.BodyHash, chainsend.Signed, chainsend.BroadcastUnknown, chainsend.Submitted, chainsend.RecoveryConfirmed)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err == nil && n != 1 {
			return chainsend.ErrConflict
		}
		return err
	})
}

func (s *Service) consumeTONWithdrawal(ctx context.Context, tx sqlx.Session, r *model.UsdWithdrawal, actual decimal.Decimal) error {
	debit, err := OrderDebit(r, actual)
	if err != nil {
		return err
	}
	var credits []account.Entry
	if debit.IsPositive() {
		credits = []account.Entry{{System: account.SystemUSDClearing, Side: account.SideCredit, Amount: debit}}
	}
	_, err = s.ledger.ConsumeWithReturn(ctx, tx, r.HoldId.Int64, credits, r.TotalUsd.Sub(debit))
	return err
}
