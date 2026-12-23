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
	TronSigned   = "signed"
	TronReview   = "review"
	TronCredited = "credited"
	TronExpired  = "expired"
)

var errNileDepositFeeLimit = errors.New("Nile deposit cannot guarantee the authorized total fee")

type TronOrders struct {
	conn   sqlx.SqlConn
	quotes *Confirmations
	users  *user.Service
	tx     *transaction.Runner
	chain  *chainassets.Service
}

func NewTronOrders(conn sqlx.SqlConn, quotes *Confirmations, users *user.Service, tx *transaction.Runner, chain *chainassets.Service) *TronOrders {
	return &TronOrders{conn, quotes, users, tx, chain}
}

type TronOrder struct {
	*model.TronDepositOrder
	BeneficiaryIdx string
}

func (s *TronOrders) Get(ctx context.Context, owner int64, idx string) (*TronOrder, error) {
	record, err := s.quotes.Get(ctx, owner, idx)
	if err != nil {
		return nil, err
	}
	if _, err := record.Quote.NileDepositTransfer(); err != nil {
		return nil, apperror.New(apperror.Unprocessable, err)
	}
	o, err := model.NewTronDepositOrderModel(s.conn).FindOneByQuoteIdx(ctx, idx)
	if errors.Is(err, sql.ErrNoRows) {
		state := AwaitingSignature
		if time.Now().UnixMilli() >= record.Quote.ExpiresAt {
			state = TronExpired
		}
		o = &model.TronDepositOrder{QuoteIdx: idx, AssetId: record.Quote.AssetID, State: state}
	} else if err != nil {
		return nil, err
	}
	return &TronOrder{o, record.Quote.Beneficiary.PublicIdx()}, nil
}

func (s *TronOrders) Authorize(ctx context.Context, actor user.Actor, idx, signature, orderSig string) (*TronOrder, error) {
	if len(signature) != 130 || len(orderSig) != 130 {
		return nil, apperror.New(apperror.InvalidArgument, nil)
	}
	signature = strings.ToLower(signature)
	orderSig = strings.ToLower(orderSig)
	record, err := s.quotes.Get(ctx, actor.UserID, idx)
	if err != nil {
		return nil, err
	}
	q := record.Quote
	_, err = q.NileDepositTransfer()
	if err != nil {
		return nil, apperror.New(apperror.Unprocessable, err)
	}
	_, err = q.BindNileDeposit(signature, orderSig)
	if err != nil {
		return nil, apperror.New(apperror.InvalidArgument, err)
	}
	rows := model.NewTronDepositOrderModel(s.conn)
	replay := func(o *model.TronDepositOrder) (*TronOrder, error) {
		if o.UserSignature != signature || o.OrderSignature != orderSig {
			return nil, apperror.New(apperror.Conflict, errors.New("order already authorized"))
		}
		return &TronOrder{o, q.Beneficiary.PublicIdx()}, nil
	}
	if o, err := rows.FindOneByQuoteIdx(ctx, idx); err == nil {
		return replay(o)
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if q.FeeFundingPending || q.HasUnfundedSponsoredFees() {
		return nil, apperror.New(apperror.Unprocessable, errNileDepositFeeLimit)
	}
	if time.Now().UnixMilli() >= q.ExpiresAt {
		return nil, apperror.New(apperror.Conflict, errors.New("quote expired"))
	}
	if err := s.chain.AdmitNileDeposit(ctx, actor.UserID, q); err != nil {
		return nil, err
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, session sqlx.Session) error {
		u, err := s.users.CheckActorInSession(ctx, session, actor)
		if err != nil {
			return err
		}
		conn := sqlx.NewSqlConnFromSession(session)
		lockedRows := model.NewTronDepositOrderModel(conn)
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
		_, err = lockedRows.Insert(ctx, &model.TronDepositOrder{QuoteIdx: idx, AssetId: q.AssetID, TxId: q.MessageSHA256, UserSignature: signature, OrderSignature: orderSig, State: TronSigned, AcceptedAt: now})
		var duplicate *mysql.MySQLError
		if errors.As(err, &duplicate) && duplicate.Number == 1062 {
			return apperror.New(apperror.Conflict, errors.New("Nile transaction already belongs to a deposit"))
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
	return &TronOrder{o, q.Beneficiary.PublicIdx()}, nil
}

func (s *TronOrders) BeneficiaryPayments(ctx context.Context, payer int64, before string, includeFixtures bool) ([]model.BeneficiaryPayment, string, error) {
	assets := []string{chainassets.TRONNileTRX}
	if includeFixtures {
		assets = append(assets, chainassets.NileUSDT(chainassets.NileDepositUSDTContract).ID)
	}
	return beneficiaryPage(ctx, model.NewTronDepositOrderModel(s.conn), payer, before, assets)
}
