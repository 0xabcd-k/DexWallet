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
	if len(private) != ed25519.PrivateKeySize || !private.Equal(ed25519.NewKeyFromSeed(private.Seed())) || base58.Encode(private.Public().(ed25519.PublicKey)) != q.FeePayer {
		return Case{}, errors.New("original Devnet sponsor key required")
	}
	if r.PayoutId.Valid {
		return r, nil
	}
	if !r.ReviewedAt.Valid || (r.Responsibility == bm.CombinedReturnPayer && !r.AuthorizedAt.Valid) {
		return Case{}, conflict("return awaits review or separate payer consent")
	}
	block, msg, fee, err := chain.SolReturnTransfer(ctx, q.FeePayer, r.Source, r.Atoms)
	if err != nil {
		return Case{}, err
	}
	if fee > maxFee || (r.Responsibility == bm.CombinedReturnPayer && fee > r.FeeCapLamports.Int64) {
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
		id, e := send.InsertSignedReturn(ctx, tx, r.Id, r.Source, r.Atoms, block, base58.Encode(ed25519.Sign(private, msg)))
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
	key := chainsend.SolanaReturnKey(r.Id)
	payout, err := send.Find(ctx, key)
	if err != nil {
		return Case{}, err
	}
	if payout.Id != r.PayoutId.Int64 || payout.Recipient != r.Source || payout.Lamports != r.Atoms || payout.AssetId != chainassets.SolanaDevnetSOL || payout.Signature != r.PayoutSignature.String {
		return Case{}, conflict("return differs from authorized payout")
	}
	payout, err = send.Step(ctx, key)
	if err != nil {
		// Preserve the signed attempt and its fee funding for a human decision. Even
		// an expired blockhash by itself does not prove the original return was absent.
		var failure *chainreceipt.SolanaPayoutFailure
		var detail string
		if errors.As(err, &failure) {
			facts := failure.Facts()
			detail = fmt.Sprintf("Finalized return %s failed at slot %d, network fee %d lamports; review required", facts.Signature, facts.Slot, facts.Fee)
		} else if errors.Is(err, chainsend.ErrSolanaExpired) {
			detail = fmt.Sprintf("Return %s past last valid height; review original history", r.PayoutSignature.String)
		}
		if detail != "" {
			_, updateErr := s.conn.ExecCtx(ctx, `UPDATE solana_payout SET recovery_state=?,recovery_error=?,recovery_checked_at=UTC_TIMESTAMP(6),recovery_lease_until=NULL
            WHERE id=? AND state IN (?,?) AND recovery_state<>?`, chainsend.RecoveryReview, detail, r.PayoutId.Int64, chainsend.Signed, chainsend.Submitted, chainsend.RecoveryRunning)
			return r, errors.Join(err, updateErr)
		}
		return r, err
	}
	if payout.State != chainsend.SolanaConfirmed {
		return r, nil
	}
	proof, err := receipts.RecordSolanaPayout(ctx, chainreceipt.Request{Network: chainassets.SolanaDevnet, AssetID: payout.AssetId, Signature: payout.Signature, Recipient: r.Source, Atoms: r.Atoms}, q.FeePayer, payout.Blockhash)
	if err != nil {
		return r, err
	}
	fee, err := strconv.ParseInt(proof.Receipt.Transaction.FeeAtoms, 10, 64)
	if err != nil || fee <= 0 {
		return r, errors.New("invalid finalized return fee")
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		locked, e := find(ctx, sqlx.NewSqlConnFromSession(tx), k, 0, "", true)
		if e != nil {
			return e
		}
		if locked.ReturnedAt.Valid {
			return nil
		}
		charged := decimal.Zero
		if locked.Responsibility == bm.CombinedReturnPayer {
			if !locked.AuthorizedAt.Valid || !locked.FeeCapUsd.Valid || !locked.UsdPerSol.Valid || locked.FeeCapUsd.Decimal.IsPositive() != locked.FeeHoldId.Valid {
				return conflict("missing independent return fee funding")
			}
			charged = decimal.Min(decimal.New(min(fee, locked.FeeCapLamports.Int64), -9).Mul(locked.UsdPerSol.Decimal).Truncate(2), locked.FeeCapUsd.Decimal)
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
