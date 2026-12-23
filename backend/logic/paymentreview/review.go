// Package paymentreview tracks human follow-up on unmatched receipts and unresolved transactions.
package paymentreview

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	bm "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/mr-tron/base58"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	Payment     = "payment"
	Refund      = "refund"
	BasePayment = "base_payment"
	BaseRefund  = "base_refund"
	TONPayment  = "ton_payment"
	TONRefund   = "ton_refund"
)

var (
	ErrInvalid  = errors.New("invalid review assignment")
	ErrInactive = errors.New("signature has no overdue outstanding evidence review")
	ErrRevision = errors.New("assignment changed; read current owner and revision")
)

type Service struct {
	conn sqlx.SqlConn
	tx   *transaction.Runner
}

func New(conn sqlx.SqlConn, tx *transaction.Runner) *Service { return &Service{conn: conn, tx: tx} }

type Item struct {
	Kind              string    `db:"kind"`
	SourceID          int64     `db:"source_id"`
	Signature         string    `db:"signature"`
	OrderIdx          string    `db:"order_idx"`
	QuoteIdx          string    `db:"quote_idx"`
	IncomingSignature string    `db:"incoming_signature"`
	Instruction       int       `db:"instruction_index"`
	ReviewAfter       time.Time `db:"review_after"`
	CheckedSlot       int64     `db:"checked_slot"`
	LastValidHeight   int64     `db:"last_valid_height"`
	Revision          int64     `db:"revision"`
	Owner             string    `db:"owner"`
	MissingEvidence   string    `db:"missing_evidence"`
	DueAt             time.Time `db:"due_at"`
}

type Filter struct {
	Owner         string
	DueOnly       bool
	Limit, Offset int
}

// List derives presence from live source evidence, even before the first assignment.
func (s *Service) List(ctx context.Context, f Filter) ([]Item, error) {
	if f.Limit <= 0 || f.Limit > 200 || f.Offset < 0 {
		return nil, errors.New("page limit must be 1..200 and offset nonnegative")
	}
	query := `SELECT kind,source_id,signature,order_idx,quote_idx,incoming_signature,instruction_index,
 review_after,checked_slot,last_valid_height,revision,owner,missing_evidence,due_at FROM (` + combinedSolSQL + `) s WHERE TRUE`
	var args []any
	if f.Owner != "" {
		query += " AND s.owner=?"
		args = append(args, f.Owner)
	}
	if f.DueOnly {
		query += " AND s.due_at<=UTC_TIMESTAMP(3)"
	}
	query += " ORDER BY due_at,s.kind,s.source_id LIMIT ? OFFSET ?"
	var rows []Item
	err := s.conn.QueryRowsCtx(ctx, &rows, query, append(args, f.Limit, f.Offset)...)
	return rows, err
}

type Key struct {
	Kind      string
	SourceID  int64
	Signature string
}

func (k Key) valid() bool {
	if k.SourceID <= 0 || len(k.Signature) > 88 {
		return false
	}
	if _, ok := exceptionSources[k.Kind]; ok {
		// The exact identifier must match the locked source row, including case.
		return k.Signature != ""
	}
	switch k.Kind {
	case Payment, Refund:
		signature, err := base58.Decode(k.Signature)
		return err == nil && len(signature) == ed25519.SignatureSize
	case BasePayment, BaseRefund:
		if !strings.HasPrefix(k.Signature, "0x") {
			return false
		}
		k.Signature = k.Signature[2:]
	case TONPayment, TONRefund:
	default:
		return false
	}
	hash, err := hex.DecodeString(k.Signature)
	return err == nil && len(hash) == 32
}

type Assignment struct {
	Operator, Owner, MissingEvidence string
	NextCheck                        time.Time
}

func validText(s string, max int) bool {
	return s != "" && utf8.ValidString(s) && utf8.RuneCountInString(s) <= max
}

func (s *Service) Assign(ctx context.Context, k Key, expected int64, a Assignment) error {
	return s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		_, err := AssignInSession(ctx, tx, k, expected, a)
		return err
	})
}

// AssignInSession lets the admin API commit the handoff and audit together.
// An identical replay returns false so it does not duplicate the audit.
func AssignInSession(ctx context.Context, tx sqlx.Session, k Key, expected int64, a Assignment) (bool, error) {
	a.Operator = strings.TrimSpace(a.Operator)
	a.Owner = strings.TrimSpace(a.Owner)
	a.MissingEvidence = strings.TrimSpace(a.MissingEvidence)
	a.NextCheck = a.NextCheck.UTC().Truncate(time.Millisecond)
	if !k.valid() || expected < 0 || !validText(a.Operator, 96) || !validText(a.Owner, 96) || !validText(a.MissingEvidence, 512) || a.NextCheck.IsZero() || a.NextCheck.Year() > 9999 {
		return false, ErrInvalid
	}

	// Re-read the exact live execution under the same locks as proof writers.
	// A stale page can never move a handoff to a replacement signature.
	var locked struct {
		Signature string `db:"signature"`
	}
	var lock string
	if source, ok := exceptionSources[k.Kind]; ok {
		lock = source.lockSQL()
	} else {
		lock = sources[k.Kind].lockSQL()
	}
	err := tx.QueryRowCtx(ctx, &locked, lock, k.SourceID, k.Signature)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && locked.Signature != k.Signature) {
		return false, ErrInactive
	}
	if err != nil {
		return false, err
	}
	var last bm.MerchantSolEvidenceReview
	err = tx.QueryRowCtx(ctx, &last, `SELECT * FROM merchant_sol_evidence_review WHERE attempt_kind=? AND source_id=? AND signature=? ORDER BY revision DESC LIMIT 1 FOR UPDATE`, k.Kind, k.SourceID, k.Signature)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if last.Revision > 0 && last.Revision-1 == expected && last.OperatorName == a.Operator && last.OwnerName == a.Owner && last.MissingEvidence == a.MissingEvidence && last.NextCheckAt.Equal(a.NextCheck) {
		return false, nil
	}
	if last.Revision != expected {
		return false, ErrRevision
	}
	if !a.NextCheck.After(time.Now()) {
		return false, ErrInvalid
	}
	_, err = bm.NewMerchantSolEvidenceReviewModel(sqlx.NewSqlConnFromSession(tx)).Insert(ctx, &bm.MerchantSolEvidenceReview{
		AttemptKind: k.Kind, SourceId: k.SourceID, Signature: k.Signature, Revision: expected + 1,
		OwnerName: a.Owner, OperatorName: a.Operator, MissingEvidence: a.MissingEvidence, NextCheckAt: a.NextCheck,
	})
	return err == nil, err
}

func (s *Service) History(ctx context.Context, k Key) ([]bm.MerchantSolEvidenceReview, error) {
	if !k.valid() {
		return nil, errors.New("original attempt and signature required")
	}
	var notes []bm.MerchantSolEvidenceReview
	err := s.conn.QueryRowsCtx(ctx, &notes, `SELECT * FROM merchant_sol_evidence_review WHERE attempt_kind=? AND source_id=? AND signature=? ORDER BY revision`, k.Kind, k.SourceID, k.Signature)
	return notes, err
}
