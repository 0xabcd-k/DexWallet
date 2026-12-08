package deposit

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	dm "github.com/0xabcd-k/DexWallet/backend/model/deposit"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// StepMerchantReturn always resumes the quote's original signed external message.
// A new signature after an ambiguous broadcast would risk refunding twice.
func (s *TonExecution) StepMerchantReturn(ctx context.Context, node *chainassets.Service, idx string, route chainassets.TONDepositFeeConfig, b TonBudget, key ed25519.PrivateKey) (*model.MerchantTonChange, error) {
	var grant model.MerchantTonFeeQuote
	if err := s.conn.QueryRowCtx(ctx, &grant, `SELECT g.* FROM merchant_ton_fee_quote g JOIN merchant_order m ON m.ton_quote_idx=g.quote_idx AND m.id=g.order_id JOIN ton_deposit_order o ON o.quote_idx=g.quote_idx
 WHERE g.quote_idx=? AND m.state=? AND o.state=? AND g.accepted_at IS NOT NULL AND o.receive_hash IS NOT NULL AND o.credit_voucher_id IS NOT NULL`, idx, model.OrderPaid, TonCredited); err != nil {
		return nil, err
	}
	if !grant.ChangeDueNano.Valid || grant.ChangeDueNano.Int64 < 0 {
		return nil, errors.New("missing merchant change amount")
	}
	if grant.ChangeDueNano.Int64 == 0 {
		return nil, nil
	}
	record, err := dm.NewDepositQuoteConfirmationModel(s.conn).FindOne(ctx, idx)
	if err != nil {
		return nil, err
	}
	var q chainassets.DepositPreview
	if err = json.Unmarshal([]byte(record.SnapshotJson), &q); err != nil {
		return nil, err
	}
	due := grant.ChangeDueNano.Int64
	if q.QuoteIdx != idx || record.UserId != grant.PayerId || q.MerchantOrderIdx == "" || q.TON == nil {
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
	expiredUnsent := err == nil && !row.BroadcastAt.Valid && !row.ReceiveHash.Valid && time.Now().Unix() >= row.ValidUntil
	if missing || expiredUnsent {
		if due > b.MaxGrossNano || b.Sender != relay.Sender || b.Recipient != relay.Recipient || decimal.New(b.MaxFeeNano, -9).LessThan(decimal.RequireFromString(q.TONChangeBudget)) {
			return nil, errors.New("explicit change recipient, amount and fee bounds required")
		}
		p, e := node.CheckMerchantReturn(ctx, q, due, route, nil)
		if e != nil {
			return nil, e
		}
		sig, hash, _, e := p.Signed(q, key, "")
		if e != nil {
			return nil, e
		}
		// Concurrent preparation can only keep one plan. Read back the winner before sending.
		if expiredUnsent {
			_, e = s.conn.ExecCtx(ctx, "UPDATE merchant_ton_change SET seqno=?,valid_until=?,sent_nano=?,platform_signature=?,body_hash=? WHERE quote_idx=? AND body_hash=? AND broadcast_at IS NULL AND receive_hash IS NULL AND valid_until<=UNIX_TIMESTAMP()", p.Seqno, p.ValidUntil, p.SentNano, sig, hash, idx, row.BodyHash)
		} else {
			_, e = s.conn.ExecCtx(ctx, "INSERT INTO merchant_ton_change(quote_idx,seqno,valid_until,sent_nano,platform_signature,body_hash) VALUES(?,?,?,?,?,?) ON DUPLICATE KEY UPDATE quote_idx=merchant_ton_change.quote_idx", idx, p.Seqno, p.ValidUntil, p.SentNano, sig, hash)
		}
		if e != nil {
			return nil, e
		}
		return rows.FindOne(ctx, idx)
	}
	if err != nil || row.ReceiveHash.Valid {
		return row, err
	}
	p := chainassets.TONMerchantReturn{Seqno: uint32(row.Seqno), ValidUntil: uint32(row.ValidUntil), SentNano: row.SentNano}
	_, hash, wire, err := p.Signed(q, nil, row.PlatformSignature)
	if err != nil {
		return row, err
	}
	if hash != row.BodyHash {
		return row, errors.New("original TON return hash differs")
	}
	e, err := node.ReadTONSendEvidence(ctx, chainassets.TONTestnet, hash)
	if err != nil {
		return row, err
	}
	costs, err := chainreceipt.VerifyTONMerchantReturn(chainreceipt.TONSentRequest{Sender: relay.Recipient, Recipient: relay.Sender, Atoms: decimal.NewFromInt(row.SentNano).String(), BodyHash: hash}, e)
	if errors.Is(err, chainreceipt.ErrTONDispatchAbsent) {
		if time.Now().Unix() >= row.ValidUntil {
			return row, errors.New("TON return expired; retain original grant for review")
		}
		if _, err = node.CheckMerchantReturn(ctx, q, due, route, &p); err != nil {
			return row, err
		}
		if time.Now().Unix() >= row.ValidUntil {
			return row, errors.New("TON return expired during preflight")
		}
		if !row.BroadcastAt.Valid {
			res, err := s.conn.ExecCtx(ctx, "UPDATE merchant_ton_change SET broadcast_at=UTC_TIMESTAMP(3) WHERE quote_idx=? AND body_hash=? AND broadcast_at IS NULL AND receive_hash IS NULL AND valid_until>UNIX_TIMESTAMP()", idx, hash)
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
	if err != nil {
		return row, err
	}
	gain := decimal.RequireFromString(costs.RecipientGainNano)
	fees := decimal.RequireFromString(costs.ChargeableNano).Add(decimal.RequireFromString(costs.RecipientFeeNano))
	if !gain.BigInt().IsInt64() || !fees.BigInt().IsInt64() || gain.LessThan(decimal.NewFromInt(due)) {
		return row, errors.New("TON return net credit below change owed or outside accounting range")
	}
	err = s.db.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		var locked model.MerchantTonChange
		if err := tx.QueryRowCtx(ctx, &locked, "SELECT * FROM merchant_ton_change WHERE quote_idx=? FOR UPDATE", idx); err != nil {
			return err
		}
		if locked.ReceiveHash.Valid {
			return nil
		}
		if locked.BodyHash != hash {
			return errors.New("different TON return owns this quote")
		}
		cap := decimal.RequireFromString(q.TONChangeCapUSD)
		charged := decimal.Min(fees.Shift(-9), decimal.RequireFromString(q.TONChangeBudget)).Mul(decimal.RequireFromString(q.GasUSDPerCoin)).Truncate(2)
		if charged.GreaterThan(cap) || grant.ChangeHoldId.Valid != cap.IsPositive() {
			return errors.New("invalid original TON change grant")
		}
		if grant.ChangeHoldId.Valid {
			var entries []account.Entry
			if charged.IsPositive() {
				entries = []account.Entry{{System: account.SystemUSDClearing, Side: account.SideCredit, Amount: charged}}
			}
			if _, err := s.ledger.ConsumeWithReturn(ctx, tx, grant.ChangeHoldId.Int64, entries, cap.Sub(charged)); err != nil {
				return err
			}
		}
		_, err := tx.ExecCtx(ctx, "UPDATE merchant_ton_change SET receive_hash=?,recipient_gain_nano=?,fee_nano=?,charged_usd=? WHERE quote_idx=?", costs.RecipientTx, gain.IntPart(), fees.IntPart(), charged, idx)
		return err
	})
	if err != nil {
		return row, err
	}
	return rows.FindOne(ctx, idx)
}
