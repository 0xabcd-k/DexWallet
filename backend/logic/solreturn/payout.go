package solreturn

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"errors"
	"fmt"
	"strconv"

	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	bm "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	pm "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	"github.com/mr-tron/base58"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type Limits struct {
	Fee, Funding int64 // Operator limits in lamports, independent of the payer's authorization.
}

func (r Case) checkBudget(plan chainassets.SolReturnTransfer, limits Limits) error {
	if plan.Fee > limits.Fee || plan.Funding > limits.Funding {
		return conflict("return exceeds operator fee or ATA funding limit")
	}
	if r.Responsibility == bm.CombinedReturnPayer && (!r.AuthorizedAt.Valid ||
		plan.Fee > r.FeeCapLamports.Int64-r.PriorPayerFee || plan.Funding > r.FundingCapLamports) {
		return conflict("return exceeds remaining network fee or ATA funding authorization")
	}
	return nil
}

func (s *Service) Sign(ctx context.Context, chain *chainassets.Service, k Key, private ed25519.PrivateKey, limits Limits) (Case, error) {
	r, err := s.Find(ctx, k)
	if err != nil {
		return Case{}, err
	}
	q, err := r.origin()
	if err != nil {
		return Case{}, err
	}
	if err = checkSigner(private, q.FeePayer); err != nil {
		return Case{}, err
	}
	if r.PayoutId.Valid {
		return r, nil
	}
	if !r.ReviewedAt.Valid || (r.Responsibility == bm.CombinedReturnPayer && !r.AuthorizedAt.Valid) {
		return Case{}, conflict("return awaits review or separate payer consent")
	}
	plan, err := chain.SolReturnTransfer(ctx, q.AssetID, q.FeePayer, r.Source, r.Atoms)
	if err != nil {
		return Case{}, err
	}
	if err = r.checkBudget(plan, limits); err != nil {
		return Case{}, err
	}
	send, err := chainsend.NewSolana(s.conn, q.FeePayer, chain, chainreceipt.New(s.conn, s.tx, chain))
	if err != nil {
		return Case{}, err
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		locked, e := find(ctx, sqlx.NewSqlConnFromSession(tx), k, 0, "", true)
		if e != nil {
			return e
		}
		if locked.PayoutId.Valid {
			return nil
		}
		if locked.Responsibility != r.Responsibility || locked.FeeQuoteIdx != r.FeeQuoteIdx || locked.AuthorizedAt != r.AuthorizedAt {
			return conflict("fee authorization changed before signing")
		}
		var hold, fundingHold sql.NullInt64
		if r.Responsibility == bm.CombinedReturnPayer && r.FeeCapUsd.Decimal.IsPositive() {
			id, e := s.ledger.Hold(ctx, tx, account.HoldRequest{UserID: r.Payer, BusinessType: account.BusinessCombinedSolReturn, BusinessID: r.Id, Amount: r.FeeCapUsd.Decimal})
			if e != nil {
				return e
			}
			hold = sql.NullInt64{Int64: id, Valid: true}
		}
		if r.Responsibility == bm.CombinedReturnPayer && r.FundingCapUsd.IsPositive() {
			id, e := s.ledger.Hold(ctx, tx, account.HoldRequest{UserID: r.Payer, BusinessType: account.BusinessCombinedReturnATA, BusinessID: r.Id, Amount: r.FundingCapUsd})
			if e != nil {
				return e
			}
			fundingHold = sql.NullInt64{Int64: id, Valid: true}
		}
		id, e := insertAttempt(ctx, tx, send, r, 0, plan, private)
		if e != nil {
			return e
		}
		_, e = tx.ExecCtx(ctx, "UPDATE merchant_combined_sol_return SET payout_id=?,fee_hold_id=?,funding_hold_id=? WHERE id=?", id, hold, fundingHold, r.Id)
		return e
	})
	if err != nil {
		return Case{}, err
	}
	return s.Find(ctx, k)
}

func checkSigner(private ed25519.PrivateKey, sender string) error {
	if len(private) != ed25519.PrivateKeySize || !private.Equal(ed25519.NewKeyFromSeed(private.Seed())) || base58.Encode(private.Public().(ed25519.PublicKey)) != sender {
		return errors.New("original Devnet sponsor key required")
	}
	return nil
}

func insertAttempt(ctx context.Context, tx sqlx.Session, send *chainsend.Solana, r Case, previous int64, plan chainassets.SolReturnTransfer, private ed25519.PrivateKey) (int64, error) {
	id, err := send.InsertSignedReturn(ctx, tx, r.Id, previous, r.AssetID, r.Source, r.Atoms, plan.Block, base58.Encode(ed25519.Sign(private, plan.Message)), plan.CreateATA)
	if err != nil {
		return 0, err
	}
	_, err = tx.ExecCtx(ctx, "INSERT INTO merchant_sol_return_attempt(payout_id,return_id,blockhash_slot) VALUES(?,?,?)", id, r.Id, plan.BlockhashSlot)
	return id, err
}

func (s *Service) currentPayout(ctx context.Context, r Case, sender string) (*pm.SolanaPayout, error) {
	p, err := pm.NewSolanaPayoutModel(s.conn).FindOne(ctx, r.PayoutId.Int64)
	if err != nil {
		return nil, err
	}
	amount := p.Lamports
	if r.AssetID == chainassets.SolanaDevnetUSDC {
		amount = p.TokenAtoms
	}
	if p.Sender != sender || p.Recipient != r.Source || amount != r.Atoms || p.AssetId != r.AssetID || p.Mint != r.Mint || p.Signature != r.PayoutSignature.String {
		return nil, conflict("return differs from authorized payout")
	}
	return p, nil
}

func returnReceipt(ctx context.Context, receipts *chainreceipt.Service, p *pm.SolanaPayout) (chainreceipt.Stored, int64, error) {
	req := chainreceipt.Request{Network: chainassets.SolanaDevnet, AssetID: p.AssetId, Signature: p.Signature, Recipient: p.Recipient, Atoms: p.Lamports}
	if p.AssetId == chainassets.SolanaDevnetUSDC {
		req.Atoms = p.TokenAtoms
		req.Instruction = int(p.CreateAta)
		return receipts.RecordSolanaTokenPayout(ctx, req, p.Sender, p.Blockhash, p.Mint)
	}
	proof, err := receipts.RecordSolanaPayout(ctx, req, p.Sender, p.Blockhash)
	return proof, 0, err
}

// Step uses the original persisted signature before any retransmission. A verified
// chain receipt may commit before the USD settlement; both can be recovered by key.
func (s *Service) Step(ctx context.Context, chain *chainassets.Service, k Key) (Case, error) {
	r, err := s.Find(ctx, k)
	if err != nil {
		return Case{}, err
	}
	if r.ReturnedAt.Valid {
		return r, nil
	}
	if !r.PayoutId.Valid {
		return Case{}, conflict("return not signed")
	}
	q, err := r.origin()
	if err != nil {
		return Case{}, err
	}
	receipts := chainreceipt.New(s.conn, s.tx, chain)
	send, err := chainsend.NewSolana(s.conn, q.FeePayer, chain, receipts)
	if err != nil {
		return Case{}, err
	}
	payout, err := s.currentPayout(ctx, r, q.FeePayer)
	if err != nil {
		return r, err
	}
	payout, err = send.Step(ctx, payout.RequestKey)
	if err != nil {
		// Preserve the signed attempt and its fee funding for a human decision. Even
		// an expired blockhash by itself does not prove the original return was absent.
		var failure *chainreceipt.SolanaPayoutFailure
		if errors.As(err, &failure) {
			return r, errors.Join(err, s.saveFailure(ctx, r, failure))
		}
		if errors.Is(err, chainsend.ErrSolanaExpired) {
			detail := fmt.Sprintf("Return %s past last valid height; review original history", r.PayoutSignature.String)
			_, updateErr := s.conn.ExecCtx(ctx, `UPDATE solana_payout SET recovery_state=?,recovery_error=?,recovery_checked_at=UTC_TIMESTAMP(6),recovery_lease_until=NULL
            WHERE id=? AND state IN (?,?) AND recovery_state<>?`, chainsend.RecoveryReview, detail, r.PayoutId.Int64, chainsend.Signed, chainsend.Submitted, chainsend.RecoveryRunning)
			return r, errors.Join(err, updateErr)
		}
		return r, err
	}
	if payout.State == chainsend.SolanaFailed {
		return r, conflict("original refund terminated; inspect its proof before retrying")
	}
	if payout.State != chainsend.SolanaConfirmed {
		return r, nil
	}
	proof, funding, err := returnReceipt(ctx, receipts, payout)
	if err != nil {
		return r, err
	}
	return s.settleConfirmed(ctx, k, r, proof.Receipt, funding)
}

func (s *Service) settleConfirmed(ctx context.Context, k Key, r Case, receipt chainreceipt.Receipt, funding int64) (Case, error) {
	if receipt.Transaction.Signature != r.PayoutSignature.String {
		return r, conflict("confirmed refund signature differs")
	}
	fee, err := strconv.ParseInt(receipt.Transaction.FeeAtoms, 10, 64)
	if err != nil || fee <= 0 {
		return r, errors.New("invalid finalized return fee")
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		locked, e := find(ctx, sqlx.NewSqlConnFromSession(tx), k, 0, "", true)
		if e != nil {
			return e
		}
		if locked.PayoutId != r.PayoutId {
			return conflict("active payout changed during settlement")
		}
		if locked.ReturnedAt.Valid {
			return nil
		}
		// A read-only archive check can finish a payment even if the broadcast
		// worker never observed its acknowledgement. Commit the marker with its fee.
		var payout struct {
			State   string `db:"state"`
			Funding int64  `db:"ata_funding_lamports"`
		}
		if e = tx.QueryRowCtx(ctx, &payout, "SELECT state,ata_funding_lamports FROM solana_payout WHERE id=? FOR UPDATE", r.PayoutId.Int64); e != nil {
			return e
		}
		switch payout.State {
		case chainsend.Signed, chainsend.Submitted:
			if _, e = tx.ExecCtx(ctx, "UPDATE solana_payout SET state=?,ata_funding_lamports=?,recovery_state=?,recovery_checked_at=UTC_TIMESTAMP(6),recovery_lease_until=NULL,recovery_error='' WHERE id=?", chainsend.SolanaConfirmed, funding, chainsend.RecoveryConfirmed, r.PayoutId.Int64); e != nil {
				return e
			}
		case chainsend.SolanaConfirmed:
			if payout.Funding != funding {
				return conflict("conflicting confirmed ATA funding")
			}
		default:
			return conflict("refund outcome conflicts with previous evidence")
		}
		charged, chargedFunding := decimal.Zero, decimal.Zero
		if locked.Responsibility == bm.CombinedReturnPayer {
			if !locked.AuthorizedAt.Valid || !locked.FeeCapUsd.Valid || !locked.UsdPerSol.Valid || locked.FeeCapUsd.Decimal.IsPositive() != locked.FeeHoldId.Valid || locked.FundingCapUsd.IsPositive() != locked.FundingHoldId.Valid {
				return conflict("missing independent return fee funding")
			}
			if locked.PriorPayerFee > 0 && locked.FeeRule != Cumulative {
				return conflict("prior failed refund fee lacks cumulative consent")
			}
			prior := min(locked.PriorPayerFee, locked.FeeCapLamports.Int64)
			billable := prior + min(fee, locked.FeeCapLamports.Int64-prior)
			charged = decimal.Min(decimal.New(billable, -9).Mul(locked.UsdPerSol.Decimal).Truncate(2), locked.FeeCapUsd.Decimal)
			chargedFunding = decimal.Min(decimal.New(min(funding, locked.FundingCapLamports), -9).Mul(locked.UsdPerSol.Decimal).Truncate(2), locked.FundingCapUsd)
			if e = s.settleHold(ctx, tx, locked.FeeHoldId, locked.FeeCapUsd.Decimal, charged); e != nil {
				return e
			}
			if e = s.settleHold(ctx, tx, locked.FundingHoldId, locked.FundingCapUsd, chargedFunding); e != nil {
				return e
			}
		}
		_, e = tx.ExecCtx(ctx, "UPDATE merchant_combined_sol_return SET paid_fee_lamports=?,charged_usd=?,charged_funding_usd=?,returned_at=UTC_TIMESTAMP(3) WHERE id=?", fee, charged, chargedFunding, locked.Id)
		return e
	})
	if err != nil {
		return r, err
	}
	return s.Find(ctx, k)
}

func (s *Service) settleHold(ctx context.Context, tx sqlx.Session, hold sql.NullInt64, cap, charged decimal.Decimal) error {
	if !hold.Valid {
		return nil
	}
	if charged.IsZero() {
		_, err := s.ledger.Release(ctx, tx, hold.Int64, am.HoldNotExecuted)
		return err
	}
	_, err := s.ledger.ConsumeWithReturn(ctx, tx, hold.Int64, []account.Entry{{System: account.SystemUSDClearing, Side: account.SideCredit, Amount: charged}}, cap.Sub(charged))
	return err
}
