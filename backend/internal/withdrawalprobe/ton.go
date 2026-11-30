package withdrawalprobe

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"os"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	model "github.com/0xabcd-k/DexWallet/backend/model/withdrawal"
	"github.com/0xabcd-k/DexWallet/backend/svc"
)

// The recovery configuration identifies the same V4R2 public key and subwallet
// for the local signing operation and the independent keyless worker.
func tonOrder(ctx context.Context, s *svc.ServiceContext, r *model.UsdWithdrawal, action, recipient, total, keyFile string) error {
	if s.Config.TONRecovery == nil {
		return errors.New("TONRecovery wallet configuration required")
	}
	w, err := s.Config.TONRecovery.Wallet()
	if err != nil {
		return err
	}
	out, err := chainsend.NewTON(s.TONSendIntents, w, nil, s.ChainAssets)
	if err != nil {
		return err
	}
	out.WithWithdrawalSettlement(s.Withdrawals.SettleTON, s.Withdrawals.FailTON)
	out.WithJettonWithdrawalSettlement(s.Withdrawals.SettleTONUSDT)
	if action == "step" {
		_, err = out.Step(ctx, chainsend.TONWithdrawalKey(r.Id), s.TONReceipts)
		if errors.Is(err, chainsend.ErrTONWithdrawalFailed) {
			return nil
		}
		return err
	}
	key, err := ReadTONTestKey(keyFile)
	if err != nil {
		return err
	}
	defer clear(key)
	if r.AssetId == chainassets.TONDepositTestUSDT {
		_, err = s.Withdrawals.AuthorizeTONUSDT(ctx, r.Id, recipient, total, key, out)
		return err
	}
	_, err = s.Withdrawals.AuthorizeTON(ctx, r.Id, recipient, total, key, out)
	return err
}

func ReadTONTestKey(path string) (ed25519.PrivateKey, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	var seed [ed25519.SeedSize]byte
	defer clear(seed[:])
	encoded := bytes.TrimSpace(raw)
	if len(encoded) != hex.EncodedLen(len(seed)) {
		return nil, errors.New("expected a hex TON testnet seed")
	}
	if _, err = hex.Decode(seed[:], encoded); err != nil {
		return nil, errors.New("invalid TON testnet seed")
	}
	return ed25519.NewKeyFromSeed(seed[:]), nil
}
