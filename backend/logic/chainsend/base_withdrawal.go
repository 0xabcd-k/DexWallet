package chainsend

import (
	"context"
	"crypto/ecdsa"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type BaseWithdrawalSettlement func(context.Context, *model.BasePayout, chainreceipt.Stored, *chainreceipt.BasePayoutFailure) error

func (s *Base) WithWithdrawalSettlement(settle BaseWithdrawalSettlement) *Base {
	s.settleWithdrawal = settle
	return s
}
func BaseWithdrawalKey(id int64) string { return withdrawalPrefix + strconv.FormatInt(id, 10) }

// BaseWithdrawalSigning binds the simulated asset, amount and fee envelope to the payout.
type BaseWithdrawalSigning struct {
	BaseTransfer
	Sender                          string
	Nonce, GasLimit                 uint64
	MaxFeePerGas, PriorityFeePerGas decimal.Decimal
	ExpiresAt                       time.Time
}

// The nonce and hash become visible to recovery only when the order link commits.
func (s *Base) InsertSignedWithdrawal(ctx context.Context, tx sqlx.Session, id int64, q BaseWithdrawalSigning, key *ecdsa.PrivateKey) (int64, string, error) {
	if id <= 0 {
		return 0, "", ErrInvalidRequest
	}
	return s.insertSigned(ctx, tx, BaseWithdrawalKey(id), q, key)
}

func (s *Base) InsertMerchantChange(ctx context.Context, tx sqlx.Session, request string, q BaseWithdrawalSigning, key *ecdsa.PrivateKey) (int64, string, error) {
	if !chainassets.IsBaseWithdrawalAsset(q.AssetID) || !strings.HasPrefix(request, MerchantChangePrefix) || !requestKey.MatchString(request) {
		return 0, "", ErrInvalidRequest
	}
	return s.insertMerchantTransfer(ctx, tx, request, q, key)
}

func (s *Base) InsertMerchantSettlement(ctx context.Context, tx sqlx.Session, request string, q BaseWithdrawalSigning, key *ecdsa.PrivateKey) (int64, string, error) {
	if !chainassets.IsBaseWithdrawalAsset(q.AssetID) || !strings.HasPrefix(request, MerchantSettlementPrefix) || !requestKey.MatchString(request) || s.settleMerchant == nil {
		return 0, "", ErrInvalidRequest
	}
	return s.insertMerchantTransfer(ctx, tx, request, q, key)
}

func (s *Base) InsertTreasuryMove(ctx context.Context, tx sqlx.Session, id int64, q BaseWithdrawalSigning, key *ecdsa.PrivateKey) (int64, string, error) {
	if id <= 0 || !chainassets.IsBaseWithdrawalAsset(q.AssetID) || s.treasury == nil {
		return 0, "", ErrInvalidRequest
	}
	return s.insertMerchantTransfer(ctx, tx, TreasuryMoveKey(id), q, key)
}

func (s *Base) InsertSurplus(ctx context.Context, tx sqlx.Session, request string, q BaseWithdrawalSigning, key *ecdsa.PrivateKey) (int64, string, error) {
	if !chainassets.IsBaseWithdrawalAsset(q.AssetID) || !strings.HasPrefix(request, BaseSurplusPrefix) || !requestKey.MatchString(request) || s.surplus == nil {
		return 0, "", ErrInvalidRequest
	}
	return s.insertMerchantTransfer(ctx, tx, request, q, key)
}

func (s *Base) InsertMerchantRefund(ctx context.Context, tx sqlx.Session, request string, q BaseWithdrawalSigning, key *ecdsa.PrivateKey) (int64, string, error) {
	if !chainassets.IsBaseWithdrawalAsset(q.AssetID) || !strings.HasPrefix(request, MerchantRefundPrefix) || !requestKey.MatchString(request) || s.settleRefund == nil {
		return 0, "", ErrInvalidRequest
	}
	return s.insertMerchantTransfer(ctx, tx, request, q, key)
}

func (s *Base) insertMerchantTransfer(ctx context.Context, tx sqlx.Session, request string, q BaseWithdrawalSigning, key *ecdsa.PrivateKey) (int64, string, error) {
	if err := transaction.RequireSession(ctx, tx); err != nil {
		return 0, "", err
	}
	if _, err := tx.ExecCtx(ctx, "INSERT INTO merchant_base_nonce(request_key,sender,nonce) VALUES(?,?,?)", request, s.sender, q.Nonce); err != nil {
		return 0, "", err
	}
	return s.insertSigned(ctx, tx, request, q, key)
}

func (s *Base) insertSigned(ctx context.Context, tx sqlx.Session, request string, q BaseWithdrawalSigning, key *ecdsa.PrivateKey) (int64, string, error) {
	if err := transaction.RequireSession(ctx, tx); err != nil {
		return 0, "", err
	}
	if key == nil || q.Sender != s.sender || !time.Now().Before(q.ExpiresAt) || q.GasLimit > math.MaxInt64 {
		return 0, "", ErrInvalidRequest
	}
	row := &model.BasePayout{RequestKey: request, ChainId: chainassets.BaseSepoliaChainID, AssetId: q.AssetID, Sender: s.sender, Recipient: q.Recipient, WeiAmount: q.WeiAmount, TokenAtoms: q.TokenAtoms, Nonce: strconv.FormatUint(q.Nonce, 10), GasLimit: int64(q.GasLimit), FeeCap: q.MaxFeePerGas.String(), TipCap: q.PriorityFeePerGas.String()}
	unsigned, err := baseUnsigned(row)
	if err != nil {
		return 0, "", err
	}
	if !strings.EqualFold(crypto.PubkeyToAddress(key.PublicKey).Hex(), row.Sender) {
		return 0, "", ErrInvalidSignature
	}
	signed, err := types.SignTx(unsigned, baseSigner, key)
	if err != nil {
		return 0, "", err
	}
	raw, err := signed.MarshalBinary()
	if err != nil {
		return 0, "", err
	}
	hash := signed.Hash().Hex()
	res, err := tx.ExecCtx(ctx, "INSERT INTO base_payout(request_key,chain_id,sender,recipient,asset_id,wei_amount,token_atoms,nonce,gas_limit,fee_cap,tip_cap,signing_hash,signed_tx,tx_hash,state) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)", row.RequestKey, row.ChainId, row.Sender, row.Recipient, row.AssetId, row.WeiAmount, row.TokenAtoms, row.Nonce, row.GasLimit, row.FeeCap, row.TipCap, baseSigner.Hash(unsigned).Hex(), hexutil.Encode(raw), hash, Signed)
	if err != nil {
		return 0, "", fmt.Errorf("reserve Base withdrawal nonce %s: %w", row.Nonce, err)
	}
	payout, err := res.LastInsertId()
	return payout, hash, err
}
