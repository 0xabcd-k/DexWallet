package backoffice

import (
	"context"
	"crypto/ecdsa"
	"database/sql"
	"encoding/json"
	"errors"
	"math/big"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainreceipt"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type BaseShortfallNode interface {
	BaseDepositEnvelope(context.Context, chainassets.DepositPreview, []byte) (*types.Transaction, error)
	BroadcastCheckedBase(context.Context, *types.Transaction, chainassets.DepositPreview, string, func() error) error
	ReadBaseEvidence(context.Context, string, string) (chainassets.BaseEvidence, error)
	ReadBaseDepositETHEvidence(context.Context, string, string) (chainassets.BaseEvidence, error)
	BaseAuthorizationUsed(context.Context, chainassets.DepositPreview, string) (bool, error)
}

func (s *ShortfallExecutor) StepBase(ctx context.Context, node BaseShortfallNode, attempt string, key *ecdsa.PrivateKey, ceiling *big.Int) (string, error) {
	var h model.ChainReceiptShortfall
	if err := s.conn.QueryRowCtx(ctx, &h, "SELECT * FROM chain_receipt_shortfall WHERE attempt_idx=? AND network=?", attempt, chainassets.BaseSepolia); err != nil {
		return "", err
	}
	if h.State != ShortfallAuthorized && h.State != ShortfallSubmitted {
		return h.State, nil
	}
	v, err := acceptedShortfall(h)
	if err != nil {
		return h.State, err
	}
	q, data, err := v.baseCall(h.WalletSignature)
	if err != nil {
		return h.State, err
	}
	if h.State == ShortfallAuthorized {
		return s.submitBaseShortfall(ctx, node, h, v, q, data, key, ceiling)
	}
	// An uncertain send never results in another signature or another broadcast.
	var signed types.Transaction
	raw, err := hexutil.Decode(h.BaseWire.String)
	if err != nil || signed.UnmarshalBinary(raw) != nil || signed.Hash().Hex() != h.TxSignature.String || chainassets.CheckBaseDepositWire(q, &signed, data) != nil {
		return h.State, chainreceipt.ErrReceiveMismatch
	}
	read := node.ReadBaseEvidence
	if q.AssetID == chainassets.BaseSepoliaETH {
		read = node.ReadBaseDepositETHEvidence
	}
	proof, err := read(ctx, h.Network, h.TxSignature.String)
	if err != nil {
		return h.State, err
	}
	receipt, err := chainreceipt.New(s.conn, s.tx, nil).RecordBaseCollection(ctx, proof, &signed, q, h.WalletSignature)
	failed := errors.Is(err, chainreceipt.ErrExecutionFailed)
	if !failed && err != nil {
		return h.State, err
	}
	if failed {
		// A reverted relay alone does not invalidate the underlying wallet grant.
		var head struct {
			Hash      common.Hash
			Timestamp *hexutil.Uint64
		}
		if json.Unmarshal(proof.Finalized, &head) != nil || head.Timestamp == nil || head.Hash == (common.Hash{}) || uint64(*head.Timestamp) <= uint64(q.BaseValidBefore) {
			return h.State, chainreceipt.ErrUnconfirmed
		}
		used, e := node.BaseAuthorizationUsed(ctx, q, head.Hash.Hex())
		if e != nil {
			return h.State, e
		}
		if used {
			return h.State, chainreceipt.ErrReceiveConflict
		}
	}
	fee := sql.NullString{String: receipt.Transaction.FeeAtoms, Valid: true}
	if _, err = v.baseFee(fee.String); err != nil {
		return h.State, err
	}
	return s.finishShortfall(ctx, h, v, failed, receipt.Transaction.Slot, fee, func(tx sqlx.Session, request *model.ChainReceiveRequest, first chainreceipt.SupplementPart) (int64, bool, error) {
		return chainreceipt.SponsoredShortfallDelivery(ctx, tx, request, first, receipt)
	})
}

func (s *ShortfallExecutor) submitBaseShortfall(ctx context.Context, node BaseShortfallNode, h model.ChainReceiptShortfall, v Shortfall, q chainassets.DepositPreview, data []byte, key *ecdsa.PrivateKey, ceiling *big.Int) (string, error) {
	var signed *types.Transaction
	var wire []byte
	if time.Now().Unix() < v.ValidUntil {
		cap, e := q.BaseFeeLimitWei()
		if e != nil || key == nil || ceiling == nil || ceiling.Cmp(cap) < 0 || crypto.PubkeyToAddress(key.PublicKey) != common.HexToAddress(v.Collector) {
			return h.State, chainreceipt.ErrReceiveMismatch
		}
		unsigned, e := node.BaseDepositEnvelope(ctx, q, data)
		if e != nil {
			return h.State, e
		}
		if unsigned == nil {
			return h.State, chainreceipt.ErrReceiveMismatch
		}
		signed, e = types.SignTx(unsigned, types.LatestSignerForChainID(big.NewInt(chainassets.BaseSepoliaChainID)), key)
		if e != nil {
			return h.State, e
		}
		if e = chainassets.CheckBaseDepositWire(q, signed, data); e != nil {
			return h.State, e
		}
		wire, e = signed.MarshalBinary()
		if e != nil {
			return h.State, e
		}
	}
	// Run after the last simulation. Persist the exact wire and reserve the
	// shared sponsor nonce under the same transaction as the final gap check.
	next := h.State
	admit := func() error {
		expired := false
		err := s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
			request, current, e := lockShortfall(ctx, tx, h.RequestId, h.AttemptIdx)
			if e != nil {
				return e
			}
			if current.State != ShortfallAuthorized || current.WalletSignature != h.WalletSignature || current.QuoteJson != h.QuoteJson || current.Network != h.Network || current.TxSignature.Valid || current.BaseWire.Valid {
				return chainreceipt.ErrReceiveConflict
			}
			if signed != nil && !request.MatchedEventId.Valid {
				e = validateShortfall(ctx, tx, request, current, v)
			}
			if signed == nil || request.MatchedEventId.Valid || errors.Is(e, chainreceipt.ErrReceiveConflict) {
				expired = true
				return resolveShortfall(ctx, tx, s.ledger, current, v, ShortfallExpired, "", 0, sql.NullInt64{})
			}
			if e != nil {
				return e
			}
			_, fee, e := v.baseAmounts()
			if e != nil {
				return e
			}
			if e = checkShortfallHold(ctx, tx, current, fee); e != nil {
				return e
			}
			if _, e = tx.ExecCtx(ctx, "INSERT INTO merchant_base_nonce(request_key,sender,nonce) VALUES(?,?,?)", "shortfall:"+h.AttemptIdx, v.Collector, signed.Nonce()); e != nil {
				return e
			}
			_, e = tx.ExecCtx(ctx, "UPDATE chain_receipt_shortfall SET state=?,tx_signature=?,base_wire=? WHERE id=?", ShortfallSubmitted, signed.Hash().Hex(), hexutil.Encode(wire), h.Id)
			return e
		})
		if err != nil {
			return err
		}
		if expired {
			next = ShortfallExpired
			return chainreceipt.ErrReceiveConflict
		}
		next = ShortfallSubmitted
		return nil
	}
	var err error
	if signed == nil {
		err = admit()
	} else {
		err = node.BroadcastCheckedBase(ctx, signed, q, h.WalletSignature, admit)
	}
	if next == ShortfallExpired {
		return next, nil
	}
	if next == ShortfallSubmitted && err != nil {
		return next, errors.Join(chainsend.ErrOutcomeUnknown, err)
	}
	if next == h.State && err == nil {
		return next, chainreceipt.ErrReceiveMismatch
	}
	return next, err
}
