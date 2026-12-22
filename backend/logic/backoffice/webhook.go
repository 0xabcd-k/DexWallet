package backoffice

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	WebhookSave     = "save"
	WebhookDisable  = "disable"
	WebhookSendTest = "test"
	WebhookRetry    = "retry"
	actionWebhook   = "merchant_webhook"
)

type WebhookCommand struct {
	MerchantIdx, Operation, Endpoint, EventIdx, Reason string
	ExpectedVersion, ExpectedAttempts                  int64
}

type DeliverySummary struct {
	IsRefund        bool         `db:"is_refund"`
	Id              int64        `db:"id"`
	OrderNo         string       `db:"order_no"`
	State           string       `db:"state"`
	EndpointVersion int64        `db:"endpoint_version"`
	Attempts        int64        `db:"attempts"`
	CreatedAt       time.Time    `db:"created_at"`
	DueAt           sql.NullTime `db:"due_at"`
	LastOutcome     string       `db:"last_outcome"`
	HTTPStatus      int64        `db:"http_status"`
}

type WebhookView struct {
	Settings            model.MerchantWebhook
	PublicKey, Audience string
	Items               []DeliverySummary
}

func (m *store) webhookSettings(ctx context.Context, id int64) (model.MerchantWebhook, error) {
	row, err := model.NewMerchantWebhookModel(m.conn).FindOne(ctx, id)
	if errors.Is(err, sqlx.ErrNotFound) {
		return model.MerchantWebhook{MerchantId: id}, nil
	}
	if err != nil {
		return model.MerchantWebhook{}, err
	}
	return *row, nil
}

func (s *Service) webhookMerchant(ctx context.Context, a Actor, page int64) (int64, error) {
	if page < 1 || page > 1000000 {
		return 0, apperror.New(apperror.InvalidArgument, nil)
	}
	p, err := s.OwnOnboarding(ctx, a)
	if err != nil {
		return 0, err
	}
	if p.State != Active && p.State != Paused {
		return 0, apperror.New(apperror.PermissionDenied, nil)
	}
	return p.MerchantID, nil
}

func (s *Service) Webhook(ctx context.Context, a Actor, page int64, no string) (v WebhookView, err error) {
	id, err := s.webhookMerchant(ctx, a, page)
	if err != nil {
		return v, err
	}
	if no != "" && !orderNumber.MatchString(no) {
		return v, apperror.New(apperror.InvalidArgument, nil)
	}
	if v.Settings, err = s.store.webhookSettings(ctx, id); err != nil {
		return v, err
	}
	if s.webhook != nil {
		v.PublicKey, v.Audience = s.webhook.publicKey, s.webhook.audience
	}
	query := `SELECT d.id,d.order_no,(d.refund_id IS NOT NULL OR d.sol_refund_id IS NOT NULL OR d.ton_refund_id IS NOT NULL OR d.base_refund_id IS NOT NULL) AS is_refund,d.state,d.endpoint_version,d.attempts,d.created_at,d.due_at,
  COALESCE(a.outcome,'') AS last_outcome,COALESCE(a.http_status,0) AS http_status
  FROM merchant_delivery d LEFT JOIN merchant_delivery_attempt a ON a.delivery_id=d.id AND a.attempt=d.attempts
  WHERE d.merchant_id=?`
	args := []any{id}
	if no != "" {
		query += " AND d.order_no=?"
		args = append(args, no)
	}
	err = s.store.conn.QueryRowsCtx(ctx, &v.Items, query+" ORDER BY d.id DESC LIMIT ? OFFSET ?", append(args, PageSize, (page-1)*PageSize)...)
	return v, err
}

func (s *Service) WebhookAttempts(ctx context.Context, a Actor, idx string, page int64) ([]model.MerchantDeliveryAttempt, error) {
	id, err := s.webhookMerchant(ctx, a, page)
	if err != nil {
		return nil, err
	}
	eventID, err := s.Decode(DeliveryRealm, idx)
	if err != nil {
		return nil, apperror.New(apperror.InvalidArgument, err)
	}
	var owned bool
	if err = s.store.conn.QueryRowCtx(ctx, &owned, "SELECT EXISTS(SELECT 1 FROM merchant_delivery WHERE id=? AND merchant_id=?)", eventID, id); err != nil {
		return nil, err
	}
	if !owned {
		return nil, apperror.New(apperror.NotFound, nil)
	}
	return deliveryAttempts(ctx, s.store.conn, eventID, page)
}

func deliveryAttempts(ctx context.Context, conn sqlx.Session, eventID, page int64) ([]model.MerchantDeliveryAttempt, error) {
	var rows []model.MerchantDeliveryAttempt
	err := conn.QueryRowsCtx(ctx, &rows, "SELECT * FROM merchant_delivery_attempt WHERE delivery_id=? ORDER BY attempt DESC LIMIT ? OFFSET ?", eventID, PageSize, (page-1)*PageSize)
	return rows, err
}

func (s *Service) ChangeWebhook(ctx context.Context, a Actor, in WebhookCommand) error {
	id, err := s.Decode(MerchantProfile, in.MerchantIdx)
	if err != nil || in.ExpectedVersion < 0 || !reasonOK(in.Reason) {
		return apperror.New(apperror.InvalidArgument, err)
	}
	if s.webhook == nil && in.Operation != WebhookDisable {
		return apperror.New(apperror.ServiceUnavailable, nil)
	}
	invalid := apperror.New(apperror.InvalidArgument, nil)
	conflict := apperror.New(apperror.Conflict, nil)
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		if e := s.merchantAccess(ctx, m, a, true); e != nil {
			return e
		}
		p, e := m.onboarding(ctx, a.ID, true)
		if e != nil {
			return e
		}
		if p.MerchantID != id {
			return apperror.New(apperror.NotFound, nil)
		}
		if p.State != Active && p.State != Paused {
			return apperror.New(apperror.PermissionDenied, nil)
		}
		current, e := m.webhookSettings(ctx, id)
		if e != nil {
			return e
		}
		if current.Version != in.ExpectedVersion {
			return conflict
		}
		if in.Operation != WebhookSave && in.Endpoint != "" || in.Operation != WebhookRetry && (in.EventIdx != "" || in.ExpectedAttempts != 0) {
			return invalid
		}
		after := in.Operation
		switch in.Operation {
		case WebhookSave, WebhookDisable:
			if in.Operation == WebhookSave && !s.webhook.validEndpoint(in.Endpoint) {
				return invalid
			}
			if current.Endpoint == in.Endpoint {
				return conflict
			}
			_, e = tx.ExecCtx(ctx, `INSERT INTO merchant_webhook(merchant_id,version,endpoint) VALUES(?,1,?)
    ON DUPLICATE KEY UPDATE version=version+1,endpoint=?`, id, in.Endpoint, in.Endpoint)
			after = fmt.Sprintf("%s v%d", in.Operation, current.Version+1)
		case WebhookSendTest:
			if current.Endpoint == "" {
				return conflict
			}
			var pending bool
			if e = tx.QueryRowCtx(ctx, &pending, `SELECT EXISTS(SELECT 1 FROM merchant_delivery WHERE merchant_id=? AND endpoint_version=? AND order_id IS NULL AND due_at IS NOT NULL)`, id, current.Version); e != nil {
				return e
			}
			if pending {
				return conflict
			}
			_, e = tx.ExecCtx(ctx, "INSERT INTO merchant_delivery(merchant_id,endpoint_version,due_at) VALUES(?,?,UTC_TIMESTAMP(6))", id, current.Version)
		case WebhookRetry:
			eventID, decodeErr := s.Decode(DeliveryRealm, in.EventIdx)
			if decodeErr != nil || in.ExpectedAttempts < 1 {
				return invalid
			}
			if current.Endpoint == "" {
				return conflict
			}
			if e = queueWebhookRetry(ctx, tx, eventID, id, current.Version, in.ExpectedAttempts); e != nil {
				return e
			}
			after = fmt.Sprintf("retry %s after %d", in.EventIdx, in.ExpectedAttempts)
		default:
			return invalid
		}
		if e != nil {
			return e
		}
		return s.audit(ctx, m, a, actionWebhook, MerchantProfile, &Account{Id: id}, fmt.Sprintf("v%d", current.Version), after, strings.TrimSpace(in.Reason), ResultSuccess)
	})
	if err != nil {
		return s.failure(ctx, a, actionWebhook, MerchantProfile, &Account{Id: id}, in.Reason, err)
	}
	return nil
}

// A manual retry starts another worker round on the original event. Both
// callers must authorize the endpoint version before entering this update.
func queueWebhookRetry(ctx context.Context, tx sqlx.Session, eventID, merchantID, version, attempts int64) error {
	res, err := tx.ExecCtx(ctx, `UPDATE merchant_delivery SET endpoint_version=?,state=?,round_attempts=0,due_at=UTC_TIMESTAMP(6)
     WHERE id=? AND merchant_id=? AND state=? AND attempts=?`, version, DeliveryPending, eventID, merchantID, DeliveryAttention, attempts)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return apperror.New(apperror.Conflict, nil)
	}
	return err
}
