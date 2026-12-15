package backoffice

import (
	"context"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
)

func (s *Service) CanPreviewCombinedNile(row model.MerchantOrder, chain *chainassets.Service, asset string) bool {
	if !s.canSplitOrder(row) {
		return false
	}
	switch asset {
	case chainassets.TRONNileTRX:
		return chain.SupportsMerchantNileTRXPreview()
	case chainassets.NileWithdrawalUSDT:
		return chain.SupportsMerchantNileUSDTPreview()
	default:
		return false
	}
}

type CombinedNilePreview struct {
	combinedSplit
	InsufficientUSD bool
	TRX             chainassets.MerchantNileTRXPreview
	USDT            chainassets.MerchantNileUSDTPreview
}

// The payer limit applies to the entire order. Only the unpaid portion is
// simulated on Nile. Neither estimate authorizes a burn or a USD fee hold.
func (s *Service) PreviewCombinedNile(ctx context.Context, chain *chainassets.Service, actor user.Actor, asset, token, balance, wallet string) (CombinedNilePreview, error) {
	var out CombinedNilePreview
	row, err := s.Checkout(ctx, token)
	if err != nil {
		return out, err
	}
	if !s.CanPreviewCombinedNile(row, chain, asset) {
		return out, apperror.New(apperror.Unprocessable, nil)
	}
	out.combinedSplit, err = s.splitOrder(ctx, row, actor, balance)
	if err != nil {
		return out, err
	}
	var expires time.Time
	if asset == chainassets.TRONNileTRX {
		out.TRX, err = chain.PreviewMerchantNileTRX(ctx, actor.UserID, wallet, out.ChainUSD, row.ExpiresAt)
		expires = out.TRX.ExpiresAt
	} else {
		out.USDT, err = chain.PreviewMerchantNileUSDT(ctx, actor.UserID, wallet, out.ChainUSD, row.ExpiresAt)
		expires = out.USDT.ExpiresAt
	}
	if err != nil {
		return out, err
	}
	out.InsufficientUSD, err = s.checkSplitFunding(ctx, actor.UserID, out.BalanceUSD, expires.UnixMilli())
	return out, err
}
