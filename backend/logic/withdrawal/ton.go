package withdrawal

import (
	"context"
	"database/sql"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	model "github.com/0xabcd-k/DexWallet/backend/model/withdrawal"
	"github.com/shopspring/decimal"
)

func (s *Service) quoteTON(ctx context.Context, userID int64, request QuoteRequest, total decimal.Decimal) (*model.UsdWithdrawal, error) {
	channel, ok := s.channel.(interface {
		PreviewTONWithdrawal(context.Context, int64, chainassets.TONWithdrawalConfig, string, string, decimal.Decimal) (chainassets.TONWithdrawalPreview, error)
	})
	if !ok {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	q, err := channel.PreviewTONWithdrawal(ctx, userID, *s.cfg.TONPreview, request.Recipient, request.PublicKey, total)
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
