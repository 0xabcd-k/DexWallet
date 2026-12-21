package backoffice

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"strconv"

	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	bm "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	pm "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func (s *SolSettlements) SettlePayout(ctx context.Context, p *pm.SolanaPayout, proof chainreceipt.Receipt) error {
	t, e := proof.Transaction, proof.Event
	fee, err := strconv.ParseInt(t.FeeAtoms, 10, 64)
	if err != nil || t.Network != chainassets.SolanaDevnet || t.Signature != p.Signature || t.FeePayer != p.Sender || e.SourceOwner != p.Sender || e.RecipientOwner != p.Recipient || e.Atoms != payoutAtoms(p) || e.Mint != p.Mint || e.AssetID != p.AssetId {
		return chainsend.ErrSolanaIntent
	}
	return s.finish(ctx, p, fee, solAttemptDelivered, "")
}
func (s *SolSettlements) FailPayout(ctx context.Context, p *pm.SolanaPayout, proof *chainreceipt.SolanaPayoutFailure) error {
	f := proof.Facts()
	if f.Fee > math.MaxInt64 || f.Signature != p.Signature || f.Sender != p.Sender || f.Recipient != p.Recipient || f.Atoms != payoutAtoms(p) || f.Blockhash != p.Blockhash || f.AssetID != p.AssetId {
		return chainsend.ErrSolanaIntent
	}
	return s.finish(ctx, p, int64(f.Fee), solAttemptFailed, proof.EvidenceJSON())
}

func (s *SolSettlements) finish(ctx context.Context, p *pm.SolanaPayout, fee int64, outcome, evidence string) error {
	if fee < 0 || fee == 0 && outcome != solAttemptAbsent || outcome != solAttemptDelivered && p.AtaFundingLamports != 0 {
		return chainsend.ErrSolanaIntent
	}
	var id int64
	if err := s.svc.store.conn.QueryRowCtx(ctx, &id, "SELECT settlement_id FROM merchant_sol_settlement_attempt WHERE payout_id=?", p.Id); err != nil {
		return err
	}
	return s.svc.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.svc.store.session(tx)
		r, err := m.lockSolSettlement(ctx, id)
		if err != nil {
			return err
		}
		if !matchesSettlementPayout(r, p) {
			return chainsend.ErrSolanaIntent
		}
		a, err := lockSettlementAttempt(ctx, tx, r)
		if err != nil {
			return err
		}
		if a.Outcome == outcome && a.NetworkFee == fee {
			return nil
		}
		if r.State != SettlementPaying || a.Outcome != solAttemptPending {
			return chainsend.ErrSolanaIntent
		}
		sendState, recovery := chainsend.SolanaFailed, chainsend.RecoveryFailed
		var failure, scan sql.NullString
		scan = a.ScanJson
		bearer, state := "", SettlementFeeReview
		switch outcome {
		case solAttemptFailed:
			failure = sql.NullString{String: evidence, Valid: true}
		case solAttemptAbsent:
			bearer, state = solFeeNone, SettlementRetryReady
			scan = sql.NullString{String: evidence, Valid: true}
		case solAttemptDelivered:
			bearer = SolFeeMerchant
			sendState, recovery = chainsend.SolanaConfirmed, chainsend.RecoveryConfirmed
		default:
			return chainsend.ErrSolanaIntent
		}
		res, err := tx.ExecCtx(ctx, `UPDATE solana_payout SET state=?,ata_funding_lamports=?,recovery_state=?,recovery_lease_until=NULL,recovery_checked_at=UTC_TIMESTAMP(6),recovery_error=''
 WHERE id=? AND signature=? AND state IN (?,?)`, sendState, p.AtaFundingLamports, recovery, p.Id, p.Signature, chainsend.Signed, chainsend.Submitted)
		if err != nil {
			return err
		}
		if n, e := res.RowsAffected(); e != nil {
			return e
		} else if n != 1 {
			return chainsend.ErrSolanaIntent
		}
		if _, err = tx.ExecCtx(ctx, "UPDATE merchant_sol_settlement_attempt SET outcome=?,network_fee=?,fee_bearer=?,failure_json=?,scan_json=? WHERE payout_id=?", outcome, fee, bearer, failure, scan, p.Id); err != nil {
			return err
		}

		if outcome != solAttemptDelivered {
			_, err = tx.ExecCtx(ctx, "UPDATE merchant_sol_settlement SET state=?,network_fee_lamports=network_fee_lamports+? WHERE id=?", state, fee, r.Id)
			return err
		}
		// The independently committed receipt must match the exact signed transfer.
		var eventID int64
		if err = tx.QueryRowCtx(ctx, &eventID, `SELECT e.id FROM chain_observed_transaction t JOIN chain_transfer_event e ON e.transaction_id=t.id
 WHERE t.network=? AND t.signature=? AND t.fee_payer=? AND t.fee_atoms=? AND e.asset_id=? AND e.instruction_index=? AND e.mint=?
 AND e.source_owner=? AND e.recipient_owner=? AND e.amount_atoms=?`, r.Network, p.Signature, r.Sender, strconv.FormatInt(fee, 10), r.AssetId, p.CreateAta, p.Mint, r.Sender, r.Recipient, payoutAtoms(p)); err != nil {
			return err
		}
		r.NetworkFeeLamports += fee
		r.FundedLamports = p.AtaFundingLamports
		return s.post(ctx, tx, r, SettlementSettled, fee)
	})
}

func lockSettlementAttempt(ctx context.Context, tx sqlx.Session, r SolSettlement) (a bm.MerchantSolSettlementAttempt, err error) {
	err = tx.QueryRowCtx(ctx, &a, "SELECT * FROM merchant_sol_settlement_attempt WHERE payout_id=? AND settlement_id=? AND quote_id=? FOR UPDATE", r.PayoutId.Int64, r.Id, r.AcceptedQuoteId.Int64)
	return
}

func settlementValue(lamports int64, rate decimal.Decimal) decimal.Decimal {
	return decimal.New(lamports, -9).Mul(rate).Truncate(2)
}

// Each authorization rounds once, including ordinary failed attempts. When a
// failure has already been posted, debit only the difference to the new total.
func (s *SolSettlements) post(ctx context.Context, tx sqlx.Session, r SolSettlement, state string, fee int64) error {
	prices, err := verifySettlementConsent(ctx, tx, r)
	if err != nil {
		return err
	}
	rate := prices.sol
	billable := min(fee, r.FeeCapLamports-r.UsedFeeLamports)
	used := r.UsedFeeLamports + billable
	total := decimal.New(used, -9).Mul(rate)
	source := account.Source{Type: account.BusinessMerchantSolFee, ID: r.PayoutId.Int64, Action: account.ActionPost}
	if state == SettlementSettled {
		if r.NetTokenAtoms > 0 {
			// ATA funding is recoverable by the merchant. Its cap is never gas headroom.
			funding := decimal.New(min(r.FundedLamports, r.FundingCapLamports), -9).Mul(rate)
			total = total.Add(funding).Add(decimal.New(r.NetTokenAtoms, -6).Mul(prices.token))
		} else {
			total = total.Add(decimal.New(r.NetLamports, -9).Mul(rate))
		}
		source = account.Source{Type: account.BusinessMerchantSolSettlement, ID: r.Id, Action: account.ActionPost}
	}
	debit := total.Truncate(2).Sub(settlementValue(r.UsedFeeLamports, rate))
	outstanding := settlementRemaining(r)
	if billable < 0 || debit.IsNegative() || debit.GreaterThan(outstanding) {
		return errors.New("SOL settlement outside confirmed USD hold")
	}
	voucher, err := s.svc.debitSettlement(ctx, tx, r, state, debit, source)
	if err != nil {
		return err
	}
	terminal := state == SettlementSettled || state == SettlementFailed
	if _, err = tx.ExecCtx(ctx, "UPDATE merchant_sol_settlement_attempt SET merchant_fee=?,voucher_id=? WHERE payout_id=?", billable, voucher, r.PayoutId.Int64); err != nil {
		return err
	}
	_, err = tx.ExecCtx(ctx, `UPDATE merchant_sol_settlement SET state=?,network_fee_lamports=?,used_fee_lamports=?,funded_lamports=?,charged_usd=charged_usd+?,
 closed_at=IF(?,UTC_TIMESTAMP(3),NULL) WHERE id=?`, state, r.NetworkFeeLamports, used, r.FundedLamports, debit, terminal, r.Id)
	return err
}

// Debit the same payable and release its hold atomically with the chain result.
func (s *Service) debitSettlement(ctx context.Context, tx sqlx.Session, r SolSettlement, state string, debit decimal.Decimal, source account.Source) (sql.NullInt64, error) {
	outstanding := settlementRemaining(r)
	var voucher sql.NullInt64
	if debit.IsPositive() {
		id, e := s.accounts.Post(ctx, tx, account.Posting{Source: source, Entries: []account.Entry{
			{System: account.SystemMerchantPayable, Side: account.SideDebit, Amount: debit},
			{System: account.SystemUSDClearing, Side: account.SideCredit, Amount: debit},
		}})
		if e != nil {
			return voucher, e
		}
		voucher = sql.NullInt64{Int64: id, Valid: true}
	}
	terminal := state == SettlementSettled || state == SettlementFailed
	release := debit
	if terminal {
		release = outstanding
	}
	if release.IsPositive() {
		res, e := tx.ExecCtx(ctx, `UPDATE merchant_payable SET settlement_held_usd=settlement_held_usd-?,balance_usd=balance_usd-?
 WHERE merchant_id=? AND settlement_held_usd>=? AND balance_usd>=?`, release, debit, r.MerchantId, outstanding, debit)
		if e != nil {
			return voucher, e
		}
		if n, e := res.RowsAffected(); e != nil {
			return voucher, e
		} else if n != 1 {
			return voucher, errors.New("missing settlement reservation")
		}
	}

	return voucher, nil
}
