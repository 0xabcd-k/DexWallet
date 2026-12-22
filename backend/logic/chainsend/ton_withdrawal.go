package chainsend

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strconv"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	"github.com/go-sql-driver/mysql"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const tonWithdrawalPrefix = "withdrawal-ton:"

func TONWithdrawalKey(id int64) string { return tonWithdrawalPrefix + strconv.FormatInt(id, 10) }

type TONWithdrawalSettlement func(context.Context, *model.ChainSendIntent, chainreceipt.TONNativeWithdrawalCost) error

type TONJettonSettlement func(context.Context, *model.ChainSendIntent, chainreceipt.TONJettonWithdrawalCost) error

func (s *TON) WithJettonWithdrawalSettlement(settle TONJettonSettlement) { s.settleJetton = settle }

type TONFailureSettlement func(context.Context, *model.ChainSendIntent, *chainreceipt.TONWithdrawalFailure) error

var ErrTONWithdrawalFailed = errors.New("TON withdrawal finalized without delivery")

func (s *TON) WithWithdrawalSettlement(settle TONWithdrawalSettlement, fail TONFailureSettlement) {
	s.settleWithdrawal = settle
	s.failWithdrawal = fail
}

// InsertSignedWithdrawal stores the exact emulated payment in the order's transaction.
// The key is only supplied by the explicitly invoked local testnet signing tool.
func (s *TON) InsertSignedWithdrawal(ctx context.Context, tx sqlx.Session, id int64, q chainassets.TONWithdrawalPreview, key ed25519.PrivateKey) (int64, string, error) {
	if id <= 0 || s.sender != q.Sender || s.wallet.SubwalletID != q.Subwallet {
		return 0, "", ErrConflict
	}
	p := Proposal{Key: TONWithdrawalKey(id), Recipient: q.Recipient, Atoms: q.Sent.Shift(9).String(), Seqno: q.Seqno, ValidUntil: q.ValidUntil}
	return s.insertWithdrawal(ctx, tx, p, q.Subwallet, q.ExpiresAt, "", key)
}

func (s *TON) InsertJettonWithdrawal(ctx context.Context, tx sqlx.Session, id int64, q chainassets.TONUSDTWithdrawalPreview, key ed25519.PrivateKey) (int64, string, error) {
	if id <= 0 {
		return 0, "", ErrConflict
	}
	return s.insertJetton(ctx, tx, TONWithdrawalKey(id), q, key)
}

func (s *TON) insertJetton(ctx context.Context, tx sqlx.Session, req string, q chainassets.TONUSDTWithdrawalPreview, key ed25519.PrivateKey) (int64, string, error) {
	if s.sender != q.Sender || s.wallet.SubwalletID != q.Subwallet || s.wallet.JettonMaster != chainassets.TONDepositTestMaster || len(q.PayloadHash) != 64 {
		return 0, "", ErrConflict
	}
	p := Proposal{Key: req, Recipient: q.Recipient, Atoms: q.NetUSDT.Shift(6).String(), Seqno: q.Seqno, ValidUntil: q.ValidUntil, Jetton: JettonTransfer{Master: chainassets.TONDepositTestMaster, Wallet: q.JettonWallet, AttachTON: strconv.FormatInt(chainassets.TONJettonTransferNano, 10), ForwardTON: "1", QueryID: strconv.FormatUint(uint64(q.ValidUntil), 10)}}
	return s.insertWithdrawal(ctx, tx, p, q.Subwallet, q.ExpiresAt, q.PayloadHash, key)
}

func (s *TON) insertWithdrawal(ctx context.Context, tx sqlx.Session, p Proposal, subwallet uint32, expires time.Time, expectedPayload string, key ed25519.PrivateKey) (int64, string, error) {
	r, body, err := s.candidate(p)
	if err != nil {
		return 0, "", err
	}
	if expectedPayload != "" && hex.EncodeToString(body.Hash()) != expectedPayload {
		return 0, "", ErrConflict
	}
	sig, err := SignTestnet(SigningRequest{View: view(r), PublicKey: r.PublicKey, SubwalletID: subwallet, PayloadBOC: body.ToBOC()}, TestPolicy{Wallet: s.wallet, Proposal: p}, key)
	if err != nil {
		return 0, "", err
	}
	if !ed25519.Verify(s.wallet.PublicKey, body.Hash(), sig) {
		return 0, "", ErrInvalidSignature
	}
	raw, msg, hash, err := envelope(s.sender, body, sig)
	if err != nil {
		return 0, "", err
	}
	result, err := tx.ExecCtx(ctx, `INSERT INTO chain_send_intent(network,request_key,sender,recipient,asset_id,amount_atoms,jetton_json,public_key,subwallet_id,seqno,valid_until,payload_hash,signed_boc,message_hash,body_hash,state,last_error)
 SELECT ?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,'' FROM DUAL WHERE UTC_TIMESTAMP(3) < ? AND UNIX_TIMESTAMP() < ?`, r.Network, p.Key, r.Sender, r.Recipient, r.AssetId, r.AmountAtoms, r.JettonJson, r.PublicKey, r.SubwalletId, r.Seqno, r.ValidUntil, r.PayloadHash, base64.StdEncoding.EncodeToString(raw), msg, hash, Signed, expires.UTC(), r.ValidUntil)
	if err != nil {
		var duplicate *mysql.MySQLError
		if errors.As(err, &duplicate) && duplicate.Number == 1062 {
			return 0, "", ErrSeqnoReserved
		}
		return 0, "", err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return 0, "", err
	}
	if count != 1 {
		return 0, "", ErrExpired
	}
	intent, err := result.LastInsertId()
	return intent, hash, err
}
