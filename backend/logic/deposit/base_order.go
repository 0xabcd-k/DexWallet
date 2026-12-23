package deposit

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	model "github.com/0xabcd-k/DexWallet/backend/model/deposit"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	BaseFailed       = "failed"
	BaseQuoteExpired = "expired"
	BaseSigned       = "signed"
	BaseReview       = "review"
	BaseCredited     = "credited"
)

type BaseOrders struct {
	ledger *account.Service
	conn   sqlx.SqlConn
	quotes *Confirmations
	users  *user.Service
	tx     *transaction.Runner
	chain  *chainassets.Service
}

func NewBaseOrders(conn sqlx.SqlConn, quotes *Confirmations, users *user.Service, tx *transaction.Runner, chain *chainassets.Service, ledger *account.Service) *BaseOrders {
	return &BaseOrders{ledger, conn, quotes, users, tx, chain}
}

type BaseOrder struct {
	*model.BaseDepositOrder
	BeneficiaryIdx string
}

func (s *BaseOrders) Get(ctx context.Context, owner int64, idx string) (*BaseOrder, error) {
	record, err := s.quotes.Get(ctx, owner, idx)
	if err != nil {
		return nil, err
	}
	if record.Quote.MerchantOrderIdx != "" {
		return nil, apperror.New(apperror.Unprocessable, errors.New("personal deposit quote required"))
	}
	if _, err := record.Quote.BaseAuthorization(); err != nil {
		return nil, apperror.New(apperror.Unprocessable, err)
	}
	o, err := model.NewBaseDepositOrderModel(s.conn).FindOneByQuoteIdx(ctx, idx)
	if errors.Is(err, sql.ErrNoRows) {
		state := AwaitingSignature
		if time.Now().UnixMilli() >= record.Quote.ExpiresAt {
			state = BaseQuoteExpired
		}
		o = &model.BaseDepositOrder{QuoteIdx: idx, AssetId: record.Quote.AssetID, State: state}
		if cap := record.Quote.BaseFailureFeeCapUSD; cap != "" {
			value, err := decimal.NewFromString(cap)
			if err != nil {
				return nil, err
			}
			o.FailureFeeCapUsd = decimal.NewNullDecimal(value)
		}
	} else if err != nil {
		return nil, err
	}
	return &BaseOrder{o, record.Quote.Beneficiary.PublicIdx()}, nil
}

func (s *BaseOrders) Authorize(ctx context.Context, actor user.Actor, idx, signature, consent string) (*BaseOrder, error) {
	if len(signature) != 132 {
		return nil, apperror.New(apperror.InvalidArgument, nil)
	}
	signature = strings.ToLower(signature)
	record, err := s.quotes.Get(ctx, actor.UserID, idx)
	if err != nil {
		return nil, err
	}
	q := record.Quote
	if q.MerchantOrderIdx != "" {
		return nil, apperror.New(apperror.Unprocessable, errors.New("personal deposit quote required"))
	}
	a, err := q.BaseAuthorization()
	if err != nil {
		return nil, apperror.New(apperror.Unprocessable, err)
	}
	if consent != q.BaseFailureFeeCapUSD {
		return nil, apperror.New(apperror.Conflict, errors.New("different Base deposit fee authorization"))
	}
	data, err := a.Data(signature)
	if err != nil {
		return nil, apperror.New(apperror.InvalidArgument, err)
	}
	rows := model.NewBaseDepositOrderModel(s.conn)
	replay := func(o *model.BaseDepositOrder) (*BaseOrder, error) {
		if o.UserSignature != signature {
			return nil, apperror.New(apperror.Conflict, errors.New("order already authorized"))
		}
		return &BaseOrder{o, q.Beneficiary.PublicIdx()}, nil
	}
	if o, err := rows.FindOneByQuoteIdx(ctx, idx); err == nil {
		return replay(o)
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if q.FeeFundingPending || q.HasUnfundedSponsoredFees() {
		return nil, apperror.New(apperror.Conflict, errors.New("funded Base quote required"))
	}
	if time.Now().UnixMilli() >= q.ExpiresAt {
		return nil, apperror.New(apperror.Conflict, errors.New("quote expired"))
	}
	if err := s.chain.AdmitBaseDeposit(ctx, actor.UserID, q, data); err != nil {
		return nil, err
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, session sqlx.Session) error {
		u, err := s.users.CheckActorInSession(ctx, session, actor)
		if err != nil {
			return err
		}
		conn := sqlx.NewSqlConnFromSession(session)
		lockedRows := model.NewBaseDepositOrderModel(conn)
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
		if user.ChainDeposit.Blocked(u.TransactionRestrictions) {
			return apperror.New(apperror.TransactionRestricted, nil)
		}
		if u.PaymentRestrictedUntil.Valid && now.Before(u.PaymentRestrictedUntil.Time) {
			return apperror.New(apperror.PaymentRestricted, nil)
		}
		if err := checkDepositBeneficiary(ctx, conn, q.Beneficiary); err != nil {
			return err
		}
		res, err := lockedRows.Insert(ctx, &model.BaseDepositOrder{QuoteIdx: idx, AssetId: q.AssetID, UserSignature: signature, State: Accepted, Sponsor: strings.ToLower(q.FeePayer), AcceptedAt: now})
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		return ReserveBaseDepositGas(ctx, session, s.ledger, u.Id, id, q)
	})
	if err != nil {
		return nil, err
	}
	o, err := rows.FindOneByQuoteIdx(ctx, idx)
	if err != nil {
		return nil, err
	}
	return &BaseOrder{o, q.Beneficiary.PublicIdx()}, nil
}

func (s *BaseOrders) BeneficiaryPayments(ctx context.Context, payer int64, before string, includeNative bool) ([]model.BeneficiaryPayment, string, error) {
	assets := []string{baseusdc.AssetID}
	if includeNative {
		assets = append(assets, chainassets.BaseSepoliaETH)
	}
	return beneficiaryPage(ctx, model.NewBaseDepositOrderModel(s.conn), payer, before, assets)
}
