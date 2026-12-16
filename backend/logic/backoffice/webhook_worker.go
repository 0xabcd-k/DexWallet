package backoffice

import (
	"context"
	"errors"
	"time"

	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	DeliveryRealm     Realm = "delivery"
	DeliveryPending         = "pending"
	DeliverySending         = "sending"
	DeliveryDone            = "delivered"
	DeliveryAttention       = "attention"
	webhookLease            = 30 * time.Second
)

var webhookDelays = [...]time.Duration{10 * time.Second, time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour}

func (s *Service) WebhooksEnabled() bool { return s.webhook != nil }

// Each committed claim consumes a slot, even if the process is lost after POST.
// The lifetime attempt number is the fence. Manual retries only reset the round.
func (s *Service) DeliverWebhook(ctx context.Context) (bool, error) {
	if s.webhook == nil {
		return false, nil
	}
	var d model.MerchantDelivery
	var target string
	var claimed bool
	err := s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		err := tx.QueryRowCtx(ctx, &d, `SELECT * FROM merchant_delivery WHERE due_at<=UTC_TIMESTAMP(6)
   ORDER BY due_at,id LIMIT 1 FOR UPDATE SKIP LOCKED`)
		if errors.Is(err, sqlx.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if d.State == DeliverySending {
			if err = finishAttempt(ctx, tx, d, outcomeUnknown, 0); err != nil {
				return err
			}
			if d.RoundAttempts > int64(len(webhookDelays)) {
				_, err = tx.ExecCtx(ctx, "UPDATE merchant_delivery SET state=?,due_at=NULL WHERE id=?", DeliveryAttention, d.Id)
				return err
			}
		}
		var w model.MerchantWebhook
		if err = tx.QueryRowCtx(ctx, &w, "SELECT * FROM merchant_webhook WHERE merchant_id=?", d.MerchantId); err != nil {
			return err
		}
		if w.Version == d.EndpointVersion {
			target = w.Endpoint
		}
		claimed = true
		d.Attempts++
		d.RoundAttempts++
		if _, err = tx.ExecCtx(ctx, `UPDATE merchant_delivery SET state=?,attempts=?,round_attempts=?,due_at=TIMESTAMPADD(SECOND,?,UTC_TIMESTAMP(6)) WHERE id=?`, DeliverySending, d.Attempts, d.RoundAttempts, int64(webhookLease/time.Second), d.Id); err != nil {
			return err
		}
		_, err = tx.ExecCtx(ctx, "INSERT INTO merchant_delivery_attempt(delivery_id,attempt,endpoint_version,outcome) VALUES(?,?,?,?)", d.Id, d.Attempts, d.EndpointVersion, DeliverySending)
		return err
	})
	if err != nil || d.Id == 0 {
		return false, err
	}
	if !claimed {
		return true, nil
	}
	msg, err := s.webhookMessage(&d)
	if err != nil {
		return true, err
	}
	outcome, status, sendErr := s.webhook.deliver(ctx, target, msg)
	if sendErr != nil {
		logx.WithContext(ctx).Errorf("merchant webhook event=%s merchant=%s attempt=%d outcome=%s: %v", msg.EventIdx, msg.MerchantIdx, d.Attempts, outcome, sendErr)
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		state := DeliveryAttention
		var next any
		if outcome == outcomeAccepted {
			state = DeliveryDone
		} else if outcome != outcomeChanged && d.RoundAttempts <= int64(len(webhookDelays)) {
			state = DeliveryPending
			next = int64(webhookDelays[d.RoundAttempts-1] / time.Second)
		}
		result, err := tx.ExecCtx(ctx, `UPDATE merchant_delivery SET state=?,due_at=TIMESTAMPADD(SECOND,?,UTC_TIMESTAMP(6))
    WHERE id=? AND state=? AND attempts=?`, state, next, d.Id, DeliverySending, d.Attempts)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n == 0 {
			return err
		}
		return finishAttempt(ctx, tx, d, outcome, status)
	})
	return true, err
}

func finishAttempt(ctx context.Context, tx sqlx.Session, d model.MerchantDelivery, outcome string, status int) error {
	result, err := tx.ExecCtx(ctx, `UPDATE merchant_delivery_attempt SET outcome=?,http_status=?,finished_at=UTC_TIMESTAMP(6)
  WHERE delivery_id=? AND attempt=? AND outcome=?`, outcome, status, d.Id, d.Attempts, DeliverySending)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return errors.New("missing active webhook attempt")
	}
	return err
}
