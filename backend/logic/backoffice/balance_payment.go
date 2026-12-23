package backoffice

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/event"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	"github.com/0xabcd-k/DexWallet/backend/logic/transfer"
	userlogic "github.com/0xabcd-k/DexWallet/backend/logic/user"
	accountmodel "github.com/0xabcd-k/DexWallet/backend/model/account"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	dm "github.com/0xabcd-k/DexWallet/backend/model/deposit"
	usermodel "github.com/0xabcd-k/DexWallet/backend/model/user"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const PaymentRealm Realm = "merchant_payment"
const OrderPaid = model.OrderPaid

type CheckoutStatus struct {
	ReturnURL                                                                      string
	TONReservedQuoteIdx, TONUSDTReservedQuoteIdx, TONBalanceUSD                    string
	TONChangeUSDT, TONChangeFundingNano, TONChangeNetworkNano                      string
	TONFailureCap, TONFailureCharged, TONFailureOutcome                            string
	TONState, TONHash, TONChange, TONChangeReceive, TONChangeCharged, TONChangeNet string
	TONChangeFailureState                                                          string
	SolFailureFeeCapUSD, SolFailureFeeOutcome, SolFailureFeeChargedUSD             string
	Base                                                                           MerchantBaseStatus
	ActiveMerchant                                                                 bool
	SolAttemptStatus, SolTxSignature, SolNetworkFee                                string
	SolTokenAssetID, SolPaidToken, SolChargedFeeToken                              string
	Available                                                                      bool
	PaymentIdx                                                                     string
	PaidAt                                                                         int64
}

func (s *Service) CheckoutStatus(ctx context.Context, row model.MerchantOrder, actor userlogic.Actor) (CheckoutStatus, error) {
	result, err := s.paymentStatus(ctx, row, actor)
	if err == nil && row.State == OrderPaid && result.PaymentIdx != "" {
		result.ReturnURL, err = s.checkoutReturnURL(ctx, row)
	}
	return result, err
}

func (s *Service) paymentStatus(ctx context.Context, row model.MerchantOrder, actor userlogic.Actor) (CheckoutStatus, error) {
	var result CheckoutStatus
	if row.CombinedTonId.Valid {
		var terms struct {
			AssetID string          `db:"asset_id"`
			Balance decimal.Decimal `db:"combined_balance_usd"`
			Active  sql.NullInt64   `db:"active_slot"`
		}
		err := s.store.conn.QueryRowCtx(ctx, &terms, "SELECT combined_balance_usd,active_slot,COALESCE(JSON_UNQUOTE(JSON_EXTRACT(snapshot_json,'$.AssetID')), '') AS asset_id FROM merchant_ton_fee_quote WHERE id=? AND payer_id=? AND order_id=? AND quote_idx=?", row.CombinedTonId.Int64, actor.UserID, row.Id, row.TonQuoteIdx.String)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return result, err
		}
		if err == nil {
			result.TONBalanceUSD = terms.Balance.StringFixed(2)
			if terms.Active.Valid {
				switch terms.AssetID {
				case "", chainassets.TONTestnetNative:
					result.TONReservedQuoteIdx = row.TonQuoteIdx.String
				case chainassets.TONDepositTestUSDT:
					result.TONUSDTReservedQuoteIdx = row.TonQuoteIdx.String
				}
			}
		}
	}
	if row.TonQuoteIdx.Valid {
		var record struct {
			Cap         string       `db:"cap"`
			Failure     string       `db:"failure"`
			Outcome     string       `db:"outcome"`
			State       string       `db:"state"`
			Hash        string       `db:"hash"`
			NetworkFee  string       `db:"network_fee"`
			Funding     string       `db:"funding"`
			DueUSDT     string       `db:"due_usdt"`
			Due         string       `db:"due"`
			Returned    string       `db:"returned"`
			Charged     string       `db:"charged"`
			Net         string       `db:"net"`
			ChangeState string       `db:"change_state"`
			Paid        sql.NullTime `db:"paid"`
		}
		err := s.store.conn.QueryRowCtx(ctx, &record, `SELECT COALESCE(CAST(o.failure_fee_cap_usd AS CHAR),'') AS cap,COALESCE(CAST(o.failure_fee_charged_usd AS CHAR),'') AS failure,o.failure_fee_outcome AS outcome,
        o.state,COALESCE(o.dispatch_hash,'') AS hash, COALESCE(CAST(q.change_due_nano AS CHAR),'') AS due,COALESCE(CAST(q.change_due_usdt AS CHAR),'') AS due_usdt,IF(c.sent_jetton_atoms IS NULL,'',COALESCE(CAST(c.fee_nano AS CHAR),'')) AS network_fee,COALESCE(CAST(c.funding_nano AS CHAR),'') AS funding,o.failure_fee_settled_at AS paid,
        COALESCE(c.failure_state,'') AS change_state,COALESCE(c.receive_hash,'') AS returned,COALESCE(CAST(c.charged_usd AS CHAR),'') AS charged,COALESCE(CAST(c.recipient_gain_nano AS CHAR),'') AS net
        FROM merchant_ton_fee_quote q JOIN ton_deposit_order o USING(quote_idx) LEFT JOIN merchant_ton_change c USING(quote_idx) WHERE q.order_id=? AND q.quote_idx=? AND q.payer_id=?`, row.Id, row.TonQuoteIdx.String, actor.UserID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return result, err
		}
		if err == nil {
			result.TONState, result.TONHash, result.TONChange = record.State, record.Hash, record.Due
			result.TONChangeUSDT, result.TONChangeFundingNano, result.TONChangeNetworkNano = record.DueUSDT, record.Funding, record.NetworkFee
			result.TONChangeFailureState = record.ChangeState
			result.TONChangeReceive, result.TONChangeCharged, result.TONChangeNet = record.Returned, record.Charged, record.Net
			result.TONFailureCap, result.TONFailureCharged, result.TONFailureOutcome = record.Cap, record.Failure, record.Outcome
			if row.State == OrderPaid {
				result.PaymentIdx, err = s.Idx(PaymentRealm, row.Id)
				result.PaidAt = record.Paid.Time.UnixMilli()
				return result, err
			}
		}
		if row.State == OrderPaid {
			return result, nil
		}
	}
	if row.BaseQuoteIdx.Valid {
		var err error
		result.Base, err = s.basePaymentStatus(ctx, row.BaseQuoteIdx.String, actor.UserID)
		if err != nil {
			return result, err
		}
		if row.State == OrderPaid && result.Base.State != "" {
			result.PaymentIdx, err = s.Idx(PaymentRealm, row.Id)
			result.PaidAt = result.Base.SettledAt.Time.UnixMilli()
			return result, err
		}
	}
	if row.SolQuoteIdx.Valid && row.SolPayerId.Int64 == actor.UserID {
		attempt, err := dm.NewSolDepositOrderModel(s.store.conn).FindOneByQuoteIdx(ctx, row.SolQuoteIdx.String)
		if err != nil {
			return result, err
		}
		if attempt.FailureFeeCapUsd.Valid {
			result.SolFailureFeeCapUSD = attempt.FailureFeeCapUsd.Decimal.StringFixed(2)
		}
		result.SolFailureFeeOutcome = attempt.FailureFeeOutcome
		if attempt.FailureFeeChargedUsd.Valid {
			result.SolFailureFeeChargedUSD = attempt.FailureFeeChargedUsd.Decimal.StringFixed(2)
		}
		result.SolAttemptStatus = attempt.ExecutionState
		result.SolTxSignature = attempt.TxSignature.String
		if attempt.ExecutionState == deposit.SolFailed || attempt.ExecutionState == deposit.SolFinalized {
			result.SolNetworkFee = decimal.New(attempt.ActualLamportsFee, -9).String()
		}
		if row.State == OrderPaid {
			if _, token := chainassets.SolanaTokenMint(attempt.AssetId); token {
				rec, err := dm.NewDepositQuoteConfirmationModel(s.store.conn).FindOne(ctx, attempt.QuoteIdx)
				if err != nil {
					return result, err
				}
				var q chainassets.DepositPreview
				if err := json.Unmarshal([]byte(rec.SnapshotJson), &q); err != nil {
					return result, err
				}
				payment, err := q.MerchantSolPayment()
				if err != nil {
					return result, err
				}
				result.SolTokenAssetID, result.SolPaidToken, result.SolChargedFeeToken = attempt.AssetId, q.PayQuantity, payment.FeeQuantity.String()
			}
			result.PaymentIdx, err = s.Idx(PaymentRealm, row.Id)
			result.PaidAt = attempt.CreditedAt.Time.UnixMilli()
			return result, err
		}
	}
	if row.State == OrderPaid && !row.SolQuoteIdx.Valid && !row.BaseQuoteIdx.Valid {
		p, err := model.NewMerchantBalancePaymentModel(s.store.conn).FindOne(ctx, row.Id)
		if err != nil {
			return result, err
		}
		if p.PayerId == actor.UserID {
			result.PaymentIdx, err = s.Idx(PaymentRealm, p.Id)
			result.PaidAt = p.CreatedAt.UnixMilli()
		}
		return result, err
	}
	if s.localPaymentsEnabled && row.State == OrderOpen {
		active, err := s.merchantAcceptsPayments(ctx, row.MerchantId)
		result.ActiveMerchant = active
		result.Available = active && slices.Contains(strings.Split(row.Methods, ","), OrderBalance)
		return result, err
	}
	return result, nil
}

func (s *Service) merchantAcceptsPayments(ctx context.Context, id int64) (bool, error) {
	var active bool
	err := s.store.conn.QueryRowCtx(ctx, &active, `SELECT EXISTS(SELECT 1 FROM merchant_profile p JOIN merchant_enterprise e ON e.id=p.enterprise_id JOIN merchant_user u ON u.id=e.main_account_id WHERE p.id=? AND p.state=? AND u.status=?)`, id, Active, usermodel.StatusActive)
	return active, err
}

// The immutable order is the payment's idempotency key. Lock the payer before any
// snapshot read so personal transfers and merchant payments share a daily budget.
func (s *Service) PayBalance(ctx context.Context, actor userlogic.Actor, token, orderIdx, amountUSD string) (row model.MerchantOrder, err error) {
	if !orderToken.MatchString(token) {
		return row, apperror.New(apperror.InvalidArgument, nil)
	}
	orderID, err := s.Decode(OrderRealm, orderIdx)
	if err != nil || orderID <= 0 {
		return row, apperror.New(apperror.InvalidArgument, err)
	}
	amount, err := transfer.ParseAmount(amountUSD)
	if err != nil {
		return row, apperror.New(apperror.InvalidArgument, err)
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		u, err := s.users.CheckActorInSession(ctx, tx, actor)
		if err != nil {
			return err
		}
		conn := sqlx.NewSqlConnFromSession(tx)
		var merchantActive bool
		row, merchantActive, err = lockOrderForPayment(ctx, conn, orderID, token)
		if err != nil {
			return err
		}
		if !row.AmountUsd.Equal(amount) {
			return apperror.New(apperror.Conflict, nil)
		}
		if row.State == OrderPaid {
			if row.TonQuoteIdx.Valid || row.SolQuoteIdx.Valid || row.BaseQuoteIdx.Valid {
				return apperror.New(apperror.Conflict, nil)
			}
			// Current read: a different payer may have committed after our ownership lookup.
			var payerID int64
			if err = conn.QueryRowCtx(ctx, &payerID, "SELECT payer_id FROM merchant_balance_payment WHERE id=? FOR SHARE", orderID); err != nil {
				return err
			}
			if payerID != actor.UserID {
				return apperror.New(apperror.Conflict, nil)
			}
			return nil
		}
		if !s.localPaymentsEnabled {
			return apperror.New(apperror.ServiceUnavailable, nil)
		}
		if !merchantActive {
			return apperror.New(apperror.PermissionDenied, nil)
		}
		if row.State != OrderOpen || !slices.Contains(strings.Split(row.Methods, ","), OrderBalance) {
			return apperror.New(apperror.Conflict, nil)
		}
		policy, now, err := transfer.ReadPolicy(ctx, conn, u)
		if err != nil {
			return err
		}
		if !now.Before(row.ExpiresAt) {
			return apperror.New(apperror.Conflict, nil)
		}
		if err = policy.CheckMerchantPayment(amount); err != nil {
			return err
		}
		voucher, err := s.accounts.Post(ctx, tx, account.Posting{
			Source: account.Source{Type: account.BusinessPayment, ID: orderID, Action: account.ActionPost},
			Entries: []account.Entry{
				account.Debit(u.Id, accountmodel.KindUSD, amount),
				{System: account.SystemMerchantPayable, Side: account.SideCredit, Amount: amount},
			},
		})
		if err != nil {
			return err
		}
		if _, err = tx.ExecCtx(ctx, `INSERT INTO merchant_balance_payment(id,payer_id,voucher_id,limit_plan_id,amount_usd,created_at) VALUES(?,?,?,?,?,?)`, orderID, u.Id, voucher, policy.Plan.Id, amount, now); err != nil {
			return err
		}
		if _, err = tx.ExecCtx(ctx, `INSERT INTO merchant_payable(merchant_id,balance_usd) VALUES(?,?) ON DUPLICATE KEY UPDATE balance_usd=balance_usd+?`, row.MerchantId, amount, amount); err != nil {
			return err
		}
		if _, err = tx.ExecCtx(ctx, "UPDATE merchant_order SET state=?,ton_quote_idx=NULL,base_quote_idx=NULL,sol_quote_idx=NULL,sol_payer_id=NULL,sol_accepted_at=NULL WHERE id=?", OrderPaid, orderID); err != nil {
			return err
		}
		row.State = OrderPaid
		row.TonQuoteIdx = sql.NullString{}
		row.BaseQuoteIdx = sql.NullString{}
		row.SolQuoteIdx = sql.NullString{}
		row.SolPayerId = sql.NullInt64{}
		row.SolAcceptedAt = sql.NullTime{}
		return event.AppendMerchantPaid(ctx, tx, event.MerchantBalancePaid, orderID, event.MerchantBalancePaidVersion, event.MerchantPayment{MerchantID: row.MerchantId, PayerID: u.Id, VoucherID: voucher, AmountUSD: amount.StringFixed(2)})
	})
	return row, err
}

// Discover immutable ownership before taking the same merchant lock order as
// close and pause. Shared merchant locks allow different orders to be inspected concurrently.
func lockOrderForPayment(ctx context.Context, conn sqlx.SqlConn, id int64, token string) (row model.MerchantOrder, active bool, err error) {
	var owner struct {
		MainID     int64 `db:"main_id"`
		MerchantID int64 `db:"merchant_id"`
	}
	err = conn.QueryRowCtx(ctx, &owner, `SELECT e.main_account_id AS main_id,p.id AS merchant_id
		FROM merchant_order o JOIN merchant_profile p ON p.id=o.merchant_id
		JOIN merchant_enterprise e ON e.id=p.enterprise_id WHERE o.id=? AND o.share_token=?`, id, token)
	if errors.Is(err, sqlx.ErrNotFound) {
		return row, false, apperror.New(apperror.NotFound, err)
	}
	if err != nil {
		return row, false, err
	}
	var status, state string
	if err = conn.QueryRowCtx(ctx, &status, "SELECT status FROM merchant_user WHERE id=? FOR SHARE", owner.MainID); err != nil {
		return row, false, err
	}
	if err = conn.QueryRowCtx(ctx, &state, "SELECT state FROM merchant_profile WHERE id=? FOR SHARE", owner.MerchantID); err != nil {
		return row, false, err
	}
	err = conn.QueryRowCtx(ctx, &row, orderSelect+" WHERE id=? FOR UPDATE", id)
	return row, state == Active && status == usermodel.StatusActive, err
}
