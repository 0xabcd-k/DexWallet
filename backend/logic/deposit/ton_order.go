package deposit

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	model "github.com/0xabcd-k/DexWallet/backend/model/deposit"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/go-sql-driver/mysql"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	TonSigned   = "signed"
	TonReview   = "review"
	TonCredited = "credited"
	TonExpired  = "expired"
)

var errTONDepositFeeFunding = errors.New("TON deposit lacks authorized failure fee funding")

type TonOrders struct {
	conn   sqlx.SqlConn
	quotes *Confirmations
	users  *user.Service
	tx     *transaction.Runner
	chain  *chainassets.Service
}

func NewTonOrders(conn sqlx.SqlConn, quotes *Confirmations, users *user.Service, tx *transaction.Runner, chain *chainassets.Service) *TonOrders {
	return &TonOrders{conn, quotes, users, tx, chain}
}

type TonOrder struct {
	*model.TonDepositOrder
	BeneficiaryIdx string
	AssetID        string
}

func (s *TonOrders) Get(ctx context.Context, owner int64, idx string) (*TonOrder, error) {
	record, err := s.quotes.Get(ctx, owner, idx)
	if err != nil {
		return nil, err
	}
	if _, err := record.Quote.TONRelay(nil, nil); err != nil {
		return nil, apperror.New(apperror.Unprocessable, err)
	}
	o, err := model.NewTonDepositOrderModel(s.conn).FindOneByQuoteIdx(ctx, idx)
	if errors.Is(err, sql.ErrNoRows) {
		state := AwaitingSignature
		if time.Now().UnixMilli() >= record.Quote.ExpiresAt {
			state = TonExpired
		}
		o = &model.TonDepositOrder{QuoteIdx: idx, State: state}
	} else if err != nil {
		return nil, err
	}
	return &TonOrder{o, record.Quote.Beneficiary.PublicIdx(), record.Quote.AssetID}, nil
}

func (s *TonOrders) Authorize(ctx context.Context, actor user.Actor, idx, signature, orderSig string) (*TonOrder, error) {
	if len(signature) != 128 || len(orderSig) != 128 {
		return nil, apperror.New(apperror.InvalidArgument, nil)
	}
	signature = strings.ToLower(signature)
	orderSig = strings.ToLower(orderSig)
	record, err := s.quotes.Get(ctx, actor.UserID, idx)
	if err != nil {
		return nil, err
	}
	q := record.Quote
	_, err = q.TONRelay(nil, nil)
	if err != nil {
		return nil, apperror.New(apperror.Unprocessable, err)
	}
	relay, err := q.BindTONDeposit(signature, orderSig)
	if err != nil {
		return nil, apperror.New(apperror.InvalidArgument, err)
	}
	rows := model.NewTonDepositOrderModel(s.conn)
	replay := func(o *model.TonDepositOrder) (*TonOrder, error) {
		if o.UserSignature != signature || o.OrderSignature != orderSig {
			return nil, apperror.New(apperror.Conflict, errors.New("order already authorized"))
		}
		return &TonOrder{o, q.Beneficiary.PublicIdx(), q.AssetID}, nil
	}
	if o, err := rows.FindOneByQuoteIdx(ctx, idx); err == nil {
		return replay(o)
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if q.FeeFundingPending || q.HasUnfundedSponsoredFees() {
		return nil, apperror.New(apperror.Unprocessable, errTONDepositFeeFunding)
	}
	if time.Now().UnixMilli() >= q.ExpiresAt {
		return nil, apperror.New(apperror.Conflict, errors.New("quote expired"))
	}
	if err := s.chain.AdmitTONDeposit(ctx, actor.UserID, q, signature); err != nil {
		return nil, err
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, session sqlx.Session) error {
		u, err := s.users.CheckActorInSession(ctx, session, actor)
		if err != nil {
			return err
		}
		conn := sqlx.NewSqlConnFromSession(session)
		lockedRows := model.NewTonDepositOrderModel(conn)
		if o, err := lockedRows.FindOneByQuoteIdx(ctx, idx); err == nil {
			_, err = replay(o)
			return err
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var clock struct {
			Now time.Time `db:"now_utc"`
		}
		if err := session.QueryRowCtx(ctx, &clock, "SELECT UTC_TIMESTAMP(3) AS now_utc"); err != nil {
			return err
		}
		now := clock.Now.UTC()
		if now.Before(record.ConfirmedAt) || now.UnixMilli() >= q.ExpiresAt {
			return apperror.New(apperror.Conflict, errors.New("original quote expired"))
		}
		if u.PaymentRestrictedUntil.Valid && now.Before(u.PaymentRestrictedUntil.Time) {
			return apperror.New(apperror.PaymentRestricted, nil)
		}
		if err := checkDepositBeneficiary(ctx, conn, q.Beneficiary); err != nil {
			return err
		}
		var paymentKey sql.NullString
		if relay.Jetton != nil {
			paymentKey = sql.NullString{String: chainassets.TONJettonPaymentKey(relay.Sender, relay.Jetton.PaymentHash), Valid: true}
		}
		_, err = lockedRows.Insert(ctx, &model.TonDepositOrder{JettonPaymentKey: paymentKey, QuoteIdx: idx, AuthHash: relay.AuthHash, UserSignature: signature, OrderSignature: orderSig, State: Accepted, AcceptedAt: now})
		var duplicate *mysql.MySQLError
		if errors.As(err, &duplicate) && duplicate.Number == 1062 {
			return apperror.New(apperror.Conflict, errors.New("TON transaction already belongs to a deposit"))
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	o, err := rows.FindOneByQuoteIdx(ctx, idx)
	if err != nil {
		return nil, err
	}
	return &TonOrder{o, q.Beneficiary.PublicIdx(), q.AssetID}, nil
}

func (s *TonOrders) BeneficiaryPayments(ctx context.Context, payer int64, before string, includeFixtures bool) ([]model.BeneficiaryPayment, string, error) {
	assets := []string{chainassets.TONTestnet + ":ton"}
	if includeFixtures {
		assets = append(assets, chainassets.TONDepositTestUSDT)
	}
	return beneficiaryPage(ctx, model.NewTonDepositOrderModel(s.conn), payer, before, assets)
}
