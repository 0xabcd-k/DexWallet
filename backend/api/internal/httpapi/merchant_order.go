package httpapi

import (
	"context"
	"github.com/0xabcd-k/DexWallet/backend/event"
	"github.com/shopspring/decimal"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
)

func OrderInput(req *types.CreateMerchantOrderRequest) backoffice.OrderInput {
	return backoffice.OrderInput{OrderNo: req.OrderNo, Title: req.Title, Note: req.Note, AmountUSD: req.AmountUsd, ValidMinutes: req.ValidMinutes, Methods: req.Methods}
}

func OrderData(s *backoffice.Service, r model.MerchantOrder) (types.MerchantOrderData, error) {
	idx, err := s.Idx(backoffice.OrderRealm, r.Id)
	if err != nil {
		return types.MerchantOrderData{}, err
	}
	var paymentIdx, method, fee string
	if r.State == backoffice.OrderPaid {
		paymentIdx, err = s.Idx(backoffice.PaymentRealm, r.Id)
		method, fee = paidMethod(r), r.PaidFeeUsd
	}
	return types.MerchantOrderData{
		PaymentIdx: paymentIdx, PaidMethod: method, FeeUsd: fee, Idx: idx, MerchantName: r.MerchantName, Title: r.Title, AmountUsd: r.AmountUsd.StringFixed(2), Methods: strings.Split(r.Methods, ","),
		State: r.State, ExpiresAt: r.ExpiresAt.UnixMilli(), OrderNo: r.OrderNo, Note: r.Note, ValidMinutes: r.ValidMinutes,
		PayUrl: r.PayUrl, TelegramUrl: r.TelegramUrl, CreatedAt: r.CreatedAt.UnixMilli(),
	}, err
}

func paidMethod(r model.MerchantOrder) string {
	if r.CombinedAttemptId.Valid || r.CombinedBaseId.Valid || r.CombinedTonId.Valid {
		return backoffice.OrderCombined
	}
	if r.TonQuoteIdx.Valid || r.SolQuoteIdx.Valid || r.BaseQuoteIdx.Valid {
		return backoffice.OrderChain
	}
	return backoffice.OrderBalance
}

func solRefundPrincipal(r model.MerchantSolRefund) (sol, usdc, testUSDT string) {
	switch r.AssetId {
	case chainassets.SolanaDevnetSOL:
		sol = decimal.New(r.PrincipalLamports, -9).String()
	case chainassets.SolanaDevnetUSDC:
		usdc = decimal.New(r.PrincipalTokenAtoms, -6).String()
	default:
		testUSDT = decimal.New(r.PrincipalTokenAtoms, -6).String()
	}
	return
}

func OrderReply(ctx context.Context, s *backoffice.Service, row model.MerchantOrder, err error) (*types.MerchantOrderResponse, error) {
	if err != nil {
		return nil, err
	}
	data, err := OrderData(s, row)
	if err != nil {
		return nil, err
	}
	if row.State == backoffice.OrderPaid {
		data.EventVersion = event.MerchantBalancePaidVersion
		if (data.PaidMethod == backoffice.OrderChain || data.PaidMethod == backoffice.OrderCombined) && row.TonQuoteIdx.Valid {
			r, e := s.LatestTONRefund(ctx, row.Id)
			if e != nil {
				return nil, e
			}
			if r.Id != 0 {
				data.RefundIdx, e = s.Idx(backoffice.TONRefundRealm, r.Id)
				if e != nil {
					return nil, e
				}
				data.RefundState, data.RefundTonHash = r.State, r.ReceiveHash.String
				if r.CombinedTonId.Valid {
					data.RefundBalanceUsd = r.BalanceUsd.StringFixed(2)
					data.RefundChainUsd = r.PrincipalUsd.StringFixed(2)
				}
				if r.PrincipalUsdtAtoms > 0 {
					data.RefundTonUsdt = decimal.New(r.PrincipalUsdtAtoms, -6).String()
					data.RefundTonUsdPerUsdt = r.UsdPerUsdt
					data.RefundFundingCapTon = decimal.New(r.FundingCapNano, -9).String()
					if r.State == backoffice.RefundCompleted {
						data.RefundFundingTon = decimal.New(r.FundingNano, -9).String()
					}
				} else {
					data.RefundTon = decimal.New(r.PrincipalNano, -9).String()
				}
				data.RefundAmountUsd, data.RefundFeeCapUsd, data.RefundUsdPerTon = r.PrincipalUsd.Add(r.BalanceUsd).StringFixed(2), r.FeeCapUsd.StringFixed(2), r.UsdPerTon
				data.RefundTonBodyHash = r.BodyHash
				data.RefundFeeCapTon = decimal.New(r.FeeCapNano, -9).String()
				data.RefundReason, data.ReviewReason = r.Reason, r.ReviewReason
				if r.BodyHash != "" {
					data.RefundMerchantGasTon = decimal.New(r.MerchantNano, -9).String()
				}
				if r.State == backoffice.RefundCompleted {
					data.RefundChargedFeeUsd = r.ChargedFeeUsd.Decimal.StringFixed(2)
					data.EventVersion = event.MerchantRefundedVersion
				}
			}
		}
		if (data.PaidMethod == backoffice.OrderChain || data.PaidMethod == backoffice.OrderCombined) && row.BaseQuoteIdx.Valid {
			r, e := s.LatestBaseRefund(ctx, row.Id)
			if e != nil {
				return nil, e
			}
			if r.Id != 0 {
				data.RefundIdx, e = s.Idx(backoffice.BaseRefundRealm, r.Id)
				if e != nil {
					return nil, e
				}
				data.RefundState, data.RefundBaseHash = r.State, r.PayoutHash
				data.RefundEth, data.RefundUsdc = backoffice.BaseRefundPrincipal(r)
				if r.CombinedBaseId.Valid {
					data.RefundBalanceUsd = r.BalanceUsd.StringFixed(2)
					data.RefundChainUsd = r.PrincipalUsd.StringFixed(2)
				}
				data.RefundAmountUsd, data.RefundFeeCapUsd, data.RefundUsdPerEth = r.PrincipalUsd.Add(r.BalanceUsd).StringFixed(2), r.FeeCapUsd.StringFixed(2), r.UsdPerEth
				data.RefundUsdPerUsdc = r.UsdPerUsdc
				data.RefundFeeCapEth = r.FeeCapWei.Shift(-18).String()
				data.RefundReason, data.ReviewReason = r.Reason, r.ReviewReason
				if r.PayoutId.Valid {
					data.RefundMerchantGasEth = r.MerchantWei.Shift(-18).String()
				}
				if r.State == backoffice.RefundCompleted {
					data.RefundChargedFeeUsd = r.ChargedFeeUsd.Decimal.StringFixed(2)
					data.EventVersion = event.MerchantRefundedVersion
				}
			}
		}
		if (data.PaidMethod == backoffice.OrderChain || data.PaidMethod == backoffice.OrderCombined) && row.SolQuoteIdx.Valid {
			r, e := s.LatestSolRefund(ctx, row.Id)
			if e != nil {
				return nil, e
			}
			if r.Id != 0 {
				data.RefundIdx, e = s.Idx(backoffice.SolRefundRealm, r.Id)
				if e != nil {
					return nil, e
				}
				if r.CombinedAttemptId.Valid {
					data.RefundBalanceUsd = r.BalanceUsd.StringFixed(2)
					data.RefundChainUsd = r.PrincipalUsd.StringFixed(2)
				}
				data.RefundAmountUsd, data.RefundFeeCapUsd, data.RefundUsdPerSol = r.PrincipalUsd.Add(r.BalanceUsd).StringFixed(2), r.FeeCapUsd.StringFixed(2), r.UsdPerSol
				if r.PayoutId.Valid {
					data.RefundMerchantGasSol = decimal.New(r.MerchantLamports, -9).String()
				}
				if r.State == backoffice.RefundCompleted {
					data.RefundChargedFeeUsd = r.ChargedFeeUsd.Decimal.StringFixed(2)
					data.EventVersion = event.MerchantRefundedVersion
				}
				if r.PrincipalTokenAtoms > 0 {
					if r.AssetId == chainassets.SolanaDevnetUSDC {
						data.RefundUsdPerUsdc = r.UsdPerToken
					} else {
						data.RefundUsdPerTestUsdt, data.TestUsdtRefundAssetId = r.UsdPerToken, r.AssetId
					}
					data.RefundFundingCapSol, data.RefundFundingCapUsd = decimal.New(r.FundingCapLamports, -9).String(), r.FundingCapUsd.StringFixed(2)
					if r.ChargedFeeUsd.Valid {
						data.RefundChargedFundingUsd = r.ChargedFundingUsd.StringFixed(2)
					}
				}
				data.RefundFeeCapSol = decimal.New(r.FeeCapLamports, -9).String()
				data.RefundReason, data.ReviewReason = r.Reason, r.ReviewReason
				data.RefundSolSignature = r.PayoutSignature
				data.RefundState = r.State
				data.RefundSol, data.RefundUsdc, data.RefundTestUsdt = solRefundPrincipal(r)
			}
		}
		if data.PaidMethod == backoffice.OrderBalance {
			r, e := s.LatestBalanceRefund(ctx, row.Id)
			if e != nil {
				return nil, e
			}
			data.RefundEnabled = s.RefundsEnabled()
			data.RefundableUsd = data.AmountUsd
			if r.Id != 0 {
				data.RefundIdx, e = s.Idx(backoffice.RefundRealm, r.Id)
				if e != nil {
					return nil, e
				}
				data.RefundAttempt, data.RefundAmountUsd, data.RefundState = r.Attempt, r.AmountUsd.StringFixed(2), r.State
				data.RefundReason, data.ReviewReason = r.Reason, r.ReviewReason
				if r.State != backoffice.RefundRejected {
					data.RefundableUsd = "0.00"
				}
				if r.State == backoffice.RefundCompleted {
					data.EventVersion = event.MerchantRefundedVersion
				}
			}
		}
	}
	return &types.MerchantOrderResponse{Code: SuccessCode, Message: "OK", TraceId: TraceID(ctx), Data: data}, nil
}

func CheckoutReply(ctx context.Context, s *backoffice.Service, chain *chainassets.Service, a Authorization, row model.MerchantOrder, err error) (*types.MerchantCheckoutResponse, error) {
	if err != nil {
		return nil, err
	}
	idx, err := s.Idx(backoffice.OrderRealm, row.Id)
	if err != nil {
		return nil, err
	}
	status, err := s.CheckoutStatus(ctx, row, a.Actor)
	if err != nil {
		return nil, err
	}
	data := types.MerchantCheckoutData{
		Idx: idx, MerchantName: row.MerchantName, Title: row.Title, AmountUsd: row.AmountUsd.StringFixed(2),
		Methods: strings.Split(row.Methods, ","), State: row.State, ExpiresAt: row.ExpiresAt.UnixMilli(), ShareToken: row.ShareToken,
		SolPaymentAvailable:     a.CanUseAppChain(ctx) && status.ActiveMerchant && s.CanQuoteSol(row, chain, chainassets.SolanaDevnetSOL),
		SolUsdcPaymentAvailable: a.CanUseAppChain(ctx) && status.ActiveMerchant && s.CanQuoteSol(row, chain, chainassets.SolanaDevnetUSDC),
		BalancePaymentAvailable: status.Available, PaymentIdx: status.PaymentIdx, PaidAt: status.PaidAt,
	}
	progress, err := s.CombinedReturnProgress(ctx, row, a.Actor.UserID)
	if err != nil {
		return nil, err
	}
	for _, release := range progress {
		data.CombinedReturns = append(data.CombinedReturns, types.CombinedReturnProgress{
			ReleasedUsd: release.ReleasedUSD.StringFixed(2), ReleasedAt: release.ReleasedAt.UTC().Format(time.RFC3339Nano),
			PendingCount: release.Pending, ReturnedCount: release.Returned,
		})
	}
	if a.CanUseAppChain(ctx) {
		r, err := s.CurrentCombinedSol(ctx, row, a.Actor.UserID)
		if err != nil {
			return nil, err
		}
		if r != nil && r.AssetID == chainassets.SolanaDevnetUSDC {
			data.CombinedUsdcState = r.State
			if chain.SupportsMerchantSol(r.AssetID) {
				data.CombinedUsdcSigningMessageSha256 = r.SigningMessageSHA256
			}
			data.CombinedUsdcReservedQuoteIdx, data.CombinedUsdcReservedBalanceUsd, data.CombinedUsdcReservedFailureUsd = r.QuoteIdx, r.BalanceUSD, r.FailureCapUSD
			data.CombinedUsdcReservedTotalUsdc, data.CombinedUsdcReservedWallet, data.CombinedUsdcReserveExpiresAt = r.Total, r.Wallet, r.ExpiresAt
		} else if r != nil && r.AssetID == chainassets.SolanaDevnetSOL {
			data.CombinedSolState = r.State
			data.CombinedSolReservedQuoteIdx, data.CombinedSolReservedBalanceUsd, data.CombinedSolReservedFailureUsd = r.QuoteIdx, r.BalanceUSD, r.FailureCapUSD
			data.CombinedSolReservedTotalSol, data.CombinedSolReservedWallet, data.CombinedSolReserveExpiresAt = r.Total, r.Wallet, r.ExpiresAt
		} else if r != nil {
			data.CombinedTokenReservedAssetId = r.AssetID
			data.CombinedTokenState = r.State
			if chain.SupportsMerchantSol(r.AssetID) {
				data.CombinedTokenSigningMessageSha256 = r.SigningMessageSHA256
			}
			data.CombinedTokenReservedQuoteIdx, data.CombinedTokenReservedBalanceUsd, data.CombinedTokenReservedFailureUsd = r.QuoteIdx, r.BalanceUSD, r.FailureCapUSD
			data.CombinedTokenReservedTotalToken, data.CombinedTokenReservedWallet, data.CombinedTokenReserveExpiresAt = r.Total, r.Wallet, r.ExpiresAt
		}
		data.TonPaymentState, data.TonDispatchHash, data.TonChangeDueNano = status.TONState, status.TONHash, status.TONChange
		data.TonChangeDueUsdt, data.TonChangeFundingNano, data.TonChangeNetworkNano = status.TONChangeUSDT, status.TONChangeFundingNano, status.TONChangeNetworkNano
		data.TonChangeFailureState = status.TONChangeFailureState
		data.TonChangeReceiveHash, data.TonChangeChargedUsd, data.TonChangeNetNano = status.TONChangeReceive, status.TONChangeCharged, status.TONChangeNet
		data.TonFailureCapUsd, data.TonFailureChargedUsd, data.TonFailureOutcome = status.TONFailureCap, status.TONFailureCharged, status.TONFailureOutcome
		data.TonUsdtPreviewAvailable = status.ActiveMerchant && s.CanPreviewTONUSDT(row, chain)
		data.TonPreviewAvailable = status.ActiveMerchant && s.CanPreviewTON(row, chain)
		data.CombinedTonUsdtPreviewAvailable = status.ActiveMerchant && s.CanPreviewCombinedTONUSDT(row, chain)
		data.CombinedTonUsdtPaymentAvailable = data.CombinedTonUsdtPreviewAvailable && chain.SupportsCombinedTONExecution(chainassets.TONDepositTestUSDT)
		data.CombinedTonUsdtReservedQuoteIdx = status.TONUSDTReservedQuoteIdx
		data.CombinedTonPreviewAvailable = status.ActiveMerchant && s.CanPreviewCombinedTON(row, chain)
		data.CombinedTonPaymentAvailable = data.CombinedTonPreviewAvailable && chain.SupportsMerchantTONExecution()
		data.CombinedTonReservedQuoteIdx, data.CombinedTonBalanceUsd = status.TONReservedQuoteIdx, status.TONBalanceUSD
		data.CombinedNileTrxPreviewAvailable = status.ActiveMerchant && s.CanPreviewCombinedNile(row, chain, chainassets.TRONNileTRX)
		data.CombinedNileUsdtPreviewAvailable = status.ActiveMerchant && s.CanPreviewCombinedNile(row, chain, chainassets.NileWithdrawalUSDT)
		data.NileUsdtPreviewAvailable = status.ActiveMerchant && s.CanPreviewNileUSDT(row, chain)
		data.CombinedBaseEthPreviewAvailable = status.ActiveMerchant && s.CanPreviewCombinedBase(row, chain, chainassets.BaseSepoliaETH)
		data.CombinedBaseUsdcPreviewAvailable = status.ActiveMerchant && s.CanPreviewCombinedBase(row, chain, baseusdc.AssetID)
		data.CombinedSolPreviewAvailable = status.ActiveMerchant && s.CanPreviewCombinedSol(row, chain, chainassets.SolanaDevnetSOL)
		data.CombinedUsdcPreviewAvailable = status.ActiveMerchant && s.CanPreviewCombinedSol(row, chain, chainassets.SolanaDevnetUSDC)
		data.NileTrxPreviewAvailable = status.ActiveMerchant && s.CanPreviewNileTRX(row, chain)
		data.BaseUsdcAvailable = status.ActiveMerchant && s.CanQuoteBase(row, chain, baseusdc.AssetID)
		data.BaseEthAvailable = status.ActiveMerchant && s.CanQuoteBase(row, chain, chainassets.BaseSepoliaETH)
		b := status.Base
		data.BaseState, data.BaseHash, data.BaseNetworkFeeWei = b.State, b.Hash, b.FeeWei
		data.BaseAssetId = b.AssetID
		data.BasePaymentCapUsd, data.BaseChangeCapUsd = b.PaymentCapUSD, b.ChangeCapUSD
		attempt, err := s.CurrentCombinedBase(ctx, row, a.Actor.UserID)
		if err != nil {
			return nil, err
		}
		if attempt != nil {
			q := attempt.Quote
			data.BaseAssetId = q.AssetID
			if q.AssetID == baseusdc.AssetID {
				data.CombinedBaseUsdcState, data.CombinedBaseUsdcQuoteIdx = attempt.State, q.QuoteIdx
				data.CombinedBaseUsdcBalanceUsd, data.CombinedBaseUsdcWallet = q.CombinedBalanceUSD, q.WalletAddress
				data.CombinedBaseUsdcTotal, data.CombinedBaseUsdcExpiresAt = q.PayQuantity, q.ExpiresAt
			} else {
				data.CombinedBaseEthState, data.CombinedBaseEthQuoteIdx = attempt.State, q.QuoteIdx
				data.CombinedBaseEthBalanceUsd, data.CombinedBaseEthWallet = q.CombinedBalanceUSD, q.WalletAddress
				data.CombinedBaseEthTotal, data.CombinedBaseEthExpiresAt = q.PayQuantity, q.ExpiresAt
			}
			data.BasePaymentCapUsd, data.BaseChangeCapUsd = q.BasePaymentCapUSD, q.BaseChangeCapUSD
		}
		data.BasePaymentGasOutcome, data.BaseChangeGasOutcome = b.PaymentOutcome, b.ChangeOutcome
		data.BasePaymentChargedUsd, data.BaseChangeChargedUsd = b.PaymentChargedUSD, b.ChangeChargedUSD
		if b.AssetID == chainassets.BaseSepoliaETH {
			data.BaseGrossEth, data.BaseChargedEth, data.BaseRefundEth = b.Gross, b.Charged, b.Refund
		} else {
			data.BaseGrossUsdc, data.BaseChargedUsdc, data.BaseRefundUsdc = b.Gross, b.Charged, b.Refund
		}
		data.BaseRefundState, data.BaseRefundHash = b.RefundState, b.RefundHash
		data.BaseRefundNetworkFeeWei = b.RefundFeeWei
		for _, prior := range b.PriorRefunds {
			data.BasePriorRefunds = append(data.BasePriorRefunds, types.BaseRefundAttempt{Attempt: prior.Attempt + 1, Hash: prior.Hash, FeeWei: prior.FeeWei})
		}
		data.BaseFeeOutsideBudgetWei, data.BaseFeeRoundingUsd = b.OutsideWei, b.RoundingUSD
		if id := chain.MerchantTestUSDTAssetID(); id != "" && status.ActiveMerchant {
			if s.CanQuoteSol(row, chain, id) {
				data.SolTestUsdtAssetId = id
			}
			if s.CanPreviewCombinedSol(row, chain, id) {
				data.CombinedTestUsdtAssetId = id
			}
		}
		data.SolTokenAssetId, data.SolPaidToken, data.SolChargedFeeToken = status.SolTokenAssetID, status.SolPaidToken, status.SolChargedFeeToken
		if status.SolTokenAssetID == chainassets.SolanaDevnetUSDC {
			data.SolPaidUsdc, data.SolChargedFeeUsdc = status.SolPaidToken, status.SolChargedFeeToken
		}
		data.SolFailureFeeCapUsd, data.SolFailureFeeOutcome, data.SolFailureFeeChargedUsd = status.SolFailureFeeCapUSD, status.SolFailureFeeOutcome, status.SolFailureFeeChargedUSD
		data.SolAttemptStatus, data.SolTxSignature, data.SolNetworkFee = status.SolAttemptStatus, status.SolTxSignature, status.SolNetworkFee
	}
	if status.PaymentIdx != "" {
		data.PaidMethod = paidMethod(row)
		if data.PaidMethod == backoffice.OrderBalance || a.CanUseAppChain(ctx) {
			data.ReturnUrl = status.ReturnURL
		}
		if a.CanUseAppChain(ctx) && (data.PaidMethod == backoffice.OrderChain || data.PaidMethod == backoffice.OrderCombined) && row.TonQuoteIdx.Valid {
			r, e := s.LatestTONRefund(ctx, row.Id)
			if e != nil {
				return nil, e
			}
			if r.Id != 0 {
				data.RefundIdx, e = s.Idx(backoffice.TONRefundRealm, r.Id)
				if e != nil {
					return nil, e
				}
				data.RefundState, data.RefundTonHash = r.State, r.ReceiveHash.String
				if r.CombinedTonId.Valid {
					data.RefundBalanceUsd = r.BalanceUsd.StringFixed(2)
				}
				if r.PrincipalUsdtAtoms > 0 {
					data.RefundTonUsdt = decimal.New(r.PrincipalUsdtAtoms, -6).String()
				} else {
					data.RefundTon = decimal.New(r.PrincipalNano, -9).String()
				}
			}
		}
		if a.CanUseAppChain(ctx) && (data.PaidMethod == backoffice.OrderChain || data.PaidMethod == backoffice.OrderCombined) && row.BaseQuoteIdx.Valid {
			r, e := s.LatestBaseRefund(ctx, row.Id)
			if e != nil {
				return nil, e
			}
			if r.Id != 0 {
				data.RefundIdx, e = s.Idx(backoffice.BaseRefundRealm, r.Id)
				if e != nil {
					return nil, e
				}
				data.RefundState, data.RefundBaseHash = r.State, r.PayoutHash
				data.RefundEth, data.RefundUsdc = backoffice.BaseRefundPrincipal(r)
				if r.CombinedBaseId.Valid {
					data.RefundBalanceUsd = r.BalanceUsd.StringFixed(2)
				}
			}
		}
		if a.CanUseAppChain(ctx) && (data.PaidMethod == backoffice.OrderChain || data.PaidMethod == backoffice.OrderCombined) && row.SolQuoteIdx.Valid {
			r, e := s.LatestSolRefund(ctx, row.Id)
			if e != nil {
				return nil, e
			}
			if r.Id != 0 {
				data.RefundIdx, e = s.Idx(backoffice.SolRefundRealm, r.Id)
				if e != nil {
					return nil, e
				}
				if r.CombinedAttemptId.Valid {
					data.RefundBalanceUsd = r.BalanceUsd.StringFixed(2)
				}
				data.RefundSolSignature = r.PayoutSignature
				data.RefundState = r.State
				data.RefundSol, data.RefundUsdc, data.RefundTestUsdt = solRefundPrincipal(r)
			}
		}
		if data.PaidMethod == backoffice.OrderBalance {
			r, e := s.LatestBalanceRefund(ctx, row.Id)
			if e != nil {
				return nil, e
			}
			if r.Id != 0 {
				data.RefundIdx, e = s.Idx(backoffice.RefundRealm, r.Id)
				if e != nil {
					return nil, e
				}
				data.RefundAmountUsd, data.RefundState = r.AmountUsd.StringFixed(2), r.State
			}
		}
		data.FeeUsd = row.PaidFeeUsd
	}
	return &types.MerchantCheckoutResponse{Code: SuccessCode, Message: "OK", TraceId: TraceID(ctx), Data: data}, nil
}

func CombinedSolReservationReply(ctx context.Context, r backoffice.CombinedSolReservation, err error) (*types.MerchantCombinedSolReservationResponse, error) {
	if err != nil {
		return nil, err
	}
	return &types.MerchantCombinedSolReservationResponse{Code: SuccessCode, Message: "OK", TraceId: TraceID(ctx), Data: types.MerchantCombinedSolReservationData{
		QuoteIdx: r.QuoteIdx, State: r.State, BalanceUsd: r.BalanceUSD, FailureFeeCapUsd: r.FailureCapUSD, TotalSol: r.Total, WalletAddress: r.Wallet, ExpiresAt: r.ExpiresAt,
	}}, nil
}

func CombinedUsdcReservationReply(ctx context.Context, r backoffice.CombinedSolReservation, err error) (*types.MerchantCombinedUsdcReservationResponse, error) {
	if err != nil {
		return nil, err
	}
	return &types.MerchantCombinedUsdcReservationResponse{Code: SuccessCode, Message: "OK", TraceId: TraceID(ctx), Data: types.MerchantCombinedUsdcReservationData{
		QuoteIdx: r.QuoteIdx, State: r.State, BalanceUsd: r.BalanceUSD, FailureFeeCapUsd: r.FailureCapUSD, TotalUsdc: r.Total, WalletAddress: r.Wallet, ExpiresAt: r.ExpiresAt,
	}}, nil
}

func CombinedSolTokenReservationReply(ctx context.Context, r backoffice.CombinedSolReservation, err error) (*types.MerchantCombinedSolTokenReservationResponse, error) {
	if err != nil {
		return nil, err
	}
	return &types.MerchantCombinedSolTokenReservationResponse{Code: SuccessCode, Message: "OK", TraceId: TraceID(ctx), Data: types.MerchantCombinedSolTokenReservationData{
		QuoteIdx: r.QuoteIdx, State: r.State, BalanceUsd: r.BalanceUSD, FailureFeeCapUsd: r.FailureCapUSD, TotalToken: r.Total, AssetId: r.AssetID, WalletAddress: r.Wallet, ExpiresAt: r.ExpiresAt,
	}}, nil
}
