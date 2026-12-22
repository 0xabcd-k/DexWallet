package backoffice

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	actionRetryDelivery = "retry_delivery"
	retryReady          = "ready"
	retryInactive       = "inactive"
	retryDisabled       = "disabled"
	retryChanged        = "changed"
	retryUnavailable    = "unavailable"
)

type deliveryRecord struct {
	model.MerchantDelivery
	MerchantName   string `db:"merchant_name"`
	CurrentVersion int64  `db:"current_version"`
	Endpoint       string `db:"endpoint"`
}

type DeliveryReview struct {
	Event                                     WebhookMessage
	MerchantName, State, RetryStatus          string
	Attempts, EndpointVersion, CurrentVersion int64
	DueAt                                     sql.NullTime
	History                                   []model.MerchantDeliveryAttempt
}

// Test notifications have no order and are only managed by the merchant.
// Lock the delivery and its destination on retry, not the financial order.
func readDelivery(ctx context.Context, tx sqlx.Session, id int64, lock bool) (deliveryRecord, error) {
	query := `SELECT d.*,w.version current_version,w.endpoint,
     (SELECT merchant_name FROM merchant_order WHERE id=d.order_id) merchant_name
   FROM merchant_delivery d JOIN merchant_webhook w ON w.merchant_id=d.merchant_id
   WHERE d.id=? AND d.order_id IS NOT NULL`
	if lock {
		query += " FOR UPDATE"
	}
	var row deliveryRecord
	err := tx.QueryRowCtx(ctx, &row, query, id)
	if errors.Is(err, sql.ErrNoRows) {
		err = apperror.New(apperror.NotFound, err)
	}
	return row, err
}

func (s *Service) deliveryRetryStatus(d deliveryRecord) string {
	switch {
	case d.State != DeliveryAttention || d.Attempts < 1:
		return retryInactive
	case d.Endpoint == "":
		return retryDisabled
	case d.CurrentVersion != d.EndpointVersion:
		return retryChanged
	case s.webhook == nil || !s.webhook.validEndpoint(d.Endpoint):
		return retryUnavailable
	default:
		return retryReady
	}
}

func (s *Service) AdminDelivery(ctx context.Context, a Actor, idx string, page int64) (v DeliveryReview, err error) {
	if a.Realm != Admin {
		return v, apperror.New(apperror.PermissionDenied, nil)
	}
	if _, err = s.check(ctx, s.store, a, true, false); err != nil {
		return v, err
	}
	id, err := s.Decode(DeliveryRealm, idx)
	if err != nil || id <= 0 || page < 1 || page > 1000000 {
		return v, apperror.New(apperror.InvalidArgument, err)
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		d, e := readDelivery(ctx, tx, id, false)
		if e != nil {
			return e
		}
		event, e := s.webhookMessage(&d.MerchantDelivery)
		if e != nil {
			return e
		}
		history, e := deliveryAttempts(ctx, tx, id, page)
		if e != nil {
			return e
		}
		v = DeliveryReview{Event: event, MerchantName: d.MerchantName, State: d.State, RetryStatus: s.deliveryRetryStatus(d),
			Attempts: d.Attempts, EndpointVersion: d.EndpointVersion, CurrentVersion: d.CurrentVersion, DueAt: d.DueAt, History: history}
		return nil
	})
	return v, err
}

func (s *Service) RetryAdminDelivery(ctx context.Context, a Actor, idx string, version, attempts int64, reason string) error {
	if a.Realm != Admin {
		return apperror.New(apperror.PermissionDenied, nil)
	}
	id, err := s.Decode(DeliveryRealm, idx)
	reason = strings.TrimSpace(reason)
	if err != nil || id <= 0 || version <= 0 || attempts <= 0 || !reasonOK(reason) {
		return apperror.New(apperror.InvalidArgument, err)
	}
	target := &Account{Id: id}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		if _, e := s.check(ctx, m, a, true, true); e != nil {
			return e
		}
		d, e := readDelivery(ctx, tx, id, true)
		if e != nil {
			return e
		}
		if version != d.EndpointVersion || attempts != d.Attempts {
			return apperror.New(apperror.Conflict, nil)
		}
		// Only the merchant can authorize a new destination for a past order.
		switch s.deliveryRetryStatus(d) {
		case retryReady:
		case retryUnavailable:
			return apperror.New(apperror.ServiceUnavailable, nil)
		default:
			return apperror.New(apperror.Conflict, nil)
		}
		if e = queueWebhookRetry(ctx, tx, id, d.MerchantId, version, attempts); e != nil {
			return e
		}
		before := fmt.Sprintf("%s event=v%d endpoint=v%d attempts=%d", d.State, d.EventVersion, version, attempts)
		return s.audit(ctx, m, a, actionRetryDelivery, DeliveryRealm, target, before, DeliveryPending, reason, ResultSuccess)
	})
	if err != nil {
		return s.failure(ctx, a, actionRetryDelivery, DeliveryRealm, target, reason, err)
	}
	return nil
}
