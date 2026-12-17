package backoffice

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	bm "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	pm "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// Advance targets one specific outgoing signature. A delayed command can
// never start broadcasting the replacement. A check may reconcile but not send.
func (s *SolPayouts) Advance(ctx context.Context, chain *chainassets.Service, idx, signature string, checkOnly bool) (bm.MerchantSolRefund, error) {
	r, err := s.Find(ctx, idx)
	if err != nil {
		return r, err
	}
	if signature == "" || r.PayoutSignature != signature {
		return r, chainsend.ErrSolanaIntent
	}
	if r.State != SolRefundPaying {
		return r, nil
	}
	p, err := pm.NewSolanaPayoutModel(s.store.conn).FindOne(ctx, r.PayoutId.Int64)
	if err != nil {
		return r, err
	}
	if !matchesPayout(r, p) {
		return r, chainsend.ErrSolanaIntent
	}
	sender, err := s.sender(chain, r.Sender)
	if err != nil {
		return r, err
	}
	if checkOnly {
		if err = sender.ValidateSignedPayout(p); err == nil {
			err = s.check(ctx, chain, r, p)
		}
	} else {
		_, err = sender.Step(ctx, p.RequestKey)
	}
	if err != nil {
		return r, err
	}
	return s.Find(ctx, idx)
}

func (s *SolPayouts) check(ctx context.Context, chain *chainassets.Service, r bm.MerchantSolRefund, p *pm.SolanaPayout) error {
	receipts := chainreceipt.New(s.store.conn, s.tx, chain)
	req := chainreceipt.Request{Network: chainassets.SolanaDevnet, AssetID: p.AssetId, Signature: p.Signature, Recipient: p.Recipient, Atoms: payoutAtoms(p), Instruction: int(p.CreateAta)}
	var proof chainreceipt.Stored
	var err error
	if p.AssetId != chainassets.SolanaDevnetSOL {
		proof, p.AtaFundingLamports, err = receipts.RecordBoundTokenPayout(ctx, req, p.Sender, p.Blockhash, p.Mint)
	} else {
		proof, err = receipts.RecordSolanaPayout(ctx, req, p.Sender, p.Blockhash)
	}
	var failure *chainreceipt.SolanaPayoutFailure
	switch {
	case err == nil:
		return s.SettlePayout(ctx, p, proof.Receipt)
	case errors.As(err, &failure):
		return s.FailPayout(ctx, p, failure)
	case !errors.Is(err, chainreceipt.ErrSolanaSignatureAbsent):
		return err
	}
	height, err := chain.SolanaBlockHeight(ctx)
	if err != nil {
		return err
	}
	if height <= p.LastValidHeight {
		return chainreceipt.ErrUnconfirmed
	}
	var a bm.MerchantSolRefundAttempt
	if err = s.store.conn.QueryRowCtx(ctx, &a, "SELECT * FROM merchant_sol_refund_attempt WHERE refund_id=? AND payout_id=?", r.Id, p.Id); err != nil {
		return err
	}
	var prior chainassets.SolExpiryScan
	if a.ScanJson.Valid {
		if err = json.Unmarshal([]byte(a.ScanJson.String), &prior); err != nil {
			return err
		}
	}
	page, err := chain.ScanCombinedSolExpiry(ctx, p.Signature, p.Blockhash, a.BlockhashSlot, p.LastValidHeight, prior)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(page)
	if err != nil {
		return err
	}
	if page.Complete() {
		return s.finish(ctx, p, 0, solAttemptAbsent, string(raw))
	}
	// Compare the previous cursor so competing archive readers cannot move it backwards.
	_, err = s.store.conn.ExecCtx(ctx, "UPDATE merchant_sol_refund_attempt SET scan_json=? WHERE payout_id=? AND outcome=? AND scan_json <=> ?", string(raw), p.Id, solAttemptPending, a.ScanJson)
	return err
}

type SolRefundDecision struct{ Bearer, Operator, Reason string }

// An ordinary failure consumes the remaining lamport allowance even if its
// USD value rounds to zero. The merchant is debited only on final settlement.
func (s *SolPayouts) Assess(ctx context.Context, idx, signature string, d SolRefundDecision) (bm.MerchantSolRefund, error) {
	r, err := s.Find(ctx, idx)
	if err != nil {
		return r, err
	}
	d.Operator, d.Reason = strings.TrimSpace(d.Operator), strings.TrimSpace(d.Reason)
	if signature == "" || signature != r.PayoutSignature || d.Operator == "" || utf8.RuneCountInString(d.Operator) > 96 || !reasonOK(d.Reason) || d.Bearer != SolFeeMerchant && d.Bearer != SolFeePlatform {
		return r, errors.New("active signature, merchant or platform responsibility, operator and evidence required")
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		if _, e := m.lockRefundOrder(ctx, r.OrderId); e != nil {
			return e
		}
		current, e := m.lastSolRefund(ctx, r.OrderId, true)
		if e != nil {
			return e
		}
		if current.Id != r.Id || current.PayoutSignature != signature {
			return chainsend.ErrSolanaIntent
		}
		var a bm.MerchantSolRefundAttempt
		if e = tx.QueryRowCtx(ctx, &a, "SELECT * FROM merchant_sol_refund_attempt WHERE payout_id=? AND refund_id=? FOR UPDATE", current.PayoutId.Int64, r.Id); e != nil {
			return e
		}
		if a.Outcome != solAttemptFailed {
			return errors.New("finalized nonpayment proof required")
		}
		if a.DecidedAt.Valid {
			if d.Bearer == a.FeeBearer && d.Operator == a.OperatorName && d.Reason == a.DecisionReason {
				return nil
			}
			return errors.New("different fee decision already recorded")
		}
		if current.State != SolRefundFeeReview {
			return chainsend.ErrSolanaIntent
		}
		used := current.MerchantLamports
		if d.Bearer == SolFeeMerchant {
			used += min(a.NetworkFee, current.FeeCapLamports-used)
		}
		next := SolRefundRetryReady
		if used >= current.FeeCapLamports {
			next = SolRefundExhausted
		}
		if _, e = tx.ExecCtx(ctx, `UPDATE merchant_sol_refund_attempt SET fee_bearer=?,operator_name=?,decision_reason=?,decided_at=UTC_TIMESTAMP(6)
 WHERE payout_id=?`, d.Bearer, d.Operator, d.Reason, a.PayoutId); e != nil {
			return e
		}
		_, e = tx.ExecCtx(ctx, "UPDATE merchant_sol_refund SET state=?,merchant_lamports=? WHERE id=?", next, used, r.Id)
		return e
	})
	if err != nil {
		return r, err
	}
	return s.Find(ctx, idx)
}
