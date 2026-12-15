package backoffice

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/transfer"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	usermodel "github.com/0xabcd-k/DexWallet/backend/model/user"
	"github.com/0xabcd-k/DexWallet/backend/session"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	OrderRealm        Realm = "merchant_order"
	OrderOpen               = model.OrderOpen
	OrderClosed             = model.OrderClosed
	OrderExpired            = "expired"
	OrderBalance            = "balance"
	OrderChain              = "chain"
	OrderCombined           = "combined"
	maxOrderMinutes         = 1440
	actionCreateOrder       = "create_merchant_order"
	actionCloseOrder        = "close_merchant_order"
)

var orderNumber = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
var orderToken = regexp.MustCompile(`^[0-9a-f]{32}$`)

type OrderInput struct {
	OrderNo, Title, Note, AmountUSD string
	ValidMinutes                    int64
	Methods                         []string
}

func (in OrderInput) normalized() (model.MerchantOrder, error) {
	row := model.MerchantOrder{OrderNo: in.OrderNo, Title: strings.TrimSpace(in.Title), Note: strings.TrimSpace(in.Note), ValidMinutes: in.ValidMinutes}
	if !orderNumber.MatchString(row.OrderNo) || row.Title == "" || utf8.RuneCountInString(row.Title) > 120 || utf8.RuneCountInString(row.Note) > 512 || row.ValidMinutes < 1 || row.ValidMinutes > maxOrderMinutes {
		return row, apperror.New(apperror.InvalidArgument, nil)
	}
	amount, err := transfer.ParseAmount(in.AmountUSD)
	if err != nil {
		return row, apperror.New(apperror.InvalidArgument, err)
	}
	row.AmountUsd = amount
	var methods []string
	for _, known := range []string{OrderBalance, OrderChain, OrderCombined} {
		for _, v := range in.Methods {
			if v == known {
				methods = append(methods, v)
				break
			}
		}
	}
	if len(methods) == 0 || len(methods) != len(in.Methods) {
		return row, apperror.New(apperror.InvalidArgument, nil)
	}
	row.Methods = strings.Join(methods, ",")
	return row, nil
}

func sameOrder(a, b model.MerchantOrder) bool {
	return a.Title == b.Title && a.Note == b.Note && a.AmountUsd.Equal(b.AmountUsd) && a.ValidMinutes == b.ValidMinutes && a.Methods == b.Methods
}

// All checkout reads and close decisions use database time. Expiry can be observed without a worker.
const orderSelect = `SELECT id,merchant_id,order_no,merchant_name,title,note,amount_usd,valid_minutes,methods,share_token,pay_url,telegram_url,
	CASE WHEN state='open' AND expires_at<=UTC_TIMESTAMP(3) THEN 'expired' ELSE state END AS state,created_at,expires_at,combined_ton_id,combined_base_id,combined_attempt_id,ton_quote_idx,base_quote_idx,sol_quote_idx,sol_payer_id,sol_accepted_at,paid_fee_usd FROM merchant_order`

func (m *store) order(ctx context.Context, id int64, no string) (row model.MerchantOrder, err error) {
	err = m.conn.QueryRowCtx(ctx, &row, orderSelect+" WHERE merchant_id=? AND order_no=?", id, no)
	if errors.Is(err, sqlx.ErrNotFound) {
		err = apperror.New(apperror.NotFound, err)
	}
	return row, err
}

// The profile owner is immutable. Both write paths take the same main account lock
// as key rotation, account suspension and merchant review before making a decision.
func (s *Service) orderOwner(ctx context.Context, m *store, lock bool) (Onboarding, Actor, error) {
	if id, ok := ctx.Value(merchantIdentityKey{}).(MerchantIdentity); ok {
		actor := Actor{Realm: MerchantProfile, ID: id.MerchantID, Version: id.Version, TraceID: id.TraceID}
		if lock {
			u, err := m.find(ctx, Merchant, id.OwnerID, true)
			if err != nil {
				return Onboarding{}, actor, err
			}
			if u.Status != usermodel.StatusActive || u.MustChangePassword != 0 {
				return Onboarding{}, actor, session.ErrInvalid
			}
		}
		p, err := m.onboarding(ctx, id.OwnerID, lock)
		if err != nil {
			return p, actor, err
		}
		if p.MerchantID != id.MerchantID || (p.State != Active && p.State != Paused) {
			return p, actor, session.ErrInvalid
		}
		if lock {
			key, err := m.latestCredential(ctx, p.MerchantID)
			if err != nil {
				return p, actor, err
			}
			if !key.PublicKey.Valid || key.Version != id.Version {
				return p, actor, session.ErrInvalid
			}
		}
		return p, actor, nil
	}
	a, err := Authorized(ctx)
	if err != nil {
		return Onboarding{}, Actor{}, err
	}
	if err := s.merchantAccess(ctx, m, a.Actor, lock); err != nil {
		return Onboarding{}, a.Actor, err
	}
	p, err := m.onboarding(ctx, a.Actor.ID, lock)
	return p, a.Actor, err
}

func (s *Service) CreateOrder(ctx context.Context, in OrderInput, links transfer.Config) (result model.MerchantOrder, err error) {
	want, err := in.normalized()
	if err != nil {
		return result, err
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		p, a, err := s.orderOwner(ctx, m, true)
		if err != nil {
			return err
		}
		existing, err := m.order(ctx, p.MerchantID, want.OrderNo)
		if err == nil {
			if !sameOrder(existing, want) {
				return apperror.New(apperror.Conflict, nil)
			}
			result = existing
			return nil
		}
		if !errors.Is(err, sqlx.ErrNotFound) {
			return err
		}
		if p.State != Active {
			return apperror.New(apperror.PermissionDenied, nil)
		}
		if links.WebURL == "" {
			return apperror.New(apperror.ServiceUnavailable, errors.New("merchant checkout requires Transfer.WebURL"))
		}
		var details MerchantDetails
		if err = json.Unmarshal([]byte(p.DetailsJSON), &details); err != nil {
			return err
		}
		var bytes [16]byte
		if _, err = rand.Read(bytes[:]); err != nil {
			return err
		}
		token := hex.EncodeToString(bytes[:])
		payURL := links.WebURL + "#/checkout/" + token
		botURL := ""
		if links.TelegramURL != "" {
			botURL = links.TelegramURL + "?startapp=order_" + token
		}
		_, err = m.conn.ExecCtx(ctx, `INSERT INTO merchant_order (merchant_id,order_no,merchant_name,title,note,amount_usd,valid_minutes,methods,share_token,pay_url,telegram_url,state,created_at,expires_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,UTC_TIMESTAMP(3),TIMESTAMPADD(MINUTE,?,UTC_TIMESTAMP(3)))`, p.MerchantID, want.OrderNo, details.DisplayName, want.Title, want.Note, want.AmountUsd, want.ValidMinutes, want.Methods, token, payURL, botURL, OrderOpen, want.ValidMinutes)
		if err != nil {
			return err
		}
		result, err = m.order(ctx, p.MerchantID, want.OrderNo)
		if err != nil {
			return err
		}
		return s.audit(ctx, m, a, actionCreateOrder, OrderRealm, &Account{Id: result.Id}, "", OrderOpen, want.OrderNo, ResultSuccess)
	})
	return result, err
}

func (s *Service) FindOrder(ctx context.Context, no string) (model.MerchantOrder, error) {
	if !orderNumber.MatchString(no) {
		return model.MerchantOrder{}, apperror.New(apperror.InvalidArgument, nil)
	}
	p, _, err := s.orderOwner(ctx, s.store, false)
	if err != nil {
		return model.MerchantOrder{}, err
	}
	return s.store.order(ctx, p.MerchantID, no)
}
func (s *Service) OrderList(ctx context.Context, page int64) ([]model.MerchantOrder, error) {
	if page < 1 || page > 1000000 {
		return nil, apperror.New(apperror.InvalidArgument, nil)
	}
	p, _, err := s.orderOwner(ctx, s.store, false)
	if err != nil {
		return nil, err
	}
	var rows []model.MerchantOrder
	err = s.store.conn.QueryRowsCtx(ctx, &rows, orderSelect+" WHERE merchant_id=? ORDER BY id DESC LIMIT ? OFFSET ?", p.MerchantID, PageSize, (page-1)*PageSize)
	return rows, err
}
func (s *Service) CloseOrder(ctx context.Context, no string) (result model.MerchantOrder, err error) {
	if !orderNumber.MatchString(no) {
		return result, apperror.New(apperror.InvalidArgument, nil)
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		p, a, err := s.orderOwner(ctx, m, true)
		if err != nil {
			return err
		}
		res, err := m.conn.ExecCtx(ctx, "UPDATE merchant_order SET state=? WHERE merchant_id=? AND order_no=? AND state=? AND expires_at>UTC_TIMESTAMP(3)", OrderClosed, p.MerchantID, no, OrderOpen)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		result, err = m.order(ctx, p.MerchantID, no)
		if err != nil || n == 0 {
			return err
		}
		return s.audit(ctx, m, a, actionCloseOrder, OrderRealm, &Account{Id: result.Id}, OrderOpen, OrderClosed, no, ResultSuccess)
	})
	return result, err
}

// Only stored share links or their opaque order code may open the payer view.
func (s *Service) Checkout(ctx context.Context, code string) (row model.MerchantOrder, err error) {
	if len(code) > 2048 || len(code) < 32 {
		return row, apperror.New(apperror.InvalidArgument, nil)
	}
	token := code[len(code)-32:]
	if !orderToken.MatchString(token) {
		return row, apperror.New(apperror.InvalidArgument, nil)
	}
	err = s.store.conn.QueryRowCtx(ctx, &row, orderSelect+" WHERE share_token=?", token)
	if errors.Is(err, sqlx.ErrNotFound) {
		return row, apperror.New(apperror.NotFound, err)
	}
	if err != nil {
		return row, err
	}
	if code != token && code != "order_"+token && code != row.PayUrl && code != row.TelegramUrl {
		return row, apperror.New(apperror.InvalidArgument, errors.New("invalid checkout link"))
	}
	return row, nil
}
