package httpapi

import (
	"context"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
)

func OrderInput(req *types.CreateMerchantOrderRequest) backoffice.OrderInput {
	return backoffice.OrderInput{OrderNo: req.OrderNo, Title: req.Title, Note: req.Note, AmountUSD: req.AmountUsd, ValidMinutes: req.ValidMinutes, Methods: req.Methods}
}

func OrderData(s *backoffice.Service, r model.MerchantOrder) (types.MerchantOrderData, error) {
	idx, err := s.Idx(backoffice.OrderRealm, r.Id)
	return types.MerchantOrderData{
		Idx: idx, MerchantName: r.MerchantName, Title: r.Title, AmountUsd: r.AmountUsd.StringFixed(2), Methods: strings.Split(r.Methods, ","),
		State: r.State, ExpiresAt: r.ExpiresAt.UnixMilli(), OrderNo: r.OrderNo, Note: r.Note, ValidMinutes: r.ValidMinutes,
		PayUrl: r.PayUrl, TelegramUrl: r.TelegramUrl, CreatedAt: r.CreatedAt.UnixMilli(),
	}, err
}

func OrderReply(ctx context.Context, s *backoffice.Service, row model.MerchantOrder, err error) (*types.MerchantOrderResponse, error) {
	if err != nil {
		return nil, err
	}
	data, err := OrderData(s, row)
	if err != nil {
		return nil, err
	}
	return &types.MerchantOrderResponse{Code: SuccessCode, Message: "OK", TraceId: TraceID(ctx), Data: data}, nil
}
