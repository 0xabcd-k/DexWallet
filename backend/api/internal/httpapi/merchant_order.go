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
	if err != nil {
		return types.MerchantOrderData{}, err
	}
	var paymentIdx, method, fee string
	if r.State == backoffice.OrderPaid {
		paymentIdx, err = s.Idx(backoffice.PaymentRealm, r.Id)
		method, fee = backoffice.OrderBalance, "0.00"
	}
	return types.MerchantOrderData{
		PaymentIdx: paymentIdx, PaidMethod: method, FeeUsd: fee, Idx: idx, MerchantName: r.MerchantName, Title: r.Title, AmountUsd: r.AmountUsd.StringFixed(2), Methods: strings.Split(r.Methods, ","),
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

func CheckoutReply(ctx context.Context, s *backoffice.Service, a Authorization, row model.MerchantOrder, err error) (*types.MerchantCheckoutResponse, error) {
	if err != nil {
		return nil, err
	}
	idx, err := s.Idx(backoffice.OrderRealm, row.Id)
	if err != nil {
		return nil, err
	}
	balance, err := s.BalanceCheckout(ctx, row, a.Actor)
	if err != nil {
		return nil, err
	}
	data := types.MerchantCheckoutData{
		Idx: idx, MerchantName: row.MerchantName, Title: row.Title, AmountUsd: row.AmountUsd.StringFixed(2),
		Methods: strings.Split(row.Methods, ","), State: row.State, ExpiresAt: row.ExpiresAt.UnixMilli(), ShareToken: row.ShareToken,
		BalancePaymentAvailable: balance.Available, PaymentIdx: balance.PaymentIdx, PaidAt: balance.PaidAt,
	}
	if balance.PaymentIdx != "" {
		data.PaidMethod = backoffice.OrderBalance
		data.FeeUsd = "0.00"
	}
	return &types.MerchantCheckoutResponse{Code: SuccessCode, Message: "OK", TraceId: TraceID(ctx), Data: data}, nil
}
