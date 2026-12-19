// Package event appends durable business facts to the caller's SQL transaction.
package event

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type Kind string

const TransferCompleted Kind = "transfer.completed"
const TransferVersion int64 = 1

const MerchantTONPaid Kind = "merchant.ton_paid"
const MerchantTONPaidVersion int64 = 1

const MerchantBasePaid Kind = "merchant.base_paid"
const MerchantBasePaidVersion int64 = 1

const MerchantSolPaid Kind = "merchant.sol_paid"
const MerchantSolPaidVersion int64 = 1

const MerchantTONRefunded Kind = "merchant.ton_refunded"
const MerchantBaseRefunded Kind = "merchant.base_refunded"
const MerchantSolRefunded Kind = "merchant.sol_refunded"
const MerchantBalanceRefunded Kind = "merchant.balance_refunded"
const MerchantRefundedVersion int64 = 2

const MerchantBalancePaid Kind = "merchant.balance_paid"
const MerchantBalancePaidVersion int64 = 1

// Integer identities are internal; the MQ envelope carries the event's public idx.
type MerchantPayment struct {
	MerchantID int64  `json:"merchantId,string"`
	PayerID    int64  `json:"payerId,string"`
	VoucherID  int64  `json:"voucherId,string"`
	AmountUSD  string `json:"amountUsd"`
}

type Transfer struct {
	SenderID    int64  `json:"senderId,string"`
	RecipientID int64  `json:"recipientId,string"`
	VoucherID   int64  `json:"voucherId,string"`
	Amount      string `json:"amount"`
	Unit        string `json:"unit"`
}

// Append never commits and never publishes. Duplicate sources are errors: callers
// must recover the original business order rather than commit unrelated writes.
func Append(ctx context.Context, session sqlx.Session, kind Kind, businessID, version int64, payload any) error {
	if err := transaction.RequireSession(ctx, session); err != nil {
		return err
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("event payload: %w", err)
	}
	_, err = session.ExecCtx(ctx, "INSERT INTO event_outbox(kind,business_id,version,payload,last_error,retry_reason) VALUES(?,?,?,?,?,?)", string(kind), businessID, version, string(data), "", "")
	return err
}

// AppendMerchantPaid snapshots the merchant's opt-in in the payment transaction.
// HTTP delivery is independent of MQ publication and never holds payment locks.
func AppendMerchantPaid(ctx context.Context, session sqlx.Session, kind Kind, orderID, version int64, payment MerchantPayment) error {
	if err := Append(ctx, session, kind, orderID, version, payment); err != nil {
		return err
	}
	_, err := session.ExecCtx(ctx, `INSERT INTO merchant_delivery(merchant_id,order_id,order_no,amount_usd,endpoint_version,due_at)
   SELECT w.merchant_id,o.id,o.order_no,o.amount_usd,w.version,UTC_TIMESTAMP(6)
   FROM merchant_webhook w JOIN merchant_order o ON o.merchant_id=w.merchant_id
   WHERE w.merchant_id=? AND w.endpoint<>'' AND o.id=?`, payment.MerchantID, orderID)
	return err
}

// The refund is a new business fact on the same order. Its notification can
// arrive before a delayed payment callback, so the order version is explicit.
func AppendMerchantRefund(ctx context.Context, session sqlx.Session, orderID, refundID int64, payment MerchantPayment) error {
	if err := Append(ctx, session, MerchantBalanceRefunded, orderID, MerchantRefundedVersion, struct {
		MerchantPayment
		RefundID int64 `json:"refundId,string"`
	}{payment, refundID}); err != nil {
		return err
	}
	_, err := session.ExecCtx(ctx, `INSERT INTO merchant_delivery(merchant_id,order_id,order_no,amount_usd,endpoint_version,due_at,event_version,refund_id)
   SELECT w.merchant_id,o.id,o.order_no,o.amount_usd,w.version,UTC_TIMESTAMP(6),?,?
   FROM merchant_webhook w JOIN merchant_order o ON o.merchant_id=w.merchant_id
   WHERE w.merchant_id=? AND w.endpoint<>'' AND o.id=?`, MerchantRefundedVersion, refundID, payment.MerchantID, orderID)
	return err
}

// The webhook carries the original order value. Merchant FX cost and Gas are
// separate settlement facts, never the amount of the customer's purchase.
type SolanaRefund struct {
	MerchantPayment
	BalanceUSD        string `json:"balanceUsd,omitempty"`
	RefundID          int64  `json:"refundId,string"`
	Signature         string `json:"signature"`
	PrincipalSOL      string `json:"principalSol,omitempty"`
	PrincipalUSDC     string `json:"principalUsdc,omitempty"`
	PrincipalTestUSDT string `json:"principalTestUsdt,omitempty"`
	TestUSDTAssetID   string `json:"testUsdtAssetId,omitempty"`
	DebitUSD          string `json:"debitUsd"`
	FeeUSD            string `json:"feeUsd"`
	FundingUSD        string `json:"fundingUsd,omitempty"`
}

func AppendMerchantSolRefund(ctx context.Context, session sqlx.Session, orderID int64, payment SolanaRefund) error {
	if err := Append(ctx, session, MerchantSolRefunded, orderID, MerchantRefundedVersion, payment); err != nil {
		return err
	}
	_, err := session.ExecCtx(ctx, `INSERT INTO merchant_delivery(merchant_id,order_id,order_no,amount_usd,endpoint_version,due_at,event_version,sol_refund_id)
   SELECT w.merchant_id,o.id,o.order_no,o.amount_usd,w.version,UTC_TIMESTAMP(6),?,?
   FROM merchant_webhook w JOIN merchant_order o ON o.merchant_id=w.merchant_id
   WHERE w.merchant_id=? AND w.endpoint<>'' AND o.id=?`, MerchantRefundedVersion, payment.RefundID, payment.MerchantID, orderID)
	return err
}

type BaseRefund struct {
	MerchantPayment
	BalanceUSD    string `json:"balanceUsd,omitempty"`
	RefundID      int64  `json:"refundId,string"`
	Hash          string `json:"hash"`
	PrincipalETH  string `json:"principalEth,omitempty"`
	PrincipalUSDC string `json:"principalUsdc,omitempty"`
	DebitUSD      string `json:"debitUsd"`
	FeeUSD        string `json:"feeUsd"`
}

func AppendMerchantBaseRefund(ctx context.Context, session sqlx.Session, orderID int64, payment BaseRefund) error {
	if err := Append(ctx, session, MerchantBaseRefunded, orderID, MerchantRefundedVersion, payment); err != nil {
		return err
	}
	_, err := session.ExecCtx(ctx, `INSERT INTO merchant_delivery(merchant_id,order_id,order_no,amount_usd,endpoint_version,due_at,event_version,base_refund_id)
   SELECT w.merchant_id,o.id,o.order_no,o.amount_usd,w.version,UTC_TIMESTAMP(6),?,?
   FROM merchant_webhook w JOIN merchant_order o ON o.merchant_id=w.merchant_id
   WHERE w.merchant_id=? AND w.endpoint<>'' AND o.id=?`, MerchantRefundedVersion, payment.RefundID, payment.MerchantID, orderID)
	return err
}

type TONRefund struct {
	BalanceUSD string `json:"balanceUsd,omitempty"`
	MerchantPayment
	RefundID      int64  `json:"refundId,string"`
	Hash          string `json:"hash"`
	PrincipalTON  string `json:"principalTon,omitempty"`
	PrincipalUSDT string `json:"principalUsdt,omitempty"`
	FundingTON    string `json:"fundingTon,omitempty"`
	DebitUSD      string `json:"debitUsd"`
	FeeUSD        string `json:"feeUsd"`
}

func AppendMerchantTONRefund(ctx context.Context, session sqlx.Session, orderID int64, payment TONRefund) error {
	if err := Append(ctx, session, MerchantTONRefunded, orderID, MerchantRefundedVersion, payment); err != nil {
		return err
	}
	_, err := session.ExecCtx(ctx, `INSERT INTO merchant_delivery(merchant_id,order_id,order_no,amount_usd,endpoint_version,due_at,event_version,ton_refund_id)
   SELECT w.merchant_id,o.id,o.order_no,o.amount_usd,w.version,UTC_TIMESTAMP(6),?,?
   FROM merchant_webhook w JOIN merchant_order o ON o.merchant_id=w.merchant_id
   WHERE w.merchant_id=? AND w.endpoint<>'' AND o.id=?`, MerchantRefundedVersion, payment.RefundID, payment.MerchantID, orderID)
	return err
}
