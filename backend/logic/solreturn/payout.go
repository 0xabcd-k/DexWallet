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

func (s *Service) Sign(ctx context.Context, chain *chainassets.Service, k Key, private ed25519.PrivateKey, maxFee int64) (Case, error) {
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
	plan, err := chain.SolReturnTransfer(ctx, q.FeePayer, r.Source, r.Atoms)
	if err != nil {
		return Case{}, err
	}
	if plan.Fee > maxFee || (r.Responsibility == bm.CombinedReturnPayer && plan.Fee > r.FeeCapLamports.Int64) {
		return Case{}, conflict("return network fee exceeds authorization")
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
		var hold sql.NullInt64
		if r.Responsibility == bm.CombinedReturnPayer && r.FeeCapUsd.Decimal.IsPositive() {
			id, e := s.ledger.Hold(ctx, tx, account.HoldRequest{UserID: r.Payer, BusinessType: account.BusinessCombinedSolReturn, BusinessID: r.Id, Amount: r.FeeCapUsd.Decimal})
			if e != nil {
				return e
			}
			hold = sql.NullInt64{Int64: id, Valid: true}
		}
		id, e := insertAttempt(ctx, tx, send, r, 0, plan, private)
		if e != nil {
			return e
		}
		_, e = tx.ExecCtx(ctx, "UPDATE merchant_combined_sol_return SET payout_id=?,fee_hold_id=? WHERE id=?", id, hold, r.Id)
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
	id, err := send.InsertSignedReturn(ctx, tx, r.Id, previous, r.Source, r.Atoms, plan.Block, base58.Encode(ed25519.Sign(private, plan.Message)))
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
	if p.Sender != sender || p.Recipient != r.Source || p.Lamports != r.Atoms || p.AssetId != chainassets.SolanaDevnetSOL || p.Signature != r.PayoutSignature.String {
		return nil, conflict("return differs from authorized payout")
	}
	return p, nil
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
	proof, err := receipts.RecordSolanaPayout(ctx, chainreceipt.Request{Network: chainassets.SolanaDevnet, AssetID: payout.AssetId, Signature: payout.Signature, Recipient: r.Source, Atoms: r.Atoms}, q.FeePayer, payout.Blockhash)
	if err != nil {
		return r, err
	}
	return s.settleConfirmed(ctx, k, r, proof.Receipt)
}

func (s *Service) settleConfirmed(ctx context.Context, k Key, r Case, receipt chainreceipt.Receipt) (Case, error) {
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
		var state string
		if e = tx.QueryRowCtx(ctx, &state, "SELECT state FROM solana_payout WHERE id=? FOR UPDATE", r.PayoutId.Int64); e != nil {
			return e
		}
		switch state {
		case chainsend.Signed, chainsend.Submitted:
			if _, e = tx.ExecCtx(ctx, "UPDATE solana_payout SET state=?,recovery_state=?,recovery_checked_at=UTC_TIMESTAMP(6),recovery_lease_until=NULL,recovery_error='' WHERE id=?", chainsend.SolanaConfirmed, chainsend.RecoveryConfirmed, r.PayoutId.Int64); e != nil {
				return e
			}
		case chainsend.SolanaConfirmed:
		default:
			return conflict("refund outcome conflicts with previous evidence")
		}
		charged := decimal.Zero
		if locked.Responsibility == bm.CombinedReturnPayer {
			if !locked.AuthorizedAt.Valid || !locked.FeeCapUsd.Valid || !locked.UsdPerSol.Valid || locked.FeeCapUsd.Decimal.IsPositive() != locked.FeeHoldId.Valid {
				return conflict("missing independent return fee funding")
			}
			if locked.PriorPayerFee > 0 && locked.FeeRule != Cumulative {
				return conflict("prior failed refund fee lacks cumulative consent")
			}
			prior := min(locked.PriorPayerFee, locked.FeeCapLamports.Int64)
			billable := prior + min(fee, locked.FeeCapLamports.Int64-prior)
			charged = decimal.Min(decimal.New(billable, -9).Mul(locked.UsdPerSol.Decimal).Truncate(2), locked.FeeCapUsd.Decimal)
			if locked.FeeHoldId.Valid {
				if charged.IsZero() {
					_, e = s.ledger.Release(ctx, tx, locked.FeeHoldId.Int64, am.HoldNotExecuted)
				} else {
					_, e = s.ledger.ConsumeWithReturn(ctx, tx, locked.FeeHoldId.Int64, []account.Entry{{System: account.SystemUSDClearing, Side: account.SideCredit, Amount: charged}}, locked.FeeCapUsd.Decimal.Sub(charged))
				}
				if e != nil {
					return e
				}
			}
		}
		_, e = tx.ExecCtx(ctx, "UPDATE merchant_combined_sol_return SET paid_fee_lamports=?,charged_usd=?,returned_at=UTC_TIMESTAMP(3) WHERE id=?", fee, charged, locked.Id)
		return e
	})
	if err != nil {
		return r, err
	}
	return s.Find(ctx, k)
}
