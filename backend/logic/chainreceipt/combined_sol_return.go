package chainreceipt

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/solanaspl"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	bm "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const combinedReturnVersion = 88
const combinedTokenReturnVersion = 91

func combinedReturnAsset(asset string) bool {
	_, token := chainassets.SolanaTokenMint(asset)
	return asset == chainassets.SolanaDevnetSOL || token
}

var merchantPaymentReference = regexp.MustCompile(`^dexwallet:merchant:([0-9]{17}):([0-9a-f]{32})$`)

type solReturnEvidence struct {
	BlockTime int64
	Meta      struct {
		PreBalances, PostBalances           []uint64
		PreTokenBalances, PostTokenBalances []tokenBalance
	}
	Transaction struct {
		Message struct {
			Instructions []instruction
			AccountKeys  []account
		}
	}
}

func combinedMemo(raw []byte) (solReturnEvidence, []string, error) {
	var e solReturnEvidence
	var stored chainassets.SolanaEvidence
	if err := json.Unmarshal(raw, &stored); err != nil {
		return e, nil, err
	}
	if len(stored.Transaction) == 0 {
		return e, nil, nil
	}
	return returnMemoFromTransaction(stored.Transaction)
}
func returnMemoFromTransaction(raw json.RawMessage) (solReturnEvidence, []string, error) {
	var e solReturnEvidence
	if err := json.Unmarshal(raw, &e); err != nil {
		return e, nil, err
	}
	var reference []string
	for _, ix := range e.Transaction.Message.Instructions {
		if ix.ProgramID != solanaspl.MemoProgram {
			continue
		}
		var text string
		if json.Unmarshal(ix.Parsed, &text) != nil {
			continue
		}
		m := merchantPaymentReference.FindStringSubmatch(text)
		if m != nil {
			if reference != nil {
				return e, nil, ErrReceiveMismatch
			}
			reference = m
		}
	}
	return e, reference, nil
}

type combinedReturnOrigin struct {
	TerminalSlot int64          `db:"terminal_slot"`
	ID           int64          `db:"id"`
	State        string         `db:"state"`
	Snapshot     string         `db:"snapshot_json"`
	HoldState    sql.NullString `db:"hold_status"`
	Released     sql.NullTime   `db:"resolved_at"`
}

func combinedOrigin(ctx context.Context, conn sqlx.SqlConn, ref []string, recipient string, lock bool) (*combinedReturnOrigin, chainassets.DepositPreview, error) {
	var o combinedReturnOrigin
	var q chainassets.DepositPreview
	var version int
	if err := conn.QueryRowCtx(ctx, &version, "SELECT version FROM schema_migrations_business WHERE dirty=0"); err != nil {
		return nil, q, err
	}
	if version < combinedReturnVersion {
		return nil, q, nil
	}
	query := `SELECT c.id,c.state,c.snapshot_json,h.status AS hold_status,h.resolved_at,
 GREATEST(COALESCE(d.finalized_slot,0),COALESCE(CAST(JSON_UNQUOTE(JSON_EXTRACT(c.expiry_scan_json,'$.CheckedSlot')) AS SIGNED),0)) AS terminal_slot
 FROM merchant_combined_sol_quote c LEFT JOIN account_hold h ON h.id=c.principal_hold_id
 LEFT JOIN sol_deposit_order d ON d.quote_idx=c.quote_idx WHERE c.quote_idx=?`
	if lock {
		query += " FOR UPDATE"
	}
	err := conn.QueryRowCtx(ctx, &o, query, ref[2])
	if errors.Is(err, sql.ErrNoRows) {
		return nil, q, nil
	}
	if err != nil {
		return nil, q, err
	}
	if err = json.Unmarshal([]byte(o.Snapshot), &q); err != nil {
		return nil, q, err
	}
	if q.MerchantOrderIdx != ref[1] || q.QuoteIdx != ref[2] || q.Recipient != recipient || !combinedReturnAsset(q.AssetID) || (q.AssetID != chainassets.SolanaDevnetSOL && version < combinedTokenReturnVersion) {
		return nil, q, nil
	}
	return &o, q, nil
}

// The stored event already passed transferChecked verification. Confirm that
// the original owner authorized it and both token balances moved by that amount.
func (e solReturnEvidence) verifiedTokenMovement(ev Event, create bool) bool {
	ixs := e.Transaction.Message.Instructions
	if ev.Instruction < 0 || ev.Instruction >= len(ixs) {
		return false
	}
	t, err := solanaspl.New(ev.SourceOwner, ev.RecipientOwner, ev.Mint, ev.Atoms, create)
	if err != nil || ev.SourceAccount != t.SourceATA || ev.RecipientAccount != t.DestinationATA ||
		(create && !validPayoutATACreation(t, ixs[0])) {
		return false
	}
	var transfer parsedTransfer
	if json.Unmarshal(ixs[ev.Instruction].Parsed, &transfer) != nil || transfer.Info.Authority != t.Sender {
		return false
	}
	source, dest := -1, -1
	for i, k := range e.Transaction.Message.AccountKeys {
		switch k.Pubkey {
		case t.SourceATA:
			source = i
		case t.DestinationATA:
			dest = i
		}
	}
	return source >= 0 && dest >= 0 && t.CheckTokenDeltas(source, dest, e.Meta.PreTokenBalances, e.Meta.PostTokenBalances) == nil
}

// The incoming event has already passed the independent finalized receipt verifier.
// Only a separate transfer whose full net value reached the collector is actionable.
func (e solReturnEvidence) verifiedAmount(r Receipt) bool {
	if mint, token := chainassets.SolanaTokenMint(r.Event.AssetID); token {
		ixs := e.Transaction.Message.Instructions
		create := len(ixs) == 3
		if (!create && len(ixs) != 2) || r.Event.Instruction >= len(ixs) || r.Event.Mint != mint {
			return false
		}
		return e.verifiedTokenMovement(r.Event, create)
	}
	return len(e.Transaction.Message.Instructions) == 2 && e.nativeCredit(r.Event)
}

func (e solReturnEvidence) nativeCredit(ev Event) bool {
	keys := e.Transaction.Message.AccountKeys
	pre, post := e.Meta.PreBalances, e.Meta.PostBalances
	if len(pre) != len(keys) || len(post) != len(keys) {
		return false
	}
	n, err := strconv.ParseUint(ev.Atoms, 10, 64)
	if err != nil {
		return false
	}
	for i, k := range keys {
		if k.Pubkey == ev.RecipientOwner {
			return post[i] >= pre[i] && post[i]-pre[i] == n
		}
	}
	return false
}
func registerCombinedReturn(ctx context.Context, conn sqlx.SqlConn, r Receipt, raw []byte, reused bool) error {
	if !combinedReturnAsset(r.Event.AssetID) || r.Event.Kind != SolanaInstruction {
		return nil
	}
	evidence, ref, err := combinedMemo(raw)
	if errors.Is(err, ErrReceiveMismatch) {
		// Ambiguous memos remain unassigned.
		return nil
	}
	if err != nil || ref == nil {
		return err
	}
	origin, q, err := combinedOrigin(ctx, conn, ref, r.Event.RecipientOwner, true)
	if err != nil || origin == nil || q.AssetID != r.Event.AssetID {
		return err
	}
	if (origin.State != bm.CombinedSolFailed && origin.State != "released") || origin.HoldState.String != am.HoldReleased || !origin.Released.Valid {
		return nil
	}
	var reserved bool
	if err = conn.QueryRowCtx(ctx, &reserved, "SELECT EXISTS(SELECT 1 FROM sol_deposit_order WHERE tx_signature=?) OR EXISTS(SELECT 1 FROM solana_payout WHERE signature=?)", r.Transaction.Signature, r.Transaction.Signature); err != nil || reserved {
		return err
	}
	if reused {
		// The receipt fingerprint predates refunds and omits block time and native
		// balance deltas. A replay cannot replace these original financial facts.
		var original string
		if err = conn.QueryRowCtx(ctx, &original, "SELECT evidence_json FROM chain_observed_transaction WHERE network=? AND signature=?", r.Transaction.Network, r.Transaction.Signature); err != nil {
			return err
		}
		stored, originalRef, e := combinedMemo([]byte(original))
		if e != nil {
			return e
		}
		if originalRef == nil || originalRef[0] != ref[0] || stored.BlockTime != evidence.BlockTime || stored.verifiedAmount(r) != evidence.verifiedAmount(r) {
			return ErrConflict
		}
	}
	eligibility := bm.CombinedReturnVerified
	switch {
	case r.Transaction.Slot <= origin.TerminalSlot || evidence.BlockTime <= 0 || !time.Unix(evidence.BlockTime, 0).After(origin.Released.Time):
		eligibility = bm.CombinedReturnTimingReview
	case r.Event.SourceOwner != q.WalletAddress || r.Event.SourceOwner == q.FeePayer || r.Event.SourceOwner == q.Recipient:
		eligibility = bm.CombinedReturnSourceReview
	case !evidence.verifiedAmount(r):
		eligibility = bm.CombinedReturnTransferReview
	}
	_, err = conn.ExecCtx(ctx, `INSERT INTO merchant_combined_sol_return(event_id,attempt_id,eligibility)
 SELECT e.id,?,IF(EXISTS(SELECT 1 FROM chain_receive_request WHERE matched_event_id=e.id),'ownership_review',?)
 FROM chain_transfer_event e JOIN chain_observed_transaction t ON t.id=e.transaction_id
 WHERE t.network=? AND t.signature=? AND e.event_kind=? AND e.instruction_index=?
 ON DUPLICATE KEY UPDATE id=merchant_combined_sol_return.id`, origin.ID, eligibility, r.Transaction.Network, r.Transaction.Signature, r.Event.Kind, r.Event.Instruction)
	return err
}

func supportsCombinedReturns(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (bool, error) {
	var version int
	err := db.QueryRowContext(ctx, "SELECT version FROM schema_migrations_business WHERE dirty=0").Scan(&version)
	return version >= combinedReturnVersion, err
}

// The ordinary listener tracks issued single-use addresses. Combined payments
// use a shared collector: queue it once per signature, irrespective of order count.
func queueCombinedCollectors(ctx context.Context, tx *sql.Tx, owners map[string]map[string]bool, slot, blockTime int64) error {
	var args []any
	for owner := range owners {
		args = append(args, owner)
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(args)), ",")
	rows, err := tx.QueryContext(ctx, "SELECT owner FROM merchant_combined_sol_collector WHERE owner IN ("+placeholders+")", args...)
	if err != nil {
		return err
	}
	var collectors []string
	for rows.Next() {
		var collector string
		if err = rows.Scan(&collector); err != nil {
			rows.Close()
			return err
		}
		collectors = append(collectors, collector)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err = rows.Close(); err != nil {
		return err
	}
	for _, collector := range collectors {
		for signature := range owners[collector] {
			if _, err = tx.ExecContext(ctx, "INSERT INTO solana_receive_candidate(combined_collector,signature,slot,block_time) VALUES(?,?,?,?)", collector, signature, slot, blockTime); err != nil {
				return err
			}
		}
	}
	return nil
}
