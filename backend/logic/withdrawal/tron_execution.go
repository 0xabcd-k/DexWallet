package withdrawal

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"database/sql"
	"errors"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/tronnative"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	sendmodel "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	model "github.com/0xabcd-k/DexWallet/backend/model/withdrawal"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type nileWithdrawalChecker interface {
	CheckNileTRXWithdrawal(context.Context, string, string, decimal.Decimal, decimal.Decimal, decimal.Decimal, string, int64, bool) (tronnative.Transfer, time.Time, error)
}

func (s *Service) AuthorizeNileTRX(ctx context.Context, id int64, recipient, total string, key *ecdsa.PrivateKey, out *chainsend.TRON) (*model.UsdWithdrawal, error) {
	return s.AuthorizeNile(ctx, id, chainassets.TRONNileTRX, recipient, total, key, out)
}

func (s *Service) AuthorizeNile(ctx context.Context, id int64, asset, recipient, total string, key *ecdsa.PrivateKey, out *chainsend.TRON) (*model.UsdWithdrawal, error) {
	r, err := model.NewUsdWithdrawalModel(s.conn).FindOne(ctx, id)
	if err != nil {
		return nil, err
	}
	if !chainassets.IsNileWithdrawalAsset(asset) || r.AssetId != asset || r.Recipient != recipient || r.TotalUsd.StringFixed(2) != total || r.FailureFeeRule != failureRule(r.AssetId) {
		return nil, chainsend.ErrConflict
	}
	if r.TronPayoutId.Valid {
		return r, nil
	}
	if r.Status != Ready || !r.HoldId.Valid {
		return nil, chainsend.ErrConflict
	}
	if err = s.allowed(r.AssetId, r.TotalUsd); err != nil {
		return nil, err
	}
	sender, err := tronnative.AddressBytes(r.Sender)
	if err != nil || r.Sender != s.cfg.sender(r.AssetId) || key == nil || !bytes.Equal(sender[1:], crypto.PubkeyToAddress(key.PublicKey).Bytes()) {
		return nil, chainsend.ErrInvalidSignature
	}
	var payment tronnative.Transfer
	var until time.Time
	if asset == chainassets.NileWithdrawalUSDT {
		checker, ok := s.channel.(interface {
			CheckNileUSDTWithdrawal(context.Context, string, string, chainassets.WithdrawalTerms, int64) (tronnative.Transfer, time.Time, error)
		})
		if !ok || !r.EnergyLimitSun.Valid {
			return nil, chainsend.ErrInvalidRequest
		}
		terms := chainassets.WithdrawalTerms{Rate: r.UsdPerCoin, GasRate: GasRate(r), FeeAtoms: r.FeeAtoms, FirstReceiptFeeAtoms: r.FirstReceiptFeeAtoms, NetAtoms: r.NetAtoms, RateSource: r.RateSource}
		if r.EnergyLimitSun.Int64 > s.cfg.NileUSDTEnergyLimitSun {
			err = chainassets.ErrNileWithdrawalTermsChanged
		} else {
			payment, until, err = checker.CheckNileUSDTWithdrawal(ctx, r.Sender, r.Recipient, terms, r.EnergyLimitSun.Int64)
		}
		if err == nil && (payment.Sun != 0 || payment.TokenContract != chainassets.NileDepositUSDTContract || payment.TokenAtoms != r.NetAtoms.String() || payment.FeeLimitSun != r.EnergyLimitSun.Int64) {
			return nil, chainsend.ErrConflict
		}
	} else {
		checker, ok := s.channel.(nileWithdrawalChecker)
		if !ok {
			return nil, chainsend.ErrInvalidRequest
		}
		payment, until, err = checker.CheckNileTRXWithdrawal(ctx, r.Sender, r.Recipient, r.NetAtoms, r.FeeAtoms, r.UsdPerCoin, r.RateSource, r.ActivationFeeSun, r.FirstReceiptFeeAtoms.IsPositive())
		if err == nil && (payment.TokenContract != "" || !decimal.NewFromInt(payment.Sun).Equal(r.NetAtoms)) {
			return nil, chainsend.ErrConflict
		}
	}
	requote := errors.Is(err, chainassets.ErrNileWithdrawalTermsChanged)
	if err != nil && !requote {
		return nil, err
	}
	if !requote && (payment.Sender != r.Sender || payment.Recipient != r.Recipient) {
		return nil, chainsend.ErrConflict
	}
	return s.authorizePayout(ctx, r, requote, func(ctx context.Context, tx sqlx.Session) error {
		payout, hash, err := out.InsertSignedWithdrawal(ctx, tx, id, payment, until, key)
		if err != nil {
			return err
		}
		_, err = tx.ExecCtx(ctx, "UPDATE usd_withdrawal SET status=?,tron_payout_id=?,tx_signature=? WHERE id=?", Executing, payout, hash, id)
		return err
	})
}

func (s *Service) SettleNileTRX(ctx context.Context, p *sendmodel.TronPayout, stored chainreceipt.Stored, failed *chainreceipt.TRONPayoutFailure) error {
	return s.SettleNile(ctx, p, stored, failed)
}

func (s *Service) SettleNile(ctx context.Context, p *sendmodel.TronPayout, stored chainreceipt.Stored, failed *chainreceipt.TRONPayoutFailure) error {
	token := p.AssetId == chainassets.NileWithdrawalUSDT
	atoms := decimal.NewFromInt(p.Sun).String()
	if token {
		if p.TokenContract != chainassets.NileDepositUSDTContract || p.Sun != 0 {
			return chainsend.ErrConflict
		}
		atoms = p.TokenAtoms
	} else if p.AssetId != chainassets.TRONNileTRX {
		return chainsend.ErrConflict
	}
	var logIndex sql.NullInt64
	proof := stored.Receipt.Transaction
	if failed != nil {
		proof = failed.Transaction()
	} else {
		e := stored.Receipt.Event
		if token {
			if e.Kind != chainreceipt.TRONLog || e.Mint != p.TokenContract || e.ProgramID != p.TokenContract || e.Instruction < 0 {
				return chainsend.ErrConflict
			}
			logIndex = sql.NullInt64{Int64: int64(e.Instruction), Valid: true}
		} else if e.Kind != chainreceipt.TRONTransfer || e.Instruction != 0 {
			return chainsend.ErrConflict
		}
		if e.AssetID != p.AssetId || e.SourceOwner != p.Sender || e.RecipientOwner != p.Recipient || e.Atoms != atoms {
			return chainsend.ErrConflict
		}
	}
	cost, err := decimal.NewFromString(proof.FeeAtoms)
	if err != nil || !cost.IsInteger() || cost.IsNegative() || proof.Network != chainassets.TRONNile || proof.Slot <= 0 || proof.Signature != p.TxId || proof.FeePayer != p.Sender {
		return chainsend.ErrConflict
	}
	return s.db.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		var r model.UsdWithdrawal
		if err := tx.QueryRowCtx(ctx, &r, "SELECT * FROM usd_withdrawal WHERE tron_payout_id=? FOR UPDATE", p.Id); err != nil {
			return err
		}
		if !r.HoldId.Valid || r.FailureFeeRule != failureRule(r.AssetId) || p.AssetId != r.AssetId || (token && (!r.EnergyLimitSun.Valid || r.EnergyLimitSun.Int64 != p.FeeLimitSun)) || r.Sender != p.Sender || r.Recipient != p.Recipient || r.NetAtoms.String() != atoms || r.TxSignature != p.TxId || p.RequestKey != chainsend.TRONWithdrawalKey(r.Id) {
			return chainsend.ErrConflict
		}
		if failed == nil && r.Status == Completed && r.ActualFeeAtoms.Valid && r.ActualFeeAtoms.Decimal.Equal(cost) {
			return nil
		}
		if failed != nil && (r.Status == Failed || r.Status == FailureReview) && r.FailureFeeAtoms.Valid && r.FailureFeeAtoms.Decimal.Equal(cost) && r.FailureSlot.Int64 == proof.Slot {
			return nil
		}
		if r.Status != Executing {
			return chainsend.ErrConflict
		}
		state, recovery := chainsend.TRONConfirmed, chainsend.RecoveryConfirmed
		if failed != nil {
			if err := s.recordFailedCost(ctx, tx, &r, cost, proof.Slot, failed.EvidenceJSON(), false); err != nil {
				return err
			}
			state, recovery = chainsend.TRONFailed, chainsend.RecoveryFailed
		} else {
			debit, err := OrderDebit(&r, cost)
			if err != nil {
				return err
			}
			var credits []account.Entry
			if debit.IsPositive() {
				credits = []account.Entry{{System: account.SystemUSDClearing, Side: account.SideCredit, Amount: debit}}
			}
			if _, err = s.ledger.ConsumeWithReturn(ctx, tx, r.HoldId.Int64, credits, r.TotalUsd.Sub(debit)); err != nil {
				return err
			}
			if _, err = tx.ExecCtx(ctx, "UPDATE usd_withdrawal SET status=?,actual_fee_atoms=? WHERE id=?", Completed, cost, r.Id); err != nil {
				return err
			}
		}
		res, err := tx.ExecCtx(ctx, "UPDATE tron_payout SET state=?,recovery_state=?,transfer_log_index=?,recovery_lease_until=NULL,recovery_error='',recovery_checked_at=UTC_TIMESTAMP(6) WHERE id=? AND tx_id=? AND state IN (?,?)", state, recovery, logIndex, p.Id, p.TxId, chainsend.Signed, chainsend.Submitted)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err == nil && n != 1 {
			return chainsend.ErrConflict
		}
		return err
	})
}
