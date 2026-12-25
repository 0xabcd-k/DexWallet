package deposit

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	accounts "github.com/0xabcd-k/DexWallet/backend/model/account"
	model "github.com/0xabcd-k/DexWallet/backend/model/deposit"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/mr-tron/base58"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// The ledger source uses the numeric order ID. The public bill displays the
// same order idx as the signed memo. Historical deposit/post entries are separate.
const ActionCreditSol account.Action = "credit_sol"
const ActionCreditUSDC account.Action = "credit_usdc"
const ActionCreditTestUSDT account.Action = "credit_test_usdt"

var ErrSolNotFinalized = errors.New("successful finalized SOL deposit required")

// SolCreditSource joins the immutable confirmation to the exact signed order.
// Both the exception desk and the keyless recovery tool use the same evidence.
const SolCreditColumns = `o.*,q.user_id payer_id,q.snapshot_json,q.confirmed_at,q.quote_expires_at`
const SolCreditFrom = ` FROM sol_deposit_order o JOIN deposit_quote_confirmation q ON q.quote_idx=o.quote_idx `

type SolCreditSource struct {
	model.SolDepositOrder
	PayerID        int64     `db:"payer_id"`
	Snapshot       string    `db:"snapshot_json"`
	ConfirmedAt    time.Time `db:"confirmed_at"`
	QuoteExpiresAt time.Time `db:"quote_expires_at"`
}

type SolCredit struct {
	order       model.SolDepositOrder
	quote       chainassets.DepositPreview
	beneficiary int64
	net         decimal.Decimal
}

func (c SolCredit) Beneficiary() int64                { return c.beneficiary }
func (c SolCredit) Quote() chainassets.DepositPreview { return c.quote }
func (c SolCredit) AmountUSD() string                 { return c.net.StringFixed(2) }

// The verifier recorded finality before either kind of USD posting. Bind its
// transaction ID to the exact message accepted during the original quote.
func (o SolCreditSource) checkFinalized(q chainassets.DepositPreview) error {
	if o.ExecutionState != SolFinalized || o.SponsorPolicy != devnetSponsorPolicy ||
		!o.AcceptedAt.Valid || !o.TxSignature.Valid || o.FinalizedSlot <= 0 {
		return ErrSolNotFinalized
	}
	if o.PayerID <= 0 || q.AssetID != o.AssetId || q.QuoteIdx != o.QuoteIdx || q.SolOrderIdx != o.OrderIdx || q.MessageSHA256 != o.MessageSha256 ||
		q.SolMessage != o.MessageBase64 || q.SolLastValidHeight != o.LastValidHeight || q.SolReviewAt != o.ReviewAfter.UnixMilli() ||
		q.ExpiresAt != o.QuoteExpiresAt.UnixMilli() || o.AcceptedAt.Time.Before(o.ConfirmedAt) || o.AcceptedAt.Time.UnixMilli() >= q.ExpiresAt {
		return errors.New("finalized order differs from confirmed SOL quote")
	}
	return VerifySolSponsor(q, o.TxSignature.String)
}

// VerifySolSponsor binds the durable transaction ID to the original quote.
func VerifySolSponsor(q chainassets.DepositPreview, signature string) error {
	pub, e1 := base58.Decode(q.FeePayer)
	sig, e2 := base58.Decode(signature)
	msg, e3 := base64.StdEncoding.DecodeString(q.SolMessage)
	if e1 != nil || e2 != nil || e3 != nil || len(pub) != ed25519.PublicKeySize || !ed25519.Verify(pub, msg, sig) {
		return errors.New("invalid finalized deposit sponsor signature")
	}
	return nil
}

// Verify binds the signed recipient idx to the account used for posting.
// Self deposits use the original payer and do not need an idx lookup.
func (o SolCreditSource) Verify(encodeUser func(int64) (string, error)) (SolCredit, error) {
	var q chainassets.DepositPreview
	if err := json.Unmarshal([]byte(o.Snapshot), &q); err != nil {
		return SolCredit{}, err
	}
	if q.MerchantOrderIdx != "" || q.CombinedBalanceUSD != "" {
		return SolCredit{}, errors.New("merchant payment is reserved for the merchant order")
	}
	if err := o.checkFinalized(q); err != nil {
		return SolCredit{}, err
	}
	net, err := q.FinalizedSolUSD(o.ActualLamportsFee, o.ActualFundingLamports, o.UserSignature)
	if err != nil {
		return SolCredit{}, err
	}
	if o.CreditVoucherId.Valid && (!o.CreditedUsd.Valid || !o.CreditedUsd.Decimal.Equal(net) || !o.CreditedAt.Valid) {
		return SolCredit{}, errors.New("credited USD differs from finalized SOL deposit")
	}
	beneficiary := o.PayerID
	if b := q.Beneficiary; b != nil {
		if encodeUser == nil {
			return SolCredit{}, errors.New("user idx lookup required for beneficiary deposit")
		}
		idx, err := encodeUser(b.UserID)
		if err != nil {
			return SolCredit{}, err
		}
		if idx != b.Idx {
			return SolCredit{}, chainreceipt.ErrReceiveMismatch
		}
		beneficiary = b.UserID
	}
	return SolCredit{o.SolDepositOrder, q, beneficiary, net}, nil
}

// Post requires the source row locked in session, including on replay.
func (c SolCredit) Post(ctx context.Context, session sqlx.Session, ledger *account.Service) (*model.SolDepositOrder, error) {
	order, q := &c.order, c.quote
	if order.CreditVoucherId.Valid {
		return order, nil
	}
	if order.Id <= 0 || !c.net.IsPositive() {
		return nil, ErrSolNotFinalized
	}
	if err := checkSolReceiptAvailable(ctx, session, order); err != nil {
		return nil, err
	}
	action := ActionCreditSol
	switch {
	case q.AssetID == chainassets.SolanaDevnetUSDC:
		action = ActionCreditUSDC
	case strings.HasPrefix(q.AssetID, chainassets.SolanaDevnetTestUSDTPrefix):
		action = ActionCreditTestUSDT
	}
	voucher, err := ledger.Post(ctx, session, account.Posting{
		Source:  account.Source{Type: account.BusinessDeposit, ID: order.Id, Action: action},
		Entries: []account.Entry{{System: account.SystemUSDClearing, Side: account.SideDebit, Amount: c.net}, account.Credit(c.beneficiary, accounts.KindUSD, c.net)},
	})
	if err != nil {
		return nil, err
	}
	if err = settleSolGas(ctx, session, ledger, order, q, "", ""); err != nil {
		return nil, err
	}
	rows := model.NewSolDepositOrderModel(sqlx.NewSqlConnFromSession(session))
	if err = rows.MarkCredited(ctx, order.Id, voucher, c.net); err != nil {
		return nil, err
	}
	return rows.FindOne(ctx, order.Id)
}

// CreditSol uses only the persisted verifier result and the accepted price.
func CreditSol(ctx context.Context, tx *transaction.Runner, ledger *account.Service, quoteIdx string, encodeUser func(int64) (string, error)) (*model.SolDepositOrder, error) {
	if !idxSyntax.MatchString(quoteIdx) {
		return nil, errors.New("invalid SOL quote idx")
	}
	var result *model.SolDepositOrder
	err := tx.TransactCtx(ctx, func(ctx context.Context, session sqlx.Session) error {
		var source SolCreditSource
		if err := session.QueryRowCtx(ctx, &source, "SELECT "+SolCreditColumns+SolCreditFrom+" WHERE o.quote_idx=? FOR UPDATE", quoteIdx); err != nil {
			return err
		}
		terms, err := source.Verify(encodeUser)
		if err != nil {
			return err
		}
		result, err = terms.Post(ctx, session, ledger)
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// SolReceiptAssigned is evaluated against the original deposit order o.
// Legacy listener assignments and independently reserved refunds exclude credit.
const SolReceiptAssigned = `EXISTS(SELECT 1 FROM chain_observed_transaction t
 JOIN chain_transfer_event e ON e.transaction_id=t.id
 WHERE t.network='` + chainassets.SolanaDevnet + `' AND t.signature=o.tx_signature AND e.event_kind='` + chainreceipt.SolanaInstruction + `' AND (
 EXISTS(SELECT 1 FROM chain_receive_request r WHERE r.matched_event_id=e.id) OR
 EXISTS(SELECT 1 FROM chain_receipt_surplus z WHERE z.event_id=e.id AND z.refund_request_id IS NOT NULL) OR
 EXISTS(SELECT 1 FROM chain_receipt_supplement s WHERE s.second_event_id=e.id AND s.confirmed_at IS NOT NULL)))`

func checkSolReceiptAvailable(ctx context.Context, session sqlx.Session, order *model.SolDepositOrder) error {
	var assigned bool
	err := session.QueryRowCtx(ctx, &assigned, "SELECT "+SolReceiptAssigned+" FROM sol_deposit_order o WHERE o.id=?", order.Id)
	if err != nil {
		return err
	}
	if assigned {
		return fmt.Errorf("SOL deposit %s: %w", order.OrderIdx, chainreceipt.ErrReceiveConflict)
	}
	return nil
}
