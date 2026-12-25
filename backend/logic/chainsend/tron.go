package chainsend

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/tronnative"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	"github.com/go-sql-driver/mysql"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const TRONConfirmed = "confirmed"

var ErrTRONExpired = errors.New("original TRON authorization expired; continue reconciling its txID")

type TRONNode interface {
	NileHead(context.Context) (tronnative.Head, error)
	NileTransactionSeen(context.Context, string) (bool, error)
	SubmitNileTRX(context.Context, tronnative.Signed) error
}
type tronTokenNode interface {
	NileUSDTContract() string
	SubmitNileUSDT(context.Context, tronnative.Signed) error
}

func (s *TRON) tokenNode(contract string) (tronTokenNode, error) {
	n, ok := s.node.(tronTokenNode)
	if !ok || contract == "" || n.NileUSDTContract() != contract {
		return nil, fmt.Errorf("%w: Nile USDT contract differs from configured asset", ErrInvalidRequest)
	}
	return n, nil
}

type TRONTreasurySettlement interface {
	ValidateTRONPayout(context.Context, *model.TronPayout) (chainassets.NileTreasuryCost, error)
	SettleTRONPayout(context.Context, *model.TronPayout, chainreceipt.Stored, *chainreceipt.TRONPayoutFailure) error
}

func (s *TRON) WithTreasuryMove(m TRONTreasurySettlement) *TRON {
	s.treasury = m
	return s
}

type TRON struct {
	treasury         TRONTreasurySettlement
	settleWithdrawal TRONWithdrawalSettlement
	settleMerchant   TRONWithdrawalSettlement
	conn             sqlx.SqlConn
	rows             model.TronPayoutModel
	sender           string
	node             TRONNode
	receipts         *chainreceipt.TRONService
}

func NewTRON(conn sqlx.SqlConn, sender string, node TRONNode, receipts *chainreceipt.TRONService) (*TRON, error) {
	if _, err := tronnative.AddressBytes(sender); err != nil || conn == nil || receipts == nil || node == nil {
		return nil, ErrInvalidRequest
	}
	return &TRON{conn: conn, rows: model.NewTronPayoutModel(conn), sender: sender, node: node, receipts: receipts}, nil
}
func (s *TRON) Find(ctx context.Context, key string) (*model.TronPayout, error) {
	if !requestKey.MatchString(key) {
		return nil, ErrInvalidRequest
	}
	row, err := s.rows.FindOneByRequestKey(ctx, key)
	if err == nil && (row.Network != chainassets.TRONNile || row.Sender != s.sender) {
		return nil, ErrConflict
	}
	return row, err
}
func tronTransfer(p *model.TronPayout) tronnative.Transfer {
	return tronnative.Transfer{
		Sender: p.Sender, Recipient: p.Recipient, Sun: p.Sun,
		TokenContract: p.TokenContract, TokenAtoms: p.TokenAtoms, FeeLimitSun: p.FeeLimitSun,
		Reference:  tronnative.Head{ID: p.RefBlockId, Height: p.RefHeight, Timestamp: p.TimestampMs},
		Expiration: p.ExpirationMs,
	}
}
func (s *TRON) Prepare(ctx context.Context, key, recipient string, sun int64) (*model.TronPayout, error) {
	if sun <= 0 {
		return nil, ErrInvalidRequest
	}
	return s.prepare(ctx, key, model.TronPayout{Recipient: recipient, AssetId: chainassets.TRONNile + ":trx", Sun: sun})
}

func (s *TRON) PrepareUSDT(ctx context.Context, key, recipient, contract, atoms string, feeLimitSun int64) (*model.TronPayout, error) {
	if _, err := tronnative.AddressBytes(contract); err != nil || feeLimitSun <= 0 {
		return nil, ErrInvalidRequest
	}
	if _, err := tronnative.TransferData(recipient, atoms); err != nil {
		return nil, ErrInvalidRequest
	}
	return s.prepare(ctx, key, model.TronPayout{Recipient: recipient, AssetId: chainassets.NileUSDT(contract).ID, TokenContract: contract, TokenAtoms: atoms, FeeLimitSun: feeLimitSun})
}

func (s *TRON) prepare(ctx context.Context, key string, payment model.TronPayout) (*model.TronPayout, error) {
	if _, err := tronnative.AddressBytes(payment.Recipient); err != nil || payment.Recipient == s.sender || strings.HasPrefix(key, MerchantSettlementPrefix) || strings.HasPrefix(key, chainreceipt.TreasuryMovePrefix) {
		return nil, ErrInvalidRequest
	}
	existing := func() (*model.TronPayout, error) {
		row, err := s.Find(ctx, key)
		if err == nil && (row.Recipient != payment.Recipient || row.Sun != payment.Sun ||
			row.AssetId != payment.AssetId || row.TokenContract != payment.TokenContract ||
			row.TokenAtoms != payment.TokenAtoms || row.FeeLimitSun != payment.FeeLimitSun) {
			return nil, ErrConflict
		}
		return row, err
	}
	if row, err := existing(); !errors.Is(err, model.ErrNotFound) {
		return row, err
	}
	if payment.TokenContract != "" {
		if _, err := s.tokenNode(payment.TokenContract); err != nil {
			return nil, err
		}
	}
	ref, err := s.node.NileHead(ctx)
	if err != nil {
		return nil, err
	}
	row := &payment
	row.RequestKey, row.Network, row.Sender, row.State = key, chainassets.TRONNile, s.sender, Prepared
	row.RefBlockId, row.RefHeight, row.TimestampMs = ref.ID, ref.Height, ref.Timestamp
	row.ExpirationMs = ref.Timestamp + tronnative.Lifetime.Milliseconds()
	raw, err := tronTransfer(row).Raw()
	if err != nil {
		return nil, err
	}
	row.RawHex, row.TxId = hex.EncodeToString(raw), tronnative.TxID(raw)
	// Use the database clock and defaults for the recovery schedule.
	_, err = s.conn.ExecCtx(ctx, `INSERT INTO tron_payout
		(request_key,network,sender,recipient,sun,asset_id,token_contract,token_atoms,fee_limit_sun,
		 ref_block_id,ref_height,timestamp_ms,expiration_ms,raw_hex,tx_id,state)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, key, row.Network, row.Sender, row.Recipient, row.Sun,
		row.AssetId, row.TokenContract, row.TokenAtoms, row.FeeLimitSun, row.RefBlockId, row.RefHeight,
		row.TimestampMs, row.ExpirationMs, row.RawHex, row.TxId, row.State)
	var duplicate *mysql.MySQLError
	if errors.As(err, &duplicate) && duplicate.Number == 1062 {
		row, err = existing()
		if errors.Is(err, model.ErrNotFound) {
			return nil, fmt.Errorf("%w: TRON transaction already reserved by another request", ErrConflict)
		}
		return row, err
	}
	if err != nil {
		return nil, err
	}
	return s.Find(ctx, key)
}
func tronSigned(row *model.TronPayout, signature string) (tronnative.Signed, error) {
	signed, err := tronTransfer(row).Bind(row.RawHex, row.TxId, signature)
	if err != nil {
		return signed, fmt.Errorf("%w: %w", ErrInvalidSignature, err)
	}
	return signed, nil
}
func (s *TRON) Bind(ctx context.Context, key, signature string) (*model.TronPayout, error) {
	row, err := s.Find(ctx, key)
	if err != nil {
		return nil, err
	}
	if _, err = tronSigned(row, signature); err != nil {
		return nil, err
	}
	signature = strings.ToLower(signature)
	if row.State == Prepared {
		if row.TokenContract != "" {
			if _, err = s.tokenNode(row.TokenContract); err != nil {
				return nil, err
			}
		}
		_, err = s.conn.ExecCtx(ctx, "UPDATE tron_payout SET signature=?,state=?,updated_at=UTC_TIMESTAMP(6) WHERE id=? AND state=?", signature, Signed, row.Id, Prepared)
		if err != nil {
			return nil, err
		}
		row, err = s.Find(ctx, key)
		if err != nil {
			return nil, err
		}
	}
	if row.Signature != signature {
		return nil, ErrConflict
	}
	return row, nil
}

// The event index is only meaningful for token transfers.
func (s *TRON) recordPayout(ctx context.Context, row *model.TronPayout) (sql.NullInt64, error) {
	if row.TokenContract == "" {
		_, err := s.receipts.RecordNativePayout(ctx, row.TxId, row.Sender, row.Recipient, row.Sun, row.Signature)
		return sql.NullInt64{}, err
	}
	stored, err := s.receipts.RecordUSDTPayout(ctx, row.TxId, row.Sender, row.Recipient, row.TokenContract, row.TokenAtoms, row.Signature)
	if err != nil {
		return sql.NullInt64{}, err
	}
	return sql.NullInt64{Int64: int64(stored.Receipt.Event.Instruction), Valid: true}, nil
}

func (s *TRON) WithMerchantSettlement(f TRONWithdrawalSettlement) *TRON {
	s.settleMerchant = f
	return s
}

func (s *TRON) CheckMerchantSettlement(ctx context.Context, key string) (*model.TronPayout, error) {
	if !strings.HasPrefix(key, MerchantSettlementPrefix) {
		return nil, ErrInvalidRequest
	}
	return s.step(ctx, key, nil, true)
}

func (s *TRON) Step(ctx context.Context, key string) (*model.TronPayout, error) {
	return s.step(ctx, key, nil, false)
}

func (s *TRON) step(ctx context.Context, key string, claim *recoveryClaim, checkOnly bool) (*model.TronPayout, error) {
	row, err := s.Find(ctx, key)
	if err != nil {
		return nil, err
	}
	if row.State == Prepared {
		return row, ErrInvalidSignature
	}
	signed, err := tronSigned(row, row.Signature)
	if err != nil {
		return row, err
	}
	if row.State == TRONConfirmed || row.State == TRONFailed {
		return row, nil
	}
	var activationFeeSun int64
	var bound bool
	var terms struct {
		Budget      int64 `db:"budget_sun"`
		TokenAtoms  int64 `db:"net_token_atoms"`
		EnergyLimit int64 `db:"energy_limit_sun"`
		Activation  int64 `db:"activation_fee_sun"`
		Extra       int64 `db:"first_receipt_fee_sun"`
	}
	merchant := strings.HasPrefix(key, MerchantSettlementPrefix)
	internal := strings.HasPrefix(key, chainreceipt.TreasuryMovePrefix)
	settle := s.settleWithdrawal
	if internal {
		if s.treasury == nil {
			return row, ErrConflict
		}
		cost, e := s.treasury.ValidateTRONPayout(ctx, row)
		if e != nil {
			return row, e
		}
		terms.Budget, terms.Extra, terms.Activation = cost.BudgetSun, cost.ExtraSun, cost.ActivationSun
		bound, activationFeeSun, settle = true, terms.Activation, s.treasury.SettleTRONPayout
	} else if merchant {
		if !chainassets.IsNileWithdrawalAsset(row.AssetId) || s.settleMerchant == nil {
			return row, ErrConflict
		}
		err = s.conn.QueryRowCtx(ctx, &terms, `SELECT a.budget_sun,q.net_token_atoms,q.energy_limit_sun,q.activation_fee_sun,q.first_receipt_fee_sun
 FROM merchant_nile_settlement_attempt a JOIN merchant_sol_settlement r
 ON r.id=a.settlement_id AND r.tron_payout_id=a.payout_id AND r.accepted_quote_id=a.quote_id
 JOIN merchant_sol_settlement_quote q ON q.id=a.quote_id AND q.settlement_id=r.id
 WHERE a.payout_id=? AND r.state='paying' AND r.payout_signature=? AND r.sender=? AND r.recipient=? AND r.asset_id=?
 AND q.net_sun=? AND q.accepted_at IS NOT NULL AND a.actual_sun IS NULL AND a.budget_sun<=q.fee_cap_sun-r.used_fee_sun`,
			row.Id, row.TxId, row.Sender, row.Recipient, row.AssetId, row.Sun)
		if err != nil {
			return row, err
		}
		if row.AssetId == chainassets.NileWithdrawalUSDT {
			if row.TokenContract != chainassets.NileDepositUSDTContract || row.Sun != 0 || row.TokenAtoms != strconv.FormatInt(terms.TokenAtoms, 10) ||
				row.FeeLimitSun <= 0 || row.FeeLimitSun > terms.EnergyLimit || row.FeeLimitSun >= terms.Budget {
				return row, ErrConflict
			}
		} else if row.TokenContract != "" || terms.TokenAtoms != 0 {
			return row, ErrConflict
		}
		bound, activationFeeSun, settle = true, terms.Activation, s.settleMerchant
	} else if strings.HasPrefix(row.RequestKey, withdrawalPrefix) {
		err = s.conn.QueryRowCtx(ctx, &activationFeeSun, "SELECT activation_fee_sun FROM usd_withdrawal WHERE tron_payout_id=?", row.Id)
		bound = err == nil
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return row, err
		}
	}
	var logIndex sql.NullInt64
	if bound {
		if settle == nil || !chainassets.IsNileWithdrawalAsset(row.AssetId) {
			return row, ErrConflict
		}
		var stored chainreceipt.Stored
		if row.AssetId == chainassets.NileWithdrawalUSDT {
			stored, err = s.receipts.RecordNileUSDTWithdrawal(ctx, row.TxId, row.Sender, row.Recipient, row.TokenContract, row.TokenAtoms, row.Signature, row.FeeLimitSun)
		} else {
			stored, err = s.receipts.RecordNileWithdrawal(ctx, row.TxId, row.Sender, row.Recipient, row.Sun, row.Signature, activationFeeSun)
		}
		var failed *chainreceipt.TRONPayoutFailure
		if err == nil || errors.As(err, &failed) {
			if err = settle(ctx, row, stored, failed); err != nil {
				return row, err
			}
			return s.Find(ctx, key)
		}
	} else {
		logIndex, err = s.recordPayout(ctx, row)
	}
	if err == nil {
		_, err = s.conn.ExecCtx(ctx, "UPDATE tron_payout SET state=?,transfer_log_index=?,recovery_state=?,recovery_checked_at=UTC_TIMESTAMP(6),recovery_lease_until=NULL,recovery_error='',updated_at=UTC_TIMESTAMP(6) WHERE id=? AND state IN (?,?)", TRONConfirmed, logIndex, RecoveryConfirmed, row.Id, Signed, Submitted)
		if err != nil {
			return row, err
		}
		return s.Find(ctx, key)
	}
	if checkOnly || !errors.Is(err, chainreceipt.ErrTRONSolidAbsent) {
		return row, err
	}
	seen, err := s.node.NileTransactionSeen(ctx, row.TxId)
	if err != nil {
		return row, err
	}
	if seen {
		return row, chainreceipt.ErrUnconfirmed
	}
	if signed.Expired(time.Now()) {
		return row, ErrTRONExpired
	}
	// An ambiguous treasury broadcast is observation-only, even when a node
	// no longer reports the transaction in its pending set.
	if internal && row.Attempts > 0 {
		return row, ErrOutcomeUnknown
	}
	head, err := s.node.NileHead(ctx)
	if err != nil {
		return row, err
	}
	if !head.Valid() || head.Height < row.RefHeight || head.Timestamp < row.TimestampMs {
		return row, fmt.Errorf("TRON head behind original transaction reference")
	}
	if head.Height == row.RefHeight && head.ID != row.RefBlockId {
		return row, fmt.Errorf("Nile head conflicts with original reference block")
	}
	if head.Timestamp >= row.ExpirationMs || signed.Expired(time.Now()) {
		return row, ErrTRONExpired
	}
	if row.State == Submitted {
		return row, chainreceipt.ErrUnconfirmed
	}
	if merchant || internal {
		guard, ok := s.node.(chainassets.NileTransferChecker)
		if !ok {
			return row, ErrConflict
		}
		if row.AssetId == chainassets.NileWithdrawalUSDT {
			_, err = guard.CheckNileUSDTTransfer(ctx, row.Sender, row.Recipient, row.TokenAtoms, decimal.NewFromInt(terms.Budget), row.FeeLimitSun, terms.Extra > 0)
		} else {
			_, err = guard.CheckNileTRXTransfer(ctx, row.Sender, row.Recipient, row.Sun, decimal.NewFromInt(terms.Budget), terms.Activation, terms.Extra > 0)
		}
		if err != nil {
			return row, err
		}
		if signed.Expired(time.Now()) {
			return row, ErrTRONExpired
		}
	}
	submit := s.node.SubmitNileTRX
	if row.TokenContract != "" {
		node, err := s.tokenNode(row.TokenContract)
		if err != nil {
			return row, err
		}
		submit = node.SubmitNileUSDT
	}
	// Record admission before network I/O. Only the exact same signed bytes may
	// be replayed after an ambiguous acknowledgement.
	query := "UPDATE tron_payout SET attempts=attempts+1,updated_at=UTC_TIMESTAMP(6) WHERE id=? AND state=? AND attempts=? AND recovery_state=?"
	args := []any{row.Id, Signed, row.Attempts}
	if claim == nil {
		args = append(args, RecoveryReady)
	} else {
		query += " AND recovery_generation=? AND recovery_lease_until>UTC_TIMESTAMP(6)"
		args = append(args, RecoveryRunning, claim.Generation)
	}
	res, err := s.conn.ExecCtx(ctx, query, args...)
	if err != nil {
		return row, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return row, err
	}
	if n == 0 {
		current, err := s.Find(ctx, key)
		if err != nil || current.State == TRONConfirmed || current.State == TRONFailed {
			return current, err
		}
		if current.State == Submitted {
			// A previously admitted broadcast may have acknowledged while this worker was observing.
			return current, nil
		}
		if claim != nil {
			return current, ErrRecoveryLeaseLost
		}
		if current.RecoveryState != RecoveryReady {
			return current, fmt.Errorf("TRON replay unavailable while recovery is %s", current.RecoveryState)
		}
		return current, nil
	}
	row.Attempts++
	if err = submit(ctx, signed); err != nil {
		return row, fmt.Errorf("%w: %w", ErrOutcomeUnknown, err)
	}
	_, err = s.conn.ExecCtx(ctx, "UPDATE tron_payout SET state=?,updated_at=UTC_TIMESTAMP(6) WHERE id=? AND state=?", Submitted, row.Id, Signed)
	if err != nil {
		return row, err
	}
	return s.Find(ctx, key)
}
