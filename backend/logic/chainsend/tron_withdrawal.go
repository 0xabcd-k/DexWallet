package chainsend

import (
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/tronnative"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const TRONFailed = "failed"

type TRONWithdrawalSettlement func(context.Context, *model.TronPayout, chainreceipt.Stored, *chainreceipt.TRONPayoutFailure) error

func (s *TRON) WithWithdrawalSettlement(f TRONWithdrawalSettlement) *TRON {
	s.settleWithdrawal = f
	return s
}
func TRONWithdrawalKey(id int64) string { return withdrawalPrefix + strconv.FormatInt(id, 10) }

// The signed request and its USD order link commit together before any broadcast.
func (s *TRON) InsertSignedWithdrawal(ctx context.Context, tx sqlx.Session, id int64, payment tronnative.Transfer, until time.Time, key *ecdsa.PrivateKey) (int64, string, error) {
	if id <= 0 {
		return 0, "", ErrInvalidRequest
	}
	return s.insertSigned(ctx, tx, TRONWithdrawalKey(id), payment, until, key)
}

func (s *TRON) InsertMerchantSettlement(ctx context.Context, tx sqlx.Session, request string, payment tronnative.Transfer, until time.Time, key *ecdsa.PrivateKey) (int64, string, error) {
	if s.settleMerchant == nil || !strings.HasPrefix(request, MerchantSettlementPrefix) || !requestKey.MatchString(request) || (payment.TokenContract == "" && payment.Sun <= 0) || (payment.TokenContract != "" && payment.Sun != 0) {
		return 0, "", ErrInvalidRequest
	}
	return s.insertSigned(ctx, tx, request, payment, until, key)
}

func (s *TRON) InsertTreasuryMove(ctx context.Context, tx sqlx.Session, id int64, payment tronnative.Transfer, until time.Time, key *ecdsa.PrivateKey) (int64, string, error) {
	if id <= 0 || s.treasury == nil {
		return 0, "", ErrInvalidRequest
	}
	return s.insertSigned(ctx, tx, TreasuryMoveKey(id), payment, until, key)
}

func (s *TRON) insertSigned(ctx context.Context, tx sqlx.Session, request string, payment tronnative.Transfer, until time.Time, key *ecdsa.PrivateKey) (int64, string, error) {
	if err := transaction.RequireSession(ctx, tx); err != nil {
		return 0, "", err
	}
	if key == nil || payment.Sender != s.sender || !time.Now().Before(until) {
		return 0, "", ErrInvalidRequest
	}
	asset := chainassets.TRONNileTRX
	if payment.TokenContract != "" {
		if payment.TokenContract != chainassets.NileDepositUSDTContract {
			return 0, "", ErrInvalidRequest
		}
		if _, err := s.tokenNode(payment.TokenContract); err != nil {
			return 0, "", err
		}
		asset = chainassets.NileWithdrawalUSDT
	}
	raw, err := payment.Raw()
	if err != nil {
		return 0, "", err
	}
	digest := sha256.Sum256(raw)
	sig, err := crypto.Sign(digest[:], key)
	if err != nil {
		return 0, "", err
	}
	hash, rawHex, signature := hex.EncodeToString(digest[:]), hex.EncodeToString(raw), hex.EncodeToString(sig)
	if _, err = payment.Bind(rawHex, hash, signature); err != nil {
		return 0, "", ErrInvalidSignature
	}
	res, err := tx.ExecCtx(ctx, `INSERT INTO tron_payout(request_key,network,sender,recipient,sun,asset_id,token_contract,token_atoms,fee_limit_sun,ref_block_id,ref_height,timestamp_ms,expiration_ms,raw_hex,tx_id,signature,state)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, request, chainassets.TRONNile, s.sender, payment.Recipient, payment.Sun, asset, payment.TokenContract, payment.TokenAtoms, payment.FeeLimitSun, payment.Reference.ID, payment.Reference.Height, payment.Reference.Timestamp, payment.Expiration, rawHex, hash, signature, Signed)
	if err != nil {
		return 0, "", err
	}
	payout, err := res.LastInsertId()
	return payout, hash, err
}
