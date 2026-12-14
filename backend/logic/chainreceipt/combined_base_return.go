package chainreceipt

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	bm "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const combinedBaseReturnVersion = 93

// A direct ETH transfer needs a signed order reference. Never infer it from
// the collector, amount or a hash supplied by the payer.
func baseReturnReference(input string) []string {
	if len(input) != 2+2*(len("dexwallet:merchant:")+17+1+32) {
		return nil
	}
	raw, err := hexutil.Decode(input)
	if err != nil {
		return nil
	}
	return merchantPaymentReference.FindStringSubmatch(string(raw))
}

// RecordCombinedBaseReturn is the same verification path for a targeted
// historical lookup and an automatically discovered finalized transfer.
func (s *BaseService) RecordCombinedBaseReturn(ctx context.Context, hash string) (Stored, error) {
	return s.recordBaseReturn(ctx, strings.ToLower(hash), nil)
}

func (s *BaseService) recordBaseReturn(ctx context.Context, hash string, w *baseWork) (Stored, error) {
	source, ok := s.verifier.source.(BaseCallSource)
	if !ok || !hexData(hash, 32) {
		return Stored{}, ErrInvalidRequest
	}
	e, err := source.ReadBaseCallEvidence(ctx, chainassets.BaseSepolia, hash)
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
	ref := baseReturnReference(hexutil.Encode(signed.Data()))
	if err != nil || ref == nil {
		return Stored{}, ErrReceiveMismatch
	}
	req := BaseRequest{Network: chainassets.BaseSepolia, Hash: hash, Recipient: strings.ToLower(signed.To().Hex()), Atoms: signed.Value().String(), AssetID: chainassets.BaseSepoliaETH}
	asset := chainassets.Asset{ID: req.AssetID, Origin: chainassets.Native, Decimals: 18}
	receipt, err := verifyBaseOutcome(req, asset, e, baseTaggedReturn)
	if err != nil {
		return Stored{}, err
	}
	if !strings.EqualFold(receipt.Event.SourceOwner, from.Hex()) {
		return Stored{}, ErrReceiveMismatch
	}
	block, err := historyBlock(e.Block)
	if err != nil {
		return Stored{}, err
	}
	if w != nil && (w.quote != ref[2] || w.blockHash != block.Hash || w.height != block.height || w.at != block.at || w.req.Atoms != req.Atoms) {
		return Stored{}, ErrConflict
	}
	var trace baseCall
	if err = json.Unmarshal(e.CallTrace, &trace); err != nil {
		return Stored{}, err
	}
	e.CallTrace = nil
	raw, err := json.Marshal(e)
	if err != nil {
		return Stored{}, err
	}
	var out Stored
	err = s.store.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		conn := sqlx.NewSqlConnFromSession(tx)
		var origin struct {
			ID       int64        `db:"id"`
			State    string       `db:"state"`
			Snapshot string       `db:"snapshot_json"`
			Released sql.NullTime `db:"resolved_at"`
			Height   int64        `db:"height"`
		}
		err := tx.QueryRowCtx(ctx, &origin, `SELECT c.id,c.state,c.snapshot_json,h.resolved_at,COALESCE(d.finalized_height,0) AS height
   FROM merchant_combined_base_quote c JOIN account_hold h ON h.id=c.principal_hold_id AND h.status=?
   LEFT JOIN base_deposit_order d ON d.quote_idx=c.quote_idx WHERE c.quote_idx=? FOR UPDATE`, am.HoldReleased, ref[2])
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
		if (origin.State != bm.CombinedBaseFailed && origin.State != bm.CombinedBaseReleased) || q.QuoteIdx != ref[2] || q.MerchantOrderIdx != ref[1] || q.AssetID != req.AssetID || q.CombinedBalanceUSD == "" || !strings.EqualFold(q.Recipient, req.Recipient) || !strings.EqualFold(q.FeePayer, q.Recipient) {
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
		case !strings.EqualFold(q.WalletAddress, from.Hex()):
			eligibility = bm.CombinedReturnSourceReview
		case len(trace.Calls) != 0:
			eligibility = bm.CombinedReturnTransferReview
		}
		_, err = tx.ExecCtx(ctx, `INSERT INTO merchant_combined_base_return(event_id,attempt_id,eligibility)
    SELECT e.id,?,IF(EXISTS(SELECT 1 FROM chain_receive_request WHERE matched_event_id=e.id),?,?)
    FROM chain_transfer_event e JOIN chain_observed_transaction t ON t.id=e.transaction_id
    WHERE t.network=? AND t.signature=? AND e.event_kind=? AND e.instruction_index=0
    ON DUPLICATE KEY UPDATE id=merchant_combined_base_return.id`, origin.ID, bm.CombinedReturnOwnershipReview, eligibility, req.Network, hash, EVMValue)
		return err
	})
	return out, err
}
