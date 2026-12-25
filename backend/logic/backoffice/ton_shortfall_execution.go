package backoffice

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainreceipt"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type TONShortfallNode interface {
	CheckTONDeposit(context.Context, chainassets.DepositPreview, []byte, []byte) error
	SubmitTON(context.Context, string, []byte) error
	ReadTONDepositEvidence(context.Context, string) (chainassets.TONEvidence, error)
	ReadTONJettonDepositEvidence(context.Context, chainassets.TONDepositRelay) (chainassets.TONEvidence, error)
	AuditTONPayerHistory(context.Context, chainassets.TONDepositRelay, int64) (chainassets.TONAuthorizationAudit, error)
}

// W5's inner authorization can be relayed independently. Even a skipped
// platform send cannot release the attempt until the full window is checked.
func unusedTONShortfall(ctx context.Context, n TONShortfallNode, q chainassets.DepositPreview, r chainassets.TONDepositRelay) error {
	a, err := n.AuditTONPayerHistory(ctx, r, q.QuotedAt)
	if err != nil {
		return err
	}
	root, err := base64.StdEncoding.DecodeString(a.ShardRoot)
	if err != nil || len(root) != 32 || a.AuthHash != r.AuthHash || a.MasterSeqno <= 0 || a.ShardTime < q.TON.ValidUntil || !a.Complete {
		return chainreceipt.ErrUnconfirmed
	}
	if a.Status != chainassets.TONAuthorizationUnused || len(a.Matches) != 0 {
		return chainreceipt.ErrReceiveConflict
	}
	return nil
}

func (s *ShortfallExecutor) StepTON(ctx context.Context, n TONShortfallNode, attempt string, key ed25519.PrivateKey, ceiling int64) (string, error) {
	var h model.ChainReceiptShortfall
	if err := s.conn.QueryRowCtx(ctx, &h, "SELECT * FROM chain_receipt_shortfall WHERE attempt_idx=? AND network=?", attempt, chainassets.TONTestnet); err != nil {
		return "", err
	}
	if h.State != ShortfallAuthorized && h.State != ShortfallSubmitted {
		return h.State, nil
	}
	v, err := acceptedShortfall(h)
	if err != nil {
		return h.State, err
	}
	q, r, err := v.tonCall(h.WalletSignature, h.TonOrderSignature.String)
	if err != nil {
		return h.State, err
	}
	userSig, _ := hex.DecodeString(h.WalletSignature)
	if h.State == ShortfallAuthorized {
		return s.submitTONShortfall(ctx, n, h, v, q, r, userSig, key, ceiling)
	}
	platformSig, err := hex.DecodeString(h.TonPlatformSignature.String)
	if err != nil || len(platformSig) != ed25519.SignatureSize {
		return h.State, chainreceipt.ErrReceiveMismatch
	}
	r, err = q.TONRelay(userSig, platformSig)
	if err != nil || r.DispatchHash != h.TxSignature.String {
		return h.State, chainreceipt.ErrReceiveMismatch
	}
	var evidence chainassets.TONEvidence
	if r.Jetton == nil {
		evidence, err = n.ReadTONDepositEvidence(ctx, r.DispatchHash)
	} else {
		evidence, err = n.ReadTONJettonDepositEvidence(ctx, r)
	}
	if err != nil {
		return h.State, err
	}
	receipt, total, paid, err := chainreceipt.New(s.conn, s.tx, nil).RecordTONCollection(ctx, evidence, r)
	var skipped *chainreceipt.TONDepositDispatchNotSent
	failed := errors.As(err, &skipped)
	slot, storage := receipt.Transaction.Slot, receipt.PlatformStorageNano
	if failed {
		if err = unusedTONShortfall(ctx, n, q, r); err != nil {
			return h.State, err
		}
		slot, total, storage = skipped.Slot, skipped.FeeNano, skipped.PlatformStorageNano
		if skipped.PlatformShortfall {
			h.FeeBearer = SurplusPlatform
		}
	} else if err != nil {
		return h.State, err
	} else {
		h.TonReceiveHash = sql.NullString{String: receipt.Transaction.Signature, Valid: true}
	}
	if _, err = v.tonFee(total, storage, paid); err != nil {
		return h.State, err
	}
	h.TonFeeNano = sql.NullInt64{Int64: total, Valid: true}
	h.TonStorageNano = sql.NullInt64{Int64: storage, Valid: true}
	h.TonSenderPaidNano = sql.NullInt64{Int64: paid, Valid: true}
	return s.finishShortfall(ctx, h, v, failed, slot, sql.NullString{}, func(tx sqlx.Session, request *model.ChainReceiveRequest, first chainreceipt.SupplementPart) (int64, bool, error) {
		return chainreceipt.SponsoredShortfallDelivery(ctx, tx, request, first, receipt)
	})
}

func (s *ShortfallExecutor) submitTONShortfall(ctx context.Context, n TONShortfallNode, h model.ChainReceiptShortfall, v Shortfall, q chainassets.DepositPreview, r chainassets.TONDepositRelay, userSig []byte, key ed25519.PrivateKey, ceiling int64) (string, error) {
	expired := time.Now().Unix() >= v.ValidUntil
	if expired {
		if err := unusedTONShortfall(ctx, n, q, r); err != nil {
			return h.State, err
		}
	} else {
		if len(key) != ed25519.PrivateKeySize || ceiling < v.TON.GasNano || hex.EncodeToString(key.Public().(ed25519.PublicKey)) != q.TON.PlatformKey {
			return h.State, chainreceipt.ErrReceiveMismatch
		}
		if err := n.CheckTONDeposit(ctx, q, userSig, nil); err != nil {
			return h.State, err
		}
	}
	next := ShortfallSubmitted
	err := s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		req, current, e := lockShortfall(ctx, tx, h.RequestId, h.AttemptIdx)
		if e != nil {
			return e
		}
		if current.State != ShortfallAuthorized || current.Network != h.Network || current.QuoteJson != h.QuoteJson || current.WalletSignature != h.WalletSignature || current.TonOrderSignature != h.TonOrderSignature || current.TonAuthHash != h.TonAuthHash || current.TxSignature.Valid || current.TonPlatformSignature.Valid {
			return chainreceipt.ErrReceiveConflict
		}
		if expired {
			next = ShortfallExpired
			return resolveShortfall(ctx, tx, s.ledger, current, v, next, "", 0, sql.NullInt64{})
		}
		if req.MatchedEventId.Valid {
			return chainreceipt.ErrReceiveConflict
		}
		if e = validateShortfall(ctx, tx, req, current, v); e != nil {
			return e
		}
		_, fee, e := v.tonAmounts()
		if e != nil {
			return e
		}
		if e = checkShortfallHold(ctx, tx, current, fee); e != nil {
			return e
		}
		if time.Now().Unix() >= v.ValidUntil {
			return chainreceipt.ErrReceiveConflict
		}
		sig := ed25519.Sign(key, r.PlatformDigest)
		if r, e = q.TONRelay(userSig, sig); e != nil {
			return e
		}
		_, e = tx.ExecCtx(ctx, "UPDATE chain_receipt_shortfall SET state=?,tx_signature=?,ton_platform_signature=? WHERE id=?", next, r.DispatchHash, hex.EncodeToString(sig), h.Id)
		return e
	})
	if err != nil {
		return h.State, err
	}
	if !expired {
		if err = n.SubmitTON(ctx, h.Network, r.Wire); err != nil {
			return next, errors.Join(chainsend.ErrOutcomeUnknown, err)
		}
	}
	return next, nil
}
