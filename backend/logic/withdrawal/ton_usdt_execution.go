package withdrawal

import (
	"context"
	"crypto/ed25519"
	"errors"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	sendmodel "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	model "github.com/0xabcd-k/DexWallet/backend/model/withdrawal"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func (s *Service) AuthorizeTONUSDT(ctx context.Context, id int64, recipient, total string, key ed25519.PrivateKey, out *chainsend.TON) (*model.UsdWithdrawal, error) {
	r, err := model.NewUsdWithdrawalModel(s.conn).FindOne(ctx, id)
	if err != nil {
		return nil, err
	}
	if r.AssetId != chainassets.TONDepositTestUSDT || r.Recipient != recipient || r.TotalUsd.StringFixed(2) != total {
		return nil, chainsend.ErrConflict
	}
	if r.TonIntentId.Valid {
		return r, nil
	}
	if r.Status != Ready || !r.HoldId.Valid {
		return nil, chainsend.ErrConflict
	}
	if r.TonStorageRule != TONUSDTSuccessRule {
		return s.authorizePayout(ctx, r, true, nil)
	}
	if err = s.allowed(r.AssetId, r.TotalUsd); err != nil {
		return nil, err
	}
	if s.cfg.sender(r.AssetId) != r.Sender {
		return nil, chainsend.ErrConflict
	}
	q, err := s.previewTONUSDT(ctx, r.UserId, recipient, r.TonPublicKey, r.TotalUsd)
	var appErr *apperror.Error
	requote := errors.Is(err, chainassets.ErrTONWithdrawalFeeBudget) || errors.As(err, &appErr) && (appErr.Code == apperror.WithdrawalBudgetTooLow || appErr.Code == apperror.InvalidArgument)
	if err != nil && !requote {
		return nil, err
	}
	if err == nil {
		if q.Sender != r.Sender || q.Recipient != r.Recipient || q.PublicKey != r.TonPublicKey {
			return nil, chainsend.ErrConflict
		}
		requote = !q.NetUSDT.Shift(6).Equal(r.NetAtoms) || !q.USDPerTON.Equal(r.GasUsdPerCoin.Decimal) || !q.USDPerUSDT.Equal(r.UsdPerCoin) || q.RateSource != r.RateSource || q.Budget.Shift(9).GreaterThan(r.FeeAtoms) || r.TonJettonFundingNano.Int64 == 0 && q.AccountFunding.IsPositive()
	}
	return s.authorizePayout(ctx, r, requote, func(ctx context.Context, tx sqlx.Session) error {
		intent, hash, err := out.InsertJettonWithdrawal(ctx, tx, id, q, key)
		if err != nil {
			return err
		}
		_, err = tx.ExecCtx(ctx, "UPDATE usd_withdrawal SET status=?,ton_intent_id=?,tx_signature=? WHERE id=?", Executing, intent, hash, id)
		return err
	})
}

func (s *Service) SettleTONUSDT(ctx context.Context, p *sendmodel.ChainSendIntent, c chainreceipt.TONJettonWithdrawalCost) error {
	network, err := decimal.NewFromString(c.NetworkNano)
	if err != nil || !network.IsInteger() || !network.IsPositive() {
		return chainsend.ErrConflict
	}
	funding, err := decimal.NewFromString(c.FundingNano)
	if err != nil || !funding.IsInteger() || funding.IsNegative() || c.Evidence() == "" || p.Network != chainassets.TONTestnet || p.AssetId != chainassets.TONDepositTestUSDT || c.BodyHash != p.BodyHash || c.Atoms != p.AmountAtoms {
		return chainsend.ErrConflict
	}
	return s.db.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		var r model.UsdWithdrawal
		if err := tx.QueryRowCtx(ctx, &r, "SELECT * FROM usd_withdrawal WHERE ton_intent_id=? FOR UPDATE", p.Id); err != nil {
			return err
		}
		if !r.HoldId.Valid || r.AssetId != p.AssetId || r.TonStorageRule != TONUSDTSuccessRule || r.Sender != p.Sender || r.Recipient != p.Recipient || r.NetAtoms.String() != c.Atoms || r.TxSignature != c.BodyHash || p.RequestKey != chainsend.TONWithdrawalKey(r.Id) {
			return chainsend.ErrConflict
		}
		if r.Status == Completed && r.ActualFeeAtoms.Valid && r.ActualFeeAtoms.Decimal.Equal(network) && r.TonActualFundingNano.Valid && r.TonActualFundingNano.Decimal.Equal(funding) && r.TonReceiptHash == c.RecipientTx {
			return nil
		}
		if r.Status != Executing {
			return chainsend.ErrConflict
		}
		if err := s.consumeTONWithdrawal(ctx, tx, &r, network.Add(funding)); err != nil {
			return err
		}
		_, err = tx.ExecCtx(ctx, "UPDATE usd_withdrawal SET status=?,actual_fee_atoms=?,ton_receipt_hash=?,ton_actual_funding_nano=?,ton_jetton_evidence=? WHERE id=?", Completed, network, c.RecipientTx, funding, c.Evidence(), r.Id)
		return err
	})
}
