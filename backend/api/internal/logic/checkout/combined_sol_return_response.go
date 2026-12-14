package checkout

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/solreturn"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/shopspring/decimal"
)

func combinedReturnService(ctx context.Context, s *svc.ServiceContext) (*solreturn.Service, user.Actor, error) {
	a, e := httpapi.Authorized(ctx)
	if e != nil {
		return nil, user.Actor{}, e
	}
	if s.Backoffice == nil {
		return nil, a.Actor, apperror.New(apperror.ServiceUnavailable, nil)
	}
	returns := s.Backoffice.CombinedSolReturns()
	if returns == nil {
		return nil, a.Actor, apperror.New(apperror.ServiceUnavailable, nil)
	}
	return returns, a.Actor, nil
}
func combinedReturnView(r solreturn.Case) types.CombinedSolReturnData {
	qty, _ := decimal.NewFromString(r.Atoms)
	d := types.CombinedSolReturnData{Signature: r.Signature, Instruction: r.Instruction, AssetId: r.AssetID, Responsibility: r.Responsibility, State: "review", ReturnSignature: r.PayoutSignature.String}
	if _, token := chainassets.SolanaTokenMint(r.AssetID); token {
		if r.AssetID == chainassets.SolanaDevnetUSDC {
			d.AmountUsdc = qty.Shift(-6).String()
		} else {
			d.AmountToken = qty.Shift(-6).String()
		}
		if r.FeeQuoteIdx.Valid {
			d.FundingCapUsd = r.FundingCapUsd.StringFixed(2)
			if r.FundingCapLamports > 0 {
				d.FundingCapSol = decimal.New(r.FundingCapLamports, -9).String()
			}
		}
		if r.ReturnedAt.Valid && (r.Funded.Int64 > 0 || r.FundingCapLamports > 0) {
			d.FundedSol = decimal.New(r.Funded.Int64, -9).String()
			d.ChargedFundingUsd = r.ChargedFundingUsd.StringFixed(2)
		}
	} else {
		d.AmountSol = qty.Shift(-9).String()
	}
	if r.Eligibility == model.CombinedReturnVerified {
		d.RefundAddress = r.Source
	}
	if r.FeeQuoteIdx.Valid {
		d.FeeRule = r.FeeRule
		if !r.AuthorizedAt.Valid {
			d.FeeRule = solreturn.Cumulative
		}
		if r.PriorPayerFee > 0 {
			d.PriorPayerFeeSol = decimal.New(r.PriorPayerFee, -9).String()
			if !r.ReturnedAt.Valid {
				d.RemainingFeeSol = decimal.New(max(0, r.FeeCapLamports.Int64-r.PriorPayerFee), -9).String()
			}
		}
		d.FeeQuoteIdx = r.FeeQuoteIdx.String
		d.FeeCapUsd = r.FeeCapUsd.Decimal.StringFixed(2)
		d.FeeSol = decimal.New(r.FeeCapLamports.Int64, -9).String()
		d.UsdPerSol = r.UsdPerSol.Decimal.String()
		d.ExpiresAt = r.QuoteExpiresAt.Time.UnixMilli()
	}
	switch {
	case r.ReturnedAt.Valid:
		d.State = "returned"
		d.ChargedUsd = r.ChargedUsd.Decimal.StringFixed(2)
		d.FeeSol = decimal.New(r.PaidFeeLamports.Int64, -9).String()
	case r.PayoutOutcome.String == solreturn.ExpiredUnpaid:
		d.State = "expired_unpaid"
		d.FeeSol = "0"
	case r.PayoutOutcome.String == solreturn.FinalFailure:
		d.State = "refund_failed"
		d.FeeSol = decimal.New(r.ActiveNetworkFee.Int64, -9).String()
		if r.ActiveFeeBearer.String != "" {
			d.State = "retry_pending"
		}
	case r.PayoutRecovery.String == chainsend.RecoveryReview || r.PayoutRecovery.String == chainsend.RecoveryFailed:
		d.State = "payout_review"
	case r.PayoutId.Valid:
		d.State = "signed"
	case r.AuthorizedAt.Valid || r.Responsibility == model.CombinedReturnPlatform:
		d.State = "authorized"
	case r.Responsibility == model.CombinedReturnPayer:
		d.State = "needs_consent"
	}
	return d
}
