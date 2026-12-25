package chainsend

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/go-sql-driver/mysql"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const BaseConfirmed = "confirmed"
const BaseFailed = "failed"
const MerchantSettlementPrefix = "merchant-settlement:"
const BaseSurplusPrefix = "base-surplus:"
const MerchantRefundPrefix = "merchant-refund:"
const MerchantChangePrefix = "merchant-change:"
const nativeTransferGas = 21000

var ErrUnsupportedBaseToken = errors.New("Base node does not support USDC payouts")
var ErrBaseNonceReserved = errors.New("Base sender nonce already reserved by another payout")
var ErrBaseNonceChanged = errors.New("Base pending nonce differs; reconcile original transaction hash")
var baseSigner = types.NewLondonSigner(big.NewInt(chainassets.BaseSepoliaChainID))

type BaseNode interface {
	PendingBaseNonce(context.Context, string) (uint64, error)
	SubmitBaseETH(context.Context, *types.Transaction) error
}

// A bound payout requires the specific business record to authorize the
// original hash and its budget, including during background recovery.
type BaseBoundSettlement interface {
	ValidateBasePayout(context.Context, *model.BasePayout) (string, error)
	SettleBasePayout(context.Context, *model.BasePayout, chainreceipt.Stored, *chainreceipt.BasePayoutFailure) error
}

type Base struct {
	surplus, treasury BaseBoundSettlement
	conn              sqlx.SqlConn
	rows              model.BasePayoutModel
	sender            string
	node              BaseNode
	receipts          *chainreceipt.BaseService
	settleWithdrawal  BaseWithdrawalSettlement
	settleChange      BaseWithdrawalSettlement
	settleRefund      BaseWithdrawalSettlement
	settleMerchant    BaseWithdrawalSettlement
}

func baseAddress(address string) (string, error) {
	normalized, err := chainassets.NormalizeBaseAddress(address)
	if err != nil || common.HexToAddress(normalized) == (common.Address{}) {
		return "", fmt.Errorf("%w: invalid Base payment address", ErrInvalidRequest)
	}
	return normalized, nil
}
func NewBase(conn sqlx.SqlConn, sender string, node BaseNode, receipts *chainreceipt.BaseService) (*Base, error) {
	sender, err := baseAddress(sender)
	if err != nil || conn == nil || node == nil || receipts == nil {
		return nil, ErrInvalidRequest
	}
	return &Base{conn: conn, rows: model.NewBasePayoutModel(conn), sender: sender, node: node, receipts: receipts}, nil
}
func (s *Base) Find(ctx context.Context, key string) (*model.BasePayout, error) {
	if !requestKey.MatchString(key) {
		return nil, ErrInvalidRequest
	}
	row, err := s.rows.FindOneByRequestKey(ctx, key)
	if err == nil && row.Sender != s.sender {
		return nil, ErrConflict
	}
	return row, err
}
func baseUint(raw string) (*big.Int, error) {
	if len(raw) == 0 || len(raw) > 78 {
		return nil, ErrInvalidRequest
	}
	n, ok := new(big.Int).SetString(raw, 10)
	if !ok || n.Sign() < 0 || n.BitLen() > 256 || n.String() != raw {
		return nil, ErrInvalidRequest
	}
	return n, nil
}
func baseUnsigned(row *model.BasePayout) (*types.Transaction, error) {
	fee, err := baseUint(row.FeeCap)
	if err != nil || fee.Sign() == 0 {
		return nil, fmt.Errorf("%w: invalid max fee per gas", ErrInvalidRequest)
	}
	tip, err := baseUint(row.TipCap)
	if err != nil || tip.Cmp(fee) > 0 {
		return nil, fmt.Errorf("%w: invalid priority fee per gas", ErrInvalidRequest)
	}
	nonce, err := strconv.ParseUint(row.Nonce, 10, 64)
	if err != nil || nonce == math.MaxUint64 || strconv.FormatUint(nonce, 10) != row.Nonce || row.GasLimit < nativeTransferGas || row.ChainId != chainassets.BaseSepoliaChainID {
		return nil, ErrInvalidRequest
	}
	addr, err := baseAddress(row.Recipient)
	if err != nil || addr == row.Sender {
		return nil, ErrInvalidRequest
	}
	to := common.HexToAddress(addr)
	tx := &types.DynamicFeeTx{ChainID: big.NewInt(row.ChainId), Nonce: nonce, To: &to, Gas: uint64(row.GasLimit), GasFeeCap: fee, GasTipCap: tip}
	switch row.AssetId {
	case chainassets.BaseSepoliaETH:
		value, err := baseUint(row.WeiAmount)
		if err != nil || value.Sign() == 0 || row.TokenAtoms != "" {
			return nil, fmt.Errorf("%w: invalid ETH amount in wei", ErrInvalidRequest)
		}
		tx.Value = value
	case baseusdc.AssetID:
		amount, err := baseUint(row.TokenAtoms)
		if err != nil || amount.Sign() == 0 || row.WeiAmount != "0" {
			return nil, fmt.Errorf("%w: invalid USDC transfer amounts", ErrInvalidRequest)
		}
		contract := common.HexToAddress(baseusdc.SepoliaContract)
		tx.To = &contract
		tx.Data = baseusdc.TransferData(to, amount)
	default:
		return nil, fmt.Errorf("%w: unsupported Base payout asset", ErrInvalidRequest)
	}
	return types.NewTx(tx), nil
}

type baseTokenNode interface {
	SubmitBaseUSDC(context.Context, *types.Transaction) error
}

func (s *Base) broadcaster(assetID string) (func(context.Context, *types.Transaction) error, error) {
	switch assetID {
	case chainassets.BaseSepoliaETH:
		return s.node.SubmitBaseETH, nil
	case baseusdc.AssetID:
		token, ok := s.node.(baseTokenNode)
		if !ok {
			return nil, ErrUnsupportedBaseToken
		}
		return token.SubmitBaseUSDC, nil
	default:
		return nil, fmt.Errorf("%w: unsupported Base payout asset", ErrInvalidRequest)
	}
}

type BaseTransfer struct {
	AssetID    string
	TokenAtoms string
	Recipient  string
	WeiAmount  string
	GasLimit   int64
	FeeCap     string
	TipCap     string
}

// The caller explicitly approves the gas limit and both EIP-1559 caps. A new
// business key may reserve only the current pending nonce on this test wallet.
func (s *Base) Prepare(ctx context.Context, key string, payment BaseTransfer) (*model.BasePayout, error) {
	if strings.HasPrefix(key, MerchantSettlementPrefix) || strings.HasPrefix(key, MerchantChangePrefix) || strings.HasPrefix(key, MerchantRefundPrefix) || strings.HasPrefix(key, BaseSurplusPrefix) || strings.HasPrefix(key, chainreceipt.TreasuryMovePrefix) {
		return nil, ErrInvalidRequest
	}
	if payment.AssetID == "" {
		payment.AssetID = chainassets.BaseSepoliaETH
	}
	recipient, err := baseAddress(payment.Recipient)
	if err != nil {
		return nil, err
	}
	existing := func() (*model.BasePayout, error) {
		row, err := s.Find(ctx, key)
		if err == nil && (row.Recipient != recipient || row.AssetId != payment.AssetID || row.TokenAtoms != payment.TokenAtoms || row.WeiAmount != payment.WeiAmount || row.GasLimit != payment.GasLimit || row.FeeCap != payment.FeeCap || row.TipCap != payment.TipCap) {
			return nil, ErrConflict
		}
		return row, err
	}
	if row, err := existing(); !errors.Is(err, model.ErrNotFound) {
		return row, err
	}
	if _, err := s.broadcaster(payment.AssetID); err != nil {
		return nil, err
	}
	nonce, err := s.node.PendingBaseNonce(ctx, s.sender)
	if err != nil {
		return nil, err
	}
	row := &model.BasePayout{
		RequestKey: key, ChainId: chainassets.BaseSepoliaChainID, Sender: s.sender, Recipient: recipient,
		AssetId: payment.AssetID, WeiAmount: payment.WeiAmount, TokenAtoms: payment.TokenAtoms,
		Nonce: strconv.FormatUint(nonce, 10), GasLimit: payment.GasLimit, FeeCap: payment.FeeCap, TipCap: payment.TipCap, State: Prepared,
	}
	tx, err := baseUnsigned(row)
	if err != nil {
		return nil, err
	}
	row.SigningHash = baseSigner.Hash(tx).Hex()
	// Let MySQL initialize the schedule and its UTC clock.
	_, err = s.conn.ExecCtx(ctx, "INSERT INTO base_payout(request_key,chain_id,sender,recipient,asset_id,wei_amount,token_atoms,nonce,gas_limit,fee_cap,tip_cap,signing_hash,state) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)", key, row.ChainId, row.Sender, row.Recipient, row.AssetId, row.WeiAmount, row.TokenAtoms, row.Nonce, row.GasLimit, row.FeeCap, row.TipCap, row.SigningHash, Prepared)
	var duplicate *mysql.MySQLError
	if errors.As(err, &duplicate) && duplicate.Number == 1062 {
		row, err = existing()
		if errors.Is(err, model.ErrNotFound) {
			return nil, ErrBaseNonceReserved
		}
		return row, err
	}
	if err != nil {
		return nil, err
	}
	return s.Find(ctx, key)
}
func baseSigned(row *model.BasePayout, wire string) (*types.Transaction, error) {
	unsigned, err := baseUnsigned(row)
	if err != nil {
		return nil, err
	}
	if row.SigningHash != baseSigner.Hash(unsigned).Hex() {
		return nil, ErrConflict
	}
	if len(wire) > 512 {
		return nil, ErrInvalidSignature
	}
	raw, err := hexutil.Decode(wire)
	var tx types.Transaction
	if err != nil || tx.UnmarshalBinary(raw) != nil || tx.Type() != types.DynamicFeeTxType || tx.ChainId().Cmp(unsigned.ChainId()) != 0 || baseSigner.Hash(&tx) != baseSigner.Hash(unsigned) {
		return nil, ErrInvalidSignature
	}
	sender, err := types.Sender(baseSigner, &tx)
	if err != nil || sender != common.HexToAddress(row.Sender) {
		return nil, ErrInvalidSignature
	}
	return &tx, nil
}
func (s *Base) Bind(ctx context.Context, key, wire string) (*model.BasePayout, error) {
	row, err := s.Find(ctx, key)
	if err != nil {
		return nil, err
	}
	tx, err := baseSigned(row, wire)
	if err != nil {
		return nil, err
	}
	wire = strings.ToLower(wire)
	if row.State == Prepared {
		_, err = s.conn.ExecCtx(ctx, "UPDATE base_payout SET signed_tx=?,tx_hash=?,state=?,updated_at=UTC_TIMESTAMP(6) WHERE id=? AND state=?", wire, tx.Hash().Hex(), Signed, row.Id, Prepared)
		if err != nil {
			return nil, err
		}
		row, err = s.Find(ctx, key)
		if err != nil {
			return nil, err
		}
	}
	if row.SignedTx != wire || row.TxHash != tx.Hash().Hex() {
		return nil, ErrConflict
	}
	return row, nil
}
func (s *Base) Step(ctx context.Context, key string) (*model.BasePayout, error) {
	return s.step(ctx, key, nil, false)
}

func (s *Base) CheckMerchantSettlement(ctx context.Context, key string) (*model.BasePayout, error) {
	if !strings.HasPrefix(key, MerchantSettlementPrefix) {
		return nil, ErrInvalidRequest
	}
	return s.step(ctx, key, nil, true)
}

func (s *Base) step(ctx context.Context, key string, claim *recoveryClaim, checkOnly bool) (*model.BasePayout, error) {
	row, err := s.Find(ctx, key)
	if err != nil {
		return nil, err
	}
	if row.State == Prepared {
		return row, ErrInvalidSignature
	}
	tx, err := baseSigned(row, row.SignedTx)
	if err != nil {
		return row, err
	}
	if tx.Hash().Hex() != row.TxHash {
		return row, ErrConflict
	}
	if row.State == BaseConfirmed || row.State == BaseFailed {
		return row, nil
	}
	bound := false
	if strings.HasPrefix(row.RequestKey, withdrawalPrefix) {
		err = s.conn.QueryRowCtx(ctx, &bound, "SELECT EXISTS(SELECT 1 FROM usd_withdrawal WHERE base_payout_id=?)", row.Id)
		if err != nil {
			return row, err
		}
		if bound && s.settleWithdrawal == nil {
			return row, fmt.Errorf("%w: Base withdrawal settlement unavailable", ErrConflict)
		}
	}
	settlement := strings.HasPrefix(key, MerchantSettlementPrefix)
	refund := strings.HasPrefix(key, MerchantRefundPrefix)
	var handler BaseBoundSettlement
	restricted := false
	switch {
	case strings.HasPrefix(key, BaseSurplusPrefix):
		handler, restricted = s.surplus, true
	case strings.HasPrefix(key, chainreceipt.TreasuryMovePrefix):
		handler, restricted = s.treasury, true
	}
	var boundBudget string
	if restricted {
		if handler == nil || !chainassets.IsBaseWithdrawalAsset(row.AssetId) {
			return row, ErrConflict
		}
		boundBudget, err = handler.ValidateBasePayout(ctx, row)
		if err != nil {
			return row, err
		}
	} else if settlement {
		if s.settleMerchant == nil || !chainassets.IsBaseWithdrawalAsset(row.AssetId) {
			return row, ErrConflict
		}
		atoms := row.TokenAtoms
		if row.AssetId == chainassets.BaseSepoliaETH {
			atoms = "0"
		}
		// Never send an orphan, a superseded attempt or a transfer for a different authorization.
		err = s.conn.QueryRowCtx(ctx, &boundBudget, `SELECT CAST(a.budget_wei AS CHAR) FROM merchant_base_settlement_attempt a
 JOIN merchant_sol_settlement r ON r.id=a.settlement_id AND r.base_payout_id=a.payout_id AND r.accepted_quote_id=a.quote_id
 JOIN merchant_sol_settlement_quote q ON q.id=a.quote_id AND q.settlement_id=r.id
 WHERE a.payout_id=? AND r.state='paying' AND r.payout_signature=? AND r.sender=? AND r.recipient=? AND r.asset_id=?
 AND CAST(q.net_wei AS CHAR)=? AND CAST(q.net_token_atoms AS CHAR)=? AND a.actual_wei IS NULL AND q.accepted_at IS NOT NULL AND a.budget_wei<=q.fee_cap_wei-r.used_fee_wei`, row.Id, row.TxHash, row.Sender, row.Recipient, row.AssetId, row.WeiAmount, atoms)
		if err != nil {
			return row, err
		}
	} else if refund {
		if s.settleRefund == nil || !chainassets.IsBaseWithdrawalAsset(row.AssetId) {
			return row, fmt.Errorf("%w: merchant Base refund settlement unavailable", ErrConflict)
		}
		atoms := row.WeiAmount
		if row.AssetId == baseusdc.AssetID {
			atoms = row.TokenAtoms
		}
		// Only the current signed attempt can be replayed. A change transaction
		// or an old refund hash must never be used as an approval.
		err = s.conn.QueryRowCtx(ctx, &boundBudget, `SELECT CAST(a.budget_wei AS CHAR) FROM merchant_base_refund_attempt a
 JOIN merchant_base_refund r ON a.refund_id=r.id AND r.payout_id=a.payout_id
 WHERE a.payout_id=? AND r.payout_hash=? AND r.sender=? AND r.recipient=? AND r.asset_id=? AND r.principal_atoms=? AND a.actual_wei IS NULL
 AND a.budget_wei<=r.fee_cap_wei-r.merchant_wei`, row.Id, row.TxHash, row.Sender, row.Recipient, row.AssetId, atoms)
		if err != nil {
			return row, err
		}
	}
	var logIndex sql.NullInt64
	var stored chainreceipt.Stored
	if row.AssetId == baseusdc.AssetID {
		stored, err = s.receipts.RecordUSDCPayoutOutcome(ctx, row.TxHash, s.sender, row.Recipient, row.TokenAtoms, bound || settlement || refund || restricted || strings.HasPrefix(key, MerchantChangePrefix))
		if err == nil {
			logIndex = sql.NullInt64{Valid: true, Int64: int64(stored.Receipt.Event.Instruction)}
		}
	} else {
		stored, err = s.receipts.RecordNativePayout(ctx, row.TxHash, s.sender, row.Recipient, row.WeiAmount)
	}
	if settlement || refund || restricted || row.MerchantBudgetWei.Valid {
		settle := s.settleChange
		if restricted {
			settle = handler.SettleBasePayout
		} else if settlement {
			settle = s.settleMerchant
		} else if refund {
			settle = s.settleRefund
		}
		if settle == nil {
			return row, errors.New("Base change settlement unavailable")
		}
		var failure *chainreceipt.BasePayoutFailure
		if err == nil || errors.As(err, &failure) {
			if e := settle(ctx, row, stored, failure); e != nil {
				return row, e
			}
			return s.Find(ctx, key)
		}
	}
	if strings.HasPrefix(key, MerchantChangePrefix) {
		var failure *chainreceipt.BasePayoutFailure
		if errors.As(err, &failure) {
			_, err = s.conn.ExecCtx(ctx, "UPDATE base_payout SET state=?,merchant_return_fee_wei=?,recovery_state=?,recovery_lease_until=NULL,recovery_checked_at=UTC_TIMESTAMP(6),recovery_error=? WHERE id=? AND state IN (?,?)", BaseFailed, failure.Transaction().FeeAtoms, RecoveryFailed, fmt.Sprintf("%s; platform fee %s wei at block %d", failure.Error(), failure.Transaction().FeeAtoms, failure.Transaction().Slot), row.Id, Signed, Submitted)
			if err != nil {
				return row, err
			}
			return s.Find(ctx, key)
		}
	}
	if bound {
		var failure *chainreceipt.BasePayoutFailure
		if err == nil || errors.As(err, &failure) {
			if err = s.settleWithdrawal(ctx, row, stored, failure); err != nil {
				return row, err
			}
			return s.Find(ctx, key)
		}
	}
	if err == nil {
		var returnFee sql.NullString
		if strings.HasPrefix(key, MerchantChangePrefix) {
			returnFee = sql.NullString{String: stored.Receipt.Transaction.FeeAtoms, Valid: true}
		}
		_, err = s.conn.ExecCtx(ctx, "UPDATE base_payout SET state=?,transfer_log_index=?,merchant_return_fee_wei=?,recovery_state=?,recovery_lease_until=NULL,recovery_checked_at=UTC_TIMESTAMP(6),recovery_error='',updated_at=UTC_TIMESTAMP(6) WHERE id=? AND state IN (?,?)", BaseConfirmed, logIndex, returnFee, RecoveryConfirmed, row.Id, Signed, Submitted)
		if err != nil {
			return row, err
		}
		return s.Find(ctx, key)
	}
	// After the first broadcast attempt a missing hash is inconclusive.
	// Keep observing the original hash even when the pending nonce is unchanged.
	if restricted && row.Attempts > 0 && errors.Is(err, chainreceipt.ErrBaseHashAbsent) {
		return row, ErrOutcomeUnknown
	}
	if checkOnly || !errors.Is(err, chainreceipt.ErrBaseHashAbsent) {
		return row, err
	}
	nonce, err := s.node.PendingBaseNonce(ctx, s.sender)
	if err != nil {
		return row, err
	}
	if nonce != tx.Nonce() {
		return row, fmt.Errorf("%w: original=%d pending=%d", ErrBaseNonceChanged, tx.Nonce(), nonce)
	}
	submit, err := s.broadcaster(row.AssetId)
	if err != nil {
		return row, err
	}
	if settlement || refund || restricted || row.MerchantBudgetWei.Valid {
		if !refund && !settlement && !restricted {
			boundBudget = row.MerchantBudgetWei.String
		}
		cap, e := baseUint(boundBudget)
		if e != nil || cap.Sign() == 0 {
			return row, errors.New("Base payout budget guard unavailable")
		}
		if restricted {
			checker, ok := s.node.(interface {
				CheckBaseSurplusBudget(context.Context, *types.Transaction, string, *big.Int) error
			})
			if !ok {
				return row, ErrConflict
			}
			err = checker.CheckBaseSurplusBudget(ctx, tx, s.sender, cap)
		} else {
			guard, ok := s.node.(interface {
				CheckBaseChangeBudget(context.Context, *types.Transaction, string, *big.Int) error
			})
			if !ok {
				return row, errors.New("Base payout budget guard unavailable")
			}
			err = guard.CheckBaseChangeBudget(ctx, tx, s.sender, cap)
		}
		if err != nil {
			return row, err
		}
	}
	// Reserve one attempt before the network call. After a lost response the
	// only possible replay has exactly the same signed bytes, nonce and hash.
	update := "UPDATE base_payout SET attempts=attempts+1,updated_at=UTC_TIMESTAMP(6) WHERE id=? AND state=? AND attempts=? AND recovery_state=?"
	args := []any{row.Id, row.State, row.Attempts}
	if claim == nil {
		args = append(args, RecoveryReady)
	} else {
		update += " AND recovery_generation=? AND recovery_lease_until>UTC_TIMESTAMP(6)"
		args = append(args, RecoveryRunning, claim.Generation)
	}
	res, err := s.conn.ExecCtx(ctx, update, args...)
	if err != nil {
		return row, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return row, err
	}
	if n == 0 {
		current, err := s.Find(ctx, key)
		if err == nil && current.State != BaseConfirmed {
			if claim != nil && (current.RecoveryState != RecoveryRunning || current.RecoveryGeneration != claim.Generation) {
				return current, ErrRecoveryLeaseLost
			}
			if claim == nil && current.RecoveryState != RecoveryReady {
				return current, fmt.Errorf("Base replay unavailable while recovery is %s", current.RecoveryState)
			}
		}
		return current, err
	}
	row.Attempts++
	if err = submit(ctx, tx); err != nil {
		return row, fmt.Errorf("%w: %w", ErrOutcomeUnknown, err)
	}
	_, err = s.conn.ExecCtx(ctx, "UPDATE base_payout SET state=?,updated_at=UTC_TIMESTAMP(6) WHERE id=? AND state=?", Submitted, row.Id, Signed)
	if err != nil {
		return row, err
	}
	return s.Find(ctx, key)
}

func (s *Base) WithChangeSettlement(f BaseWithdrawalSettlement) *Base { s.settleChange = f; return s }

func (s *Base) WithMerchantSettlement(f BaseWithdrawalSettlement) *Base {
	s.settleMerchant = f
	return s
}
func (r *BaseRecovery) WithMerchantSettlement(f BaseWithdrawalSettlement) *BaseRecovery {
	r.executor.WithMerchantSettlement(f)
	return r
}

func (s *Base) WithMerchantRefund(f BaseWithdrawalSettlement) *Base { s.settleRefund = f; return s }
func (r *BaseRecovery) WithMerchantRefund(f BaseWithdrawalSettlement) *BaseRecovery {
	r.executor.WithMerchantRefund(f)
	return r
}

func (s *Base) WithSurplus(f BaseBoundSettlement) *Base { s.surplus = f; return s }
func (r *BaseRecovery) WithSurplus(f BaseBoundSettlement) *BaseRecovery {
	r.executor.WithSurplus(f)
	return r
}

func (s *Base) WithTreasuryMove(f BaseBoundSettlement) *Base { s.treasury = f; return s }
func (r *BaseRecovery) WithTreasuryMove(f BaseBoundSettlement) *BaseRecovery {
	r.executor.WithTreasuryMove(f)
	return r
}
