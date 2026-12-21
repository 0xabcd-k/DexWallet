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
func (s *SolSettlements) Advance(ctx context.Context, chain *chainassets.Service, idx, signature string, checkOnly bool) (SolSettlement, error) {
	r, err := s.Find(ctx, idx)
	if err != nil {
		return r, err
	}
	if signature == "" || r.PayoutSignature != signature {
		return r, chainsend.ErrSolanaIntent
	}
	if r.State != SettlementPaying {
		return r, nil
	}
	p, err := pm.NewSolanaPayoutModel(s.svc.store.conn).FindOne(ctx, r.PayoutId.Int64)
	if err != nil {
		return r, err
	}
	if !matchesSettlementPayout(r, p) {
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

func (s *SolSettlements) check(ctx context.Context, chain *chainassets.Service, r SolSettlement, p *pm.SolanaPayout) error {
	receipts := chainreceipt.New(s.svc.store.conn, s.svc.tx, chain)
	req := chainreceipt.Request{Network: chainassets.SolanaDevnet, AssetID: p.AssetId, Signature: p.Signature, Recipient: p.Recipient, Atoms: payoutAtoms(p), Instruction: int(p.CreateAta)}
	var proof chainreceipt.Stored
	var err error
	if p.AssetId == chainassets.SolanaDevnetUSDC {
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
	var a bm.MerchantSolSettlementAttempt
	if err = s.svc.store.conn.QueryRowCtx(ctx, &a, "SELECT * FROM merchant_sol_settlement_attempt WHERE settlement_id=? AND payout_id=?", r.Id, p.Id); err != nil {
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
	_, err = s.svc.store.conn.ExecCtx(ctx, "UPDATE merchant_sol_settlement_attempt SET scan_json=? WHERE payout_id=? AND outcome=? AND scan_json <=> ?", string(raw), p.Id, solAttemptPending, a.ScanJson)
	return err
}

type SolSettlementDecision struct{ Bearer, Operator, Reason, Next string }

// Only a recorded final failure can be assessed. The decision also pins
// whether the remaining authorization stays reserved for another attempt.
func (s *SolSettlements) Assess(ctx context.Context, idx, signature string, d SolSettlementDecision) (SolSettlement, error) {
	r, err := s.Find(ctx, idx)
	if err != nil {
		return r, err
	}
	d.Operator, d.Reason = strings.TrimSpace(d.Operator), strings.TrimSpace(d.Reason)
	if (d.Next != SettlementRetryReady && d.Next != SettlementFailed) || signature == "" || signature != r.PayoutSignature || d.Operator == "" || utf8.RuneCountInString(d.Operator) > 96 || !reasonOK(d.Reason) || d.Bearer != SolFeeMerchant && d.Bearer != SolFeePlatform {
		return r, errors.New("active signature, merchant or platform responsibility, operator, evidence and retry_ready or failed required")
	}
	err = s.svc.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		current, e := s.svc.store.session(tx).lockSolSettlement(ctx, r.Id)
		if e != nil {
			return e
		}
		if current.PayoutSignature != signature {
			return chainsend.ErrSolanaIntent
		}
		a, e := lockSettlementAttempt(ctx, tx, current)
		if e != nil {
			return e
		}
		if a.Outcome != solAttemptFailed {
			return errors.New("finalized nonpayment proof required")
		}
		if a.DecidedAt.Valid {
			if d.Bearer == a.FeeBearer && d.Operator == a.OperatorName && d.Reason == a.DecisionReason && current.State == d.Next {
				return nil
			}
			return errors.New("different fee decision already recorded")
		}
		if current.State != SettlementFeeReview {
			return chainsend.ErrSolanaIntent
		}
		fee := int64(0)
		if d.Bearer == SolFeeMerchant {
			fee = a.NetworkFee
		}
		if _, e = tx.ExecCtx(ctx, `UPDATE merchant_sol_settlement_attempt SET fee_bearer=?,operator_name=?,decision_reason=?,decided_at=UTC_TIMESTAMP(6)
 WHERE payout_id=?`, d.Bearer, d.Operator, d.Reason, a.PayoutId); e != nil {
			return e
		}
		return s.post(ctx, tx, current, d.Next, fee)
	})
	if err != nil {
		return r, err
	}
	return s.Find(ctx, idx)
}
