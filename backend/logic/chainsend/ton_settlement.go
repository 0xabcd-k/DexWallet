package chainsend

import (
	"context"
	"crypto/ed25519"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func (s *TON) WithMerchantSettlement(settle TONWithdrawalSettlement, jetton TONJettonSettlement, fail TONFailureSettlement) {
	s.settleMerchant, s.settleMerchantJetton, s.failMerchant = settle, jetton, fail
}

// A merchant intent is signed in the same transaction as its allocation and
// cannot enter the generic send path without an accepted quote and an attempt.
func (s *TON) InsertMerchantSettlement(ctx context.Context, tx sqlx.Session, req string, q chainassets.TONWithdrawalPreview, key ed25519.PrivateKey) (int64, string, error) {
	if !strings.HasPrefix(req, MerchantSettlementPrefix) {
		return 0, "", ErrConflict
	}
	return s.insertNativeTransfer(ctx, tx, req, q, key)
}

func (s *TON) insertNativeTransfer(ctx context.Context, tx sqlx.Session, req string, q chainassets.TONWithdrawalPreview, key ed25519.PrivateKey) (int64, string, error) {
	if s.sender != q.Sender || s.wallet.SubwalletID != q.Subwallet {
		return 0, "", ErrConflict
	}
	p := Proposal{Key: req, Recipient: q.Recipient, Atoms: q.Sent.Shift(9).String(), Seqno: q.Seqno, ValidUntil: q.ValidUntil}
	return s.insertWithdrawal(ctx, tx, p, q.Subwallet, q.ExpiresAt, "", key)
}

func (s *TON) InsertMerchantJettonSettlement(ctx context.Context, tx sqlx.Session, req string, q chainassets.TONUSDTWithdrawalPreview, key ed25519.PrivateKey) (int64, string, error) {
	if !strings.HasPrefix(req, MerchantSettlementPrefix) {
		return 0, "", ErrConflict
	}
	return s.insertJetton(ctx, tx, req, q, key)
}

func (s *TON) checkMerchantSettlement(ctx context.Context, r *model.ChainSendIntent) error {
	if r.RecoveryState == RecoveryFailed {
		return ErrTONWithdrawalFailed
	}
	if s.failMerchant == nil || !chainassets.IsTONWithdrawalAsset(r.AssetId) || r.State == Prepared ||
		r.AssetId == chainassets.TONTestnetNative && s.settleMerchant == nil ||
		r.AssetId == chainassets.TONDepositTestUSDT && (s.settleMerchantJetton == nil || view(r).Jetton.Master != chainassets.TONDepositTestMaster) {
		return ErrConflict
	}
	var bound bool
	err := s.store.conn.QueryRowCtx(ctx, &bound, `SELECT EXISTS(
 SELECT 1 FROM merchant_ton_settlement_attempt a
 JOIN merchant_sol_settlement s ON s.id=a.settlement_id AND s.ton_intent_id=a.intent_id
 JOIN merchant_sol_settlement_quote q ON q.settlement_id=s.id AND q.id=a.quote_id AND q.id=s.accepted_quote_id
 WHERE a.intent_id=? AND s.payout_signature=? AND s.network=? AND s.asset_id=? AND s.sender=? AND s.recipient=?
 AND CAST(IF(s.asset_id=?,q.net_token_atoms,q.sent_nano) AS CHAR)=? AND q.accepted_at IS NOT NULL AND a.budget_nano<=q.fee_cap_nano
 AND (s.state='settled' OR (s.state='paying' AND a.actual_nano IS NULL AND a.budget_nano<=q.fee_cap_nano-s.used_fee_nano)))`, r.Id, r.BodyHash, r.Network, r.AssetId, r.Sender, r.Recipient, chainassets.TONDepositTestUSDT, r.AmountAtoms)
	if err != nil {
		return err
	}
	if !bound {
		return ErrConflict
	}
	return nil
}
