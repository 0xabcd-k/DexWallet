// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package chainassets

import (
	"context"
	"errors"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	assets "github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"

	"github.com/zeromicro/go-zero/core/logx"
)

type DepositQuotePreviewLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewDepositQuotePreviewLogic(ctx context.Context, svcCtx *svc.ServiceContext) *DepositQuotePreviewLogic {
	return &DepositQuotePreviewLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *DepositQuotePreviewLogic) DepositQuotePreview(req *types.DepositQuoteRequest) (resp *types.DepositQuoteResponse, err error) {
	authorization, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	if l.svcCtx.ChainAssets == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	// Gross and net inputs are mutually exclusive. An old app must not
	// silently sign a new order using a different meaning for its input.
	if req.BeneficiaryIdx != "" && (req.GrossUsd == "" || req.TargetUsd != "") ||
		req.BeneficiaryIdx == "" && (req.TargetUsd == "" || req.GrossUsd != "") {
		return nil, apperror.New(apperror.InvalidArgument, errors.New("expected grossUsd for a beneficiary or targetUsd for self"))
	}
	var q assets.DepositPreview
	if req.BeneficiaryIdx != "" {
		id, err := l.svcCtx.UserIdx.Decode(req.BeneficiaryIdx)
		if err != nil {
			return nil, apperror.New(apperror.InvalidArgument, err)
		}
		target, err := l.svcCtx.Transfers.Target(l.ctx, authorization.Actor, id)
		if err != nil {
			return nil, err
		}
		beneficiary := assets.DepositBeneficiary{UserID: target.Id, Idx: req.BeneficiaryIdx}
		quote, err := l.svcCtx.ChainAssets.PreviewBeneficiaryDeposit(l.ctx, authorization.Actor.UserID, beneficiary, req.AssetId, req.GrossUsd, req.WalletAddress)
		if err != nil {
			return nil, err
		}
		q = quote
	} else if req.WalletAddress == "" {
		q, err = l.svcCtx.ChainAssets.PreviewDepositContext(l.ctx, req.AssetId, req.TargetUsd, time.Now())
	} else {
		q, err = l.svcCtx.ChainAssets.PreviewWalletDeposit(l.ctx, authorization.Actor.UserID, req.AssetId, req.TargetUsd, req.WalletAddress)
	}
	if err != nil {
		return nil, err
	}
	if req.SupportsTonGasReserve && q.TON != nil && l.svcCtx.DepositConfirmations != nil {
		if err := deposit.OfferTONReserve(l.ctx, l.svcCtx.Accounts, authorization.Actor.UserID, &q); err != nil {
			return nil, err
		}
	}
	if req.SupportsBaseGasReserve && q.BaseValidBefore > 0 {
		if err := deposit.OfferBaseGasReserve(l.ctx, l.svcCtx.Accounts, authorization.Actor.UserID, &q); err != nil {
			return nil, err
		}
	}
	if req.SupportsSolGasReserve && q.SolOrderIdx != "" {
		if err := deposit.OfferSolGasReserve(l.ctx, l.svcCtx.Accounts, authorization.Actor.UserID, &q); err != nil {
			return nil, err
		}
	}
	if q.WalletAddress != "" && l.svcCtx.DepositConfirmations != nil {
		q, err = l.svcCtx.DepositConfirmations.Offer(l.ctx, authorization.Actor.UserID, q)
		if err != nil {
			return nil, err
		}
	}
	if time.Now().UnixMilli() >= q.ExpiresAt {
		return nil, apperror.New(apperror.ServiceUnavailable, errors.New("deposit quote expired during preview"))
	}
	return &types.DepositQuoteResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx),
		Data: depositQuoteData(q)}, nil
}

func depositQuoteData(q assets.DepositPreview) types.DepositQuoteData {
	var recipient, payer string
	if q.SolOrderIdx != "" {
		recipient, payer = q.Recipient, q.FeePayer
	}
	var baseRecipient, basePayer, depositETHRate string
	if q.BaseFailureFeeCapUSD != "" {
		depositETHRate = q.GasUSDPerCoin
	}
	if q.BaseValidBefore > 0 {
		baseRecipient, basePayer = q.Recipient, q.FeePayer
	}
	var ref, tronRecipient, owner string
	var refTime int64
	if q.TRONReference != nil {
		ref, refTime, tronRecipient, owner = q.TRONReference.ID, q.TRONReference.Timestamp, q.Recipient, q.FeePayer
	}
	var tonRate string
	if q.TONFailureFeeCapUSD != "" {
		tonRate = q.GasUSDPerCoin
	}
	var tonUntil, tonSeq int64
	var tonRecipient, tonAuth, tonSimulated, tonCode, tonSenderPaid string
	tonSenderPaid = q.EstimatedSenderPaidGas
	if q.TON != nil && q.QuoteIdx != "" {
		tonSenderPaid = q.TON.SenderPaidGas
		tonSimulated, tonCode = q.TON.SimulatedGas, q.TON.JettonWalletCode
		tonUntil, tonSeq, tonRecipient, tonAuth = int64(q.TON.ValidUntil), int64(q.TON.UserSeqno), q.Recipient, q.TON.AuthorizationHash
	}
	return types.DepositQuoteData{TonFailureFeeCapUsd: q.TONFailureFeeCapUSD, TonGasUsdPerTon: tonRate, GrossUsd: q.GrossUSD, BaseGasUsdPerEth: depositETHRate, BaseFailureFeeCapUsd: q.BaseFailureFeeCapUSD, SolFailureFeeCapUsd: q.SolFailureFeeCapUSD, FeeFundingPending: q.FeeFundingPending, BeneficiaryIdx: q.Beneficiary.PublicIdx(), TonSenderPaidGas: tonSenderPaid, TonJettonWalletCode: tonCode, TonSimulatedGas: tonSimulated, TonValidUntil: tonUntil, TonUserSeqno: tonSeq, TonRecipient: tonRecipient, TonAuthorizationHash: tonAuth, TronRefBlock: ref, TronRefTime: refTime, TronRecipient: tronRecipient, TronResourceOwner: owner, BaseValidBefore: q.BaseValidBefore, BaseRecipient: baseRecipient, BaseFeePayer: basePayer, SolOrderIdx: q.SolOrderIdx, SolRecipient: recipient, SolFeePayer: payer, QuoteIdx: q.QuoteIdx, MaxGas: q.MaxGas, AssetId: q.AssetID, TargetUsd: q.TargetUSD, UsdPerCoin: q.USDPerCoin,
		PayQuantity: q.PayQuantity, GasAssetId: q.GasAssetID, EstimatedGas: q.EstimatedGas, GasUsd: q.GasUSD,
		NetUsd: q.NetUSD, RateVersion: q.Version, RateSource: q.RateSource, AsOf: q.AsOf, QuotedAt: q.QuotedAt, ExpiresAt: q.ExpiresAt,
		EmulatedMessageHash: q.EmulatedMessageHash, RelayAttached: q.RelayAttached, RelaySurplus: q.RelaySurplus, JettonExcess: q.JettonExcess,
		DelegatedEnergy: q.DelegatedEnergy, DelegatedBandwidth: q.DelegatedBandwidth, AccountFunding: q.AccountFunding, AccountFundingUsd: q.AccountFundingUSD,
		WalletFeePreview: q.WalletFeePreview, WalletAddress: q.WalletAddress, MessageSha256: q.MessageSHA256, FeeBlockHash: q.FeeBlockHash, CanSubmit: false,
	}
}
