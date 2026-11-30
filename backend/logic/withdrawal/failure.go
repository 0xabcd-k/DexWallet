package withdrawal

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	accounts "github.com/0xabcd-k/DexWallet/backend/model/account"
	sendmodel "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	model "github.com/0xabcd-k/DexWallet/backend/model/withdrawal"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	TONUSDTFailureRule    = "a05_ton_usdt_failure_v1"
	TONNativeFeeRule      = "a05_ton_native_v1"
	NileUSDTFeeRule       = "a05_nile_usdt_v1"
	NileTRXFeeRule        = "a05_nile_trx_v1"
	BaseUSDCFeeRule       = "a05_base_usdc_v1"
	BaseETHFeeRule        = "a05_base_eth_v1"
	TestUSDTFailedFeeRule = "a05_test_usdt_failure_v1"
	USDCFailedFeeRule     = "a05_usdc_failure_v1"
	FailedFeeRule         = "a05_sol_failure_v1"
	FailureReview         = "failure_review"
	Failed                = "failed"
	OrdinaryFailure       = "ordinary_failure"
	PlatformFault         = "platform_fault"
	NoCharge              = "no_charge"
)

func failureRule(assetID string) string {
	switch assetID {
	case chainassets.TONDepositTestUSDT:
		return TONUSDTFailureRule
	case chainassets.TONTestnetNative:
		return TONNativeFeeRule
	case chainassets.NileWithdrawalUSDT:
		return NileUSDTFeeRule
	case chainassets.TRONNileTRX:
		return NileTRXFeeRule
	case baseusdc.AssetID:
		return BaseUSDCFeeRule
	case chainassets.BaseSepoliaETH:
		return BaseETHFeeRule
	case chainassets.SolanaDevnetSOL:
		return FailedFeeRule
	case chainassets.SolanaDevnetUSDC:
		return USDCFailedFeeRule
	default:
		if _, ok := chainassets.SolanaTokenMint(assetID); ok {
			return TestUSDTFailedFeeRule
		}
		return ""
	}
}

// Native transfers use the payout exchange rate for their gas.
func GasRate(r *model.UsdWithdrawal) decimal.Decimal {
	if r.AssetId != chainassets.TONTestnetNative && r.AssetId != chainassets.SolanaDevnetSOL && r.AssetId != chainassets.BaseSepoliaETH && r.AssetId != chainassets.TRONNileTRX {
		return r.GasUsdPerCoin.Decimal
	}
	return r.UsdPerCoin
}

// For A05 only. The original USD account supports cents. Truncating a positive
// fee ensures both actual cost and the amount authorized bound the user debit.
func FailureBillableUSD(r *model.UsdWithdrawal) decimal.Decimal {
	if (r.FailureFeeRule == "" || r.FailureFeeRule != failureRule(r.AssetId)) || !r.FailureFeeAtoms.Valid {
		return decimal.Zero
	}
	if chainassets.IsNileWithdrawalAsset(r.AssetId) {
		return decimal.Min(r.FailureFeeAtoms.Decimal, r.FeeAtoms).Shift(-6).Mul(GasRate(r)).Truncate(2)
	}
	if chainassets.IsBaseWithdrawalAsset(r.AssetId) {
		return decimal.Min(r.TotalUsd, baseFeeUSD(r.FailureFeeAtoms.Decimal, r.FeeAtoms, GasRate(r))).Truncate(2)
	}
	return decimal.Min(r.FailureFeeAtoms.Decimal, r.FeeAtoms).Shift(-9).Mul(GasRate(r)).Truncate(2)
}

func (s *Service) FailSolana(ctx context.Context, p *sendmodel.SolanaPayout, proof *chainreceipt.SolanaPayoutFailure) error {
	f := proof.Facts()
	actual := decimal.NewFromUint64(f.Fee)
	return s.db.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		var r model.UsdWithdrawal
		if err := tx.QueryRowCtx(ctx, &r, "SELECT * FROM usd_withdrawal WHERE solana_payout_id=? FOR UPDATE", p.Id); err != nil {
			return err
		}
		if !r.HoldId.Valid || p.RequestKey != chainsend.SolanaWithdrawalKey(r.Id) || !matchesWithdrawalAsset(&r, p) || f.AssetID != r.AssetId ||
			f.Signature != r.TxSignature || f.Signature != p.Signature || f.Sender != r.Sender || f.Sender != p.Sender || f.Recipient != r.Recipient || f.Recipient != p.Recipient ||
			f.Blockhash != p.Blockhash || f.Atoms != r.NetAtoms.String() || f.Slot <= 0 {
			return chainsend.ErrConflict
		}
		if r.Status == Failed || r.Status == FailureReview {
			if r.FailureSlot.Int64 == f.Slot && r.FailureFeeAtoms.Valid && r.FailureFeeAtoms.Decimal.Equal(actual) {
				return nil
			}
			return chainsend.ErrConflict
		}
		if r.Status != Executing {
			return chainsend.ErrConflict
		}
		if err := s.recordFailedCost(ctx, tx, &r, actual, f.Slot, proof.EvidenceJSON(), false); err != nil {
			return err
		}
		result, err := tx.ExecCtx(ctx, "UPDATE solana_payout SET state=?,recovery_state=?,recovery_lease_until=NULL,recovery_checked_at=UTC_TIMESTAMP(6),recovery_error='',updated_at=UTC_TIMESTAMP(6) WHERE id=? AND signature=? AND state IN (?,?)",
			chainsend.SolanaFailed, chainsend.RecoveryFailed, p.Id, p.Signature, chainsend.Signed, chainsend.Submitted)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err == nil && n != 1 {
			return fmt.Errorf("%w: original payout no longer pending", chainsend.ErrConflict)
		}
		return err
	})
}

func (s *Service) reviewFailure(ctx context.Context, tx sqlx.Session, r *model.UsdWithdrawal, admin int64, decision, reason string) (*model.UsdWithdrawal, bool, error) {
	if r.Status == Failed && r.FailureDecision == decision && r.FailureReviewerId.Valid && r.FailureReviewerId.Int64 == admin && r.FailureReason == reason {
		return r, false, nil
	}
	if r.Status != FailureReview || !r.FailureFeeHoldId.Valid {
		return nil, false, apperror.New(apperror.Conflict, nil)
	}
	if decision == OrdinaryFailure {
		credits := []account.Entry{{System: account.SystemUSDClearing, Side: account.SideCredit, Amount: FailureBillableUSD(r)}}
		if _, err := s.ledger.Consume(ctx, tx, r.FailureFeeHoldId.Int64, credits); err != nil {
			return nil, false, err
		}
	} else {
		if _, err := s.ledger.Release(ctx, tx, r.FailureFeeHoldId.Int64, accounts.HoldNotExecuted); err != nil {
			return nil, false, err
		}
	}
	_, err := tx.ExecCtx(ctx, "UPDATE usd_withdrawal SET status=?, failure_decision=?,failure_reviewer_id=?,failure_reason=? WHERE id=?", Failed, decision, admin, reason, r.Id)
	r.Status, r.FailureDecision, r.FailureReason = Failed, decision, reason
	r.FailureReviewerId = sql.NullInt64{Int64: admin, Valid: true}
	return r, true, err
}

func (s *Service) recordFailedCost(ctx context.Context, tx sqlx.Session, r *model.UsdWithdrawal, actual decimal.Decimal, slot int64, evidence string, platformFault bool) error {
	r.FailureFeeAtoms = decimal.NewNullDecimal(actual)
	billable := FailureBillableUSD(r)
	if billable.GreaterThan(r.TotalUsd) {
		return chainsend.ErrConflict
	}
	// Release the entire original hold and reserve only the billable fee in
	// the same transaction. Its source cannot be spent between the two writes.
	if _, err := s.ledger.Release(ctx, tx, r.HoldId.Int64, accounts.HoldNotExecuted); err != nil {
		return err
	}
	var feeHold sql.NullInt64
	status, decision := Failed, NoCharge
	if platformFault {
		decision = PlatformFault
	} else if billable.IsPositive() {
		id, err := s.ledger.Hold(ctx, tx, account.HoldRequest{UserID: r.UserId, BusinessType: account.BusinessWithdrawalFee, BusinessID: r.Id, Amount: billable})
		if err != nil {
			return err
		}
		feeHold = sql.NullInt64{Int64: id, Valid: true}
		status, decision = FailureReview, ""
	}
	_, err := tx.ExecCtx(ctx, "UPDATE usd_withdrawal SET status=?,ton_receipt_hash=?,ton_failure_storage_nano=?,failure_fee_atoms=?,failure_slot=?,failure_evidence=?,failure_fee_hold_id=?,failure_decision=? WHERE id=?", status, r.TonReceiptHash, r.TonFailureStorageNano, actual, slot, evidence, feeHold, decision, r.Id)
	return err
}
