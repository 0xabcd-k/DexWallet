package chainreceipt

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	bm "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	combinedBaseReturnVersion     = 93
	combinedBaseUSDCReturnVersion = 94
)

type baseReturnRef struct{ order, quote string }

// A direct ETH transfer needs a signed order reference. Never infer it from
// the collector, amount or a hash supplied by the payer.
func baseReturnReference(input string) *baseReturnRef {
	if len(input) != 2+2*(len("dexwallet:merchant:")+17+1+32) {
		return nil
	}
	raw, err := hexutil.Decode(input)
	if err != nil {
		return nil
	}
	m := merchantPaymentReference.FindStringSubmatch(string(raw))
	if m == nil {
		return nil
	}
	return &baseReturnRef{m[1], m[2]}
}

// RecordCombinedBaseReturn is the same verification path for a targeted
// historical lookup and an automatically discovered finalized transfer.
func (s *BaseService) RecordCombinedBaseReturn(ctx context.Context, hash string) (Stored, error) {
	return s.recordBaseReturn(ctx, strings.ToLower(hash), nil)
}

func (s *BaseService) recordBaseReturn(ctx context.Context, hash string, w *baseWork) (Stored, error) {
	if !hexData(hash, 32) {
		return Stored{}, ErrInvalidRequest
	}
	read := s.verifier.source.ReadBaseEvidence
	if w != nil && w.kind == EVMValue {
		source, ok := s.verifier.source.(BaseCallSource)
		if !ok {
			return Stored{}, ErrInvalidRequest
		}
		read = source.ReadBaseCallEvidence
	}
	e, err := read(ctx, chainassets.BaseSepolia, hash)
	if err != nil {
		return Stored{}, err
	}
	if null(e.Transaction) || null(e.Receipt) || null(e.Block) {
		return Stored{}, ErrUnconfirmed
	}
	var signed types.Transaction
	if err = json.Unmarshal(e.Transaction, &signed); err != nil {
		return Stored{}, err
	}
	if signed.To() == nil || signed.Hash().Hex() != hash || !signed.ChainId().IsInt64() || signed.ChainId().Int64() != chainassets.BaseSepoliaChainID || signed.Type() != types.DynamicFeeTxType {
		return Stored{}, ErrReceiveMismatch
	}
	from, err := types.Sender(types.LatestSignerForChainID(signed.ChainId()), &signed)
	if err != nil {
		return Stored{}, ErrReceiveMismatch
	}
	req := BaseRequest{Network: chainassets.BaseSepolia, Hash: hash}
	token := strings.EqualFold(signed.To().Hex(), baseusdc.SepoliaContract)
	if !token && (len(e.CallTrace) == 0 || null(e.CallTrace)) {
		source, ok := s.verifier.source.(BaseCallSource)
		if !ok {
			return Stored{}, ErrInvalidRequest
		}
		e, err = source.ReadBaseCallEvidence(ctx, req.Network, hash)
		if err != nil {
			return Stored{}, err
		}
		if null(e.Transaction) || null(e.Receipt) || null(e.Block) {
			return Stored{}, ErrUnconfirmed
		}
		if err = json.Unmarshal(e.Transaction, &signed); err != nil || signed.Hash().Hex() != hash {
			return Stored{}, ErrReceiveMismatch
		}
	}

	block, err := historyBlock(e.Block)
	if err != nil {
		return Stored{}, err
	}
	var receipt Receipt
	var ref *baseReturnRef
	var nested bool
	if token {
		receipt, ref, err = verifyIndependentUSDC(&signed, req, e, block.at)
		if err != nil {
			return Stored{}, err
		}
	} else {
		ref = baseReturnReference(hexutil.Encode(signed.Data()))
		if ref == nil {
			return Stored{}, ErrReceiveMismatch
		}
		req.AssetID, req.Recipient, req.Atoms = chainassets.BaseSepoliaETH, strings.ToLower(signed.To().Hex()), signed.Value().String()
		asset := chainassets.Asset{ID: req.AssetID, Origin: chainassets.Native, Decimals: 18}
		receipt, err = verifyBaseOutcome(req, asset, e, baseTaggedReturn)
		if err != nil {
			return Stored{}, err
		}
		var trace baseCall
		if err = json.Unmarshal(e.CallTrace, &trace); err != nil {
			return Stored{}, err
		}
		nested = len(trace.Calls) != 0
	}
	if !strings.EqualFold(receipt.Transaction.FeePayer, from.Hex()) {
		return Stored{}, ErrReceiveMismatch
	}
	if w != nil && (w.quote != ref.quote || w.kind != receipt.Event.Kind || w.index != receipt.Event.Instruction || w.blockHash != block.Hash || w.height != block.height || w.at != block.at || w.req.Atoms != receipt.Event.Atoms) {
		return Stored{}, ErrConflict
	}
	e.CallTrace = nil
	raw, err := json.Marshal(e)
	if err != nil {
		return Stored{}, err
	}

	return s.storeBaseReturn(ctx, *ref, receipt, raw, block, nested)
}

// The sender of the outer transaction can be a relayer. Only the wallet
// signing the USDC authorization and debited in Transfer can receive a refund.
func verifyIndependentUSDC(signed *types.Transaction, req BaseRequest, e chainassets.BaseEvidence, at int64) (Receipt, *baseReturnRef, error) {
	a, ok := baseusdc.ParseIndependentAuthorization(signed)
	if !ok {
		return Receipt{}, nil, ErrReceiveMismatch
	}
	order, quote, ok := baseusdc.ReturnReference(a.Nonce)
	if !ok || at >= a.ValidBefore {
		return Receipt{}, nil, ErrReceiveMismatch
	}
	req.AssetID, req.Recipient, req.Atoms = baseusdc.AssetID, strings.ToLower(a.To.Hex()), a.Amount.String()
	asset := chainassets.Asset{ID: req.AssetID, Origin: chainassets.Issuer, Contract: baseusdc.SepoliaContract, Decimals: 6}
	receipt, err := verifyBase(req, asset, e)
	if err != nil {
		return Receipt{}, nil, err
	}
	var logs baseReceipt
	if err = json.Unmarshal(e.Receipt, &logs); err != nil {
		return Receipt{}, nil, err
	}
	nonces, err := baseAuthorizationNonces(logs, a.From.Hex())
	if err != nil || len(nonces) != 1 || nonces[0] != a.Nonce || !strings.EqualFold(receipt.Event.SourceOwner, a.From.Hex()) || len(*logs.Logs) != 2 {
		return Receipt{}, nil, ErrReceiveMismatch
	}

	return receipt, &baseReturnRef{order, quote}, nil
}

func (s *BaseService) storeBaseReturn(ctx context.Context, ref baseReturnRef, receipt Receipt, raw []byte, block baseHistoryBlock, nested bool) (Stored, error) {
	var out Stored
	hash := receipt.Transaction.Signature
	err := s.store.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		conn := sqlx.NewSqlConnFromSession(tx)
		if receipt.Event.AssetID == baseusdc.AssetID {
			var ready bool
			if err := tx.QueryRowCtx(ctx, &ready, "SELECT version>=? AND dirty=0 FROM schema_migrations_business", combinedBaseUSDCReturnVersion); err != nil {
				return err
			}
			if !ready {
				return errors.New("USDC returns require business 94")
			}
		}
		var origin struct {
			ID       int64        `db:"id"`
			State    string       `db:"state"`
			Snapshot string       `db:"snapshot_json"`
			Released sql.NullTime `db:"resolved_at"`
			Height   int64        `db:"height"`
		}
		err := tx.QueryRowCtx(ctx, &origin, `SELECT c.id,c.state,c.snapshot_json,h.resolved_at,COALESCE(d.finalized_height,0) AS height
   FROM merchant_combined_base_quote c JOIN account_hold h ON h.id=c.principal_hold_id AND h.status=?
   LEFT JOIN base_deposit_order d ON d.quote_idx=c.quote_idx WHERE c.quote_idx=? FOR UPDATE`, am.HoldReleased, ref.quote)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrReceiveMismatch
		}
		if err != nil {
			return err
		}
		var q chainassets.DepositPreview
		if err = json.Unmarshal([]byte(origin.Snapshot), &q); err != nil {
			return err
		}
		if (origin.State != bm.CombinedBaseFailed && origin.State != bm.CombinedBaseReleased) || q.QuoteIdx != ref.quote || q.MerchantOrderIdx != ref.order || q.AssetID != receipt.Event.AssetID || q.CombinedBalanceUSD == "" || !strings.EqualFold(q.Recipient, receipt.Event.RecipientOwner) || !strings.EqualFold(q.FeePayer, q.Recipient) {
			return ErrReceiveMismatch
		}
		var reserved bool
		if err = tx.QueryRowCtx(ctx, &reserved, "SELECT EXISTS(SELECT 1 FROM base_deposit_order WHERE tx_hash=?) OR EXISTS(SELECT 1 FROM base_payout WHERE tx_hash=?)", hash, hash); err != nil {
			return err
		}
		if reserved {
			return ErrReceiveConflict
		}
		out, err = storeReceipt(ctx, conn, receipt, raw)
		if err != nil {
			return err
		}
		eligibility := bm.CombinedReturnVerified
		switch {
		case !origin.Released.Valid || block.height <= origin.Height || !time.Unix(block.at, 0).After(origin.Released.Time):
			eligibility = bm.CombinedReturnTimingReview
		case !strings.EqualFold(q.WalletAddress, receipt.Event.SourceOwner):
			eligibility = bm.CombinedReturnSourceReview
		case nested:
			eligibility = bm.CombinedReturnTransferReview
		}
		_, err = tx.ExecCtx(ctx, `INSERT INTO merchant_combined_base_return(event_id,attempt_id,eligibility)
    SELECT e.id,?,IF(EXISTS(SELECT 1 FROM chain_receive_request WHERE matched_event_id=e.id),?,?)
    FROM chain_transfer_event e JOIN chain_observed_transaction t ON t.id=e.transaction_id
    WHERE t.network=? AND t.signature=? AND e.event_kind=? AND e.instruction_index=?
    ON DUPLICATE KEY UPDATE id=merchant_combined_base_return.id`, origin.ID, bm.CombinedReturnOwnershipReview, eligibility, chainassets.BaseSepolia, hash, receipt.Event.Kind, receipt.Event.Instruction)
		return err
	})
	return out, err
}
