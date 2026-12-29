// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/shopspring/decimal"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type AdminTreasuryMovesLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAdminTreasuryMovesLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AdminTreasuryMovesLogic {
	return &AdminTreasuryMovesLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *AdminTreasuryMovesLogic) AdminTreasuryMoves(req *types.AdminTreasuryMovesRequest) (resp *types.AdminTreasuryMovesResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx
	items, more, enabled, err := s.Backoffice.AdminTreasuryMoves(l.ctx, a.Actor, req.Network, req.Scope, req.Page)
	if err != nil {
		return nil, err
	}
	data := types.AdminTreasuryMovesData{Enabled: enabled, HasMore: more, Items: make([]types.TreasuryMove, 0, len(items))}
	for _, row := range items {
		item, e := moveData(s.Backoffice, a.Actor, row)
		if e != nil {
			return nil, e
		}
		item.CanReview = item.CanReview && enabled
		item.CanCancel = item.CanCancel && enabled
		data.Items = append(data.Items, item)
	}
	return &types.AdminTreasuryMovesResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}

func moveData(s *domain.Service, a domain.Actor, r domain.TreasuryMove) (v types.TreasuryMove, err error) {
	v = types.TreasuryMove{Network: r.Network, Purpose: r.Purpose, State: r.State, AssetId: r.AssetId, Sender: r.Sender, Recipient: r.Recipient,
		FeeSol: domain.MoveSOL(r.FeeLamports), FundingSol: domain.MoveSOL(r.FundingLamports),
		Reason: r.Reason, ReviewReason: r.ReviewReason, CancelReason: r.CancelReason,
		CreatedAt: r.CreatedAt.UnixMilli(), UpdatedAt: r.UpdatedAt.UnixMilli(),
		CanReview: a.ID != r.ApplicantId && r.State == domain.MovePending,
		CanCancel: a.ID == r.ApplicantId && (r.State == domain.MovePending || r.State == domain.MoveApproved)}
	v.Signature = r.PayoutSignature
	if r.FinishedAt.Valid {
		v.FinishedAt = r.FinishedAt.Time.UnixMilli()
		v.ActualFeeSol = domain.MoveSOL(r.ActualFeeLamports)
		v.FundedSol = domain.MoveSOL(r.FundedLamports)
	}
	if r.Network == chainassets.TONTestnet {
		ton := func(nano int64) string { return decimal.New(nano, -9).String() }
		v.FeeSol, v.ActualFeeSol, v.FundingSol, v.FundedSol = "", "", "", ""
		v.FeeCapTon, v.EstimatedFeeTon = ton(r.FeeCapNano), ton(r.EstimatedFeeNano)
		if r.AssetId == chainassets.TONTestnetNative {
			v.EstimatedGainTon = ton(r.EstimatedGainNano)
		} else if r.EstimatedFundingNano > 0 {
			v.EstimatedFundingTon = ton(r.EstimatedFundingNano)
		}
		if r.ActualFeeNano.Valid {
			v.ActualFeeTon, v.StorageTon = ton(r.ActualFeeNano.Int64), ton(r.StorageNano)
			if r.AssetId == chainassets.TONTestnetNative {
				v.ActualGainTon = ton(r.ActualGainNano)
			} else if r.EstimatedFundingNano > 0 || r.FundedNano > 0 {
				v.FundedTon = ton(r.FundedNano)
			}
		}
	} else if r.Network == chainassets.TRONNile {
		trx := func(sun int64) string { return decimal.New(sun, -6).String() }
		v.FeeSol, v.ActualFeeSol, v.FundingSol, v.FundedSol = "", "", "", ""
		v.FeeCapTrx, v.EstimatedFeeTrx = trx(r.FeeCapSun), trx(r.EstimatedFeeSun)
		if r.EnergyLimitSun > 0 {
			v.EnergyLimitTrx = trx(r.EnergyLimitSun)
		}
		if r.FirstReceiptFeeSun > 0 {
			v.FirstReceiptFeeTrx = trx(r.FirstReceiptFeeSun)
		}
		if r.ActualFeeSun.Valid {
			v.ActualFeeTrx = trx(r.ActualFeeSun.Int64)
		}
	} else if r.FeeWei != "" {
		v.FeeSol, v.ActualFeeSol, v.FundingSol, v.FundedSol = "", "", "", ""
		if v.FeeEth, err = domain.MoveETH(r.FeeWei); err != nil {
			return
		}
		if r.FinishedAt.Valid {
			if v.ActualFeeEth, err = domain.MoveETH(r.ActualFeeWei); err != nil {
				return
			}
		}
	}
	if r.ReviewedAt.Valid {
		v.ReviewedAt = r.ReviewedAt.Time.UnixMilli()
	}
	if v.Idx, err = s.Idx(domain.TreasuryMoveRealm, r.Id); err != nil {
		return
	}
	if v.ApplicantIdx, err = s.Idx(domain.Admin, r.ApplicantId); err != nil {
		return
	}
	if v.ReviewerIdx, err = s.Idx(domain.Admin, r.ReviewerId); err != nil {
		return
	}
	v.Quantity, err = domain.MoveQuantity(r)
	return
}
