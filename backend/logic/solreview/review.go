// Package solreview tracks human follow-up on overdue signed Devnet combined payments and returns.
package solreview

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	"github.com/0xabcd-k/DexWallet/backend/logic/solreturn"
	bm "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/mr-tron/base58"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	Payment = "payment"
	Refund  = "refund"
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

// Reuse the interval between the original quote deadline and human review deadline.
// Each signed replacement receives a fresh window anchored to its own creation.
const refundDeadline = `TIMESTAMPADD(MICROSECOND,1000*(
 CAST(JSON_UNQUOTE(JSON_EXTRACT(q.snapshot_json,'$.SolReviewAt')) AS SIGNED)-
 CAST(JSON_UNQUOTE(JSON_EXTRACT(q.snapshot_json,'$.ExpiresAt')) AS SIGNED)),p.created_at)`

const paymentSources = `SELECT '` + Payment + `' AS kind,o.id AS source_id,q.order_id,0 AS event_id,o.tx_signature AS signature,
 JSON_UNQUOTE(JSON_EXTRACT(q.snapshot_json,'$.MerchantOrderIdx')) AS order_idx,q.quote_idx,
 '' AS incoming_signature,0 AS instruction_index,o.review_after,o.last_valid_height,
 COALESCE(JSON_EXTRACT(q.expiry_scan_json,'$.CheckedSlot'),0) AS checked_slot` + outstandingPayments

const outstandingPayments = ` FROM merchant_combined_sol_quote q JOIN sol_deposit_order o ON o.quote_idx=q.quote_idx
 WHERE q.state='` + bm.CombinedSolAccepted + `' AND o.tx_signature IS NOT NULL
 AND o.execution_state IN ('` + deposit.SolSigned + `','` + deposit.SolSubmitted + `','` + deposit.SolReview + `')
 AND o.review_after<=UTC_TIMESTAMP(3)`

const refundSources = `SELECT '` + Refund + `' AS kind,p.id AS source_id,q.order_id,e.id AS event_id,p.signature,
 JSON_UNQUOTE(JSON_EXTRACT(q.snapshot_json,'$.MerchantOrderIdx')) AS order_idx,q.quote_idx,
 t.signature AS incoming_signature,e.instruction_index,` + refundDeadline + ` AS review_after,p.last_valid_height,
 COALESCE(JSON_EXTRACT(a.scan_json,'$.CheckedSlot'),0) AS checked_slot` + outstandingRefunds

const outstandingRefunds = ` FROM merchant_combined_sol_return r JOIN merchant_sol_return_attempt a ON a.payout_id=r.payout_id AND a.return_id=r.id
 JOIN solana_payout p ON p.id=a.payout_id JOIN merchant_combined_sol_quote q ON q.id=r.attempt_id
 JOIN chain_transfer_event e ON e.id=r.event_id JOIN chain_observed_transaction t ON t.id=e.transaction_id
 WHERE r.returned_at IS NULL AND a.outcome='` + solreturn.Pending + `' AND ` + refundDeadline + `<=UTC_TIMESTAMP(3)`

// ActiveSQL shares the live signature and review window with the admin workbench.
const ActiveSQL = `SELECT s.*,COALESCE(h.revision,0) AS revision,COALESCE(h.owner_name,'') AS owner,
 COALESCE(h.missing_evidence,'') AS missing_evidence,COALESCE(h.next_check_at,s.review_after) AS due_at
 FROM (` + paymentSources + ` UNION ALL ` + refundSources + `) s
 LEFT JOIN merchant_sol_evidence_review h ON h.id=(SELECT n.id FROM merchant_sol_evidence_review n
 WHERE n.attempt_kind=s.kind AND n.source_id=s.source_id ORDER BY n.revision DESC LIMIT 1)`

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
 review_after,checked_slot,last_valid_height,revision,owner,missing_evidence,due_at FROM (` + ActiveSQL + `) s WHERE TRUE`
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
	if (k.Kind != Payment && k.Kind != Refund) || k.SourceID <= 0 || len(k.Signature) > 88 {
		return false
	}
	signature, err := base58.Decode(k.Signature)
	return err == nil && len(signature) == ed25519.SignatureSize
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

	// Lock the same business row as the proof writer, before reading a snapshot of
	// the current signature, evidence and latest handoff. No chain calls under lock.
	lock := "SELECT id FROM sol_deposit_order WHERE id=? FOR UPDATE"
	check := "SELECT 1" + outstandingPayments + " AND o.id=? AND o.tx_signature=?"
	if k.Kind == Refund {
		lock = "SELECT id FROM merchant_combined_sol_return WHERE payout_id=? FOR UPDATE"
		check = "SELECT 1" + outstandingRefunds + " AND p.id=? AND p.signature=?"
	}
	var id int64
	err := tx.QueryRowCtx(ctx, &id, lock, k.SourceID)
	if err == nil {
		err = tx.QueryRowCtx(ctx, &id, check, k.SourceID, k.Signature)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrInactive
	}
	if err != nil {
		return false, err
	}
	var last bm.MerchantSolEvidenceReview
	err = tx.QueryRowCtx(ctx, &last, `SELECT * FROM merchant_sol_evidence_review WHERE attempt_kind=? AND source_id=? ORDER BY revision DESC LIMIT 1`, k.Kind, k.SourceID)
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
