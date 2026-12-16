package deposit

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"errors"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type tonMerchantReturnNode interface {
	CheckMerchantReturn(context.Context, chainassets.DepositPreview, int64, chainassets.TONDepositFeeConfig, *chainassets.TONMerchantReturn) (chainassets.TONMerchantReturn, error)
	ReadTONSendEvidence(context.Context, string, string) (chainassets.TONEvidence, error)
	SubmitTON(context.Context, string, []byte) error
}

// A broadcast attempt can only be replaced after verified non-delivery and fee review.
func (s *TonExecution) StepMerchantReturn(ctx context.Context, node tonMerchantReturnNode, idx string, route chainassets.TONDepositFeeConfig, b TonBudget, key ed25519.PrivateKey) (*model.MerchantTonChange, error) {
	var grant model.MerchantTonFeeQuote
	if err := s.conn.QueryRowCtx(ctx, &grant, "SELECT * FROM merchant_ton_fee_quote WHERE quote_idx=? AND accepted_at IS NOT NULL", idx); err != nil {
		return nil, err
	}
	if !grant.ReturnEventId.Valid {
		var credited bool
		if err := s.conn.QueryRowCtx(ctx, &credited, `SELECT EXISTS(SELECT 1 FROM merchant_order m JOIN ton_deposit_order o ON o.quote_idx=m.ton_quote_idx
            WHERE m.ton_quote_idx=? AND m.id=? AND m.state=? AND o.state=? AND o.receive_hash IS NOT NULL AND o.credit_voucher_id IS NOT NULL)`, idx, grant.OrderId, model.OrderPaid, TonCredited); err != nil {
			return nil, err
		}
		if !credited {
			return nil, sql.ErrNoRows
		}
	}
	jetton := grant.ChangeDueUsdt.Valid
	due := grant.ChangeDueNano.Int64
	if jetton {
		units := grant.ChangeDueUsdt.Decimal.Shift(6)
		if !units.IsInteger() || !units.BigInt().IsInt64() || grant.ChangeDueNano.Valid {
			return nil, errors.New("invalid merchant USDT change amount")
		}
		due = units.IntPart()
	} else if !grant.ChangeDueNano.Valid {
		return nil, errors.New("missing merchant change amount")
	}
	if due < 0 {
		return nil, errors.New("negative merchant change amount")
	}
	if due == 0 {
		return nil, nil
	}
	q, err := merchantReturnTerms(ctx, s.conn, &grant)
	if err != nil {
		return nil, err
	}
	if jetton != (q.AssetID == chainassets.TONDepositTestUSDT) || q.QuoteIdx != idx || q.MerchantOrderIdx == "" || q.TON == nil {
		return nil, errors.New("merchant change identity mismatch")
	}
	// Quote input may use a friendly address. Operator budgets and receipts use raw W5 addresses.
	relay, err := q.TONRelay(nil, nil)
	if err != nil {
		return nil, err
	}
	rows := model.NewMerchantTonChangeModel(s.conn)
	row, err := rows.FindOne(ctx, idx)
	missing := errors.Is(err, sql.ErrNoRows)
	if !missing && err != nil {
		return nil, err
	}
	if !missing && (row.ReceiveHash.Valid || row.FailureState == tonChangeBudgetExhausted) {
		return row, nil
	}
	if !missing && row.FailureState == tonChangeAwaitingReview {
		return row, errors.New("finalized TON return did not deliver; review its original fee")
	}
	budget, err := merchantReturnBudget(q, &grant)
	if err != nil {
		return row, err
	}
	used := int64(0)
	if !missing {
		used = row.UsedFailureNano
	}
	if used < 0 || used >= budget.nano {
		return row, errors.New("no remaining merchant return budget")
	}
	// Keep the signed snapshot intact. Only the preflight ceiling changes on retry.
	preflight := q
	preflight.TONChangeBudget = decimal.New(budget.nano-used, -9).String()
	maxDue := b.MaxGrossNano
	if jetton {
		maxDue = b.MaxJettonAtoms
	}
	bounded := due <= maxDue && b.Sender == relay.Sender && b.Recipient == relay.Recipient && b.MaxFeeNano >= budget.nano-used
	retry := !missing && row.FailureState == tonChangeRetryReady
	expiredUnsent := !missing && !row.BroadcastAt.Valid && time.Now().Unix() >= row.ValidUntil
	if missing || expiredUnsent || retry {
		if !bounded {
			return row, errors.New("explicit change recipient, amount and remaining fee bounds required")
		}
		p, e := node.CheckMerchantReturn(ctx, preflight, due, route, nil)
		if e != nil {
			return row, e
		}
		if retry && int64(p.Seqno) <= row.Seqno || expiredUnsent && int64(p.Seqno) < row.Seqno {
			return row, errors.New("platform W5 sequence is stale for this return")
		}
		if jetton && p.JettonAtoms != due || !jetton && (p.JettonAtoms != 0 || p.SentNano < due) {
			return row, errors.New("return plan differs from original liability")
		}
		atoms := sql.NullInt64{Valid: jetton, Int64: p.JettonAtoms}
		sig, hash, _, e := p.Signed(q, key, "")
		if e != nil {
			return nil, e
		}
		// Concurrent preparation can only keep one plan. Read back the winner before sending.
		if retry {
			_, e = s.conn.ExecCtx(ctx, `UPDATE merchant_ton_change SET seqno=?,valid_until=?,sent_nano=?,sent_jetton_atoms=?,platform_signature=?,body_hash=?,broadcast_at=NULL,failure_state=''
				WHERE quote_idx=? AND body_hash=? AND failure_state=? AND receive_hash IS NULL`, p.Seqno, p.ValidUntil, p.SentNano, atoms, sig, hash, idx, row.BodyHash, tonChangeRetryReady)
		} else if expiredUnsent {
			_, e = s.conn.ExecCtx(ctx, "UPDATE merchant_ton_change SET seqno=?,valid_until=?,sent_nano=?,sent_jetton_atoms=?,platform_signature=?,body_hash=? WHERE quote_idx=? AND body_hash=? AND failure_state='' AND broadcast_at IS NULL AND receive_hash IS NULL AND valid_until<=UNIX_TIMESTAMP()", p.Seqno, p.ValidUntil, p.SentNano, atoms, sig, hash, idx, row.BodyHash)
		} else {
			_, e = s.conn.ExecCtx(ctx, "INSERT INTO merchant_ton_change(quote_idx,seqno,valid_until,sent_nano,sent_jetton_atoms,platform_signature,body_hash) VALUES(?,?,?,?,?,?,?) ON DUPLICATE KEY UPDATE quote_idx=merchant_ton_change.quote_idx", idx, p.Seqno, p.ValidUntil, p.SentNano, atoms, sig, hash)
		}
		if e != nil {
			return nil, e
		}
		return rows.FindOne(ctx, idx)
	}
	p := chainassets.TONMerchantReturn{Seqno: uint32(row.Seqno), ValidUntil: uint32(row.ValidUntil), SentNano: row.SentNano, JettonAtoms: row.SentJettonAtoms.Int64}
	if row.SentJettonAtoms.Valid != jetton || jetton && p.JettonAtoms != due || !jetton && p.SentNano < due {
		return row, errors.New("stored return differs from original liability")
	}
	_, hash, wire, err := p.Signed(q, nil, row.PlatformSignature)
	if err != nil {
		return row, err
	}
	if hash != row.BodyHash {
		return row, errors.New("original TON return hash differs")
	}
	costs, e, err := readMerchantReturn(ctx, node, q, relay, p, hash)
	if errors.Is(err, chainreceipt.ErrTONDispatchAbsent) {
		if time.Now().Unix() >= row.ValidUntil {
			return row, errors.New("TON return expired; retain original grant for review")
		}
		if !bounded {
			return row, errors.New("explicit change recipient, amount and remaining fee bounds required")
		}
		if _, err = node.CheckMerchantReturn(ctx, preflight, due, route, &p); err != nil {
			return row, err
		}
		if time.Now().Unix() >= row.ValidUntil {
			return row, errors.New("TON return expired during preflight")
		}
		if !row.BroadcastAt.Valid {
			res, err := s.conn.ExecCtx(ctx, "UPDATE merchant_ton_change SET broadcast_at=UTC_TIMESTAMP(3) WHERE quote_idx=? AND body_hash=? AND failure_state='' AND broadcast_at IS NULL AND receive_hash IS NULL AND valid_until>UNIX_TIMESTAMP()", idx, hash)
			if err != nil {
				return row, err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return row, err
			}
			if n != 1 {
				return rows.FindOne(ctx, idx)
			}
		}
		return row, node.SubmitTON(ctx, chainassets.TONTestnet, wire)
	}
	var failed *chainreceipt.TONMerchantReturnNotSent
	if errors.As(err, &failed) {
		if err = s.recordMerchantReturnFailure(ctx, row, failed, e); err != nil {
			return row, err
		}
		return rows.FindOne(ctx, idx)
	}
	if err != nil {
		return row, err
	}
	if costs.gain < due || jetton && costs.gain != due {
		return row, errors.New("return receipt differs from change owed")
	}
	err = s.db.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		var locked model.MerchantTonChange
		if err := tx.QueryRowCtx(ctx, &locked, "SELECT * FROM merchant_ton_change WHERE quote_idx=? FOR UPDATE", idx); err != nil {
			return err
		}
		if locked.ReceiveHash.Valid {
			return nil
		}
		if locked.BodyHash != hash || locked.FailureState != "" {
			return errors.New("different TON return owns this quote")
		}
		total := locked.UsedFailureNano + min(costs.network, budget.nano-locked.UsedFailureNano)
		funding := costs.funding
		if q.IndependentJettonAtoms > 0 {
			funding = min(funding, q.IndependentReserveCapNano)
		}
		total += min(funding, budget.nano-total)
		charged, err := s.settleMerchantReturnBudget(ctx, tx, &grant, budget, total)
		if err != nil {
			return err
		}
		_, err = tx.ExecCtx(ctx, "UPDATE merchant_ton_change SET receive_hash=?,recipient_gain_nano=?,fee_nano=?,funding_nano=?,charged_usd=? WHERE quote_idx=?", costs.hash, sql.NullInt64{Int64: costs.gain, Valid: !jetton}, costs.network, sql.NullInt64{Int64: costs.funding, Valid: jetton}, charged, idx)
		return err
	})
	if err != nil {
		return row, err
	}
	return rows.FindOne(ctx, idx)
}

type merchantReturnReceipt struct {
	hash                   string
	gain, network, funding int64
}

type merchantJettonReturnNode interface {
	ReadTONJettonWithdrawalEvidence(context.Context, string, string) (chainassets.TONEvidence, error)
	ReadTONJettonWalletHistory(context.Context, string, uint64, uint64, int64) (*chainassets.TONJettonWalletHistory, error)
}

func readMerchantReturn(ctx context.Context, node tonMerchantReturnNode, q chainassets.DepositPreview, relay chainassets.TONDepositRelay, p chainassets.TONMerchantReturn, hash string) (receipt merchantReturnReceipt, e chainassets.TONEvidence, err error) {
	var gain, network, funding decimal.Decimal
	if relay.Jetton != nil {
		src, ok := node.(merchantJettonReturnNode)
		if !ok {
			return receipt, e, errors.New("Jetton return evidence unavailable")
		}
		e, err = src.ReadTONJettonWithdrawalEvidence(ctx, hash, relay.Sender)
		if err != nil {
			return receipt, e, err
		}
		c, err := chainreceipt.VerifyTONMerchantJettonReturn(ctx, src, q, p, hash, &e)
		if err != nil {
			return receipt, e, err
		}
		receipt.hash = c.RecipientTx
		gain, network, funding = decimal.RequireFromString(c.Atoms), decimal.RequireFromString(c.NetworkNano), decimal.RequireFromString(c.FundingNano)
	} else {
		e, err = node.ReadTONSendEvidence(ctx, chainassets.TONTestnet, hash)
		if err != nil {
			return receipt, e, err
		}
		c, err := chainreceipt.VerifyTONMerchantReturnAttempt(chainreceipt.TONSentRequest{Sender: relay.Recipient, Recipient: relay.Sender, Atoms: decimal.NewFromInt(p.SentNano).String(), BodyHash: hash}, e, q, p)
		if err != nil {
			return receipt, e, err
		}
		receipt.hash = c.RecipientTx
		gain = decimal.RequireFromString(c.RecipientGainNano)
		network = decimal.RequireFromString(c.ChargeableNano).Add(decimal.RequireFromString(c.RecipientFeeNano))
	}
	if !gain.BigInt().IsInt64() || !network.BigInt().IsInt64() || !funding.BigInt().IsInt64() {
		return receipt, e, errors.New("return outside accounting range")
	}
	receipt.gain, receipt.network, receipt.funding = gain.IntPart(), network.IntPart(), funding.IntPart()
	return receipt, e, nil
}
