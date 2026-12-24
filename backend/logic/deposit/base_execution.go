package deposit

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	accounts "github.com/0xabcd-k/DexWallet/backend/model/account"
	model "github.com/0xabcd-k/DexWallet/backend/model/deposit"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const baseCreditAction account.Action = "credit_base_usdc"
const baseETHCreditAction account.Action = "credit_base_eth"

type BaseDepositNetwork interface {
	BaseDepositEnvelope(context.Context, chainassets.DepositPreview, []byte) (*types.Transaction, error)
	BroadcastBaseDeposit(context.Context, *types.Transaction, chainassets.DepositPreview, string) error
	ReadBaseEvidence(context.Context, string, string) (chainassets.BaseEvidence, error)
	ReadBaseDepositETHEvidence(context.Context, string, string) (chainassets.BaseEvidence, error)
}
type BaseExecution struct {
	conn   sqlx.SqlConn
	db     *transaction.Runner
	ledger *account.Service
	chain  BaseDepositNetwork
}

func NewBaseExecution(conn sqlx.SqlConn, db *transaction.Runner, ledger *account.Service, chain BaseDepositNetwork) *BaseExecution {
	return &BaseExecution{conn, db, ledger, chain}
}

type BaseBudget struct {
	Recipient, MerchantOrderIdx  string
	ETHWei, USDCAtoms, MaxFeeWei *big.Int
}

// Only the unsigned stage needs the local operator's one-order budget and key.
// Later steps reconstruct and observe the single durable wire even after expiry.
func (s *BaseExecution) Step(ctx context.Context, idx string, budget BaseBudget, key *ecdsa.PrivateKey) (*model.BaseDepositOrder, error) {
	rows := model.NewBaseDepositOrderModel(s.conn)
	o, err := rows.FindOneByQuoteIdx(ctx, idx)
	if err != nil {
		return nil, err
	}
	if o.State == BaseFailed || o.State == BaseCredited || (o.State == BaseReview && (!o.TxHash.Valid || o.ActualFeeWei != "")) {
		return o, nil
	}
	record, err := model.NewDepositQuoteConfirmationModel(s.conn).FindOne(ctx, idx)
	if err != nil {
		return o, err
	}
	var q chainassets.DepositPreview
	if err = json.Unmarshal([]byte(record.SnapshotJson), &q); err != nil {
		return o, err
	}
	if o.AssetId != q.AssetID || q.QuoteIdx != idx || q.ExpiresAt != record.QuoteExpiresAt.UnixMilli() || o.AcceptedAt.Before(record.ConfirmedAt) || o.AcceptedAt.UnixMilli() >= q.ExpiresAt || !strings.EqualFold(o.Sponsor, q.FeePayer) {
		return o, errors.New("inconsistent Base deposit admission")
	}
	a, err := q.BaseAuthorization()
	if err != nil {
		return o, err
	}
	data, err := a.Data(o.UserSignature)
	if err != nil {
		return o, err
	}
	cap, err := q.BaseFeeLimitWei()
	if err != nil {
		return o, err
	}
	funded := q.BaseFailureFeeCapUSD != "" || o.FailureFeeCapUsd.Valid
	if funded {
		if o.FailureFeeOutcome != "" {
			return o, errors.New("Base deposit fee authorization already settled")
		}
		if _, err := acceptedBaseDepositReserve(o, q); err != nil {
			return o, err
		}
	}
	stopUnsent := func() (*model.BaseDepositOrder, error) {
		if err := s.stopDepositBeforeSend(ctx, o, q); err != nil {
			return o, err
		}
		return rows.FindOne(ctx, o.Id)
	}
	mark := func(state string) (*model.BaseDepositOrder, error) {
		if state == o.State {
			return o, nil
		}
		_, err := s.conn.ExecCtx(ctx, "UPDATE base_deposit_order SET state=? WHERE id=? AND state=?", state, o.Id, o.State)
		if err != nil {
			return o, err
		}
		return rows.FindOne(ctx, o.Id)
	}
	if !o.TxHash.Valid {
		if time.Now().Unix() >= q.BaseValidBefore {
			if q.MerchantOrderIdx != "" {
				if err = s.settleMerchant(ctx, o, record.UserId, q, chainreceipt.Receipt{}, true); err != nil {
					return o, err
				}
				return rows.FindOne(ctx, o.Id)
			}
			if funded {
				return stopUnsent()
			}
			return mark(BaseReview)
		}
		gross := budget.USDCAtoms
		if q.AssetID == chainassets.BaseSepoliaETH {
			gross = budget.ETHWei
		}
		if budget.MerchantOrderIdx != q.MerchantOrderIdx || key == nil || gross == nil || budget.MaxFeeWei == nil || a.Amount.Cmp(gross) != 0 || cap.Cmp(budget.MaxFeeWei) > 0 || !common.IsHexAddress(budget.Recipient) || common.HexToAddress(budget.Recipient) != a.To || crypto.PubkeyToAddress(key.PublicKey) != common.HexToAddress(q.FeePayer) {
			return o, errors.New("explicit matching Base sponsor, recipient, asset quantity and fee budget required")
		}
		if q.BasePaymentCapUSD != "" {
			if err = s.db.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
				for _, purpose := range []string{BaseGasPayment, BaseGasChange} {
					g, e := lockBaseGrant(ctx, tx, q, purpose)
					if e != nil {
						return e
					}
					if g.Outcome != "" {
						return errors.New("Base payment fee grant already settled")
					}
				}
				return nil
			}); err != nil {
				return o, err
			}
		}
		unsigned, err := s.chain.BaseDepositEnvelope(ctx, q, data)
		if err != nil && (funded || q.MerchantOrderIdx != "") {
			var e *apperror.Error
			if errors.As(err, &e) && e.Code == apperror.Conflict {
				if funded {
					return stopUnsent()
				}
				if e := s.settleMerchant(ctx, o, record.UserId, q, chainreceipt.Receipt{}, true); e != nil {
					return o, e
				}
				return rows.FindOne(ctx, o.Id)
			}
		}
		if err != nil {
			return o, err
		}
		signed, err := types.SignTx(unsigned, types.LatestSignerForChainID(unsigned.ChainId()), key)
		if err != nil {
			return o, err
		}
		if err = chainassets.CheckBaseDepositWire(q, signed, data); err != nil {
			return o, err
		}
		wire, err := signed.MarshalBinary()
		if err != nil {
			return o, err
		}
		if signed.Nonce() > math.MaxInt64 {
			return o, errors.New("unsupported sponsor nonce")
		}
		err = s.saveBaseSignature(ctx, o, q, signed, wire)
		if err != nil {
			return o, err
		}
		return rows.FindOne(ctx, o.Id)
	}
	wire, err := hexutil.Decode(o.SignedWire)
	if err != nil {
		return o, err
	}
	var tx types.Transaction
	if err = tx.UnmarshalBinary(wire); err != nil {
		return o, err
	}
	if tx.Hash().Hex() != o.TxHash.String || !o.SponsorNonce.Valid || uint64(o.SponsorNonce.Int64) != tx.Nonce() {
		return o, errors.New("inconsistent saved Base transaction")
	}
	if err := chainassets.CheckBaseDepositWire(q, &tx, data); err != nil {
		return o, err
	}
	read := s.chain.ReadBaseEvidence
	if q.AssetID == chainassets.BaseSepoliaETH {
		read = s.chain.ReadBaseDepositETHEvidence
	}
	e, err := read(ctx, chainassets.BaseSepolia, o.TxHash.String)
	if err != nil {
		return o, err
	}
	r, err := chainreceipt.VerifyBaseDeposit(e, &tx, q, o.UserSignature)
	if q.MerchantOrderIdx != "" && (err == nil || errors.Is(err, chainreceipt.ErrExecutionFailed)) {
		if err != nil {
			node, ok := s.chain.(merchantBaseNode)
			if !ok {
				return o, errors.New("merchant authorization lookup unavailable")
			}
			block := r.Transaction.BlockHash
			if q.CombinedBalanceUSD != "" {
				// The reverted transaction does not consume the wallet permission.
				// Require a finalized head beyond its window before releasing the principal.
				var head struct {
					Hash      common.Hash
					Timestamp *hexutil.Uint64
				}
				if json.Unmarshal(e.Finalized, &head) != nil || head.Hash == (common.Hash{}) || head.Timestamp == nil {
					return o, errors.New("missing finalized Base combined authorization block")
				}
				if uint64(*head.Timestamp) <= uint64(q.BaseValidBefore) {
					return mark(BaseReview)
				}
				block = head.Hash.Hex()
			}
			used, e := node.MerchantBaseNonceUsed(ctx, q, block)
			if e != nil {
				return o, e
			}
			if used {
				return mark(BaseReview)
			}
		}
		if e := s.settleMerchant(ctx, o, record.UserId, q, r, err != nil); e != nil {
			return o, e
		}
		return rows.FindOne(ctx, o.Id)
	}
	switch {
	case err == nil:
		creditUser := record.UserId
		if q.Beneficiary != nil {
			creditUser = q.Beneficiary.UserID
		}
		if err = s.credit(ctx, o, creditUser, q, r); err != nil {
			return o, err
		}
		return rows.FindOne(ctx, o.Id)
	case errors.Is(err, chainreceipt.ErrExecutionFailed):
		return s.reviewDepositRevert(ctx, o, q, e.Finalized, r.Transaction)
	case errors.Is(err, chainreceipt.ErrUnconfirmed):
		return o, nil
	case !errors.Is(err, chainreceipt.ErrBaseHashAbsent):
		return o, err
	}
	if q.MerchantOrderIdx != "" {
		node, ok := s.chain.(merchantBaseNode)
		if !ok {
			return o, errors.New("merchant authorization lookup unavailable")
		}
		used, err := node.MerchantBaseNonceUsed(ctx, q, "")
		if err != nil {
			return o, err
		}
		if used {
			return mark(BaseReview)
		}
	}
	if time.Now().Unix() >= q.BaseValidBefore {
		if q.MerchantOrderIdx != "" {
			if err = s.releaseUnsentMerchant(ctx, o, record.UserId, q); err != nil {
				return o, err
			}
			return rows.FindOne(ctx, o.Id)
		}
		if funded {
			return stopUnsent()
		}
		return mark(BaseReview)
	}
	if o.State == BaseReview {
		return o, nil
	}
	if !bytes.Equal(bytes.TrimSpace(e.Transaction), []byte("null")) || !bytes.Equal(bytes.TrimSpace(e.Receipt), []byte("null")) {
		return o, errors.New("incomplete Base history lookup")
	}
	if funded || q.MerchantOrderIdx != "" {
		node, ok := s.chain.(interface {
			BroadcastCheckedBase(context.Context, *types.Transaction, chainassets.DepositPreview, string, func() error) error
		})
		if !ok {
			return o, errors.New("Base broadcast guard unavailable")
		}
		err := node.BroadcastCheckedBase(ctx, &tx, q, o.UserSignature, func() error {
			if funded {
				return s.markDepositBroadcast(ctx, o)
			}
			return s.markMerchantBroadcast(ctx, idx)
		})
		var conflict *apperror.Error
		if errors.As(err, &conflict) && conflict.Code == apperror.Conflict {
			if funded {
				return stopUnsent()
			}
			if e := s.releaseUnsentMerchant(ctx, o, record.UserId, q); e != nil {
				return o, e
			}
			return rows.FindOne(ctx, o.Id)
		}
		return o, err
	}
	return o, s.chain.BroadcastBaseDeposit(ctx, &tx, q, o.UserSignature)
}

func (s *BaseExecution) reviewDepositRevert(ctx context.Context, o *model.BaseDepositOrder, q chainassets.DepositPreview, final json.RawMessage, facts chainreceipt.Transaction) (*model.BaseDepositOrder, error) {
	var head struct {
		Hash      common.Hash
		Timestamp *hexutil.Uint64
	}
	if err := json.Unmarshal(final, &head); err != nil || head.Timestamp == nil || head.Hash == (common.Hash{}) {
		return o, errors.New("missing finalized Base authorization block")
	}
	// Even after a revert, another relayer can use a USDC authorization until
	// it expires on-chain. Query its state at the same verified finalized head.
	state, fee, height := BaseReview, "", int64(0)
	if uint64(*head.Timestamp) > uint64(q.BaseValidBefore) {
		node, ok := s.chain.(interface {
			BaseAuthorizationUsed(context.Context, chainassets.DepositPreview, string) (bool, error)
		})
		if !ok {
			return o, errors.New("Base deposit authorization lookup unavailable")
		}
		used, err := node.BaseAuthorizationUsed(ctx, q, head.Hash.Hex())
		if err != nil {
			return o, err
		}
		if !used {
			state, fee, height = BaseFailed, facts.FeeAtoms, facts.Slot
		}
	}
	err := s.db.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		var row model.BaseDepositOrder
		if err := tx.QueryRowCtx(ctx, &row, "SELECT * FROM base_deposit_order WHERE id=? FOR UPDATE", o.Id); err != nil {
			return err
		}
		if row.State != BaseSigned && row.State != BaseReview || row.ActualFeeWei != "" {
			return nil
		}
		if row.TxHash != o.TxHash || row.TxHash.String != facts.Signature {
			return errors.New("original Base deposit hash changed")
		}
		if state == BaseFailed {
			if err := s.settleDepositGas(ctx, tx, &row, q, "", fee, ""); err != nil {
				return err
			}
		}
		_, err := tx.ExecCtx(ctx, "UPDATE base_deposit_order SET state=?,actual_fee_wei=?,finalized_height=? WHERE id=?", state, fee, height, row.Id)
		return err
	})
	if err != nil {
		return o, err
	}
	return model.NewBaseDepositOrderModel(s.conn).FindOne(ctx, o.Id)
}

func (s *BaseExecution) credit(ctx context.Context, o *model.BaseDepositOrder, userID int64, q chainassets.DepositPreview, r chainreceipt.Receipt) error {
	fee, ok := new(big.Int).SetString(r.Transaction.FeeAtoms, 10)
	if !ok || fee.Sign() < 0 {
		return errors.New("invalid verified network fee")
	}
	cap, err := q.BaseFeeLimitWei()
	if err != nil {
		return err
	}
	return s.db.TransactCtx(ctx, func(ctx context.Context, session sqlx.Session) error {
		var row model.BaseDepositOrder
		if err := session.QueryRowCtx(ctx, &row, "SELECT * FROM base_deposit_order WHERE id=? FOR UPDATE", o.Id); err != nil {
			return err
		}
		if row.State == BaseCredited {
			return nil
		}
		if row.State != BaseSigned && row.State != BaseReview {
			return errors.New("ineligible Base credit state")
		}
		if err := s.settleDepositGas(ctx, session, &row, q, baseGasOnChain, "", ""); err != nil {
			return err
		}
		if fee.Cmp(cap) > 0 {
			_, err := session.ExecCtx(ctx, "UPDATE base_deposit_order SET state=?,actual_fee_wei=?,finalized_height=? WHERE id=?", BaseReview, fee.String(), r.Transaction.Slot, o.Id)
			return err
		}
		net, err := baseCreditAmount(q, r.Event.Atoms, fee, cap)
		if err != nil {
			return err
		}
		var assigned bool
		if err := session.QueryRowCtx(ctx, &assigned, `SELECT EXISTS(SELECT 1 FROM chain_observed_transaction t JOIN chain_transfer_event e ON e.transaction_id=t.id
   WHERE t.network=? AND t.signature=? AND e.event_kind=? AND e.instruction_index=?
    AND (EXISTS(SELECT 1 FROM chain_receive_request r WHERE r.matched_event_id=e.id)
     OR EXISTS(SELECT 1 FROM chain_receipt_supplement p WHERE p.second_event_id=e.id AND p.confirmed_at IS NOT NULL)))`, chainassets.BaseSepolia, o.TxHash.String, r.Event.Kind, r.Event.Instruction); err != nil {
			return err
		}
		if assigned {
			return fmt.Errorf("Base deposit %s: %w", o.QuoteIdx, chainreceipt.ErrReceiveConflict)
		}
		action := baseCreditAction
		if q.AssetID == chainassets.BaseSepoliaETH {
			action = baseETHCreditAction
		}
		voucher, err := s.ledger.Post(ctx, session, account.Posting{Source: account.Source{Type: account.BusinessDeposit, ID: o.Id, Action: action}, Entries: []account.Entry{{System: account.SystemUSDClearing, Side: account.SideDebit, Amount: net}, account.Credit(userID, accounts.KindUSD, net)}})
		if err != nil {
			return err
		}
		_, err = session.ExecCtx(ctx, "UPDATE base_deposit_order SET state=?,actual_fee_wei=?,finalized_height=?,credit_voucher_id=?,credited_usd=? WHERE id=?", BaseCredited, fee.String(), r.Transaction.Slot, voucher, net, o.Id)
		return err
	})
}

// Apply both original USD rates and round only the final ledger amount.
func baseCreditAmount(q chainassets.DepositPreview, atoms string, fee, cap *big.Int) (decimal.Decimal, error) {
	rate, err := decimal.NewFromString(q.USDPerCoin)
	if err != nil || !rate.IsPositive() {
		return decimal.Zero, errors.New("invalid locked deposit asset rate")
	}
	gasRate, err := decimal.NewFromString(q.GasUSDPerCoin)
	if err != nil || !gasRate.IsPositive() {
		return decimal.Zero, errors.New("invalid locked ETH/USD rate")
	}
	received, err := decimal.NewFromString(atoms)
	if err != nil {
		return decimal.Zero, err
	}
	usd, _ := accounts.Lookup(accounts.KindUSD)
	var scale int32
	switch q.AssetID {
	case baseusdc.AssetID:
		scale = 6
	case chainassets.BaseSepoliaETH:
		scale = 18
		if !rate.Equal(gasRate) {
			return decimal.Zero, errors.New("different ETH rates in same quote")
		}
	default:
		return decimal.Zero, errors.New("unsupported deposit settlement asset")
	}
	gross, err := q.ReceivedDepositUSD(received.Shift(-scale), rate)
	if err != nil {
		return decimal.Zero, err
	}
	quoted := gross.Sub(decimal.NewFromBigInt(cap, -18).Mul(gasRate)).Truncate(usd.Scale)
	if quoted.StringFixed(usd.Scale) != q.NetUSD {
		return decimal.Zero, errors.New("original Base net differs from locked terms")
	}
	net := gross.Sub(decimal.NewFromBigInt(fee, -18).Mul(gasRate)).Truncate(usd.Scale)
	if !net.IsPositive() {
		return decimal.Zero, errors.New("nonpositive Base deposit credit")
	}
	return net, nil
}

func (s *BaseExecution) saveBaseSignature(ctx context.Context, o *model.BaseDepositOrder, q chainassets.DepositPreview, signed *types.Transaction, wire []byte) error {
	save := func(exec sqlx.Session) error {
		result, err := exec.ExecCtx(ctx, "UPDATE base_deposit_order SET state=?,sponsor_nonce=?,signed_wire=?,tx_hash=? WHERE id=? AND state=?", BaseSigned, signed.Nonce(), hexutil.Encode(wire), signed.Hash().Hex(), o.Id, Accepted)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil || count == 0 || q.MerchantOrderIdx == "" {
			return err
		}
		_, err = exec.ExecCtx(ctx, "INSERT INTO merchant_base_nonce(request_key,sender,nonce) VALUES(?,?,?)", "merchant-pay:"+q.QuoteIdx, o.Sponsor, signed.Nonce())
		return err
	}
	if q.MerchantOrderIdx == "" {
		return save(s.conn)
	}
	return s.db.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error { return save(tx) })
}
