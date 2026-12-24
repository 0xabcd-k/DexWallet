package chainsend

import (
	"context"
	"crypto/ed25519"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const TONSurplusPrefix = "ton-surplus:"

type TONSurplusSettlement interface {
	ValidateTONSurplus(context.Context, *model.ChainSendIntent) error
	SettleTONSurplus(context.Context, *model.ChainSendIntent, chainreceipt.TONNativeWithdrawalCost) error
	SettleTONUSDTSurplus(context.Context, *model.ChainSendIntent, chainreceipt.TONJettonWithdrawalCost) error
	FailTONSurplus(context.Context, *model.ChainSendIntent, *chainreceipt.TONWithdrawalFailure) error
}

func (s *TON) WithTONSurplus(surplus TONSurplusSettlement) { s.surplus = surplus }

func (s *TON) InsertTONSurplus(ctx context.Context, tx sqlx.Session, req string, q chainassets.TONWithdrawalPreview, key ed25519.PrivateKey) (int64, string, error) {
	if !strings.HasPrefix(req, TONSurplusPrefix) || s.surplus == nil {
		return 0, "", ErrConflict
	}
	return s.insertNativeTransfer(ctx, tx, req, q, key)
}

func (s *TON) InsertTONUSDTSurplus(ctx context.Context, tx sqlx.Session, req string, q chainassets.TONUSDTWithdrawalPreview, key ed25519.PrivateKey) (int64, string, error) {
	if !strings.HasPrefix(req, TONSurplusPrefix) || s.surplus == nil {
		return 0, "", ErrConflict
	}
	return s.insertJetton(ctx, tx, req, q, key)
}

func (s *TON) checkSurplus(ctx context.Context, r *model.ChainSendIntent) error {
	if r.RecoveryState == RecoveryFailed {
		return ErrTONWithdrawalFailed
	}
	if s.surplus == nil || !chainassets.IsTONWithdrawalAsset(r.AssetId) || r.State == Prepared ||
		r.AssetId == tonAsset && r.JettonJson != jettonJSON(JettonTransfer{}) ||
		r.AssetId == chainassets.TONDepositTestUSDT && view(r).Jetton.Master != chainassets.TONDepositTestMaster {
		return ErrConflict
	}
	return s.surplus.ValidateTONSurplus(ctx, r)
}
