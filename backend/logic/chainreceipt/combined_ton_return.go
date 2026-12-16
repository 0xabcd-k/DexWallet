package chainreceipt

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	bm "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type TONReturnReview struct {
	QuoteIdx, Hash, Responsibility, Reviewer, Reason                  string
	AmountNano, JettonAtoms, FeeCapNano, ReserveCapNano, ApproveUntil int64
}

// A separate fee offer has no payment execution, principal or failure grant.
type TONReturnTerms struct {
	IncomingHash, RefundAddress, Responsibility, Reviewer string
	USDPerTON, FeeCapUSD                                  string
	FeeCapNano                                            int64
	ReserveCapNano                                        int64 `json:",omitempty"`
}

// DATETIME supports dates through 9999-12-31 UTC.
const lastMySQLUnixSecond = 253402300799

var tonReviewer = regexp.MustCompile(`^[A-Za-z0-9._@-]{1,96}$`)

func tonReturnReference(kind string, e chainassets.TONEvidence) ([]string, error) {
	t, err := tonOneTransaction(e.Transaction)
	if err != nil {
		return nil, err
	}
	body, err := tonForwardedBody(kind, t, e.Parent)
	if err != nil {
		return nil, err
	}
	s := body.BeginParse()
	op, err := s.LoadUInt(32)
	if err != nil || op != 0 {
		return nil, nil
	}
	comment, err := s.LoadStringSnake()
	if err != nil {
		return nil, err
	}
	return merchantPaymentReference.FindStringSubmatch(comment), nil
}

// ReviewCombinedReturn verifies the incoming payment directly from the configured
// node. The operator cannot override its source, merchant reference or destination.
func (s *TONService) ReviewCombinedReturn(ctx context.Context, input TONReturnReview) (string, error) {
	input.Reason = strings.TrimSpace(input.Reason)
	if !tonReviewer.MatchString(input.Reviewer) || input.Reason == "" || !utf8.ValidString(input.Reason) || utf8.RuneCountInString(input.Reason) > 512 ||
		(input.Responsibility != bm.CombinedReturnPayer && input.Responsibility != bm.CombinedReturnPlatform) ||
		input.AmountNano < 0 || input.JettonAtoms < 0 || (input.AmountNano > 0) == (input.JettonAtoms > 0) ||
		input.ReserveCapNano < 0 || input.ReserveCapNano >= input.FeeCapNano || input.AmountNano > 0 && input.ReserveCapNano != 0 || input.ApproveUntil <= 0 || input.ApproveUntil > lastMySQLUnixSecond {
		return "", ErrInvalidRequest
	}
	var origin bm.MerchantTonFeeQuote
	if err := s.store.conn.QueryRowCtx(ctx, &origin, "SELECT * FROM merchant_ton_fee_quote WHERE quote_idx=? AND principal_hold_id IS NOT NULL", input.QuoteIdx); err != nil {
		return "", err
	}
	asset, atoms := chainassets.TONTestnetNative, input.AmountNano
	var nano, usdt any
	if input.JettonAtoms > 0 {
		asset, atoms = chainassets.TONDepositTestUSDT, input.JettonAtoms
		usdt = decimal.New(atoms, -6)
	} else {
		nano = atoms
	}
	var offer struct{ Execution *chainassets.DepositPreview }
	if err := json.Unmarshal([]byte(origin.SnapshotJson), &offer); err != nil {
		return "", err
	}
	q := offer.Execution
	if q == nil || q.AssetID != asset || q.QuoteIdx != input.QuoteIdx || q.CombinedBalanceUSD != origin.CombinedBalanceUsd.StringFixed(2) {
		return "", ErrReceiveMismatch
	}
	relay, err := q.TONRelay(nil, nil)
	if err != nil {
		return "", err
	}
	r, err := s.verifier.Verify(ctx, TONRequest{Network: chainassets.TONTestnet, AssetID: q.AssetID, Recipient: relay.Recipient, Hash: input.Hash, Atoms: strconv.FormatInt(atoms, 10)})
	if err != nil {
		return "", err
	}
	if relay.Jetton != nil && r.Event.RecipientAccount != relay.Jetton.ReceiverWallet {
		return "", ErrReceiveMismatch
	}
	proof := r.evidence.(chainassets.TONEvidence)
	ref, err := tonReturnReference(r.Event.Kind, proof)
	if err != nil || ref == nil || ref[1] != q.MerchantOrderIdx || ref[2] != q.QuoteIdx || r.Event.SourceOwner != relay.Sender {
		return "", ErrReceiveMismatch
	}
	sentAt, err := s.independentTONOrigin(ctx, &proof, relay)
	if err != nil {
		return "", err
	}
	rate, err := decimal.NewFromString(q.GasUSDPerCoin)
	if err != nil || !rate.IsPositive() {
		return "", ErrReceiveMismatch
	}
	capUSD := decimal.New(input.FeeCapNano, -9).Mul(rate).Truncate(2)
	if input.Responsibility == bm.CombinedReturnPlatform {
		capUSD = decimal.Zero
	}
	terms := TONReturnTerms{IncomingHash: r.Transaction.Signature, RefundAddress: relay.Sender, Responsibility: input.Responsibility, Reviewer: input.Reviewer, USDPerTON: q.GasUSDPerCoin, FeeCapUSD: capUSD.StringFixed(2), FeeCapNano: input.FeeCapNano, ReserveCapNano: input.ReserveCapNano}
	snapshot, err := json.Marshal(terms)
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(proof)
	if err != nil {
		return "", err
	}
	var id [16]byte
	if _, err = rand.Read(id[:]); err != nil {
		return "", err
	}
	idx := hex.EncodeToString(id[:])
	err = s.store.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		var cutoff struct {
			Released time.Time `db:"resolved_at"`
			Now      time.Time `db:"now_utc"`
		}
		err := tx.QueryRowCtx(ctx, &cutoff, `SELECT h.resolved_at,UTC_TIMESTAMP(3) now_utc FROM merchant_ton_fee_quote p
            JOIN account_hold h ON h.id=p.principal_hold_id AND h.status=? AND h.resolved_at IS NOT NULL
            WHERE p.id=? AND p.active_slot IS NULL AND (p.released_at IS NOT NULL OR p.accepted_at IS NOT NULL) FOR UPDATE`, am.HoldReleased, origin.Id)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrReceiveConflict
		}
		if err != nil {
			return err
		}
		if !time.Unix(sentAt, 0).After(cutoff.Released) {
			return ErrReceiveMismatch
		}
		if _, err = storeReceipt(ctx, sqlx.NewSqlConnFromSession(tx), r, raw); err != nil {
			return err
		}
		var eventID int64
		if err = tx.QueryRowCtx(ctx, &eventID, `SELECT e.id FROM chain_transfer_event e JOIN chain_observed_transaction t ON t.id=e.transaction_id
            WHERE t.network=? AND t.signature=? AND e.event_kind=? AND e.instruction_index=0 FOR UPDATE`, r.Transaction.Network, r.Transaction.Signature, r.Event.Kind); err != nil {
			return err
		}
		var claimed bool
		if err = tx.QueryRowCtx(ctx, &claimed, `SELECT EXISTS(SELECT 1 FROM chain_receive_request WHERE matched_event_id=?) OR EXISTS(SELECT 1 FROM ton_deposit_order WHERE receive_hash=?)`, eventID, r.Transaction.Signature); err != nil {
			return err
		}
		if claimed {
			return ErrReceiveConflict
		}
		expires := time.Unix(input.ApproveUntil, 0).UTC()
		var old bm.MerchantTonFeeQuote
		err = tx.QueryRowCtx(ctx, &old, "SELECT * FROM merchant_ton_fee_quote WHERE return_event_id=? FOR UPDATE", eventID)
		if err == nil {
			if old.ReturnOriginId.Int64 != origin.Id || old.ReturnReason.String != input.Reason || old.ChangeDueNano.Int64 != input.AmountNano || !old.ChangeDueUsdt.Decimal.Equal(decimal.New(input.JettonAtoms, -6)) {
				return ErrReceiveConflict
			}
			if old.SnapshotJson == string(snapshot) && old.ExpiresAt.Equal(expires) {
				idx = old.QuoteIdx
				return nil
			}
			var prev TONReturnTerms
			if old.AcceptedAt.Valid || old.ExpiresAt.After(cutoff.Now) || !expires.After(cutoff.Now) || json.Unmarshal([]byte(old.SnapshotJson), &prev) != nil || prev.Responsibility != input.Responsibility || prev.Reviewer != input.Reviewer {
				return ErrReceiveConflict
			}
			_, err = tx.ExecCtx(ctx, "UPDATE merchant_ton_fee_quote SET quote_idx=?,snapshot_json=?,expires_at=? WHERE id=?", idx, string(snapshot), expires, old.Id)
			return err
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if !expires.After(cutoff.Now) {
			return ErrInvalidRequest
		}
		var authorized sql.NullTime
		if input.Responsibility == bm.CombinedReturnPlatform {
			authorized = sql.NullTime{Time: cutoff.Now, Valid: true}
		}
		_, err = tx.ExecCtx(ctx, `INSERT INTO merchant_ton_fee_quote(quote_idx,order_id,payer_id,snapshot_json,expires_at,return_event_id,return_origin_id,return_reason,change_due_nano,change_due_usdt,reserved_at,accepted_at)
            VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, idx, origin.OrderId, origin.PayerId, string(snapshot), expires, eventID, origin.Id, input.Reason, nano, usdt, authorized, authorized)
		return err
	})
	if err != nil {
		return "", err
	}
	return idx, nil
}

// For a Jetton the immediate parent is the sender's token wallet. Follow its
// incoming message back to the W5. A relayed W5 call cannot be a second payment.
func (s *TONService) independentTONOrigin(ctx context.Context, proof *chainassets.TONEvidence, relay chainassets.TONDepositRelay) (int64, error) {
	received, err := tonOneTransaction(proof.Transaction)
	if err != nil {
		return 0, err
	}
	parent, err := tonOneTransaction(proof.Parent)
	if err != nil || parent.In == nil || parent.Now > received.Now {
		return 0, ErrReceiveMismatch
	}
	if relay.Jetton == nil {
		if parent.In.Source != "" {
			return 0, ErrReceiveMismatch
		}
		return parent.Now, nil
	}
	if err = normalizeTONTransaction(chainassets.TONTestnet, &parent, false); err != nil {
		return 0, err
	}
	if parent.Account != relay.Jetton.SenderWallet || parent.In.Source != relay.Sender || isTrue(parent.In.Bounced) {
		return 0, ErrReceiveMismatch
	}
	prior, err := s.verifier.source.ReadTONEvidence(ctx, chainassets.TONTestnet, parent.Hash, "", "")
	if err != nil {
		return 0, err
	}
	payer, err := tonOneTransaction(prior.Parent)
	if err != nil {
		return 0, err
	}
	if err = normalizeTONTransaction(chainassets.TONTestnet, &payer, true); err != nil {
		return 0, err
	}
	if payer.In.Source != "" || payer.Account != relay.Sender || payer.TraceID != parent.TraceID || payer.MCSeqno > parent.MCSeqno || payer.Now > parent.Now || payer.Hash == parent.Hash {
		return 0, ErrReceiveMismatch
	}
	if err = tonSuccessful(payer); err != nil {
		return 0, err
	}
	if err = matchTONParent(parent, payer); err != nil {
		return 0, err
	}
	proof.Dispatch = prior.Parent
	return payer.Now, nil
}
