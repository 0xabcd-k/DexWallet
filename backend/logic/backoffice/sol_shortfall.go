package backoffice

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/transfer"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainreceipt"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	actionReviewShortfall = "review_sol_shortfall"
	ShortfallReady        = "ready"
	ShortfallAuthorized   = "authorized"
	ShortfallSubmitted    = "submitted"
	ShortfallFeeReview    = "fee_review"
	ShortfallFailed       = "failed"
	ShortfallExpired      = "expired"
	ShortfallUnapplied    = "unapplied"
)

type SolShortfall struct {
	AttemptIdx, RequestIdx, MerchantIdx, Wallet, Collector, FirstSignature string
	TotalLamports, FirstLamports, DueLamports                              string
	ExpiresAt                                                              int64
	Responsibility, State, PriorUSD, ChargedUSD, TxSignature               string
	AccountIdx, Sponsor, Blockhash, FeeLamports, FeeUSD, SOLUSD            string
	ValidUntil                                                             int64
	ExecutionEnabled                                                       bool
}

func ShortfallInquiry(idx, wallet string, until int64) string {
	return fmt.Sprintf("DexWallet SOL shortfall inquiry v1\nNetwork: solana-devnet\nAccount: %s\nWallet: %s\nRead shortfalls and get quotes only. No payment or fee authorization.\nValid until (Unix): %d", idx, wallet, until)
}

func (v SolShortfall) amounts() (due, fee int64, usd decimal.Decimal, err error) {
	due, e1 := strconv.ParseInt(v.DueLamports, 10, 64)
	fee, e2 := strconv.ParseInt(v.FeeLamports, 10, 64)
	price, e3 := decimal.NewFromString(v.SOLUSD)
	if e1 != nil || e2 != nil || e3 != nil || !price.IsPositive() || fee <= 0 || due <= 0 || v.ValidUntil > v.ExpiresAt {
		return 0, 0, decimal.Zero, chainreceipt.ErrReceiveMismatch
	}
	switch v.Responsibility {
	case SurplusPayer:
		usd = decimal.New(fee, -9).Mul(price).Truncate(2)
	case SurplusPlatform:
		usd = decimal.Zero
	default:
		return 0, 0, decimal.Zero, chainreceipt.ErrReceiveMismatch
	}
	return
}

// Bind the exact terms to the two-signer transfer. A read proof or a
// confirmation for two already-delivered receipts cannot authorize it.
func (v SolShortfall) Message() ([]byte, error) {
	due, _, usd, err := v.amounts()
	if err != nil || usd.StringFixed(2) != v.FeeUSD {
		return nil, chainreceipt.ErrReceiveMismatch
	}
	digest := sha256.Sum256([]byte(strings.Join([]string{"DexWallet SOL shortfall v1", "solana-devnet", v.AccountIdx, v.AttemptIdx, v.RequestIdx, v.MerchantIdx, v.FirstSignature, v.FirstLamports, v.TotalLamports, v.DueLamports, v.Responsibility, v.PriorUSD, v.SOLUSD, v.FeeLamports, v.FeeUSD, strconv.FormatInt(v.ExpiresAt, 10), strconv.FormatInt(v.ValidUntil, 10)}, "\n")))
	return chainassets.SolShortfallMessage(v.Sponsor, v.Wallet, v.Collector, v.Blockhash, due, "dw-short:"+hex.EncodeToString(digest[:]))
}

func (s *Service) ReviewSolShortfall(ctx context.Context, actor Actor, in ReceiptMatch, previous, signature, fault string) error {
	if actor.Realm != Admin || !s.localPaymentsEnabled {
		return apperror.New(apperror.PermissionDenied, nil)
	}
	request, e1 := s.Decode(ReceiveRequestRealm, in.RequestIdx)
	first, e2 := s.Decode(TransferEventRealm, in.EventIdx)
	in.Reason = strings.TrimSpace(in.Reason)
	if e1 != nil || e2 != nil || !reasonOK(in.Reason) || in.Revision < 0 || len(in.Signature) > 88 || in.Signature == "" || len(previous) > 32 || len(signature) > 88 || (fault != SurplusPayer && fault != SurplusPlatform) {
		return apperror.New(apperror.InvalidArgument, nil)
	}
	target := &Account{Id: first}
	err := s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		if _, e := s.check(ctx, m, actor, true, true); e != nil {
			return e
		}
		q, e := lockReceiveRequest(ctx, tx, request)
		if e != nil {
			return e
		}
		if e = checkReceiptRevision(ctx, tx, first, in.Signature, in.Revision); e != nil {
			return e
		}
		var old model.ChainSolShortfall
		e = tx.QueryRowCtx(ctx, &old, "SELECT * FROM chain_sol_shortfall WHERE request_id=? ORDER BY id DESC LIMIT 1 FOR UPDATE", request)
		if e != nil && !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		// A failure verdict identifies the exact chain transaction. A retry
		// proposal must be a separate request and cannot replay that verdict.
		if previous != old.AttemptIdx || old.State == ShortfallFeeReview && signature != old.TxSignature.String || old.State != ShortfallFeeReview && signature != "" {
			return chainreceipt.ErrReceiveConflict
		}
		prior := old.PriorUsd.Add(old.ChargedUsd)
		if old.State == ShortfallFeeReview {
			if old.FirstEventId != first || signature == "" || old.Responsibility == SurplusPlatform && fault != SurplusPlatform {
				return chainreceipt.ErrReceiveConflict
			}
			v, e := acceptedShortfall(old)
			if e != nil || v.FirstSignature != in.Signature {
				return chainreceipt.ErrReceiveMismatch
			}
			if e = resolveShortfall(ctx, tx, s.accounts, old, v, ShortfallFailed, fault, old.FinalSlot.Int64, sql.NullInt64{}); e != nil {
				return e
			}
			return s.audit(ctx, m, actor, actionReviewShortfall, TransferEventRealm, target, signature, ShortfallFailed+" "+fault, in.Reason, ResultSuccess)
		}
		if q.ExpiresAt <= time.Now().Unix() || old.Id != 0 && old.State != ShortfallExpired && old.State != ShortfallFailed && !(old.State == ShortfallReady && old.FirstRevision != in.Revision && old.FirstEventId == first) {
			return chainreceipt.ErrReceiveConflict
		}
		p, e := chainreceipt.LockSolShortfall(ctx, tx, q, first)
		if e != nil {
			return e
		}
		if in.Signature != p.Signature {
			return chainreceipt.ErrReceiveMismatch
		}
		if e = chainreceipt.CheckSolShortfallGap(ctx, tx, q, p, ""); e != nil {
			return e
		}
		if old.State == ShortfallReady {
			if _, e = tx.ExecCtx(ctx, "UPDATE chain_sol_shortfall SET state=? WHERE id=?", ShortfallExpired, old.Id); e != nil {
				return e
			}
		}
		var nonce [16]byte
		if _, e = rand.Read(nonce[:]); e != nil {
			return e
		}
		attempt := hex.EncodeToString(nonce[:])
		_, e = tx.ExecCtx(ctx, `INSERT INTO chain_sol_shortfall(request_id,first_event_id,first_revision,previous_id,attempt_idx,responsibility,state,prior_usd) VALUES(?,?,?,?,?,?,?,?)`, request, first, in.Revision, old.Id, attempt, fault, ShortfallReady, prior.StringFixed(2))
		if e != nil {
			return e
		}
		return s.audit(ctx, m, actor, actionReviewShortfall, TransferEventRealm, target, previous, in.RequestIdx+" "+p.Signature+" "+attempt+" "+fault, in.Reason, ResultSuccess)
	})
	if err != nil {
		return s.failure(ctx, actor, actionReviewShortfall, TransferEventRealm, target, in.Reason, supplementError(err))
	}
	return nil
}

type shortfallRow struct {
	model.ChainSolShortfall
	Wallet    string `db:"payer_owner"`
	Collector string `db:"collector"`
	Total     string `db:"total"`
	Paid      string `db:"paid"`
	Incoming  string `db:"incoming"`
	Merchant  int64  `db:"beneficiary_id"`
	Deadline  int64  `db:"expires_at"`
}

const shortfallDetails = `SELECT h.*,q.payer_owner,a.owner collector,q.amount_atoms total,e.amount_atoms paid,x.signature incoming,q.beneficiary_id,q.expires_at
 FROM chain_sol_shortfall h JOIN chain_receive_request q ON h.request_id=q.id
 JOIN chain_receive_address a ON a.id=q.address_id JOIN chain_transfer_event e ON e.id=h.first_event_id
 JOIN chain_observed_transaction x ON x.id=e.transaction_id `

func (s *Service) shortfallView(r shortfallRow) (SolShortfall, error) {
	v := SolShortfall{AttemptIdx: r.AttemptIdx, Wallet: r.Wallet, Collector: r.Collector, FirstSignature: r.Incoming, TotalLamports: r.Total, FirstLamports: r.Paid, ExpiresAt: r.Deadline, Responsibility: r.Responsibility, State: r.State, PriorUSD: r.PriorUsd.StringFixed(2), ChargedUSD: r.ChargedUsd.StringFixed(2), TxSignature: r.TxSignature.String}
	var err error
	if v.RequestIdx, err = s.Idx(ReceiveRequestRealm, r.RequestId); err != nil {
		return v, err
	}
	if v.MerchantIdx, err = s.Idx(MerchantProfile, r.Merchant); err != nil {
		return v, err
	}
	v.DueLamports, err = chainreceipt.MerchantShortfall(&model.ChainReceiveRequest{Purpose: chainreceipt.ReceiveMerchantPayment, AmountAtoms: r.Total}, r.Paid)
	return v, err
}

type ShortfallAccess struct {
	Wallet, Signature string
	Until             int64
}

func (s *Service) checkShortfallRead(actor user.Actor, a ShortfallAccess) (string, error) {
	idx, e := s.Idx(Product, actor.UserID)
	if e != nil || !s.localPaymentsEnabled || actor.UserID <= 0 || !validSupplementTime(a.Until) || !verifySurplusSignature(a.Wallet, ShortfallInquiry(idx, a.Wallet, a.Until), a.Signature) {
		return "", apperror.New(apperror.PermissionDenied, nil)
	}
	return idx, nil
}

func (s *Service) ListSolShortfalls(ctx context.Context, actor user.Actor, a ShortfallAccess, page int64) ([]SolShortfall, bool, error) {
	if _, e := s.checkShortfallRead(actor, a); e != nil {
		return nil, false, e
	}
	if page < 1 || page > 1000000 {
		return nil, false, apperror.New(apperror.InvalidArgument, nil)
	}
	var rows []shortfallRow
	err := s.store.conn.QueryRowsCtx(ctx, &rows, shortfallDetails+` WHERE q.payer_owner=? AND NOT EXISTS(SELECT 1 FROM chain_sol_shortfall n WHERE n.previous_id=h.id AND n.request_id=h.request_id)
 AND (h.state<>? OR (q.matched_event_id IS NULL AND q.expires_at>UNIX_TIMESTAMP())) ORDER BY h.id DESC LIMIT ? OFFSET ?`, a.Wallet, ShortfallReady, PageSize+1, (page-1)*PageSize)
	if err != nil {
		return nil, false, err
	}
	out := make([]SolShortfall, 0, len(rows))
	for _, r := range rows[:min(len(rows), PageSize)] {
		v, e := s.shortfallView(r)
		if e != nil {
			return nil, false, e
		}
		out = append(out, v)
	}
	return out, len(rows) > PageSize, nil
}

type ShortfallChain interface {
	PriceSolShortfall(context.Context, int64, string, string, int64) (chainassets.SolShortfallPrice, error)
	CheckSolShortfall(context.Context, []byte, string, string, int64, int64) error
}

func lockShortfall(ctx context.Context, tx sqlx.Session, id int64, attempt string) (*model.ChainReceiveRequest, model.ChainSolShortfall, error) {
	var h model.ChainSolShortfall
	q, e := lockReceiveRequest(ctx, tx, id)
	if e != nil {
		return nil, h, e
	}
	e = tx.QueryRowCtx(ctx, &h, "SELECT * FROM chain_sol_shortfall WHERE request_id=? AND attempt_idx=? FOR UPDATE", id, attempt)
	return q, h, e
}

func validateShortfall(ctx context.Context, tx sqlx.Session, q *model.ChainReceiveRequest, h model.ChainSolShortfall, v SolShortfall) error {
	if time.Now().Unix() >= v.ValidUntil || q.ExpiresAt != v.ExpiresAt || h.AttemptIdx != v.AttemptIdx || q.AmountAtoms != v.TotalLamports || h.Responsibility != v.Responsibility || h.PriorUsd.StringFixed(2) != v.PriorUSD {
		return chainreceipt.ErrReceiveConflict
	}
	p, e := chainreceipt.LockSolShortfall(ctx, tx, q, h.FirstEventId)
	if e != nil {
		return e
	}
	if p.Signature != v.FirstSignature || p.SourceOwner != v.Wallet || p.RecipientOwner != v.Collector || p.AmountAtoms != v.FirstLamports {
		return chainreceipt.ErrReceiveMismatch
	}
	due, e := chainreceipt.MerchantShortfall(q, p.AmountAtoms)
	if e != nil || due != v.DueLamports {
		return chainreceipt.ErrReceiveMismatch
	}
	if e = checkReceiptRevision(ctx, tx, p.Id, p.Signature, h.FirstRevision); e != nil {
		return e
	}
	return chainreceipt.CheckSolShortfallGap(ctx, tx, q, p, "")
}

func (s *Service) QuoteSolShortfall(ctx context.Context, chain ShortfallChain, actor user.Actor, a ShortfallAccess, attempt string) (SolShortfall, error) {
	var v SolShortfall
	idx, err := s.checkShortfallRead(actor, a)
	if err != nil {
		return v, err
	}
	var r shortfallRow
	err = s.store.conn.QueryRowCtx(ctx, &r, shortfallDetails+" WHERE h.attempt_idx=? AND q.payer_owner=? AND h.state=?", attempt, a.Wallet, ShortfallReady)
	if err != nil {
		return v, supplementError(err)
	}
	v, err = s.shortfallView(r)
	if err != nil {
		return v, err
	}
	due, e := strconv.ParseInt(v.DueLamports, 10, 64)
	if e != nil || v.ExpiresAt <= time.Now().Unix() {
		return v, apperror.New(apperror.Conflict, e)
	}
	price, e := chain.PriceSolShortfall(ctx, actor.UserID, v.Wallet, v.Collector, due)
	if e != nil {
		return v, e
	}
	v.AccountIdx, v.Sponsor, v.Blockhash, v.FeeLamports, v.SOLUSD, v.ValidUntil = idx, price.Sponsor, price.Blockhash, strconv.FormatInt(price.Fee, 10), price.SOLUSD, min(price.ValidUntil, v.ExpiresAt)
	_, _, fee, e := v.amounts()
	if e != nil {
		return v, e
	}
	v.FeeUSD = fee.StringFixed(2)
	msg, e := v.Message()
	if e != nil {
		return v, e
	}
	if e = chain.CheckSolShortfall(ctx, msg, v.Wallet, v.Sponsor, due, price.Fee); e != nil {
		return v, e
	}
	v.ExecutionEnabled = s.solShortfalls
	raw, e := json.Marshal(v)
	if e != nil {
		return v, e
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		q, h, e := lockShortfall(ctx, tx, r.RequestId, attempt)
		if e != nil {
			return e
		}
		if h.State != ShortfallReady || !validSupplementTime(a.Until) {
			return chainreceipt.ErrReceiveConflict
		}
		if e = validateShortfall(ctx, tx, q, h, v); e != nil {
			return e
		}
		if !v.ExecutionEnabled {
			return nil
		}
		_, e = tx.ExecCtx(ctx, "UPDATE chain_sol_shortfall SET quote_json=? WHERE id=?", string(raw), h.Id)
		return e
	})
	return v, supplementError(err)
}

func acceptedShortfall(h model.ChainSolShortfall) (SolShortfall, error) {
	var v SolShortfall
	if !h.QuoteJson.Valid || json.Unmarshal([]byte(h.QuoteJson.String), &v) != nil || v.AttemptIdx != h.AttemptIdx || v.Responsibility != h.Responsibility || v.PriorUSD != h.PriorUsd.StringFixed(2) || !v.ExecutionEnabled {
		return v, chainreceipt.ErrReceiveMismatch
	}
	msg, e := v.Message()
	if e != nil || !verifySurplusSignature(v.Wallet, string(msg), h.WalletSignature) {
		return v, apperror.New(apperror.PermissionDenied, nil)
	}
	return v, nil
}

func (s *Service) AuthorizeSolShortfall(ctx context.Context, actor user.Actor, attempt, sig string) (SolShortfall, error) {
	var v SolShortfall
	if !s.solShortfalls || !s.localPaymentsEnabled || len(attempt) != 32 || len(sig) > 88 || sig == "" {
		return v, apperror.New(apperror.PermissionDenied, nil)
	}
	idx, err := s.Idx(Product, actor.UserID)
	if err != nil {
		return v, err
	}
	var request int64
	if err = s.store.conn.QueryRowCtx(ctx, &request, "SELECT request_id FROM chain_sol_shortfall WHERE attempt_idx=?", attempt); err != nil {
		return v, supplementError(err)
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		u, e := s.users.CheckActorInSession(ctx, tx, actor)
		if e != nil {
			return e
		}
		q, h, e := lockShortfall(ctx, tx, request, attempt)
		if e != nil {
			return e
		}
		if h.WalletSignature != "" && (h.WalletSignature != sig || h.UserId.Int64 != actor.UserID) {
			return chainreceipt.ErrReceiveConflict
		}
		h.WalletSignature = sig
		if v, e = acceptedShortfall(h); e != nil {
			return e
		}
		if v.AccountIdx != idx {
			return apperror.New(apperror.PermissionDenied, nil)
		}
		if h.State != ShortfallReady {
			v.State, v.TxSignature, v.ChargedUSD = h.State, h.TxSignature.String, h.ChargedUsd.StringFixed(2)
			return nil
		}
		if e = validateShortfall(ctx, tx, q, h, v); e != nil {
			return e
		}
		if id, e := s.Decode(MerchantProfile, v.MerchantIdx); e != nil || id != q.BeneficiaryId {
			return chainreceipt.ErrReceiveMismatch
		}
		var merchant string
		if e = tx.QueryRowCtx(ctx, &merchant, "SELECT state FROM merchant_profile WHERE id=? FOR SHARE", q.BeneficiaryId); e != nil {
			return e
		}
		if merchant != Active {
			return apperror.New(apperror.PermissionDenied, nil)
		}
		policy, acceptedAt, e := transfer.ReadPolicy(ctx, sqlx.NewSqlConnFromSession(tx), u)
		if e != nil {
			return e
		}
		due, _, fee, e := v.amounts()
		if e != nil {
			return e
		}
		price, _ := decimal.NewFromString(v.SOLUSD)
		// Count only the new SOL principal against the daily budget. The
		// existing receipt is already on chain. Never round a subminimum
		// payment up to meet the policy minimum.
		principal := decimal.New(due, -9).Mul(price)
		if e = policy.CheckMerchantPayment(principal); e != nil {
			return e
		}
		var hold sql.NullInt64
		if fee.IsPositive() {
			id, e := s.accounts.Hold(ctx, tx, account.HoldRequest{BusinessType: account.BusinessSolShortfallFee, BusinessID: h.Id, UserID: actor.UserID, Amount: fee})
			if e != nil {
				return e
			}
			hold = sql.NullInt64{Int64: id, Valid: true}
		}
		_, e = tx.ExecCtx(ctx, "UPDATE chain_sol_shortfall SET state=?,user_id=?,wallet_signature=?,hold_id=?,limit_usd=?,accepted_at=? WHERE id=?", ShortfallAuthorized, actor.UserID, sig, hold, principal.RoundCeil(2).StringFixed(2), acceptedAt, h.Id)
		v.State = ShortfallAuthorized
		return e
	})
	return v, supplementError(err)
}
